package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type cacheModelTestRepo struct {
	service.AccountRepository
	account *service.Account
}

func (r *cacheModelTestRepo) GetByID(context.Context, int64) (*service.Account, error) {
	return r.account, nil
}

func (r *cacheModelTestRepo) UpdateOpenAIPromptCacheSettings(_ context.Context, account *service.Account, updates map[string]any) (time.Time, error) {
	for key, value := range updates {
		account.Extra[key] = value
	}
	return time.Now(), nil
}

func TestAccountHandlerPromptCacheInspectAndDisable(t *testing.T) {
	repo := &cacheModelTestRepo{account: &service.Account{
		ID: 42, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"model_mapping": map[string]any{"alias": "gpt-6.3-astra"}},
		Extra:       map[string]any{"openai_prompt_cache_models": []string{"other", "gpt-6.3-astra"}},
	}}
	h := &AccountHandler{accountTestService: service.NewAccountTestService(repo, nil, nil, nil, nil, nil, nil, nil)}
	router := gin.New()
	router.POST("/accounts/:id/test", h.Test)
	router.PUT("/accounts/:id/prompt-cache-model", h.UpdateOpenAIPromptCacheModel)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/accounts/42/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		return rec
	}
	inspect := call(http.MethodPost, "test", `{"mode":"prompt_cache","action":"inspect","model_id":"alias"}`)
	require.Equal(t, http.StatusOK, inspect.Code)
	require.Contains(t, inspect.Body.String(), `"type":"test_complete"`)
	require.NotContains(t, inspect.Body.String(), "cache_round")
	line, _, _ := strings.Cut(inspect.Body.String(), "\n")
	info := gjson.Get(strings.TrimPrefix(line, "data: "), "data")
	require.True(t, info.Get("enabled").Bool())
	require.Equal(t, "true", info.Get("legacy_compat").Raw)
	require.Equal(t, "gpt-6.3-astra", info.Get("final_model").String())
	payload := `{"model_id":"alias","final_model":"gpt-6.3-astra","version":"` + info.Get("version").String() + `","enabled":false}`
	saved := call(http.MethodPut, "prompt-cache-model", payload)
	require.Equal(t, http.StatusOK, saved.Code)
	require.JSONEq(t, `["other"]`, gjson.Get(saved.Body.String(), "data.models").Raw)
	require.Equal(t, "true", gjson.Get(saved.Body.String(), "data.legacy_compat").Raw)
	require.Equal(t, http.StatusConflict, call(http.MethodPut, "prompt-cache-model", payload).Code)
	payload = `{"model_id":"alias","final_model":"gpt-6.3-astra","version":"` + gjson.Get(saved.Body.String(), "data.version").String() + `","enabled":true,"legacy_compat":false}`
	saved = call(http.MethodPut, "prompt-cache-model", payload)
	require.Equal(t, http.StatusOK, saved.Code)
	require.JSONEq(t, `["other","gpt-6.3-astra"]`, gjson.Get(saved.Body.String(), "data.models").Raw)
	require.Equal(t, "false", gjson.Get(saved.Body.String(), "data.legacy_compat").Raw)
	require.Equal(t, false, repo.account.Extra[service.OpenAIPromptCacheLegacyCompatExtraKey])
	require.Equal(t, http.StatusBadRequest, call(http.MethodPost, "test", `{"mode":"prompt_cache",`).Code)
}
