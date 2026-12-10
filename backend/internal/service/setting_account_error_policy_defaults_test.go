//go:build unit

package service

import (
	"errors"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestAccountErrorPolicyDefaults_AccountDecisions(t *testing.T) {
	settings := NewSettingService(newMockSettingRepo(), &config.Config{})
	previous := accountErrorPolicyDefaultsService.Swap(settings)
	t.Cleanup(func() { accountErrorPolicyDefaultsService.Store(previous) })
	ctx := t.Context()
	accountRepo := &errorPolicyRepoStub{}
	policy := NewRateLimitService(accountRepo, nil, &config.Config{}, nil, nil)
	account := &Account{Type: AccountTypeAPIKey, Credentials: map[string]any{
		"pool_mode":                             true,
		"custom_error_codes_use_system_default": true,
	}}
	require.True(t, account.IsPoolModeRetryableStatus(http.StatusTooManyRequests))
	require.False(t, account.IsCustomErrorCodesEnabled())
	require.True(t, account.ShouldHandleErrorCode(http.StatusForbidden))
	require.Equal(t, ErrorPolicySkipped, policy.CheckErrorPolicy(ctx, account, http.StatusForbidden, nil))

	saved, err := settings.SetAccountErrorPolicyDefaults(ctx, AccountErrorPolicyDefaults{
		PoolModeRetryStatusCodes: []int{http.StatusServiceUnavailable},
		CustomErrorCodes:         []int{http.StatusGone},
	})
	require.NoError(t, err)
	saved.CustomErrorCodes[0] = http.StatusForbidden
	require.True(t, account.IsPoolModeRetryableStatus(http.StatusServiceUnavailable))
	require.False(t, account.IsPoolModeRetryableStatus(http.StatusTooManyRequests))
	require.True(t, account.IsCustomErrorCodesEnabled())
	require.False(t, account.ShouldHandleErrorCode(http.StatusForbidden))
	require.Equal(t, ErrorPolicyMatched, policy.CheckErrorPolicy(ctx, account, http.StatusGone, nil))
	require.Equal(t, ErrorPolicySkipped, policy.CheckErrorPolicy(ctx, account, http.StatusForbidden, nil))
	require.False(t, policy.HandleUpstreamError(ctx, account, http.StatusBadGateway, nil, nil))
	require.Equal(t, 0, accountRepo.setErrCalls)
	require.True(t, policy.HandleUpstreamError(ctx, account, http.StatusGone, nil, nil))
	require.Equal(t, 1, accountRepo.setErrCalls)

	account.Credentials["pool_mode_retry_status_codes"] = "invalid stored value"
	require.True(t, account.IsPoolModeRetryableStatus(http.StatusServiceUnavailable))
	account.Credentials["pool_mode_retry_status_codes"] = []any{float64(http.StatusTooManyRequests)}
	require.True(t, account.IsPoolModeRetryableStatus(http.StatusTooManyRequests))
	require.False(t, account.IsPoolModeRetryableStatus(http.StatusServiceUnavailable))
	account.Credentials["pool_mode_retry_status_codes"] = []any{}
	require.False(t, account.IsPoolModeRetryableStatus(http.StatusServiceUnavailable))

	account.Credentials["custom_error_codes_enabled"] = true
	account.Credentials["custom_error_codes"] = []any{float64(http.StatusForbidden)}
	require.True(t, account.IsCustomErrorCodesEnabled())
	require.False(t, account.ShouldHandleErrorCode(http.StatusForbidden))
	require.True(t, account.ShouldHandleErrorCode(http.StatusGone))

	account.Credentials["custom_error_codes_use_system_default"] = false
	require.True(t, account.ShouldHandleErrorCode(http.StatusForbidden))
	require.False(t, account.ShouldHandleErrorCode(http.StatusGone))
	account.Credentials["custom_error_codes"] = []any{}
	require.True(t, account.IsCustomErrorCodesEnabled())
	require.True(t, account.ShouldHandleErrorCode(http.StatusForbidden))
	delete(account.Credentials, "custom_error_codes")
	require.True(t, account.IsCustomErrorCodesEnabled())
	require.True(t, account.ShouldHandleErrorCode(http.StatusForbidden))

	account.Credentials["custom_error_codes_use_system_default"] = true
	account.Credentials["custom_error_codes_enabled"] = false
	require.False(t, account.IsCustomErrorCodesEnabled())
	require.True(t, account.ShouldHandleErrorCode(http.StatusForbidden))
	delete(account.Credentials, "custom_error_codes_enabled")
	account.Type = AccountTypeBedrock
	require.False(t, account.IsCustomErrorCodesEnabled())
	require.True(t, account.ShouldHandleErrorCode(http.StatusForbidden))

	account.Type = AccountTypeAPIKey
	delete(account.Credentials, "pool_mode_retry_status_codes")
	_, err = settings.SetAccountErrorPolicyDefaults(ctx, AccountErrorPolicyDefaults{})
	require.NoError(t, err)
	require.True(t, account.IsPoolModeRetryableStatus(http.StatusTooManyRequests))
	require.False(t, account.IsCustomErrorCodesEnabled())
	require.True(t, account.ShouldHandleErrorCode(http.StatusForbidden))
	require.False(t, policy.HandleUpstreamError(ctx, account, http.StatusBadGateway, nil, nil))
	require.Equal(t, 1, accountRepo.setErrCalls)
}

func TestAccountErrorPolicyDefaults_CacheKeepsLastKnownOnReadFailure(t *testing.T) {
	ctx := t.Context()
	repo := newMockSettingRepo()
	writer := NewSettingService(repo, &config.Config{})
	reader := NewSettingService(repo, &config.Config{})
	old, err := writer.SetAccountErrorPolicyDefaults(ctx, AccountErrorPolicyDefaults{CustomErrorCodes: []int{503}})
	require.NoError(t, err)
	require.Equal(t, old, reader.accountErrorPolicyDefaultsCached())

	expire := func() {
		cache := &reader.accountErrorPolicyDefaults
		cache.value.Store(&cachedAccountErrorPolicyDefaults{settings: cache.value.Load().settings})
	}
	next, err := writer.SetAccountErrorPolicyDefaults(ctx, AccountErrorPolicyDefaults{CustomErrorCodes: []int{502}})
	require.NoError(t, err)
	require.Equal(t, next, writer.accountErrorPolicyDefaultsCached())
	require.Equal(t, old, reader.accountErrorPolicyDefaultsCached())

	expire()
	repo.getValueErr = errors.New("settings DB unavailable")
	require.Equal(t, old, reader.accountErrorPolicyDefaultsCached())
	repo.getValueErr = nil
	require.NoError(t, repo.Set(ctx, accountErrorPolicyDefaultsKey, `{"pool_mode_retry_status_codes":[],"custom_error_codes":null}`))
	_, err = reader.GetAccountErrorPolicyDefaults(ctx)
	require.Error(t, err)
	expire()
	require.Equal(t, old, reader.accountErrorPolicyDefaultsCached())

	_, err = writer.SetAccountErrorPolicyDefaults(ctx, next)
	require.NoError(t, err)
	expire()
	require.Equal(t, next, reader.accountErrorPolicyDefaultsCached())
}
