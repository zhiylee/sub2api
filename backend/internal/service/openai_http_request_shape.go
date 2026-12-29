package service

import (
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/requestshape"
)

type openAIHTTPRules = requestshape.HTTPRules

// Observe the logical request before plugin dispatch or compression. MarkHTTP
// prevents a second observation by the repository transport.
func beginOpenAIHTTPShape(request *http.Request, proxyURL string, account *Account, rules []openAIHTTPRules) (*http.Request, *requestshape.Span) {
	var proxyID int64
	if account.ProxyID != nil && proxyURL != "" {
		proxyID = *account.ProxyID
	}
	span := requestshape.HTTPAttempt(request, account.ID, proxyID)
	if span == nil {
		return request, nil
	}
	if len(rules) > 0 {
		span.Rules(rules[0])
	} else if cacheRule, ok := request.Context().Value(openAIWSBridgeCacheRuleKey{}).(string); ok {
		// Bridge retries rebuild their requests from the same turn context.
		span.PromptCacheRule(cacheRule)
	}
	return span.MarkHTTP(request), span
}

func finishOpenAIHTTPShape(span *requestshape.Span, account *Account, resp *http.Response, sendErr error) {
	var id string
	// Account-defined diagnostic headers can point at arbitrary fields.
	// Never export e.g. a session cookie as a request ID.
	name := strings.ToLower(UpstreamRequestIDHeaderName(account))
	if resp != nil && (name == "request-id" || strings.HasSuffix(name, "-request-id")) {
		id = UpstreamRequestIDFromHeaders(account, resp.Header)
	}
	span.WrapHTTP(resp, sendErr, id)
}

// The video bridge sends inference directly, bypassing the plugin transport.
// Observe the replayable body before compression. Uploads keep their own path.
func (s *OpenAIGatewayService) doOpenAIVideoInferenceWithShape(req *http.Request, proxyURL string, account *Account, allowCodexCompression bool) (*http.Response, error) {
	req, span := beginOpenAIHTTPShape(req, proxyURL, account, nil)
	resp, err := s.doOpenAIVideoDirectHTTP(req, proxyURL, account, allowCodexCompression)
	if span != nil {
		finishOpenAIHTTPShape(span, account, resp, err)
	}
	return resp, err
}
