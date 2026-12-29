package repository

import (
	"context"
	"fmt"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/Wei-Shaw/sub2api/internal/pkg/systemusage"
	"github.com/lib/pq"
)

func usageUserScopeCondition(ctx context.Context, column string, args []any) (string, []any) {
	filter := systemusage.UserFilterFromContext(ctx)
	var operator string
	switch filter.Scope {
	case systemusage.ScopeUser:
		if len(filter.SystemUserIDs) == 0 {
			return "", args
		}
		operator = "<> ALL"
	case systemusage.ScopeSystem:
		if len(filter.SystemUserIDs) == 0 {
			return "FALSE", args
		}
		operator = "= ANY"
	default:
		return "", args
	}
	condition := fmt.Sprintf("%s %s($%d::bigint[])", column, operator, len(args)+1)
	return condition, append(args, pq.Array(filter.SystemUserIDs))
}

func appendUsageUserScopeQueryFilter(ctx context.Context, query string, column string, args []any) (string, []any) {
	condition, args := usageUserScopeCondition(ctx, column, args)
	if condition != "" {
		query += " AND " + condition
	}
	return query, args
}

func usageUserScopePredicate(ctx context.Context, column string) func(*entsql.Selector) {
	filter := systemusage.UserFilterFromContext(ctx)
	switch filter.Scope {
	case systemusage.ScopeUser:
		if len(filter.SystemUserIDs) > 0 {
			return entsql.FieldNotIn(column, filter.SystemUserIDs...)
		}
	case systemusage.ScopeSystem:
		return entsql.FieldIn(column, filter.SystemUserIDs...)
	}
	return nil
}
