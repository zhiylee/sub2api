package service

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var ErrPromptCacheSettingsChanged = infraerrors.Conflict("PROMPT_CACHE_SETTINGS_CHANGED", "Account settings changed. Refresh before saving.")

type OpenAIPromptCacheSettings struct {
	Models       []string       `json:"models"`
	Subsidies    map[string]any `json:"subsidies"`
	Version      string         `json:"version"`
	UpdatedAt    time.Time      `json:"updated_at"`
	LegacyCompat bool           `json:"legacy_compat"`
}

type promptCacheSettingsRepository interface {
	UpdateOpenAIPromptCacheSettings(context.Context, *Account, map[string]any) (time.Time, error)
}

func (s *AccountTestService) UpdateOpenAIPromptCacheModel(ctx context.Context, id int64, requested, final, version string, enabled bool, legacyCompat *bool) (*OpenAIPromptCacheSettings, error) {
	account, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	info, err := inspectPromptCacheModel(account, strings.TrimSpace(requested))
	if err != nil || final != info.FinalModel || version != info.Version {
		return nil, ErrPromptCacheSettingsChanged
	}
	models := openAIPromptCacheModels(account)
	updates := make(map[string]any)
	compat := info.LegacyCompat
	if legacyCompat != nil && *legacyCompat != compat {
		compat = *legacyCompat
		updates[OpenAIPromptCacheLegacyCompatExtraKey] = compat
	}
	subsidies := account.Extra[OpenAICacheSubsidyExtraKey]
	if enabled != info.Enabled {
		key := openAIPromptCacheModelID(final)
		if enabled {
			models = append(slices.Clone(models), key)
		} else {
			models = slices.DeleteFunc(slices.Clone(models), func(existing string) bool {
				return openAIPromptCacheModelID(existing) == key
			})
		}
		maps.Copy(updates, OpenAIPromptCacheModelUpdates(account, models))
		if retained, found := updates[OpenAICacheSubsidyExtraKey]; found {
			subsidies = retained
		}
	}
	updated := info.UpdatedAt
	if len(updates) > 0 {
		repo, ok := s.accountRepo.(promptCacheSettingsRepository)
		if !ok {
			return nil, errors.New("prompt cache model persistence unavailable")
		}
		updated, err = repo.UpdateOpenAIPromptCacheSettings(ctx, account, updates)
		if err != nil {
			return nil, err
		}
		version = promptCacheProbeDigest(info.BaselineKey, models, subsidies, compat)
	}
	if models == nil {
		models = []string{}
	}
	// 诊断可能在账号编辑页打开后才读取配置。回传本次保存保留的补贴，避免旧表单覆盖它。
	saved := Account{Extra: map[string]any{openAIPromptCacheModelsKey: models, OpenAICacheSubsidyExtraKey: subsidies}}
	rules := saved.OpenAICacheSubsidiesForEdit()
	if rules == nil {
		rules = map[string]any{}
	}
	return &OpenAIPromptCacheSettings{
		Models: models, Subsidies: rules, Version: version, UpdatedAt: updated, LegacyCompat: compat,
	}, nil
}
