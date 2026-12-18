//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAlphaSearchProbePersistsAcrossUnrelatedAccountEdit(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	account := mustCreateAccount(t, tx.Client(), &service.Account{
		Name:        "alpha-search-probe",
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key"},
	})
	readAccount := func() *service.Account {
		current, err := repo.GetByID(ctx, account.ID)
		require.NoError(t, err)
		return current
	}
	staleForm := readAccount()
	probe := service.OpenAIAlphaSearchProbe{
		Verdict: service.OpenAIAlphaSearchProbeUnsupported, CheckedAt: time.Now().UTC(), HTTPStatus: 405,
	}
	require.NoError(t, repo.UpdateOpenAIAlphaSearchProbe(ctx, readAccount(), probe))
	require.NoError(t, repo.Update(ctx, staleForm))

	observed := readAccount()
	require.Equal(t, &probe, observed.OpenAIAlphaSearchProbe())
	require.False(t, observed.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityAlphaSearch))

	disabled := service.OpenAIAlphaSearchModeDisabled
	require.NoError(t, repo.UpdateWithAccountBillingSettings(ctx, readAccount(), service.AccountBillingSettingsUpdate{AlphaSearchMode: &disabled}))
	require.Nil(t, readAccount().OpenAIAlphaSearchProbe())
	probe.CheckedAt = probe.CheckedAt.Add(time.Second)
	require.ErrorIs(t, repo.UpdateOpenAIAlphaSearchProbe(ctx, observed, probe), service.ErrOpenAIAlphaSearchProbeStale)

	require.NoError(t, repo.UpdateOpenAIAlphaSearchProbe(ctx, readAccount(), probe))
	require.NotNil(t, readAccount().OpenAIAlphaSearchProbe())
	_, err := repo.BulkUpdate(ctx, []int64{account.ID}, service.AccountBulkUpdate{Credentials: map[string]any{"base_url": "https://relay.example"}})
	require.NoError(t, err)
	current := readAccount()
	require.Nil(t, current.OpenAIAlphaSearchProbe())
	require.Equal(t, disabled, current.OpenAIAlphaSearchMode())
	require.True(t, current.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityResponses))
}

func TestAlphaSearchEndpointSelectionUsesCurrentPolicy(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	account := mustCreateAccount(t, tx.Client(), &service.Account{
		Name:        "alpha-search-only",
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key"},
	})
	read := func() *service.Account {
		current, err := repo.GetByID(ctx, account.ID)
		require.NoError(t, err)
		return current
	}
	staleForm := read()
	current := read()
	disabled := service.OpenAIAlphaSearchModeDisabled
	require.NoError(t, repo.UpdateWithAccountBillingSettings(ctx, current, service.AccountBillingSettingsUpdate{AlphaSearchMode: &disabled}))
	staleForm.Name = "renamed"
	require.NoError(t, repo.Update(ctx, staleForm))
	require.Equal(t, disabled, read().OpenAIAlphaSearchMode())

	searchOnly := map[string]any{"chat_completions": false, "embeddings": false, "seedance": false}
	staleForm.Credentials[service.OpenAIEndpointCapabilitiesCredentialKey] = searchOnly
	require.ErrorContains(t, repo.Update(ctx, staleForm), "Select at least one endpoint capability")

	credentials := map[string]any{service.OpenAIEndpointCapabilitiesCredentialKey: searchOnly}
	_, err := repo.BulkUpdate(ctx, []int64{account.ID}, service.AccountBulkUpdate{Credentials: credentials})
	require.ErrorContains(t, err, "Select at least one endpoint capability")
	require.Equal(t, disabled, read().OpenAIAlphaSearchMode())
	_, err = repo.BulkUpdate(ctx, []int64{account.ID}, service.AccountBulkUpdate{Credentials: credentials,
		Extra: map[string]any{service.OpenAIAlphaSearchModeExtraKey: string(service.OpenAIAlphaSearchModeAuto)},
	})
	require.NoError(t, err)
	current = read()
	require.True(t, current.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityAlphaSearch))
	require.False(t, current.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityChatCompletions))
	require.False(t, current.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityEmbeddings))
	require.ErrorContains(t, repo.UpdateExtra(ctx, account.ID, map[string]any{service.OpenAIAlphaSearchModeExtraKey: "disabled"}),
		"Select at least one endpoint capability")
}
