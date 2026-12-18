package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	accountErrorPolicyDefaultsKey       = "account_error_policy_defaults"
	accountErrorPolicyDefaultsCacheTTL  = 60 * time.Second
	accountErrorPolicyDefaultsErrorTTL  = 5 * time.Second
	accountErrorPolicyDefaultsDBTimeout = 2 * time.Second
)

type AccountErrorPolicyDefaults struct {
	PoolModeRetryStatusCodes []int `json:"pool_mode_retry_status_codes"`
	CustomErrorCodes         []int `json:"custom_error_codes"`
}

func normalizeAccountErrorPolicyStatusCodes(field string, codes []int) ([]int, error) {
	for _, code := range codes {
		if code < 100 || code > 599 {
			return nil, infraerrors.BadRequest("INVALID_ACCOUNT_ERROR_POLICY_DEFAULTS", field+" must contain integers between 100 and 599")
		}
	}
	normalized := append([]int{}, codes...)
	slices.Sort(normalized)
	return slices.Compact(normalized), nil
}

func (settings AccountErrorPolicyDefaults) normalized() (AccountErrorPolicyDefaults, error) {
	retryCodes, err := normalizeAccountErrorPolicyStatusCodes("pool_mode_retry_status_codes", settings.PoolModeRetryStatusCodes)
	if err != nil {
		return AccountErrorPolicyDefaults{}, err
	}
	customCodes, err := normalizeAccountErrorPolicyStatusCodes("custom_error_codes", settings.CustomErrorCodes)
	if err != nil {
		return AccountErrorPolicyDefaults{}, err
	}
	return AccountErrorPolicyDefaults{PoolModeRetryStatusCodes: retryCodes, CustomErrorCodes: customCodes}, nil
}

type cachedAccountErrorPolicyDefaults struct {
	settings  AccountErrorPolicyDefaults
	expiresAt time.Time
}

type accountErrorPolicyDefaultsCache struct {
	value atomic.Pointer[cachedAccountErrorPolicyDefaults]
	// Serialize DB writes and refreshes so a slow read cannot restore older settings.
	mu sync.Mutex
}

func (s *SettingService) GetAccountErrorPolicyDefaults(ctx context.Context) (AccountErrorPolicyDefaults, error) {
	var settings AccountErrorPolicyDefaults
	raw, err := s.settingRepo.GetValue(ctx, accountErrorPolicyDefaultsKey)
	if errors.Is(err, ErrSettingNotFound) || (err == nil && raw == "") {
		return AccountErrorPolicyDefaults{PoolModeRetryStatusCodes: []int{}, CustomErrorCodes: []int{}}, nil
	}
	if err != nil {
		return settings, fmt.Errorf("get account error policy defaults: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		return AccountErrorPolicyDefaults{}, fmt.Errorf("decode account error policy defaults: %w", err)
	}
	if settings.PoolModeRetryStatusCodes == nil || settings.CustomErrorCodes == nil {
		return AccountErrorPolicyDefaults{}, errors.New("invalid stored account error policy defaults: both status code lists must be arrays")
	}
	normalized, err := settings.normalized()
	if err != nil {
		return AccountErrorPolicyDefaults{}, fmt.Errorf("invalid stored account error policy defaults: %s", err)
	}
	return normalized, nil
}

func (s *SettingService) SetAccountErrorPolicyDefaults(ctx context.Context, settings AccountErrorPolicyDefaults) (AccountErrorPolicyDefaults, error) {
	settings, err := settings.normalized()
	if err != nil {
		return AccountErrorPolicyDefaults{}, err
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return AccountErrorPolicyDefaults{}, fmt.Errorf("encode account error policy defaults: %w", err)
	}

	cache := &s.accountErrorPolicyDefaults
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if err := s.settingRepo.Set(ctx, accountErrorPolicyDefaultsKey, string(data)); err != nil {
		return AccountErrorPolicyDefaults{}, fmt.Errorf("save account error policy defaults: %w", err)
	}
	cache.value.Store(&cachedAccountErrorPolicyDefaults{
		settings:  settings,
		expiresAt: time.Now().Add(accountErrorPolicyDefaultsCacheTTL),
	})
	return AccountErrorPolicyDefaults{
		PoolModeRetryStatusCodes: slices.Clone(settings.PoolModeRetryStatusCodes),
		CustomErrorCodes:         slices.Clone(settings.CustomErrorCodes),
	}, nil
}

// accountErrorPolicyDefaultsCached returns read-only lists for gateway decisions.
func (s *SettingService) accountErrorPolicyDefaultsCached() AccountErrorPolicyDefaults {
	cache := &s.accountErrorPolicyDefaults
	if cached := cache.value.Load(); cached != nil && time.Now().Before(cached.expiresAt) {
		return cached.settings
	}

	cache.mu.Lock()
	defer cache.mu.Unlock()
	cached := cache.value.Load()
	if cached != nil && time.Now().Before(cached.expiresAt) {
		return cached.settings
	}

	ctx, cancel := context.WithTimeout(context.Background(), accountErrorPolicyDefaultsDBTimeout)
	defer cancel()
	settings, err := s.GetAccountErrorPolicyDefaults(ctx)
	ttl := accountErrorPolicyDefaultsCacheTTL
	if err != nil {
		slog.Warn("Failed to load account error policy defaults", "error", err)
		ttl = accountErrorPolicyDefaultsErrorTTL
		if cached != nil {
			settings = cached.settings
		}
	}
	cache.value.Store(&cachedAccountErrorPolicyDefaults{settings: settings, expiresAt: time.Now().Add(ttl)})
	return settings
}
