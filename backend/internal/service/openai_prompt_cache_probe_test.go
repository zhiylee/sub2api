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

const promptCacheCompleted = `data: {"type":"response.completed","response":{"model":"gpt-6.3-astra","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"OK"}]}],"usage":{"input_tokens":3500,"output_tokens":5,"input_tokens_details":{"cached_tokens":0},"attribution":{"request_fields":{"instructions":{"input_tokens":11,"cached_tokens":0}}}}}}`

type promptCacheTestRepo struct {
	AccountRepository
	account *Account
}

func (repo *promptCacheTestRepo) GetByID(context.Context, int64) (*Account, error) {
	return repo.account, nil
}

func (repo *promptCacheTestRepo) UpdateOpenAIPromptCacheModels(_ context.Context, a *Account, models []string) (time.Time, error) {
	for key, value := range OpenAIPromptCacheModelUpdates(a, models) {
		a.Extra[key] = value
	}
	a.UpdatedAt = time.Now().UTC()
	return a.UpdatedAt, nil
}

func newPromptCacheTest(accountModels []string) (*AccountTestService, *Account, *httpUpstreamSequenceRecorder) {
	account := &Account{
		ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, UpdatedAt: time.Now().UTC(),
		Credentials: map[string]any{
			"base_url": "https://relay.example.com/v1", "api_key": "fake-key",
			"model_mapping": map[string]any{"alias": "gpt-6.3-astra", "alias2": "gpt-6.3-astra"},
		},
		Extra: map[string]any{openAIPromptCacheModelsKey: accountModels, "unrelated": "keep"},
	}
	upstream := &httpUpstreamSequenceRecorder{}
	for i := 0; i < 6; i++ {
		upstream.responses = append(upstream.responses, &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(promptCacheCompleted + "\n\n"))})
	}
	return &AccountTestService{accountRepo: &promptCacheTestRepo{account: account}, openaiGatewayService: &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}}, account, upstream
}

func testPromptCacheSSE(ctx context.Context, svc *AccountTestService, action, scenario string) string {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/admin/accounts/42/test", nil)
	c.Request.Header.Set("Authorization", "Bearer admin-only")
	c.Request.Header.Set("User-Agent", "admin-browser")
	c.Request.Header.Set("session_id", "admin-session")
	svc.TestOpenAIPromptCache(c, 42, "alias", OpenAIPromptCacheProbeOptions{Action: action, Scenario: scenario})
	return rec.Body.String()
}

func TestOpenAIPromptCacheProbeCompare(t *testing.T) {
	svc, account, upstream := newPromptCacheTest([]string{"other"})
	inspect := testPromptCacheSSE(t.Context(), svc, "inspect", "missing")
	require.Empty(t, upstream.bodies)
	require.Contains(t, inspect, `"aliases":["alias2"]`)
	require.Contains(t, inspect, `"final_model":"gpt-6.3-astra"`)
	result := testPromptCacheSSE(t.Context(), svc, "compare", "missing")
	require.Contains(t, result, `"type":"test_complete"`)
	require.NotContains(t, result, "fake-key")
	require.NotContains(t, result, "relay.example.com")
	require.Equal(t, 6, strings.Count(result, `"type":"cache_round"`))
	require.Equal(t, 3, strings.Count(result, `"rule":"fill_template"`))
	require.Equal(t, 6, strings.Count(result, `"cached_tokens":0`))
	require.Equal(t, 6, strings.Count(result, `"instructions_tokens":11`))
	require.Equal(t, []string{"other"}, openAIPromptCacheModels(account))
	require.Len(t, upstream.bodies, 6)
	sessions := [2]string{}
	for i, raw := range upstream.bodies {
		req := upstream.reqs[i]
		require.Equal(t, "https://relay.example.com/v1/responses", req.URL.String())
		require.Equal(t, "Bearer fake-key", req.Header.Get("Authorization"))
		require.NotEqual(t, "admin-browser", req.UserAgent())
		require.True(t, HTTPUpstreamRedirectsDisabled(req.Context()))
		body := gjson.ParseBytes(raw)
		require.True(t, body.Get("stream").Bool())
		require.Equal(t, "false", body.Get("store").Raw)
		require.Equal(t, "gpt-6.3-astra", body.Get("model").String())
		session := body.Get("prompt_cache_key").String()
		require.NotEmpty(t, session)
		require.NotEqual(t, "admin-session", session)
		require.Equal(t, session, req.Header.Get("session_id"))
		if i < 2 {
			sessions[i] = session
		}
		require.Equal(t, sessions[i%2], session)
		if i%2 == 0 {
			require.False(t, body.Get("instructions").Exists())
			require.Equal(t, "user", body.Get("input.0.role").String())
			continue
		}
		require.Equal(t, openAIPromptCacheInstructions, body.Get("instructions").String())
		require.Equal(t, "developer", body.Get("input.0.role").String())
		require.Equal(t, openAIPromptCacheTemplate("gpt-6.3-astra"), promptCacheMessageText(body.Get("input.0")))
		input, ok := body.Get("input").Value().([]any)
		require.True(t, ok, "probe input must be an array")
		require.Len(t, input, i+1)
		require.Equal(t, gjson.GetBytes(upstream.bodies[i-1], "input").Value(), input[1:])
	}
	require.NotEqual(t, sessions[0], sessions[1])
}

