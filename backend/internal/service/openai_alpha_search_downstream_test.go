package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAlphaSearchCompatibilityFailoverDoesNotPenalizeRelay(t *testing.T) {
	unsupported := `{"error":{"message":"channel does not support /v1/alpha/search"}}`
	svc, repo, account, c, _, payload := newAlphaSearchAPIKeyBadRequestFixture(t, unsupported)
	account.Credentials["pool_mode"] = true
	account.Credentials["pool_mode_retry_status_codes"] = []any{http.StatusInternalServerError}
	account.Credentials["custom_error_codes_enabled"] = true
	account.Credentials["custom_error_codes"] = []any{http.StatusInternalServerError}
	upstream, ok := svc.httpUpstream.(*httpUpstreamRecorder)
	require.True(t, ok)
	upstream.resp = &http.Response{
		StatusCode: http.StatusInternalServerError,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(unsupported)),
	}

	result, err := svc.ForwardAlphaSearch(context.Background(), c, account, payload, nil)

	require.Nil(t, result)
	var failure *UpstreamFailoverError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, http.StatusInternalServerError, failure.StatusCode)
	require.False(t, failure.RetryableOnSameAccount)
	require.False(t, failure.ShouldReportAccountScheduleFailure())
	require.Zero(t, repo.setErrorCalls)
	require.False(t, c.Writer.Written())
}

func TestAlphaSearchEndpointUnsupportedRequiresEndpointEvidence(t *testing.T) {
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	for _, tc := range []struct {
		name string
		code int
		body string
		want bool
	}{
		{"missing route", http.StatusNotFound, `{"error":{"message":"Not Found"}}`, true},
		{"missing model", http.StatusNotFound, `{"error":{"type":"model_not_found","message":"Unavailable"}}`, false},
		{"missing ref", http.StatusNotFound, `{"error":{"message":"Search result reference not found"}}`, false},
		{"model does not support search", http.StatusBadRequest, `{"error":{"message":"This model does not support /v1/alpha/search"}}`, false},
		{"relay does not support search", http.StatusBadRequest, `{"error":{"message":"channel does not support /v1/alpha/search"}}`, true},
		{"unsupported in plain text", http.StatusBadGateway, "channel does not support /v1/alpha/search", true},
		{"request rejected", http.StatusBadRequest, `{"error":{"message":"请求被拒绝","type":"invalid_request_error"}}`, false},
		{"overloaded", http.StatusBadGateway, `{"error":{"message":"do request failed"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(tc.body)
			require.Equal(t, tc.want, isOpenAIAlphaSearchEndpointUnsupported(account, tc.code, extractUpstreamErrorMessage(body), body))
		})
	}
}

func TestGenerateOpenAIAlphaSearchSessionHashRespectsSessionSignals(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/alpha/search", nil)
	c.Set("api_key", &APIKey{ID: 1})

	require.Empty(t, GenerateOpenAIAlphaSearchSessionHash(c, ""))
	bodyHash := GenerateOpenAIAlphaSearchSessionHash(c, "search-session")
	c.Request.Header.Set("session_id", "search-session")
	require.Equal(t, bodyHash, GenerateOpenAIAlphaSearchSessionHash(c, ""))
	require.NotEqual(t, bodyHash, GenerateOpenAIAlphaSearchSessionHash(c, "different-id"))
	require.Empty(t, openAILegacySessionHashFromContext(c.Request.Context()))
	c.Set("api_key", &APIKey{ID: 2})
	require.NotEqual(t, bodyHash, GenerateOpenAIAlphaSearchSessionHash(c, "search-session"))
}

func TestOpenAIAlphaSearchUsesUpstreamReference(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{
		{`{"commands":{"search_query":[{"q":"news"}]}}`, false},
		{`{"commands":{"open":[{"ref_id":"https://example.com"}]}}`, false},
		{`{"commands":{"click":[{"ref_id":"turn0search0","id":2}]}}`, true},
		{`{"commands":{"search_query":[{"q":"news"}],"find":[{"ref_id":"turn0search0","pattern":"term"}]}}`, true},
	} {
		require.Equal(t, tc.want, OpenAIAlphaSearchUsesUpstreamReference([]byte(tc.body)), tc.body)
	}
}

func TestForwardAlphaSearchRejectsInvalidSuccessBeforeBinding(t *testing.T) {
	svc, _, account, c, _, payload := newAlphaSearchAPIKeyBadRequestFixture(t, "")
	upstream, ok := svc.httpUpstream.(*httpUpstreamRecorder)
	require.True(t, ok)
	upstream.resp = &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/html"}},
		Body:       io.NopCloser(strings.NewReader("<html>upstream login</html>")),
	}
	result, err := svc.ForwardAlphaSearch(context.Background(), c, account, payload, func() error {
		t.Fatal("invalid response attempted to bind a search session")
		return nil
	})
	var failure *UpstreamFailoverError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, http.StatusBadGateway, failure.StatusCode)
	require.False(t, failure.ShouldReportAccountScheduleFailure())
	require.Nil(t, result)
	require.False(t, c.Writer.Written())
}
