package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

const (
	AccountTestModeAlphaSearch     = "alpha_search"
	openAIAlphaSearchProbeTimeout  = 20 * time.Second
	openAIAlphaSearchProbeBodySize = 512 * 1024
)

// ProbeOpenAIAPIKeyAlphaSearch checks the account's direct search route. The
// probe bypasses gateway selection, usage accounting and account health.
func (s *AccountTestService) ProbeOpenAIAPIKeyAlphaSearch(ctx context.Context, accountID int64) error {
	account, err := s.accountRepo.GetByID(ctx, accountID)
	if err != nil {
		return err
	}
	if !account.IsOpenAIAlphaSearchProbeAccount() || account.IsSyntheticUITest() ||
		account.OpenAIAlphaSearchMode() == OpenAIAlphaSearchModeDisabled || account.OpenAIAlphaSearchProbe() != nil {
		return nil
	}
	_, err = s.probeOpenAIAPIKeyAlphaSearch(ctx, account, "")
	if errors.Is(err, ErrOpenAIAlphaSearchProbeStale) {
		return nil
	}
	return err
}

func (s *AccountTestService) TestOpenAIAlphaSearch(c *gin.Context, accountID int64, model string) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")

	account, err := s.accountRepo.GetByID(c.Request.Context(), accountID)
	if err != nil {
		_ = s.sendErrorAndEnd(c, "Account not found")
		return
	}
	if !account.IsOpenAIAlphaSearchProbeAccount() || account.IsSyntheticUITest() {
		_ = s.sendErrorAndEnd(c, "Alpha Search probing requires an OpenAI API key account")
		return
	}
	s.sendEvent(c, TestEvent{Type: "test_start", Model: model})
	probe, err := s.probeOpenAIAPIKeyAlphaSearch(c.Request.Context(), account, model)
	if err != nil {
		_ = s.sendErrorAndEnd(c, "Could not save the Alpha Search probe result")
		return
	}
	result := struct {
		OpenAIAlphaSearchProbe
		Retained *OpenAIAlphaSearchProbe `json:"retained,omitempty"`
	}{OpenAIAlphaSearchProbe: probe, Retained: retainedOpenAIAlphaSearchProbe(account, probe)}
	s.sendEvent(c, TestEvent{Type: "test_complete", Success: true, Data: result})
}

func (s *AccountTestService) probeOpenAIAPIKeyAlphaSearch(ctx context.Context, account *Account, model string) (OpenAIAlphaSearchProbe, error) {
	probeCtx, cancel := context.WithTimeout(ctx, openAIAlphaSearchProbeTimeout)
	defer cancel()
	probe := OpenAIAlphaSearchProbe{Verdict: OpenAIAlphaSearchProbeUnknown, CheckedAt: time.Now().UTC()}
	if s.openaiGatewayService == nil {
		return probe, fmt.Errorf("OpenAI gateway unavailable")
	}
	gateway := s.openaiGatewayService
	probe.Model = gateway.selectAlphaSearchProbeModel(probeCtx, account, model)
	if probe.Model == "" {
		probe.Reason = "model_unavailable"
	} else {
		probe.HTTPStatus, probe.Verdict, probe.Reason = gateway.runOpenAIAlphaSearchProbe(probeCtx, account, probe.Model)
	}
	// An inconclusive attempt can explain a failure to the operator without
	// replacing recent evidence about endpoint support.
	if retainedOpenAIAlphaSearchProbe(account, probe) != nil {
		return probe, nil
	}
	return probe, persistOpenAIAlphaSearchProbe(ctx, s.accountRepo, account, probe)
}

func retainedOpenAIAlphaSearchProbe(account *Account, attempt OpenAIAlphaSearchProbe) *OpenAIAlphaSearchProbe {
	previous := account.OpenAIAlphaSearchProbe()
	if attempt.Verdict == OpenAIAlphaSearchProbeUnknown && previous.CurrentVerdict(attempt.CheckedAt) != OpenAIAlphaSearchProbeUnknown {
		return previous
	}
	return nil
}

func (s *OpenAIGatewayService) selectAlphaSearchProbeModel(ctx context.Context, account *Account, requested string) string {
	if model := strings.TrimSpace(requested); model != "" {
		return normalizeOpenAIModelForUpstream(account, account.GetMappedModel(model))
	}
	candidates := make([]string, 0, len(account.GetModelMapping()))
	for _, target := range account.GetModelMapping() {
		if model := normalizeOpenAIModelForUpstream(account, strings.TrimSpace(target)); model != "" {
			candidates = append(candidates, model)
		}
	}
	if model := chooseAlphaSearchProbeModel(candidates); model != "" {
		return model
	}

	catalog, err := s.FetchOpenAIModelsList(WithHTTPUpstreamRedirectsDisabled(ctx), account)
	if err != nil {
		return ""
	}
	for _, item := range gjson.GetBytes(catalog.Body, "data").Array() {
		model := item.Get("id").String()
		if account.IsModelSupported(model) {
			candidates = append(candidates, normalizeOpenAIModelForUpstream(account, account.GetMappedModel(model)))
		}
	}
	return chooseAlphaSearchProbeModel(candidates)
}

