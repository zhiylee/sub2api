package service

import (
	"context"
	"errors"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var ErrPromptCacheSettingsChanged = infraerrors.Conflict("PROMPT_CACHE_SETTINGS_CHANGED", "Account settings changed. Refresh before saving.")

type OpenAIPromptCacheSettings struct {
	Models    []string  `json:"models"`
	Version   string    `json:"version"`
	UpdatedAt time.Time `json:"updated_at"`
}

type promptCacheSettingsRepository interface {
	UpdateOpenAIPromptCacheModels(context.Context, *Account, []string) (time.Time, error)
}

func (s *AccountTestService) UpdateOpenAIPromptCacheModel(ctx context.Context, id int64, requested, final, version string, enabled bool) (*OpenAIPromptCacheSettings, error) {
	account, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	info, err := inspectPromptCacheModel(account, strings.TrimSpace(requested))
	if err != nil || final != info.FinalModel || version != info.Version {
		return nil, ErrPromptCacheSettingsChanged
	}
	current := openAIPromptCacheModels(account)
	if enabled == info.Enabled {
		if current == nil {
			current = []string{}
		}
		return &OpenAIPromptCacheSettings{Models: current, Version: info.Version, UpdatedAt: info.UpdatedAt}, nil
	}
	models := make([]string, 0, len(current)+1)
	key := openAIPromptCacheModelID(final)
	for _, existing := range current {
		if openAIPromptCacheModelID(existing) != key {
			models = append(models, existing)
		}
	}
	if enabled {
		models = append(models, key)
	}
	repo, ok := s.accountRepo.(promptCacheSettingsRepository)
	if !ok {
		return nil, errors.New("prompt cache model persistence unavailable")
	}
	updated, err := repo.UpdateOpenAIPromptCacheModels(ctx, account, models)
	if err != nil {
		return nil, err
	}
	subsidies := OpenAIPromptCacheModelUpdates(account, models)[OpenAICacheSubsidyExtraKey]
	return &OpenAIPromptCacheSettings{Models: models, Version: promptCacheProbeDigest(info.BaselineKey, models, subsidies), UpdatedAt: updated}, nil
}
