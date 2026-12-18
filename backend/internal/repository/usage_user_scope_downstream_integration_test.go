//go:build integration

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/systemusage"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUsageLogUserScopes(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	client := tx.Client()
	repo := newUsageLogRepositoryWithSQL(client, tx)
	users := newUserRepositoryWithSQL(client, tx)
	keys := newAPIKeyRepositoryWithSQL(client, tx)
	account := mustCreateAccount(t, client, &service.Account{Name: "usage-scope"})
	start := time.Date(2036, 8, 28, 8, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)

	var ids []int64
	for i := range 3 {
		name := fmt.Sprintf("usage-scope-%d", i)
		user := mustCreateUser(t, client, &service.User{Email: name + "@example.com"})
		key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "sk-" + name, Name: name})
		_, err := repo.Create(ctx, &service.UsageLog{
			UserID: user.ID, APIKeyID: key.ID, AccountID: account.ID,
			Model: "gpt", InputTokens: 10, OutputTokens: 5,
			CreatedAt: start.Add(time.Minute),
		})
		require.NoError(t, err)
		ids = append(ids, user.ID)
	}
	// A global aggregate for the same hour must be used only in the all scope.
	_, err := tx.ExecContext(ctx, `INSERT INTO usage_dashboard_hourly (bucket_start, total_requests) VALUES ($1, 500)`, start)
	require.NoError(t, err)

	params := pagination.PaginationParams{Page: 1, PageSize: 1}
	filters := UsageLogFilters{AccountID: account.ID, StartTime: &start, EndTime: &end, ExactTotal: true}
	for _, tc := range []struct {
		name   string
		filter systemusage.UserFilter
		want   []int64
	}{
		{"all", systemusage.UserFilter{}, ids},
		{"user", systemusage.UserFilter{Scope: systemusage.ScopeUser, SystemUserIDs: ids[:2]}, ids[2:]},
		{"system", systemusage.UserFilter{Scope: systemusage.ScopeSystem, SystemUserIDs: ids[:2]}, ids[:2]},
		{"system without configured users", systemusage.UserFilter{Scope: systemusage.ScopeSystem}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scoped := tc.filter.WithContext(ctx)
			count := int64(len(tc.want))
			rows, page, err := repo.ListWithFilters(scoped, params, filters)
			require.NoError(t, err)
			require.Equal(t, count, page.Total)
			require.Len(t, rows, min(1, len(tc.want)))
			for _, row := range rows {
				require.Contains(t, tc.want, row.UserID)
			}

			stats, err := repo.GetStatsWithFilters(scoped, filters)
			require.NoError(t, err)
			require.Equal(t, count, stats.TotalRequests)
			require.Equal(t, count*15, stats.TotalTokens)
			for _, endpoint := range stats.EndpointPaths {
				require.Equal(t, count, endpoint.Requests)
			}

			trend, err := repo.GetUsageTrendWithUsageFilters(scoped, start, end, "hour", UsageLogFilters{})
			require.NoError(t, err)
			switch {
			case tc.filter.Scope == systemusage.ScopeAll:
				require.Len(t, trend, 1)
				require.EqualValues(t, 500, trend[0].Requests)
			case count > 0:
				require.Len(t, trend, 1)
				require.Equal(t, count, trend[0].Requests)
			default:
				require.Empty(t, trend)
			}

			models, err := repo.GetModelStatsWithUsageFiltersBySource(scoped, start, end, filters, usagestats.ModelSourceRequested)
			require.NoError(t, err)
			require.Len(t, models, min(1, len(tc.want)))
			for _, model := range models {
				require.Equal(t, count, model.Requests)
			}
			groups, err := repo.GetGroupStatsWithUsageFilters(scoped, start, end, filters)
			require.NoError(t, err)
			require.Len(t, groups, min(1, len(tc.want)))
			for _, group := range groups {
				require.Equal(t, count, group.Requests)
			}
			breakdown, err := repo.GetUserBreakdownStats(scoped, start, end, usagestats.UserBreakdownDimension{AccountID: account.ID}, 30)
			require.NoError(t, err)
			require.Len(t, breakdown, len(tc.want))
			for _, row := range breakdown {
				require.Contains(t, tc.want, row.UserID)
			}

			matchingKeys, err := keys.SearchAPIKeys(scoped, 0, "usage-scope-", 30)
			require.NoError(t, err)
			require.Len(t, matchingKeys, len(tc.want))
			for _, key := range matchingKeys {
				require.Contains(t, tc.want, key.UserID)
			}
			_, matchedUsers, err := users.ListWithFilters(scoped, params, service.UserListFilters{Search: "usage-scope-", IncludeDeleted: true})
			require.NoError(t, err)
			require.Equal(t, count, matchedUsers.Total)
		})
	}
}
