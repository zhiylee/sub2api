package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOpenAIHTTPFirstOutputSettingsCacheCopiesOverrides(t *testing.T) {
	ctx := context.Background()
	svc := NewSettingService(&panelRateLimitSettingRepo{}, nil)
	var missingService *SettingService
	require.Equal(t, OpenAIHTTPFirstOutputSettings{}, missingService.GetOpenAIHTTPFirstOutputSettingsCached(ctx))
	require.Equal(t, OpenAIHTTPFirstOutputSettings{}, svc.GetOpenAIHTTPFirstOutputSettingsCached(ctx))

	settings := OpenAIHTTPFirstOutputSettings{
		TimeoutSeconds:           new(0),
		HighEffortTimeoutSeconds: new(240),
		RetrySameAccountOnce:     true,
	}
	require.NoError(t, svc.SetOpenAIHTTPFirstOutputSettings(ctx, settings))
	*settings.TimeoutSeconds = 75
	*settings.HighEffortTimeoutSeconds = 300

	cached := svc.GetOpenAIHTTPFirstOutputSettingsCached(ctx)
	require.Equal(t, 0, *cached.TimeoutSeconds)
	require.Equal(t, 240, *cached.HighEffortTimeoutSeconds)
	require.True(t, cached.RetrySameAccountOnce)
	*cached.HighEffortTimeoutSeconds = 600

	stored, err := svc.GetOpenAIHTTPFirstOutputSettings(ctx)
	require.NoError(t, err)
	require.Equal(t, 0, *stored.TimeoutSeconds)
	require.Equal(t, 240, *stored.HighEffortTimeoutSeconds)
	require.Equal(t, stored, svc.GetOpenAIHTTPFirstOutputSettingsCached(ctx))

	require.NoError(t, svc.SetOpenAIHTTPFirstOutputSettings(ctx, OpenAIHTTPFirstOutputSettings{}))
	require.Equal(t, OpenAIHTTPFirstOutputSettings{}, svc.GetOpenAIHTTPFirstOutputSettingsCached(ctx))
}

func TestOpenAIHTTPFirstOutputSettingsCacheRefreshesAfterExpiry(t *testing.T) {
	ctx := context.Background()
	repo := &panelRateLimitSettingRepo{}
	first := NewSettingService(repo, nil)
	second := NewSettingService(repo, nil)
	require.Equal(t, OpenAIHTTPFirstOutputSettings{}, second.GetOpenAIHTTPFirstOutputSettingsCached(ctx))

	want := OpenAIHTTPFirstOutputSettings{TimeoutSeconds: new(90), RetrySameAccountOnce: true}
	require.NoError(t, first.SetOpenAIHTTPFirstOutputSettings(ctx, want))
	require.Equal(t, OpenAIHTTPFirstOutputSettings{}, second.GetOpenAIHTTPFirstOutputSettingsCached(ctx))
	require.Equal(t, 1, repo.getValueCalls)

	second.openAIHTTPFirstOutputSettings.value.Store(&cachedOpenAIHTTPFirstOutputSettings{expiresAt: time.Now().Add(-time.Second)})
	require.Equal(t, want, second.GetOpenAIHTTPFirstOutputSettingsCached(ctx))
	require.Equal(t, 2, repo.getValueCalls)
}
