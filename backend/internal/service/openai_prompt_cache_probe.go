package service

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

const AccountTestModePromptCache = "prompt_cache"

const promptCacheProbeTurns = 3

type OpenAIPromptCacheProbeOptions struct {
	Action   string `json:"action"`
	Scenario string `json:"scenario"`
	Version  string `json:"version"`
}

type promptCacheProbeInfo struct {
	FinalModel   string    `json:"final_model"`
	Aliases      []string  `json:"aliases"`
	HasTemplate  bool      `json:"has_template"`
	Enabled      bool      `json:"enabled"`
	LegacyCompat bool      `json:"legacy_compat"`
	UpdatedAt    time.Time `json:"updated_at"`
	Version      string    `json:"version"`
	BaselineKey  string    `json:"baseline_key"`
}

type promptCacheProbeRound struct {
	Arm                string                 `json:"arm"`
	Turn               int                    `json:"turn"`
	Rule               string                 `json:"rule"`
	Input              *int64                 `json:"input_tokens"`
	Cached             *int64                 `json:"cached_tokens"`
	AttributedCached   *int64                 `json:"attributed_cached_tokens,omitempty"`
	Output             *int64                 `json:"output_tokens"`
	Instructions       *int64                 `json:"instructions_tokens,omitempty"`
	CachedInstructions *int64                 `json:"instructions_cached_tokens,omitempty"`
	Items              []promptCacheUsageItem `json:"items,omitempty"`
	OK                 bool                   `json:"ok"`
	validAttribution   bool
}

type promptCacheUsageItem struct {
	Input  *int64 `json:"input_tokens"`
	Cached *int64 `json:"cached_tokens"`
}

func promptCacheProbeDigest(values ...any) string {
	data, _ := json.Marshal(values)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func inspectPromptCacheModel(account *Account, requested string) (promptCacheProbeInfo, error) {
	var info promptCacheProbeInfo
	if !account.IsOpenAIApiKey() || account.IsSyntheticUITest() || account.ParentAccountID != nil ||
		!account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityResponses) ||
		shouldForwardOpenAIResponsesViaRawChatCompletions(account) {
		return info, infraerrors.BadRequest("PROMPT_CACHE_ACCOUNT_UNSUPPORTED", "An OpenAI API key account with Responses support is required")
	}
	_, final := resolveOpenAIForwardMappedModels(account, requested, false)
	if requested == "" || final == "" || strings.ContainsAny(requested+final, "*\r\n") ||
		!account.IsModelSupported(requested) || IsGPTImageGenerationModel(final) {
		return info, infraerrors.BadRequest("PROMPT_CACHE_MODEL_UNSUPPORTED", "Select a supported Responses text model")
	}
	info.FinalModel = final
	info.UpdatedAt = account.UpdatedAt
	info.Enabled = openAIPromptCacheEnabled(account, final)
	info.LegacyCompat = openAIPromptCacheLegacyCompat(account)
	template := openAIPromptCacheTemplate(final)
	info.HasTemplate = template != ""
	info.Aliases = []string{}
	for alias := range account.GetModelMapping() {
		_, target := resolveOpenAIForwardMappedModels(account, alias, false)
		if alias != requested && openAIPromptCacheModelID(target) == openAIPromptCacheModelID(final) {
			info.Aliases = append(info.Aliases, alias)
		}
	}
	slices.Sort(info.Aliases)
	// Ordinary traffic changes updated_at. Compare the actual route before
	// saving and keep the baseline usable across an optimization toggle.
	info.BaselineKey = promptCacheProbeDigest(account.ID, account.Credentials, account.ProxyID, upstreamModelsProxyURL(account),
		account.IsOpenAIPassthroughEnabled(), account.GetHeaderOverrides(), requested, final, template, openAIPromptCacheInstructions)
	// 移除优化模型会清除补贴。若其他管理员刚修改了补贴，旧诊断页必须重新读取后再保存。
	info.Version = promptCacheProbeDigest(info.BaselineKey, openAIPromptCacheModels(account), account.Extra[OpenAICacheSubsidyExtraKey], info.LegacyCompat)
	return info, nil
}

