package admin

import (
	"context"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/systemusage"
	"github.com/gin-gonic/gin"
)

func bindUsageUserScope(c *gin.Context) bool {
	scope := systemusage.Scope(strings.TrimSpace(c.Query("usage_scope")))
	switch scope {
	case systemusage.ScopeAll, "all":
		return true
	case systemusage.ScopeUser, systemusage.ScopeSystem:
		ids := systemusage.UserIDs()
		if scope == systemusage.ScopeUser && len(ids) == 0 {
			return true
		}
		filter := systemusage.UserFilter{Scope: scope, SystemUserIDs: ids}
		c.Request = c.Request.WithContext(filter.WithContext(c.Request.Context()))
		return true
	default:
		response.BadRequest(c, "Invalid usage_scope, use all, user, or system")
		return false
	}
}

func scopedUsageCacheKey(ctx context.Context, key string) string {
	filter := systemusage.UserFilterFromContext(ctx)
	if filter.Scope == systemusage.ScopeAll {
		return key
	}
	return key + "/" + mustMarshalDashboardCacheKey(filter)
}
