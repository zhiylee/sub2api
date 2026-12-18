package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	openAIHTTPFirstOutputSettingsKey       = "openai_first_output_timeout_settings"
	openAIHTTPFirstOutputSettingsCacheTTL  = 60 * time.Second
	openAIHTTPFirstOutputSettingsErrorTTL  = 5 * time.Second
	openAIHTTPFirstOutputSettingsDBTimeout = 2 * time.Second
)

// OpenAIHTTPFirstOutputSettings holds the stored overrides. A nil timeout
// inherits the value read at startup. A pointer to zero is an explicit override.
type OpenAIHTTPFirstOutputSettings struct {
	TimeoutSeconds           *int `json:"timeout_seconds"`
	HighEffortTimeoutSeconds *int `json:"high_effort_timeout_seconds"`
	RetrySameAccountOnce     bool `json:"retry_same_account_once"`
}

func (settings OpenAIHTTPFirstOutputSettings) validate() error {
	if seconds := settings.TimeoutSeconds; seconds != nil && *seconds != 0 && (*seconds < 30 || *seconds > 600) {
		return infraerrors.BadRequest("INVALID_OPENAI_FIRST_OUTPUT_TIMEOUT", "timeout_seconds must be null, 0 or between 30 and 600")
	}
	if seconds := settings.HighEffortTimeoutSeconds; seconds != nil && *seconds != 0 && (*seconds < 30 || *seconds > 1800) {
		return infraerrors.BadRequest("INVALID_OPENAI_FIRST_OUTPUT_TIMEOUT", "high_effort_timeout_seconds must be null, 0 or between 30 and 1800")
	}
	return nil
}

func (settings OpenAIHTTPFirstOutputSettings) clone() OpenAIHTTPFirstOutputSettings {
	if settings.TimeoutSeconds != nil {
		settings.TimeoutSeconds = new(*settings.TimeoutSeconds)
	}
	if settings.HighEffortTimeoutSeconds != nil {
		settings.HighEffortTimeoutSeconds = new(*settings.HighEffortTimeoutSeconds)
	}
	return settings
}

type cachedOpenAIHTTPFirstOutputSettings struct {
	settings  OpenAIHTTPFirstOutputSettings
	expiresAt time.Time
}

type openAIHTTPFirstOutputSettingsCache struct {
	value atomic.Pointer[cachedOpenAIHTTPFirstOutputSettings]
	// Serialize DB reads and writes with cache publication so a slow read
	// cannot overwrite a value just saved by an administrator.
	mu sync.Mutex
}

// GetOpenAIHTTPFirstOutputSettings reads the stored overrides for the admin API.
func (s *SettingService) GetOpenAIHTTPFirstOutputSettings(ctx context.Context) (OpenAIHTTPFirstOutputSettings, error) {
	var settings OpenAIHTTPFirstOutputSettings
	raw, err := s.settingRepo.GetValue(ctx, openAIHTTPFirstOutputSettingsKey)
	if errors.Is(err, ErrSettingNotFound) || (err == nil && raw == "") {
		return settings, nil
	}
	if err != nil {
		return settings, fmt.Errorf("get OpenAI first output timeout settings: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		return OpenAIHTTPFirstOutputSettings{}, fmt.Errorf("decode OpenAI first output timeout settings: %w", err)
	}
	if err := settings.validate(); err != nil {
		return OpenAIHTTPFirstOutputSettings{}, fmt.Errorf("invalid stored OpenAI first output timeout settings: %s", err)
	}
	return settings, nil
}

func (s *SettingService) InheritedOpenAIHTTPFirstOutputTimeouts() (timeoutSeconds, highEffortTimeoutSeconds int) {
	if s.cfg == nil {
		return 0, 0
	}
	return s.cfg.Gateway.OpenAIFirstOutputTimeoutSeconds, s.cfg.Gateway.OpenAIHighEffortFirstOutputTimeoutSeconds
}

func (s *SettingService) SetOpenAIHTTPFirstOutputSettings(ctx context.Context, settings OpenAIHTTPFirstOutputSettings) error {
	settings = settings.clone()
	if err := settings.validate(); err != nil {
		return err
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return fmt.Errorf("encode OpenAI first output timeout settings: %w", err)
	}

	cache := &s.openAIHTTPFirstOutputSettings
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if err := s.settingRepo.Set(ctx, openAIHTTPFirstOutputSettingsKey, string(data)); err != nil {
		return fmt.Errorf("save OpenAI first output timeout settings: %w", err)
	}
	cache.value.Store(&cachedOpenAIHTTPFirstOutputSettings{
		settings:  settings,
		expiresAt: time.Now().Add(openAIHTTPFirstOutputSettingsCacheTTL),
	})
	return nil
}

// GetOpenAIHTTPFirstOutputSettingsCached returns the raw overrides for a gateway attempt.
func (s *SettingService) GetOpenAIHTTPFirstOutputSettingsCached(ctx context.Context) OpenAIHTTPFirstOutputSettings {
	if s == nil || s.settingRepo == nil {
		return OpenAIHTTPFirstOutputSettings{}
	}
	cache := &s.openAIHTTPFirstOutputSettings
	if cached := cache.value.Load(); cached != nil && time.Now().Before(cached.expiresAt) {
		return cached.settings.clone()
	}

	cache.mu.Lock()
	defer cache.mu.Unlock()
	cached := cache.value.Load()
	if cached != nil && time.Now().Before(cached.expiresAt) {
		return cached.settings.clone()
	}

	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), openAIHTTPFirstOutputSettingsDBTimeout)
	defer cancel()
	settings, err := s.GetOpenAIHTTPFirstOutputSettings(dbCtx)
	ttl := openAIHTTPFirstOutputSettingsCacheTTL
	if err != nil {
		slog.Warn("Failed to load OpenAI first output timeout settings", "error", err)
		ttl = openAIHTTPFirstOutputSettingsErrorTTL
		if cached != nil {
			settings = cached.settings
		}
	}
	cache.value.Store(&cachedOpenAIHTTPFirstOutputSettings{settings: settings, expiresAt: time.Now().Add(ttl)})
	return settings.clone()
}
