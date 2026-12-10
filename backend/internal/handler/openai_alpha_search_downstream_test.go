package handler

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type alphaSearchSessionCache struct {
	service.GatewayCache
	bindings           map[string]int64
	touched            []string
	writes             []string
	competingAccountID int64
}

func (c *alphaSearchSessionCache) GetSessionAccountID(_ context.Context, _ int64, key string) (int64, error) {
	c.touched = append(c.touched, key)
	if accountID := c.bindings[key]; accountID > 0 {
		return accountID, nil
	}
	return 0, service.ErrStickySessionNotFound
}

func (c *alphaSearchSessionCache) SetSessionAccountID(_ context.Context, _ int64, key string, accountID int64, _ time.Duration) error {
	c.touched = append(c.touched, key)
	c.writes = append(c.writes, key)
	c.bindings[key] = accountID
	return nil
}

func (c *alphaSearchSessionCache) RefreshSessionTTL(_ context.Context, _ int64, key string, _ time.Duration) error {
	c.touched = append(c.touched, key)
	c.writes = append(c.writes, key)
	return nil
}

func (c *alphaSearchSessionCache) DeleteSessionAccountID(_ context.Context, _ int64, key string) error {
	c.touched = append(c.touched, key)
	c.writes = append(c.writes, key)
	delete(c.bindings, key)
	return nil
}

func (c *alphaSearchSessionCache) CompareAndBindSessionAccountID(ctx context.Context, groupID int64, key string, accountID int64, replaceable []int64, ttl time.Duration) (bool, error) {
	if c.competingAccountID > 0 {
		c.bindings[key] = c.competingAccountID
		c.competingAccountID = 0
	}
	if current := c.bindings[key]; current > 0 && current != accountID {
		return false, nil
	}
	return true, c.SetSessionAccountID(ctx, groupID, key, accountID, ttl)
}

type alphaSearchSessionUpstream struct {
	alphaSearchUpstream
	responses []int64
}

