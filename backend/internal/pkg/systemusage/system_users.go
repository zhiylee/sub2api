package systemusage

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const userIDsEnv = "SUB2API_SYSTEM_USER_IDS"

var configuredUserIDs = sync.OnceValue(loadUserIDs)

// UserIDs returns the system accounts configured for this process.
func UserIDs() []int64 {
	return slices.Clone(configuredUserIDs())
}

func loadUserIDs() []int64 {
	value, set := os.LookupEnv(userIDsEnv)
	if !set {
		return []int64{1}
	}
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	userIDs := make([]int64, 0, len(parts))
	for _, part := range parts {
		id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err != nil || id <= 0 {
			slog.Warn("Invalid system user list, using the default", "env", userIDsEnv)
			return []int64{1}
		}
		userIDs = append(userIDs, id)
	}
	return userIDs
}

type Scope string

const (
	ScopeAll    Scope = ""
	ScopeUser   Scope = "user"
	ScopeSystem Scope = "system"
)

// UserFilter belongs to an explicitly scoped admin usage read. The configured
// IDs are resolved once for the request so its queries and cache keys agree.
type UserFilter struct {
	Scope         Scope
	SystemUserIDs []int64
}

type userFilterKey struct{}

func (f UserFilter) WithContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, userFilterKey{}, f)
}

func UserFilterFromContext(ctx context.Context) UserFilter {
	filter, _ := ctx.Value(userFilterKey{}).(UserFilter)
	return filter
}
