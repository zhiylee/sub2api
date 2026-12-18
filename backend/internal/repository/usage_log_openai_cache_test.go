package repository

import (
	"database/sql/driver"
	"slices"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUsageLogOpenAICacheDetails(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := &usageLogRepository{sql: db}
	columns := strings.Split(usageLogSelectColumns, ", ")
	index := slices.Index(columns[1:], "openai_cache_details") // SELECT 首列为 id
	require.NotEqual(t, -1, index)
	require.Equal(t, "jsonb", usageLogInsertArgTypes[index])
	for _, details := range []*service.OpenAICacheDetails{
		nil,
		{
			UpstreamCacheReadTokens: 6941, AttributedCachedTokens: new(8576),
			InstructionsCachedTokens: new(0), PromptCacheRule: "reuse_developer",
			CacheSubsidyTokens: 929, CacheSubsidyCost: 0.015,
			CacheSubsidyUpstreamCost: new(0.0), AttributionStatus: "valid",
		},
	} {
		prepared := prepareUsageLogInsert(&service.UsageLog{
			RequestID: "cache-test", APIKeyID: 1, InputTokens: 778, CacheReadTokens: 7870,
			OpenAICacheDetails: details,
		})
		batch, args := buildUsageLogBatchInsertQuery([]string{"one"}, map[string]usageLogInsertPrepared{"one": prepared})
		bestEffort, bestArgs := buildUsageLogBestEffortInsertQuery([]usageLogInsertPrepared{prepared})
		for _, query := range []string{batch, bestEffort} {
			require.Equal(t, 3, strings.Count(query, "openai_cache_details"))
		}
		require.Equal(t, args[1:], bestArgs)
		if details == nil {
			require.Nil(t, bestArgs[index])
		}
		// 用实际写入参数模拟数据库返回，检查列序、旧行 NULL 和显式零值。
		row := append([]driver.Value{int64(42)}, anySliceToDriverValues(bestArgs)...)
		mock.ExpectQuery("SELECT .*openai_cache_details.* FROM usage_logs WHERE id").
			WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows(columns).AddRow(row...))
		log, err := repo.GetByID(t.Context(), 42)
		require.NoError(t, err)
		require.Equal(t, details, log.OpenAICacheDetails)
		require.Equal(t, 7870, log.CacheReadTokens)
	}
	require.NoError(t, mock.ExpectationsWereMet())
}