func (s *AccountTestService) TestOpenAIPromptCache(c *gin.Context, id int64, requested string, opts OpenAIPromptCacheProbeOptions) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	ctx := c.Request.Context()
	account, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		_ = s.sendErrorAndEnd(c, "Account not found")
		return
	}
	requested = strings.TrimSpace(requested)
	info, err := inspectPromptCacheModel(account, requested)
	if err != nil {
		_ = s.sendErrorAndEnd(c, infraerrors.FromError(err).Message)
		return
	}
	if opts.Version != "" && opts.Version != info.Version {
		_ = s.sendErrorAndEnd(c, "Account settings changed. Refresh before testing.")
		return
	}
	s.sendEvent(c, TestEvent{Type: "test_start", Model: requested, Data: info})
	complete := TestEvent{Type: "test_complete", Success: true}
	if opts.Action != "inspect" {
		recommendation, err := s.runPromptCacheProbe(c, account, info.FinalModel, opts)
		if err != nil {
			_ = s.sendErrorAndEnd(c, err.Error())
			return
		}
		if opts.Action == "compat" {
			complete.Data = map[string]string{"recommendation": recommendation}
		}
	}
	s.sendEvent(c, complete)
}

func (s *AccountTestService) runPromptCacheProbe(c *gin.Context, account *Account, model string, opts OpenAIPromptCacheProbeOptions) (string, error) {
	if s.openaiGatewayService == nil || account.GetOpenAIApiKey() == "" || (account.ProxyID != nil && account.Proxy == nil) {
		return "", errors.New("account credentials, proxy or gateway unavailable")
	}
	template := openAIPromptCacheTemplate(model)
	scenario := opts.Scenario
	compat := opts.Action == "compat"
	if compat {
		if template == "" {
			return "", errors.New("no built-in Codex template for this model")
		}
		scenario = "dev"
	}
	switch scenario {
	case "top", "missing":
		if template == "" {
			return "", errors.New("no built-in Codex template for this model")
		}
	case "dev", "dynamic":
		if template == "" {
			template = "You are a helpful assistant. Follow the user's instructions."
		}
	default:
		return "", errors.New("unknown prompt cache scenario")
	}

	type arm struct {
		name, session string
		account       *Account
	}
	var arms []arm
	switch opts.Action {
	case "saved":
		arms = []arm{{"saved", uuid.NewString(), account}}
	case "compare", "off", "on", "compat":
		names := []string{"off", "on"}
		if compat {
			names = []string{"empty", "short"}
		}
		for _, name := range names {
			if !compat && opts.Action != "compare" && opts.Action != name {
				continue
			}
			clone := *account
			clone.Extra = make(map[string]any, len(account.Extra)+1)
			maps.Copy(clone.Extra, account.Extra)
			delete(clone.Extra, openAIPromptCacheModelsKey)
			if name != "off" {
				clone.Extra[openAIPromptCacheModelsKey] = []string{model}
			}
			if compat {
				clone.Extra[OpenAIPromptCacheLegacyCompatExtraKey] = name == "short"
			}
			arms = append(arms, arm{name, uuid.NewString(), &clone})
		}
	default:
		return "", errors.New("unknown prompt cache action")
	}
	ctx := c.Request.Context()
	var compatRows [promptCacheProbeTurns][2]promptCacheProbeRound
	for turn := range promptCacheProbeTurns {
		for idx, arm := range arms {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			payload := promptCacheProbeBody(model, arm.session, scenario, template, turn+1)
			body, rule := applyOpenAIPromptCache(arm.account, model, payload)
			row := promptCacheProbeRound{Arm: arm.name, Turn: turn + 1, Rule: rule}
			err := s.openaiGatewayService.sendPromptCacheProbe(ctx, arm.account, model, arm.session, body, &row)
			s.sendEvent(c, TestEvent{Type: "cache_round", Data: row})
			if err != nil {
				return "", err
			}
			if compat {
				compatRows[turn][idx] = row
			}
		}
	}
	if compat {
		return recommendPromptCacheLegacyCompat(compatRows), nil
	}
	return "", nil
}

func promptCacheProbeBody(model, session, scenario, template string, turn int) []byte {
	body := map[string]any{"model": model, "stream": true, "store": false, "prompt_cache_key": session}
	var input []map[string]any
	switch scenario {
	case "top":
		body["instructions"] = template
	case "dev", "dynamic":
		input = append(input, promptCacheDeveloper(template))
		if scenario == "dynamic" && turn == 2 {
			body["instructions"] = "For this turn, reply only OK."
		}
	}
	// Replay the same client history for both arms, never the rewritten request.
	for i := 1; i <= turn; i++ {
		if i > 1 {
			input = append(input, map[string]any{"role": "assistant", "content": "OK"})
		}
		input = append(input, map[string]any{"role": "user", "type": "message", "content": []map[string]string{{"type": "input_text", "text": fmt.Sprintf("Trial %d. Reply only OK.", i)}}})
	}
	body["input"] = input
	payload, _ := json.Marshal(body)
	return payload
}

