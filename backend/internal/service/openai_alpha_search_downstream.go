package service

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// GenerateOpenAIAlphaSearchSessionHash keeps result references on a search
// account without letting search reads, writes or TTL updates touch a Responses
// binding. Search has no legacy alias because old keys were shared.
func GenerateOpenAIAlphaSearchSessionHash(c *gin.Context, searchID string) string {
	seed := strings.TrimSpace(searchID)
	if seed == "" {
		seed = explicitOpenAIHeaderSessionID(c)
	}
	if seed == "" {
		return ""
	}
	return "alpha_search:" + strconv.FormatInt(getAPIKeyIDFromContext(c), 10) + ":" + DeriveSessionHashFromSeed(seed)
}

// An upstream reference can only be resolved by the search account that issued it.
func OpenAIAlphaSearchUsesUpstreamReference(body []byte) bool {
	usesReference := false
	gjson.GetBytes(body, "commands").ForEach(func(_, command gjson.Result) bool {
		command.ForEach(func(_, entry gjson.Result) bool {
			ref := strings.TrimSpace(entry.Get("ref_id").String())
			if ref == "" {
				return true
			}
			parsed, err := url.Parse(ref)
			usesReference = err != nil || parsed.Host == "" ||
				(!strings.EqualFold(parsed.Scheme, "https") && !strings.EqualFold(parsed.Scheme, "http"))
			return !usesReference
		})
		return !usesReference
	})
	return usesReference
}

var ErrOpenAIAlphaSearchSessionConflict = errors.New("alpha search session belongs to a different account")
var ErrOpenAIAlphaSearchSessionCacheUnavailable = errors.New("alpha search session cache unavailable")

func (s *OpenAIGatewayService) OpenAIAlphaSearchSessionAccount(ctx context.Context, groupID *int64, sessionHash string) (int64, error) {
	if sessionHash == "" {
		return 0, nil
	}
	if s.cache == nil {
		return 0, ErrOpenAIAlphaSearchSessionCacheUnavailable
	}
	accountID, err := s.cache.GetSessionAccountID(ctx, derefGroupID(groupID), s.openAISessionCacheKey(sessionHash))
	if errors.Is(err, ErrStickySessionNotFound) {
		return 0, nil
	}
	return accountID, err
}

// BindOpenAIAlphaSearchSession atomically claims a search session before its
// first successful result reaches the client. A competing account cannot take
// over, as its references may collide with references already issued.
func (s *OpenAIGatewayService) BindOpenAIAlphaSearchSession(ctx context.Context, groupID *int64, sessionHash string, accountID int64) error {
	if sessionHash == "" {
		return nil
	}
	cache, ok := s.cache.(GatewayStickySessionCompareCache)
	if !ok {
		return ErrOpenAIAlphaSearchSessionCacheUnavailable
	}
	bound, err := cache.CompareAndBindSessionAccountID(ctx, derefGroupID(groupID),
		s.openAISessionCacheKey(sessionHash), accountID, nil, s.openAIWSSessionStickyTTL())
	if err != nil {
		return errors.Join(ErrOpenAIAlphaSearchSessionCacheUnavailable, err)
	}
	if !bound {
		return ErrOpenAIAlphaSearchSessionConflict
	}
	return nil
}

func validOpenAIAlphaSearchResponse(body []byte) bool {
	if !gjson.ValidBytes(body) {
		return false
	}
	response := gjson.ParseBytes(body)
	results := response.Get("results")
	encrypted := response.Get("encrypted_output")
	return response.IsObject() && response.Get("output").Type == gjson.String &&
		response.Get("error").Type == gjson.Null &&
		(results.Type == gjson.Null || results.IsArray()) &&
		(encrypted.Type == gjson.Null || encrypted.Type == gjson.String)
}

func newOpenAIAlphaSearchCompatibilityError(resp *http.Response, body []byte) *UpstreamFailoverError {
	err := &UpstreamFailoverError{
		StatusCode:      resp.StatusCode,
		ResponseHeaders: resp.Header,
		ResponseBody:    body,
		Stage:           GatewayFailureStageRequestCompatibility,
	}
	if resp.StatusCode == http.StatusBadRequest {
		err.Reason = OpenAIAlphaSearchRejectedReason
	}
	return err
}

func (s *OpenAIGatewayService) alphaSearchUpstreamFailover(ctx context.Context, account *Account, requestedModel string, resp *http.Response, message string, body []byte) *UpstreamFailoverError {
	applyAccountEffects := shouldApplyOpenAIAlphaSearchAccountErrorSideEffects(resp.StatusCode, message, body)
	shouldDisable := false
	if applyAccountEffects {
		shouldDisable = s.handleFailoverSideEffects(ctx, resp, account, body, openAIAlphaSearchSchedulingModel(account, requestedModel))
	}
	retryable := !shouldDisable && account.IsPoolMode() && account.IsPoolModeRetryableStatus(resp.StatusCode)
	if account.IsOpenAIOAuthLike() && resp.StatusCode == http.StatusTooManyRequests {
		return s.newOpenAIAccountFailoverError(account, resp.StatusCode, resp.Header, body, message, shouldDisable, retryable)
	}
	if isOpenAIHTTPUpstreamAccessStateError(resp.StatusCode, message, body) {
		return newOpenAIUpstreamFailoverError(resp.StatusCode, resp.Header, body, message, retryable)
	}
	if !applyAccountEffects {
		err := newOpenAIAlphaSearchCompatibilityError(resp, body)
		err.RetryableOnSameAccount = retryable
		return err
	}
	return &UpstreamFailoverError{StatusCode: resp.StatusCode, ResponseBody: body, RetryableOnSameAccount: retryable}
}

// isOpenAIAlphaSearchEndpointUnsupported identifies endpoint-level evidence
// for API key relays. An unavailable model or an account/request policy error
// cannot establish that an account lacks the endpoint.
func isOpenAIAlphaSearchEndpointUnsupported(account *Account, statusCode int, upstreamMessage string, responseBody []byte) bool {
	if account == nil || account.Type != AccountTypeAPIKey {
		return false
	}
	if isOpenAICompatibleModelNotFoundBody(responseBody) ||
		strings.EqualFold(gjson.GetBytes(responseBody, "error.type").String(), "model_not_found") ||
		isOpenAIHTTPUpstreamAccessStateError(statusCode, upstreamMessage, responseBody) ||
		isOpenAIAlphaSearchRequestScoped400(upstreamMessage, responseBody) {
		return false
	}
	message := strings.ToLower(strings.TrimSpace(upstreamMessage))
	if message == "" && !gjson.ValidBytes(responseBody) {
		message = strings.ToLower(strings.TrimSpace(string(responseBody)))
	}
	if strings.Contains(message, "model ") || strings.Contains(message, "model:") {
		return false
	}
	namesEndpoint := strings.Contains(message, "alpha/search")
	explicitlyUnsupported := namesEndpoint &&
		(strings.Contains(message, "does not support") || strings.Contains(message, "not supported") || strings.Contains(message, "unsupported"))
	switch statusCode {
	case http.StatusNotFound:
		return message == "not found" || message == "404 page not found" ||
			(message == "" && len(bytes.TrimSpace(responseBody)) == 0) ||
			(namesEndpoint && strings.Contains(message, "not found")) || explicitlyUnsupported
	case http.StatusMethodNotAllowed:
		return true
	}
	return (statusCode == http.StatusBadRequest || statusCode >= http.StatusInternalServerError) && explicitlyUnsupported
}
