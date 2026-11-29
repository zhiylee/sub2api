package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/systemusage"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAdminUsageUserScope(t *testing.T) {
	t.Setenv("SUB2API_SYSTEM_USER_IDS", "42, 7")
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		query string
		scope systemusage.Scope
		ok    bool
	}{
		{"", systemusage.ScopeAll, true},
		{"all", systemusage.ScopeAll, true},
		{"user", systemusage.ScopeUser, true},
		{"system", systemusage.ScopeSystem, true},
		{"other", systemusage.ScopeAll, false},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/?usage_scope="+tc.query, nil)
		require.Equal(t, tc.ok, bindUsageUserScope(c))
		filter := systemusage.UserFilterFromContext(c.Request.Context())
		require.Equal(t, tc.scope, filter.Scope)
		if tc.scope != systemusage.ScopeAll {
			require.Equal(t, []int64{42, 7}, filter.SystemUserIDs)
		}
	}
}

func TestScopedUsageCacheKeyIncludesUserScope(t *testing.T) {
	ctx := context.Background()
	const key = `{"user_id":0}`
	require.Equal(t, key, scopedUsageCacheKey(ctx, key))
	user := systemusage.UserFilter{Scope: systemusage.ScopeUser, SystemUserIDs: []int64{42, 7}}
	system := systemusage.UserFilter{Scope: systemusage.ScopeSystem, SystemUserIDs: []int64{42, 7}}
	systemKey := scopedUsageCacheKey(system.WithContext(ctx), key)
	require.NotEqual(t, key, scopedUsageCacheKey(user.WithContext(ctx), key))
	require.NotEqual(t, scopedUsageCacheKey(user.WithContext(ctx), key), systemKey)
	system.SystemUserIDs = []int64{11}
	require.NotEqual(t, systemKey, scopedUsageCacheKey(system.WithContext(ctx), key))
}
