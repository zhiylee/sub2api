package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIAlphaSearchProbeVerdict(t *testing.T) {
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		verdict OpenAIAlphaSearchProbeVerdict
	}{
		{"results", 200, `{"output":"IANA site","results":[{"url":"https://www.iana.org/help/example-domains"}]}`, OpenAIAlphaSearchProbeSupported},
		{"legacy result", 200, `{"output":"IANA site","encrypted_output":null}`, OpenAIAlphaSearchProbeSupported},
		{"generic JSON", 200, `{"output":"OK"}`, OpenAIAlphaSearchProbeUnknown},
		{"HTML", 200, "<html>Home</html>", OpenAIAlphaSearchProbeUnknown},
		{"route missing", 404, "404 page not found", OpenAIAlphaSearchProbeUnsupported},
		{"method unsupported", 405, "", OpenAIAlphaSearchProbeUnsupported},
		{"explicit unsupported", 500, `{"error":{"message":"channel does not support /v1/alpha/search"}}`, OpenAIAlphaSearchProbeUnsupported},
		{"model missing", 404, `{"error":{"code":"model_not_found","message":"Model not found"}}`, OpenAIAlphaSearchProbeUnknown},
		{"generic rejection", 400, `{"error":{"type":"invalid_request_error","message":"请求被拒绝"}}`, OpenAIAlphaSearchProbeUnknown},
		{"forbidden", 403, "Access denied", OpenAIAlphaSearchProbeUnknown},
		{"upstream unavailable", 503, "Service unavailable", OpenAIAlphaSearchProbeUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			verdict, _ := classifyOpenAIAlphaSearchProbe(account, tc.status, []byte(tc.body))
			require.Equal(t, tc.verdict, verdict)
		})
	}
}

type alphaSearchProbeTestRepo struct {
	AccountRepository
	account *Account
	results []OpenAIAlphaSearchProbe
}

func (r *alphaSearchProbeTestRepo) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}

func (r *alphaSearchProbeTestRepo) UpdateOpenAIAlphaSearchProbe(_ context.Context, _ *Account, probe OpenAIAlphaSearchProbe) error {
	r.results = append(r.results, probe)
	return nil
}

func TestOpenAIAlphaSearchProbeUsesConfiguredModelAndTransport(t *testing.T) {
	proxyID := int64(3)
	account := &Account{
		ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 2,
		ProxyID: &proxyID, Proxy: &Proxy{ID: proxyID, Protocol: "http", Host: "127.0.0.1", Port: 7890},
		Credentials: map[string]any{
			"base_url": "https://relay.example.com/v1",
			"api_key":  "test-key",
			"model_mapping": map[string]any{
				"gpt-image-2": "gpt-image-2",
				"alias":       "gpt-6.2-sol",
			},
		},
	}
	repo := &alphaSearchProbeTestRepo{account: account}
	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"output":"IANA site","results":[]}`)),
	}}
	gateway := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	svc := &AccountTestService{accountRepo: repo, openaiGatewayService: gateway}

	require.NoError(t, svc.ProbeOpenAIAPIKeyAlphaSearch(context.Background(), account.ID))

	require.Len(t, repo.results, 1)
	require.Equal(t, OpenAIAlphaSearchProbeSupported, repo.results[0].Verdict)
	require.Equal(t, "gpt-6.2-sol", repo.results[0].Model)
	require.Equal(t, "https://relay.example.com/v1/alpha/search", upstream.lastReq.URL.String())
	require.Equal(t, "Bearer test-key", upstream.lastReq.Header.Get("Authorization"))
	require.Equal(t, "http://127.0.0.1:7890", upstream.lastProxyURL)
	require.True(t, HTTPUpstreamRedirectsDisabled(upstream.lastReq.Context()))
	require.Equal(t, "gpt-6.2-sol", gjson.GetBytes(upstream.lastBody, "model").String())
	require.NotEmpty(t, gjson.GetBytes(upstream.lastBody, "commands.search_query.0.q").String())

	account.Extra = map[string]any{"openai_alpha_search_mode": "disabled"}
	require.NoError(t, svc.ProbeOpenAIAPIKeyAlphaSearch(context.Background(), account.ID))
	require.Len(t, repo.results, 1)

	upstream.resp.Body = io.NopCloser(strings.NewReader(`{"error":{"message":"请求被拒绝"}}`))
	upstream.resp.StatusCode = http.StatusBadRequest
	response := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(response)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	svc.TestOpenAIAlphaSearch(c, account.ID, "alias")

	require.Len(t, repo.results, 2)
	require.Equal(t, OpenAIAlphaSearchProbeUnknown, repo.results[1].Verdict)
	require.Equal(t, http.StatusBadRequest, repo.results[1].HTTPStatus)
	require.Contains(t, response.Body.String(), `"type":"test_complete"`)
}

func TestOpenAIAlphaSearchInconclusiveRetestPreservesRecentVerdict(t *testing.T) {
	for _, verdict := range []OpenAIAlphaSearchProbeVerdict{OpenAIAlphaSearchProbeSupported, OpenAIAlphaSearchProbeUnsupported} {
		t.Run(string(verdict), func(t *testing.T) {
			account := &Account{
				ID:          1,
				Platform:    PlatformOpenAI,
				Type:        AccountTypeAPIKey,
				Credentials: map[string]any{"api_key": "test-key"},
				Extra: map[string]any{OpenAIAlphaSearchProbeExtraKey: map[string]any{
					"verdict":    string(verdict),
					"checked_at": time.Now().UTC().Add(-time.Hour).Format(time.RFC3339Nano),
				}},
			}
			repo := &alphaSearchProbeTestRepo{account: account}
			upstream := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"Rate limit exceeded"}}`)),
			}}
			gateway := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
			svc := &AccountTestService{accountRepo: repo, openaiGatewayService: gateway}

			response := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(response)
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
			svc.TestOpenAIAlphaSearch(c, account.ID, "gpt-5.6-sol")

			require.Empty(t, repo.results)
			require.Contains(t, response.Body.String(), `"verdict":"unknown"`)
			require.Contains(t, response.Body.String(), `"retained":{"verdict":"`+string(verdict)+`"`)
		})
	}
}
