package repository

import (
	"context"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestChannelMonitorV2CacheExcludedUsersFromEnv(t *testing.T) {
	t.Setenv(channelMonitorV2CacheExcludedUserIDsEnv, "")
	require.Empty(t, loadChannelMonitorV2CacheExcludedUserIDs())
	require.NoError(t, os.Unsetenv(channelMonitorV2CacheExcludedUserIDsEnv))
	require.True(t, NewChannelMonitorV2Repository(nil).(*channelMonitorV2Repository).excludesCacheUser(1))

	t.Setenv(channelMonitorV2CacheExcludedUserIDsEnv, " 42, 7 ")
	require.Equal(t, []int64{42, 7}, loadChannelMonitorV2CacheExcludedUserIDs())

	t.Setenv(channelMonitorV2CacheExcludedUserIDsEnv, "42, -7")
	require.Equal(t, []int64{1}, loadChannelMonitorV2CacheExcludedUserIDs())
}

func TestChannelMonitorV2LoadFactsUsesScopedCacheSamples(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	repo := &channelMonitorV2Repository{db: db, cacheExcludedUserIDs: []int64{1}}
	start := time.Date(2026, time.November, 29, 1, 0, 0, 0, time.UTC)
	filter := service.ChannelMonitorV2Filter{
		Start: start, End: start.Add(15 * time.Minute), Bucket: 5 * time.Minute,
		RestrictGroups: true, AllowedGroupIDs: []int64{12},
	}
	cfg := service.ChannelMonitorV2Config{
		Platforms: []service.ChannelMonitorV2PlatformConfig{{Platform: "openai", Enabled: true}},
	}
	const scopedCache = `FROM channel_monitor_v2_user_metrics_rollup m
		WHERE m.bucket_start >= $1 AND m.bucket_start < $2 AND m.platform = ANY($3)
		AND m.group_id = ANY($4) AND m.bucket_seconds = $5 AND m.user_id <> ALL($6::bigint[])`
	mock.ExpectQuery(regexp.QuoteMeta(scopedCache)).
		WithArgs(start, filter.End, pq.Array([]string{"openai"}), pq.Array([]int64{12}), 300, pq.Array([]int64{1})).
		WillReturnRows(sqlmock.NewRows([]string{
			"start", "platform", "group_id", "group", "model", "success", "errors", "affected", "attempts",
			"input", "output", "cache_create", "cache_read", "ttft_sum", "ttft_count", "duration_sum", "duration_count",
			"sample_cache_read", "sample_input",
		}).
			AddRow(start, "openai", 12, "", "gpt", 10, 1, 0, 0, 260, 90, 5, 95, 5000, 10, 10000, 10, 75, 100).
			AddRow(start.Add(5*time.Minute), "openai", 12, "", "gpt", 8, 0, 0, 0, 120, 60, 0, 80, 4000, 8, 8000, 8, 0, 0).
			AddRow(start.Add(10*time.Minute), "openai", 12, "", "gpt", 2, 0, 0, 0, 50, 5, 0, 0, 500, 2, 1000, 2, 0, 50))

	facts, err := repo.loadFacts(context.Background(), filter, cfg, true)
	require.NoError(t, err)
	require.Len(t, facts, 3)
	total := newMetricAccumulator()
	for _, fact := range facts {
		total.addFact(fact)
	}
	metrics := total.metric(15, true)
	require.EqualValues(t, 21, metrics.RequestCount)
	require.EqualValues(t, 175, metrics.CacheReadTokens)
	require.EqualValues(t, 765, metrics.TokenCount)
	require.EqualValues(t, 20, metrics.TTFT.SampleCount)
	require.EqualValues(t, 75, metrics.CacheRateNumerator)
	require.EqualValues(t, 150, metrics.CacheRateDenominator)
	require.Equal(t, 0.5, metrics.CacheRate)
	require.True(t, metrics.CacheRateHasSamples)

	probeOnly := newMetricAccumulator()
	probeOnly.addFact(facts[1])
	probeMetrics := probeOnly.metric(5, true)
	require.EqualValues(t, 8, probeMetrics.SuccessRequests)
	require.False(t, probeMetrics.CacheRateHasSamples)
	thresholds := service.DefaultChannelMonitorV2HealthThresholds()
	thresholds.MinimumSample = 1
	probeHealth := service.ChannelMonitorV2HealthForWithThresholds(probeMetrics, thresholds)
	require.NotNil(t, probeHealth.Score)
	require.Nil(t, probeHealth.CacheScore)

	misses := newMetricAccumulator()
	misses.addFact(facts[2])
	missMetrics := misses.metric(5, true)
	require.True(t, missMetrics.CacheRateHasSamples)
	require.Zero(t, missMetrics.CacheRate)
	require.NotNil(t, service.ChannelMonitorV2HealthForWithThresholds(missMetrics, thresholds).CacheScore)
	require.NoError(t, mock.ExpectationsWereMet())
}