func (s *OpenAIGatewayService) sendPromptCacheProbe(ctx context.Context, account *Account, model, session string, body []byte, row *promptCacheProbeRound) error {
	ctx, cancel := context.WithTimeout(WithHTTPUpstreamRedirectsDisabled(ctx), 50*time.Second)
	defer cancel()
	// Do not forward the admin browser's headers, path or identity.
	inbound, _ := http.NewRequestWithContext(ctx, http.MethodPost, "/v1/responses", nil)
	inbound.Header.Set("Content-Type", "application/json")
	inbound.Header.Set("User-Agent", CodexCanonicalUserAgent())
	inbound.Header.Set("session_id", session)
	c := &gin.Context{Request: inbound}
	var req *http.Request
	var err error
	if account.IsOpenAIPassthroughEnabled() {
		req, err = s.buildUpstreamRequestOpenAIPassthrough(ctx, c, account, body, account.GetOpenAIApiKey())
	} else {
		req, err = s.buildUpstreamRequest(ctx, c, account, body, account.GetOpenAIApiKey(), true, session, true)
	}
	if err != nil {
		return errors.New("could not build the upstream Responses request")
	}
	resp, err := s.doOpenAIUpstream(req, upstreamModelsProxyURL(account), account)
	if err != nil {
		return errors.New("could not connect to the upstream Responses endpoint")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("upstream HTTP %d", resp.StatusCode)
	}
	return readPromptCacheProbeStream(resp.Body, model, row)
}

func readPromptCacheProbeStream(body io.Reader, model string, row *promptCacheProbeRound) error {
	// A probe only asks for OK. Bound the whole stream, including partial frames.
	const limit = 2 << 20
	scanner := bufio.NewScanner(io.LimitReader(body, limit))
	scanner.Buffer(nil, limit)
	var frames openAISSEDataAccumulator
	var terminal gjson.Result
	consume := func(data []byte) {
		if terminal.Exists() || !gjson.ValidBytes(data) {
			return
		}
		switch gjson.GetBytes(data, "type").String() {
		case "response.completed", "response.failed", "response.incomplete", "error":
			terminal = gjson.ParseBytes(data)
		}
	}
	for scanner.Scan() {
		frames.AddLine(scanner.Text(), consume)
		if terminal.Exists() {
			break
		}
	}
	frames.Flush(consume)
	if scanner.Err() != nil || terminal.Get("type").String() != "response.completed" {
		return errors.New("upstream stream failed or ended without response.completed")
	}
	response := terminal.Get("response")
	if response.Get("status").String() != "completed" || openAIPromptCacheModelID(response.Get("model").String()) != openAIPromptCacheModelID(model) {
		return errors.New("upstream response incomplete or model mismatch")
	}
	row.readUsage(response.Get("usage"))
	if row.Input == nil || row.Output == nil || row.Cached == nil || *row.Cached > *row.Input {
		return errors.New("missing or invalid token usage")
	}
	if strings.TrimSpace(extractOpenAIResponsesCompletedText(response.Value())) != "OK" {
		return errors.New("unexpected model output")
	}
	row.OK = true
	return nil
}

func (row *promptCacheProbeRound) readUsage(usage gjson.Result) {
	count := func(n gjson.Result) *int64 {
		if value, ok := openAICacheTokenCount(n); ok {
			return new(int64(value))
		}
		return nil
	}
	row.Input = count(usage.Get("input_tokens"))
	row.Output = count(usage.Get("output_tokens"))
	row.Cached = count(usage.Get("input_tokens_details.cached_tokens"))
	// 诊断和计费共用分项校验。实测保留每项数字，不向管理端发送上游标识或内容。
	a := parseOpenAICacheAttribution(usage)
	row.validAttribution = a.Status == "valid"
	if a.AttributedCachedTokens != nil {
		row.AttributedCached = new(int64(*a.AttributedCachedTokens))
	}
	instructions := usage.Get("attribution.request_fields.instructions")
	row.Instructions = count(instructions.Get("input_tokens"))
	row.CachedInstructions = count(instructions.Get("cached_tokens"))
	usage.Get("attribution.items").ForEach(func(_, part gjson.Result) bool {
		if part.IsObject() {
			row.Items = append(row.Items, promptCacheUsageItem{
				Input: count(part.Get("input_tokens")), Cached: count(part.Get("cached_tokens")),
			})
		}
		return true
	})
}
