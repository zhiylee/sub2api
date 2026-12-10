package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOpenAIAlphaSearchCapabilityKeepsResponses(t *testing.T) {
	account := &Account{
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{OpenAIEndpointCapabilitiesCredentialKey: []any{"chat_completions"}},
		Extra:       map[string]any{},
	}
	require.True(t, account.IsOpenAIAlphaSearchProbeAccount())
	require.True(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAlphaSearch))

	account.Extra[OpenAIAlphaSearchModeExtraKey] = string(OpenAIAlphaSearchModeDisabled)
	require.False(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAlphaSearch))
	require.True(t, account.IsOpenAIAlphaSearchProbeAccount())

	account.Extra[OpenAIAlphaSearchModeExtraKey] = string(OpenAIAlphaSearchModeAuto)
	probe := map[string]any{
		"verdict":     string(OpenAIAlphaSearchProbeUnsupported),
		"checked_at":  time.Now().UTC().Format(time.RFC3339Nano),
		"http_status": float64(404),
	}
	account.Extra[OpenAIAlphaSearchProbeExtraKey] = probe
	require.False(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAlphaSearch))
	require.Equal(t, 404, account.OpenAIAlphaSearchProbe().HTTPStatus)
	require.True(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityResponses))
	require.True(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))

	probe["checked_at"] = time.Now().UTC().Add(-OpenAIAlphaSearchUnsupportedTTL).Format(time.RFC3339Nano)
	require.True(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAlphaSearch))
}

func TestOpenAIAlphaSearchDefaultsOnIndependentlyOfOtherEndpoints(t *testing.T) {
	for _, tc := range []struct {
		name              string
		configuration     any
		textEnabled       bool
		embeddingsEnabled bool
		seedanceEnabled   bool
	}{
		{name: "default", textEnabled: true, embeddingsEnabled: true},
		{name: "embeddings", configuration: []any{"embeddings"}, embeddingsEnabled: true},
		{name: "seedance", configuration: []string{"seedance"}, seedanceEnabled: true},
		{name: "search only", configuration: map[string]any{"chat_completions": false, "embeddings": false, "seedance": false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := &Account{
				Platform: PlatformOpenAI,
				Type:     AccountTypeAPIKey,
				Credentials: map[string]any{
					OpenAIEndpointCapabilitiesCredentialKey: tc.configuration,
					"base_url":                              "https://relay.example",
				},
			}
			require.True(t, account.IsOpenAIAlphaSearchProbeAccount())
			require.True(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAlphaSearch))
			require.NoError(t, account.ValidateOpenAIAPIKeyEndpointSelection())

			account.Extra = map[string]any{OpenAIAlphaSearchModeExtraKey: string(OpenAIAlphaSearchModeDisabled)}
			require.False(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAlphaSearch))
			require.Equal(t, tc.textEnabled, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
			require.Equal(t, tc.embeddingsEnabled, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityEmbeddings))
			require.Equal(t, tc.seedanceEnabled, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilitySeedance))
			if tc.textEnabled || tc.embeddingsEnabled || tc.seedanceEnabled {
				require.NoError(t, account.ValidateOpenAIAPIKeyEndpointSelection())
			} else {
				require.Error(t, account.ValidateOpenAIAPIKeyEndpointSelection())
			}
		})
	}
}
