package repository

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strconv"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

var _ service.OpenAIAlphaSearchProbeRepository = (*accountRepository)(nil)

// UpdateOpenAIAlphaSearchProbe commits only an observation for the same upstream
// configuration and probe state. Ordinary traffic updates account timestamps,
// so those timestamps are not used as a compare-and-swap version.
func (r *accountRepository) UpdateOpenAIAlphaSearchProbe(
	ctx context.Context,
	account *service.Account,
	probe service.OpenAIAlphaSearchProbe,
) error {
	if !account.IsOpenAIAlphaSearchProbeAccount() {
		return service.ErrOpenAIAlphaSearchProbeStale
	}
	if previous := account.OpenAIAlphaSearchProbe(); previous != nil && !probe.CheckedAt.After(previous.CheckedAt) {
		return service.ErrOpenAIAlphaSearchProbeStale
	}
	if dbent.TxFromContext(ctx) != nil {
		return r.updateOpenAIAlphaSearchProbeInTx(ctx, account, probe)
	}
	tx, err := r.client.Tx(ctx)
	if errors.Is(err, dbent.ErrTxStarted) {
		return r.updateOpenAIAlphaSearchProbeInTx(ctx, account, probe)
	}
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := r.updateOpenAIAlphaSearchProbeInTx(dbent.NewTxContext(ctx, tx), account, probe); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	r.syncSchedulerAccountSnapshotDetached(ctx, account.ID)
	return nil
}

func (r *accountRepository) updateOpenAIAlphaSearchProbeInTx(
	ctx context.Context,
	account *service.Account,
	probe service.OpenAIAlphaSearchProbe,
) error {
	credentials, err := json.Marshal(normalizeJSONMap(account.Credentials))
	if err != nil {
		return err
	}
	expectedMode, err := json.Marshal(account.Extra[service.OpenAIAlphaSearchModeExtraKey])
	if err != nil {
		return err
	}
	expectedProbe, err := json.Marshal(account.Extra[service.OpenAIAlphaSearchProbeExtraKey])
	if err != nil {
		return err
	}
	observation, err := json.Marshal(probe)
	if err != nil {
		return err
	}
	client := clientFromContext(ctx, r.client)
	proxyMatches, err := lockAndMatchProbeProxyIdentity(ctx, client, account)
	if err != nil {
		return err
	}
	if !proxyMatches {
		return service.ErrOpenAIAlphaSearchProbeStale
	}
	result, err := client.ExecContext(ctx, `
		UPDATE accounts
		SET extra = jsonb_set(COALESCE(extra, '{}'::jsonb), '{openai_alpha_search_probe}', $1::jsonb),
			updated_at = NOW()
		WHERE id = $2 AND deleted_at IS NULL AND parent_account_id IS NULL
			AND platform = 'openai' AND type = 'apikey'
			AND credentials = $3::jsonb
			AND proxy_id IS NOT DISTINCT FROM $4
			AND COALESCE(extra -> 'openai_alpha_search_mode', 'null'::jsonb) = $5::jsonb
			AND COALESCE(extra -> 'openai_alpha_search_probe', 'null'::jsonb) = $6::jsonb
	`, string(observation), account.ID, string(credentials), account.ProxyID, string(expectedMode), string(expectedProbe))
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return service.ErrOpenAIAlphaSearchProbeStale
	}
	return enqueueSchedulerOutbox(ctx, client, service.SchedulerOutboxEventAccountChanged, &account.ID, nil, nil)
}

func mergeAlphaSearchAccountExtra(
	extra map[string]any,
	account *service.Account,
	currentJSON []byte,
	identityUnchanged bool,
	requestedMode *service.OpenAIAlphaSearchMode,
) error {
	delete(extra, service.OpenAIAlphaSearchModeExtraKey)
	delete(extra, service.OpenAIAlphaSearchProbeExtraKey)
	if !service.SupportsOpenAIAlphaSearchMode(account.Platform, account.Type) {
		return nil
	}
	var current map[string]any
	if len(currentJSON) > 0 {
		if err := json.Unmarshal(currentJSON, &current); err != nil {
			return err
		}
	}
	currentMode, _ := current[service.OpenAIAlphaSearchModeExtraKey].(string)
	mode := currentMode
	if requestedMode != nil {
		mode = string(*requestedMode)
	}
	if mode != "" {
		extra[service.OpenAIAlphaSearchModeExtraKey] = mode
	}
	if requestedMode != nil || current["endpoint_selection_changed"] == true {
		updated := *account
		updated.Extra = extra
		if err := updated.ValidateOpenAIAPIKeyEndpointSelection(); err != nil {
			return err
		}
	}
	if identityUnchanged && mode == currentMode && account.IsOpenAIAlphaSearchProbeAccount() {
		if observation := current[service.OpenAIAlphaSearchProbeExtraKey]; observation != nil {
			extra[service.OpenAIAlphaSearchProbeExtraKey] = observation
		}
	}
	return nil
}

// Validate under the write transaction so concurrent endpoint and Search
// edits cannot both turn off the last selected endpoint.
func validateLockedOpenAIEndpointSelection(ctx context.Context, exec sqlExecutor, ids []int64, credentials, extra map[string]any) error {
	capabilities, setsCapabilities := credentials[service.OpenAIEndpointCapabilitiesCredentialKey]
	mode, setsMode := extra[service.OpenAIAlphaSearchModeExtraKey]
	if !setsCapabilities && !setsMode {
		return nil
	}
	rows, err := exec.QueryContext(ctx, `
		SELECT id, credentials -> 'openai_capabilities', extra -> 'openai_alpha_search_mode'
		FROM accounts
		WHERE id = ANY($1) AND deleted_at IS NULL AND platform = 'openai' AND type = 'apikey'
		ORDER BY id
		FOR NO KEY UPDATE
	`, pq.Array(ids))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var rawCapabilities, rawMode []byte
		if err := rows.Scan(&id, &rawCapabilities, &rawMode); err != nil {
			return err
		}
		effectiveCapabilities, effectiveMode := capabilities, mode
		if !setsCapabilities && len(rawCapabilities) > 0 {
			if err := json.Unmarshal(rawCapabilities, &effectiveCapabilities); err != nil {
				return err
			}
		}
		if !setsMode && len(rawMode) > 0 {
			if err := json.Unmarshal(rawMode, &effectiveMode); err != nil {
				return err
			}
		}
		updated := service.Account{
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeAPIKey,
			Credentials: map[string]any{service.OpenAIEndpointCapabilitiesCredentialKey: effectiveCapabilities},
			Extra:       map[string]any{service.OpenAIAlphaSearchModeExtraKey: effectiveMode},
		}
		if err := updated.ValidateOpenAIAPIKeyEndpointSelection(); err != nil {
			return infraerrors.FromError(err).WithMetadata(map[string]string{"account_id": strconv.FormatInt(id, 10)})
		}
	}
	return rows.Err()
}

func stripAlphaSearchProbeFromExtraUpdate(extra map[string]any) map[string]any {
	if _, exists := extra[service.OpenAIAlphaSearchProbeExtraKey]; exists {
		extra = maps.Clone(extra)
		delete(extra, service.OpenAIAlphaSearchProbeExtraKey)
	}
	return extra
}

// Both bulk updates and key-level Extra updates apply their own JSONB merge.
// Wrap that merge so a new connection or forced mode can never inherit the
// previous probe verdict.
func invalidateAlphaSearchProbeSQL(extra, changed string) string {
	return "(" + extra + ") - (CASE WHEN " + changed + " THEN ARRAY['openai_alpha_search_probe'] ELSE ARRAY[]::text[] END)"
}