func chooseAlphaSearchProbeModel(candidates []string) string {
	sort.Strings(candidates)
	fallback := ""
	for _, model := range candidates {
		lower := strings.ToLower(model)
		if lower == "" || strings.Contains(lower, "*") || lower == "codex-auto-review" ||
			IsGPTImageGenerationModel(model) || strings.Contains(lower, "embedding") ||
			strings.Contains(lower, "audio") || strings.Contains(lower, "realtime") ||
			strings.Contains(lower, "transcribe") || strings.HasPrefix(lower, "tts-") {
			continue
		}
		if strings.HasPrefix(lower, "gpt-") {
			return model
		}
		if fallback == "" {
			fallback = model
		}
	}
	return fallback
}

func (s *OpenAIGatewayService) runOpenAIAlphaSearchProbe(ctx context.Context, account *Account, model string) (int, OpenAIAlphaSearchProbeVerdict, string) {
	const query = "IANA Example Domains reserved for documentation"
	payload, err := json.Marshal(map[string]any{
		"id":    uuid.NewString(),
		"model": model,
		"input": []map[string]any{{
			"type":    "message",
			"role":    "user",
			"content": []map[string]string{{"type": "input_text", "text": "Find the IANA Example Domains page and return its URL."}},
		}},
		"commands": map[string]any{
			"search_query": []map[string]string{{"q": query}},
		},
		"settings":          map[string]any{"allowed_callers": []string{"direct"}, "external_web_access": true},
		"max_output_tokens": 1000,
	})
	if err != nil {
		return 0, OpenAIAlphaSearchProbeUnknown, "request_invalid"
	}
	// Preserve the same URL, account header overrides, credentials and egress as
	// the native API key search path.
	req, err := s.buildOpenAIAlphaSearchRequest(WithHTTPUpstreamRedirectsDisabled(ctx), nil, account, payload, account.GetOpenAIApiKey())
	if err != nil {
		return 0, OpenAIAlphaSearchProbeUnknown, "request_invalid"
	}
	resp, err := s.doOpenAIUpstream(req, upstreamModelsProxyURL(account), account)
	if err != nil {
		return 0, OpenAIAlphaSearchProbeUnknown, "transport_error"
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, openAIAlphaSearchProbeBodySize+1))
	if err != nil || len(body) > openAIAlphaSearchProbeBodySize {
		return resp.StatusCode, OpenAIAlphaSearchProbeUnknown, "response_unreadable"
	}
	verdict, reason := classifyOpenAIAlphaSearchProbe(account, resp.StatusCode, body)
	return resp.StatusCode, verdict, reason
}

func classifyOpenAIAlphaSearchProbe(account *Account, status int, body []byte) (OpenAIAlphaSearchProbeVerdict, string) {
	if status >= http.StatusOK && status < http.StatusMultipleChoices {
		if validOpenAIAlphaSearchResponse(body) {
			output := gjson.GetBytes(body, "output")
			encrypted := gjson.GetBytes(body, "encrypted_output")
			results := gjson.GetBytes(body, "results")
			if strings.TrimSpace(output.String()) != "" && (results.IsArray() || encrypted.Exists()) {
				return OpenAIAlphaSearchProbeSupported, "search_response"
			}
		}
		return OpenAIAlphaSearchProbeUnknown, "invalid_search_response"
	}

	msg := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(body)))
	if isOpenAICompatibleModelNotFoundBody(body) {
		return OpenAIAlphaSearchProbeUnknown, "model_unavailable"
	}
	if isOpenAIAlphaSearchEndpointUnsupported(account, status, msg, body) {
		return OpenAIAlphaSearchProbeUnsupported, "endpoint_unsupported"
	}
	return OpenAIAlphaSearchProbeUnknown, "upstream_rejected"
}

func (s *OpenAIGatewayService) observeOpenAIAlphaSearchResponse(ctx context.Context, account *Account, model string, status int, body []byte) {
	if !account.IsOpenAIAlphaSearchProbeAccount() || account.OpenAIAlphaSearchMode() == OpenAIAlphaSearchModeDisabled {
		return
	}
	if _, ok := s.accountRepo.(OpenAIAlphaSearchProbeRepository); !ok {
		return
	}
	verdict, reason := classifyOpenAIAlphaSearchProbe(account, status, body)
	if verdict == OpenAIAlphaSearchProbeUnknown {
		return
	}
	now := time.Now().UTC()
	if old := account.OpenAIAlphaSearchProbe(); old != nil && old.Verdict == verdict &&
		now.Sub(old.CheckedAt) < 12*time.Hour {
		return
	}
	// Real requests fill in missing observations for legacy accounts and retry
	// an expired negative observation. Avoid turning every search into a write.
	writeCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := persistOpenAIAlphaSearchProbe(writeCtx, s.accountRepo, account, OpenAIAlphaSearchProbe{
		Verdict: verdict, CheckedAt: now, Model: model, HTTPStatus: status, Reason: reason,
	}); err != nil && !errors.Is(err, ErrOpenAIAlphaSearchProbeStale) {
		slog.Warn("openai_alpha_search_observation_failed", "account_id", account.ID)
	}
}

func persistOpenAIAlphaSearchProbe(ctx context.Context, repo AccountRepository, account *Account, probe OpenAIAlphaSearchProbe) error {
	store, ok := repo.(OpenAIAlphaSearchProbeRepository)
	if !ok {
		return errors.New("alpha search probe persistence is unavailable")
	}
	return store.UpdateOpenAIAlphaSearchProbe(ctx, account, probe)
}