func TestOpenAIPromptCacheProbeSingleArm(t *testing.T) {
	for _, tc := range []struct {
		action, savedModel, rule string
	}{
		{"off", "gpt-6.3-astra", ""},
		{"on", "other", "move_template"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			svc, account, upstream := newPromptCacheTest([]string{tc.savedModel})
			result := testPromptCacheSSE(t.Context(), svc, tc.action, "top")
			require.Contains(t, result, `"type":"test_complete"`)
			require.Equal(t, 3, strings.Count(result, `"arm":"`+tc.action+`"`))
			require.Equal(t, 3, strings.Count(result, `"rule":"`+tc.rule+`"`))
			require.Len(t, upstream.bodies, 3)
			for _, body := range upstream.bodies {
				require.Equal(t, tc.action == "on", gjson.GetBytes(body, "instructions").Str == openAIPromptCacheInstructions)
			}
			require.Equal(t, []string{tc.savedModel}, openAIPromptCacheModels(account))
			require.Equal(t, "keep", account.Extra["unrelated"])
		})
	}
}

func TestOpenAIPromptCacheProbePassthroughIgnoresStaleMapping(t *testing.T) {
	svc, account, upstream := newPromptCacheTest([]string{"gpt-6.3-astra"})
	account.Extra["openai_passthrough"] = true
	info, err := inspectPromptCacheModel(account, "alias")
	require.NoError(t, err)
	require.Equal(t, "alias", info.FinalModel)
	require.Empty(t, info.Aliases)
	require.False(t, info.Enabled)
	require.False(t, info.HasTemplate)
	require.Contains(t, testPromptCacheSSE(t.Context(), svc, "compare", "missing"), "no built-in Codex template")
	require.Empty(t, upstream.bodies)
	for _, resp := range upstream.responses {
		resp.Body = io.NopCloser(strings.NewReader(strings.Replace(promptCacheCompleted, "gpt-6.3-astra", "alias", 1) + "\n\n"))
	}
	result := testPromptCacheSSE(t.Context(), svc, "compare", "dev")
	require.Contains(t, result, `"type":"test_complete"`)
	require.Equal(t, 3, strings.Count(result, `"rule":"reuse_developer"`))
	require.Len(t, upstream.bodies, 6)
	for _, body := range upstream.bodies {
		require.Equal(t, "alias", gjson.GetBytes(body, "model").String())
	}
}

