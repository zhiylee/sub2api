package repository

import (
	"encoding/json"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOpenAIPromptCacheModelsInSchedulerMetadata(t *testing.T) {
	account := service.Account{
		Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Extra: map[string]any{
			"openai_prompt_cache_models":                  []string{"gpt-6.3-astra", "alias"},
			service.OpenAIUpstreamFreeFastExtraKey:        true,
			service.OpenAIPromptCacheLegacyCompatExtraKey: false,
			service.OpenAICacheSubsidyExtraKey:            map[string]any{"gpt-6.3-astra": map[string]any{"limit_percent": 91.0, "min_margin_percent": 15.0}},
		},
	}
	data, err := json.Marshal(buildSchedulerMetadataAccount(account))
	require.NoError(t, err)
	var restored service.Account
	require.NoError(t, json.Unmarshal(data, &restored))
	require.Equal(t, []any{"gpt-6.3-astra", "alias"}, restored.Extra["openai_prompt_cache_models"])
	require.Equal(t, true, restored.Extra[service.OpenAIUpstreamFreeFastExtraKey])
	require.Equal(t, false, restored.Extra[service.OpenAIPromptCacheLegacyCompatExtraKey])
	require.Equal(t, account.Extra[service.OpenAICacheSubsidyExtraKey], restored.Extra[service.OpenAICacheSubsidyExtraKey])
}

func TestUpdateOpenAIPromptCacheSettings(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	repo := newAccountRepositoryWithSQL(client, db, nil)
	account := &service.Account{ID: 42, UpdatedAt: time.Now().UTC()}
	updates := map[string]any{
		"openai_prompt_cache_models":                  []string{"gpt-6.3-astra"},
		service.OpenAIPromptCacheLegacyCompatExtraKey: false,
	}
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .*updated_at.*FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectRollback()
	_, err = repo.UpdateOpenAIPromptCacheSettings(t.Context(), account, updates)
	require.ErrorIs(t, err, service.ErrPromptCacheSettingsChanged)

	now := account.UpdatedAt.Add(time.Second)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .*updated_at.*FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(account.ID))
	mock.ExpectExec("UPDATE accounts SET extra = COALESCE").WithArgs(`{"openai_prompt_cache_legacy_compat":false,"openai_prompt_cache_models":["gpt-6.3-astra"]}`, account.ID).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO scheduler_outbox").WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectQuery("SELECT .*updated_at.*").WillReturnRows(sqlmock.NewRows([]string{"id", "updated_at"}).AddRow(account.ID, now))
	mock.ExpectCommit()
	got, err := repo.UpdateOpenAIPromptCacheSettings(t.Context(), account, updates)
	require.NoError(t, err)
	require.Equal(t, now, got)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestOpenAIPromptCacheCompatUpdateEnqueuesSchedulerOutbox(t *testing.T) {
	require.True(t, shouldEnqueueSchedulerOutboxForExtraUpdates(map[string]any{
		service.OpenAIPromptCacheLegacyCompatExtraKey: false,
	}))
}
