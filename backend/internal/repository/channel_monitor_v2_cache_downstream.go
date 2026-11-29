package repository

import (
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

const channelMonitorV2CacheExcludedUserIDsEnv = "SUB2API_SYSTEM_USER_IDS"

type channelMonitorV2CacheTokens struct {
	read, input int64
}

func loadChannelMonitorV2CacheExcludedUserIDs() []int64 {
	defaultUserIDs := []int64{1}
	value, set := os.LookupEnv(channelMonitorV2CacheExcludedUserIDsEnv)
	if !set {
		return defaultUserIDs
	}
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	userIDs := make([]int64, 0, len(parts))
	for _, part := range parts {
		userID, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err != nil || userID <= 0 {
			slog.Warn("Invalid channel monitor V2 cache user list, using the default", "env", channelMonitorV2CacheExcludedUserIDsEnv)
			return defaultUserIDs
		}
		userIDs = append(userIDs, userID)
	}
	return userIDs
}

func (r *channelMonitorV2Repository) excludesCacheUser(userID int64) bool {
	return slices.Contains(r.cacheExcludedUserIDs, userID)
}

func (r *channelMonitorV2Repository) cacheMetricsQuery(filter service.ChannelMonitorV2Filter, where string, args []any) (string, string, []any) {
	if len(r.cacheExcludedUserIDs) == 0 {
		return "", "", args
	}
	args = append(args, pq.Array(r.cacheExcludedUserIDs))
	// The subquery uses the same time, bucket, platform and group predicates as
	// the outer query. Joining one row per dimension preserves its totals.
	join := fmt.Sprintf(`
LEFT JOIN (
  SELECT m.bucket_start, m.platform, m.group_id, m.model,
         SUM(m.cache_read_tokens) AS read_tokens,
         SUM(m.input_tokens + m.cache_creation_tokens + m.cache_read_tokens) AS input_tokens
  FROM %s m
  %s AND m.user_id <> ALL($%d::bigint[])
  GROUP BY m.bucket_start, m.platform, m.group_id, m.model
) cache_metrics ON cache_metrics.bucket_start = m.bucket_start
  AND cache_metrics.platform = m.platform AND cache_metrics.group_id = m.group_id
  AND cache_metrics.model = m.model
`, channelMonitorV2UserMetricsTable(filter), where, len(args))
	return ",COALESCE(SUM(cache_metrics.read_tokens),0),COALESCE(SUM(cache_metrics.input_tokens),0)", join, args
}

func (a *metricAccumulator) addCacheTokens(f channelMonitorV2Fact) {
	if f.cacheTokens == nil {
		a.cacheTokens.read += f.CacheRead
		a.cacheTokens.input += f.Input + f.CacheCreation + f.CacheRead
		return
	}
	a.cacheTokens.read += f.cacheTokens.read
	a.cacheTokens.input += f.cacheTokens.input
}