func TestOpenAIPromptCacheProbeSaveAndRetest(t *testing.T) {
	svc, account, upstream := newPromptCacheTest([]string{"other"})
	info, err := inspectPromptCacheModel(account, "alias")
	require.NoError(t, err)
	account.UpdatedAt = account.UpdatedAt.Add(time.Second)
	save := func(ver string, enable bool) (*OpenAIPromptCacheSettings, error) {
		return svc.UpdateOpenAIPromptCacheModel(t.Context(), 42, "alias", info.FinalModel, ver, enable)
	}
	updated, err := save(info.Version, true)
	require.NoError(t, err)
	require.Equal(t, []string{"other", "gpt-6.3-astra"}, updated.Models)
	current, err := inspectPromptCacheModel(account, "alias")
	require.NoError(t, err)
	require.Equal(t, info.BaselineKey, current.BaselineKey)
	require.Equal(t, updated.Version, current.Version)
	_, err = save(info.Version, false)
	require.ErrorIs(t, err, ErrPromptCacheSettingsChanged)
	result := testPromptCacheSSE(t.Context(), svc, "saved", "dynamic")
	require.Contains(t, result, `"type":"test_complete"`)
	require.Equal(t, 2, strings.Count(result, `"rule":"reuse_developer"`))
	require.Equal(t, "For this turn, reply only OK.", gjson.GetBytes(upstream.bodies[1], "instructions").String())
	removed, err := save(updated.Version, false)
	require.NoError(t, err)
	require.Equal(t, []string{"other"}, removed.Models)
	require.Equal(t, "keep", account.Extra["unrelated"])
	result = testPromptCacheSSE(t.Context(), svc, "saved", "missing")
	require.Equal(t, 3, strings.Count(result, `"rule":""`))
	require.Len(t, upstream.bodies, 6)
	for _, body := range upstream.bodies[3:] {
		require.False(t, gjson.GetBytes(body, "instructions").Exists())
		require.Equal(t, "user", gjson.GetBytes(body, "input.0.role").String())
	}
}

func TestOpenAIPromptCacheProbeProtectsConcurrentSubsidyEdit(t *testing.T) {
	svc, account, _ := newPromptCacheTest([]string{"gpt-6.3-astra"})
	info, err := inspectPromptCacheModel(account, "alias")
	require.NoError(t, err)
	account.Extra[OpenAICacheSubsidyExtraKey] = map[string]any{info.FinalModel: map[string]any{"limit_percent": 91, "min_margin_percent": 15}}
	_, err = svc.UpdateOpenAIPromptCacheModel(t.Context(), account.ID, "alias", info.FinalModel, info.Version, false)
	require.ErrorIs(t, err, ErrPromptCacheSettingsChanged)
	require.NotEmpty(t, account.Extra[OpenAICacheSubsidyExtraKey])
	refreshed, err := inspectPromptCacheModel(account, "alias")
	require.NoError(t, err)
	saved, err := svc.UpdateOpenAIPromptCacheModel(t.Context(), account.ID, "alias", info.FinalModel, refreshed.Version, false)
	require.NoError(t, err)
	require.Empty(t, account.Extra[OpenAICacheSubsidyExtraKey])
	after, err := inspectPromptCacheModel(account, "alias")
	require.NoError(t, err)
	require.Equal(t, saved.Version, after.Version)
}

func TestOpenAIPromptCacheProbeSettingsWithNoModels(t *testing.T) {
	svc, account, _ := newPromptCacheTest(nil)
	delete(account.Extra, openAIPromptCacheModelsKey)
	info, err := inspectPromptCacheModel(account, "alias")
	require.NoError(t, err)
	save := func() (*OpenAIPromptCacheSettings, error) {
		return svc.UpdateOpenAIPromptCacheModel(t.Context(), 42, "alias", info.FinalModel, info.Version, false)
	}
	result, err := save()
	require.NoError(t, err)
	require.Equal(t, []string{}, result.Models)
	require.NotContains(t, account.Extra, openAIPromptCacheModelsKey)
	account.Credentials["base_url"] = "https://new-relay.example.com/v1"
	_, err = save()
	require.ErrorIs(t, err, ErrPromptCacheSettingsChanged)
}

