package repository

import (
	"context"
	"encoding/json"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
)

func TestMergeAlphaSearchAccountExtraUsesLatestObservation(t *testing.T) {
	account := &service.Account{Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey}
	current := []byte(`{"openai_alpha_search_mode":"disabled","openai_alpha_search_probe":{"verdict":"unsupported"}}`)
	extra := map[string]any{service.OpenAIAlphaSearchProbeExtraKey: "stale-form-value"}
	require.NoError(t, mergeAlphaSearchAccountExtra(extra, account, current, true, nil))
	require.Equal(t, "disabled", extra[service.OpenAIAlphaSearchModeExtraKey])
	require.Equal(t, map[string]any{"verdict": "unsupported"}, extra[service.OpenAIAlphaSearchProbeExtraKey])

	require.NoError(t, mergeAlphaSearchAccountExtra(extra, account, current, false, nil))
	require.Equal(t, "disabled", extra[service.OpenAIAlphaSearchModeExtraKey])
	require.NotContains(t, extra, service.OpenAIAlphaSearchProbeExtraKey)

	auto := service.OpenAIAlphaSearchModeAuto
	require.NoError(t, mergeAlphaSearchAccountExtra(extra, account, current, true, &auto))
	require.Equal(t, "auto", extra[service.OpenAIAlphaSearchModeExtraKey])
	require.NotContains(t, extra, service.OpenAIAlphaSearchProbeExtraKey)
}

func TestUpdateOpenAIAlphaSearchProbeRequiresSameConfiguration(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	repo := newAccountRepositoryWithSQL(client, db, nil)

	account := &service.Account{ID: 42, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key"},
		Extra:       map[string]any{service.OpenAIAlphaSearchModeExtraKey: "disabled"},
	}
	probe := service.OpenAIAlphaSearchProbe{
		Verdict: service.OpenAIAlphaSearchProbeUnsupported, CheckedAt: time.Now().UTC(), HTTPStatus: 404,
	}
	payload, err := json.Marshal(probe)
	require.NoError(t, err)

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE accounts.*`+regexp.QuoteMeta("AND credentials = $3::jsonb AND proxy_id IS NOT DISTINCT FROM $4 AND COALESCE(extra -> 'openai_alpha_search_mode', 'null'::jsonb) = $5::jsonb AND COALESCE(extra -> 'openai_alpha_search_probe', 'null'::jsonb) = $6::jsonb")).
		WithArgs(string(payload), account.ID, `{"api_key":"test-key"}`, nil, `"disabled"`, "null").
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()
	require.ErrorIs(t, repo.UpdateOpenAIAlphaSearchProbe(context.Background(), account, probe), service.ErrOpenAIAlphaSearchProbeStale)
	require.NoError(t, mock.ExpectationsWereMet())
}