func (u *alphaSearchSessionUpstream) Do(r *http.Request, proxy string, accountID int64, concurrency int) (*http.Response, error) {
	if strings.HasSuffix(r.URL.Path, "/alpha/search") {
		return u.alphaSearchUpstream.Do(r, proxy, accountID, concurrency)
	}
	u.responses = append(u.responses, accountID)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"id":"resp_conversation","object":"response","status":"completed","model":"gpt-5.6-sol","output":[],"usage":{"input_tokens":16,"output_tokens":1,"input_tokens_details":{"cached_tokens":12}}}`)),
	}, nil
}

func TestAlphaSearchFailoverKeepsResponsesBinding(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, sessionHeader := range []bool{true, false} {
		name := "body only"
		if sessionHeader {
			name = "session header"
		}
		t.Run(name, func(t *testing.T) {
			accounts := []service.Account{
				newPinnedCodexAccount(1, service.StatusActive, true, false),
				newPinnedCodexAccount(2, service.StatusActive, true, false),
			}
			for i := range accounts {
				accounts[i].Concurrency = 0
				accounts[i].Extra = map[string]any{"openai_passthrough": true}
			}
			repo := &openAIWSFailoverHandlerAccountRepoStub{accounts: accounts}
			cache := &alphaSearchSessionCache{bindings: make(map[string]int64)}
			cfg := &config.Config{RunMode: config.RunModeSimple}
			cfg.Gateway.OpenAIWS.SessionHashReadOldFallback = true
			cfg.Gateway.OpenAIWS.SessionHashDualWriteOld = true
			upstream := &alphaSearchSessionUpstream{alphaSearchUpstream: alphaSearchUpstream{successAccount: 2}}
			usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 8)}
			billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			gateway := service.NewOpenAIGatewayService(repo, usage, nil, nil, nil, nil, cache, cfg,
				nil, nil, service.NewBillingService(cfg, nil), service.NewRateLimitService(repo, nil, cfg, nil, nil), billing, upstream,
				&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
			h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), billing, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
			group := &service.Group{ID: 42, Platform: service.PlatformOpenAI, Status: service.StatusActive}
			apiKey := &service.APIKey{ID: 1, GroupID: &group.ID, Group: group, User: &service.User{ID: 2, Status: service.StatusActive}}

			request := func(path, body string, handle gin.HandlerFunc) *httptest.ResponseRecorder {
				t.Helper()
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
				c.Request.Header.Set("Content-Type", "application/json")
				if sessionHeader {
					c.Request.Header.Set("session_id", "same-session")
				}
				c.Set(string(middleware.ContextKeyAPIKey), apiKey)
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 2})
				handle(c)
				return rec
			}
			assertOK := func(rec *httptest.ResponseRecorder) {
				t.Helper()
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			}
			const query = `{"id":"same-session","model":"gpt-5.6-sol","commands":{"search_query":[{"q":"news"}]}}`
			const open = `{"id":"same-session","model":"gpt-5.6-sol","commands":{"open":[{"ref_id":"turn0search0"}]}}`

			responses := `{"model":"gpt-5.6-sol","input":"hello","prompt_cache_key":"same-session","stream":false}`
			assertOK(request("/v1/responses", responses, h.Responses))
			responsesKey := "openai:" + service.DeriveSessionHashFromSeed("same-session")
			legacyResponsesKey := fmt.Sprintf("openai:%x", sha256.Sum256([]byte("same-session")))
			require.EqualValues(t, 1, cache.bindings[responsesKey])
			require.EqualValues(t, 1, cache.bindings[legacyResponsesKey])
			repo.accounts[1].Extra[service.OpenAIAlphaSearchProbeExtraKey] = map[string]any{
				"verdict": "supported", "model": "gpt-5.6-sol", "checked_at": time.Now().UTC().Format(time.RFC3339Nano),
			}
			cache.touched = nil
			cache.writes = nil

			assertOK(request("/v1/alpha/search", query, h.AlphaSearch))
			assertOK(request("/v1/alpha/search", open, h.AlphaSearch))
			require.Equal(t, []int64{1, 2, 2}, upstream.alphaSearchUpstream.calls)
			require.NotEmpty(t, cache.touched)
			searchKey := "openai:alpha_search:1:" + service.DeriveSessionHashFromSeed("same-session")
			require.Equal(t, []string{searchKey, searchKey}, cache.writes)
			require.NotContains(t, cache.touched, responsesKey)
			require.NotContains(t, cache.touched, legacyResponsesKey)
			require.EqualValues(t, 2, cache.bindings[searchKey])
			require.EqualValues(t, 1, cache.bindings[responsesKey])
			require.EqualValues(t, 1, cache.bindings[legacyResponsesKey])

			assertOK(request("/v1/responses", responses, h.Responses))
			require.Equal(t, []int64{1, 1}, upstream.responses)

			repo.accounts[1].Extra[service.OpenAIAlphaSearchModeExtraKey] = "disabled"
			unavailable := request("/v1/alpha/search", open, h.AlphaSearch)
			require.Equal(t, http.StatusServiceUnavailable, unavailable.Code, unavailable.Body.String())
			require.Contains(t, unavailable.Body.String(), "alpha_search_session_unavailable")
			require.EqualValues(t, 2, cache.bindings[searchKey])
			require.Equal(t, []int64{1, 2, 2}, upstream.alphaSearchUpstream.calls)

			delete(cache.bindings, searchKey)
			missing := request("/v1/alpha/search", open, h.AlphaSearch)
			require.Equal(t, http.StatusConflict, missing.Code, missing.Body.String())
			require.Contains(t, missing.Body.String(), "alpha_search_reference_unavailable")
			require.Equal(t, []int64{1, 2, 2}, upstream.alphaSearchUpstream.calls)

			delete(repo.accounts[1].Extra, service.OpenAIAlphaSearchModeExtraKey)
			cache.competingAccountID = 1
			conflict := request("/v1/alpha/search", query, h.AlphaSearch)
			require.Equal(t, http.StatusConflict, conflict.Code, conflict.Body.String())
			require.Contains(t, conflict.Body.String(), "alpha_search_session_conflict")
			require.NotContains(t, conflict.Body.String(), alphaSearchSuccess)
			require.EqualValues(t, 1, cache.bindings[searchKey])
		})
	}
}