func TestOpenAIPromptCacheProbeItemUsage(t *testing.T) {
	svc, _, upstream := newPromptCacheTest(nil)
	sample := strings.Replace(promptCacheCompleted, `"request_fields":`, `"items":{"private-id":{"input_tokens":150,"cached_tokens":0,"text":"private-content"},"other":{"input_tokens":20}},"request_fields":`, 1)
	upstream.responses[0].Body = io.NopCloser(strings.NewReader(sample + "\n\n"))
	result := testPromptCacheSSE(t.Context(), svc, "saved", "missing")
	require.Contains(t, result, `"items":[{"input_tokens":150,"cached_tokens":0},{"input_tokens":20,"cached_tokens":null}]`)
	require.NotContains(t, result, "attributed_cached_tokens")
	require.NotContains(t, result, "private-")
}

func TestOpenAIPromptCacheProbeAttribution(t *testing.T) {
	for _, tc := range []struct{ name, parts, want string }{
		{"all fields", `"items":{"private-id":{"input_tokens":3400,"cached_tokens":3328}},"request_fields":{"instructions":{"input_tokens":11,"cached_tokens":2},"private-field":{"input_tokens":89,"cached_tokens":50}}`, "3380"},
		{"explicit zero", `"items":[{"input_tokens":3500,"cached_tokens":0}]`, "0"},
		{"partial input", `"items":[{"input_tokens":3499,"cached_tokens":1}]`, ""},
		{"missing cached", `"items":[{"input_tokens":3500}]`, ""},
		{"missing input", `"items":[{"input_tokens":3500,"cached_tokens":1}],"request_fields":{"other":{"cached_tokens":0}}`, ""},
		{"invalid cached", `"items":[{"input_tokens":3500,"cached_tokens":3501}]`, ""},
		{"malformed part", `"items":[{"input_tokens":3500,"cached_tokens":1},null]`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, upstream := newPromptCacheTest(nil)
			sample := strings.Replace(promptCacheCompleted, `"request_fields":{"instructions":{"input_tokens":11,"cached_tokens":0}}`, tc.parts, 1)
			upstream.responses[0].Body = io.NopCloser(strings.NewReader(sample + "\n\n"))
			result := testPromptCacheSSE(t.Context(), svc, "saved", "missing")
			require.Contains(t, result, `"type":"test_complete"`)
			require.NotContains(t, result, "private-")
			if tc.want == "" {
				require.NotContains(t, result, "attributed_cached_tokens")
			} else {
				require.Contains(t, result, `"attributed_cached_tokens":`+tc.want)
			}
		})
	}
}

func TestOpenAIPromptCacheProbeStopsOnFailure(t *testing.T) {
	for _, code := range []int{401, 403, 429} {
		svc, _, upstream := newPromptCacheTest(nil)
		upstream.responses[0].StatusCode = code
		result := testPromptCacheSSE(t.Context(), svc, "compare", "top")
		require.Contains(t, result, `"type":"error"`)
		require.NotContains(t, result, `"type":"test_complete"`)
		require.Len(t, upstream.bodies, 1)
	}
	svc, _, upstream := newPromptCacheTest(nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.Contains(t, testPromptCacheSSE(ctx, svc, "compare", "dev"), `"type":"error"`)
	require.Empty(t, upstream.bodies)
	upstream.responses[0].Body = io.NopCloser(strings.NewReader(strings.Replace(promptCacheCompleted, `"cached_tokens":0`, `"cached_tokens":null`, 1)))
	result := testPromptCacheSSE(t.Context(), svc, "compare", "dev")
	require.Contains(t, result, `"cached_tokens":null`)
	require.Contains(t, result, `"type":"error"`)
	require.Len(t, upstream.bodies, 1)
}
