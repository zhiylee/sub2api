package service

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func promptCacheTestAccount() *Account {
	return &Account{ID: 670, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
		Credentials: map[string]any{"api_key": "test-api-key"},
		Extra:       map[string]any{openAIPromptCacheModelsKey: []any{"gpt-6.3-astra"}},
	}
}

func TestOpenAIPromptCacheRules(t *testing.T) {
	const model = "gpt-6.3-astra"
	account := promptCacheTestAccount()
	template := openAIPromptCacheTemplate(model)
	require.NotEmpty(t, template)
	for _, tc := range []struct{ name, input, rule string }{
		{"missing", `{"input":"hello"}`, "fill_template"},
		{"blank", `{"input":[{"role":"user","content":"hello"}],"instructions":"  "}`, "fill_template"},
		{"null", `{"input":"hey","instructions":null}`, "fill_template"},
		{"dev", `{"input":[{"role":"developer","content":"stay focused"},{"role":"user","content":"1"}]}`, "reuse_developer"},
		{"later", `{"input":[{"role":"user","content":"1"},{"role":"developer","content":"a"}]}`, ""},
		{"custom", `{"input":"hey","instructions":"respond briefly"}`, ""},
		{"empty developer", `{"input":[{"role":"developer","content":""},{"role":"user","content":"1"}]}`, ""},
		{"system", `{"input":[{"role":"system","content":"custom"}]}`, "convert_system"},
		{"nonstring", `{"input":"hey","instructions":[]}`, ""},
		{"mixed", `{"input":[{"role":"user","content":[{"type":"input_image","image_url":"test"}]}]}`, ""},
		{"continuation", `{"input":"hey","previous_response_id":"resp_1"}`, ""},
		{"compact trigger", `{"input":[{"role":"developer","content":"avoid changes"},{"type":"compaction_trigger"}]}`, ""},
		{"conversation", `{"input":"hey","conversation":{"id":"c"}}`, ""},
		{"ref", `{"input":[{"type":"item_reference","id":"abc"},{"role":"user","content":"a"}]}`, ""},
		{"tool result", `{"input":[{"type":"function_call_output","call_id":"id","output":"ok"}]}`, ""},
		{"incomplete history", `{"input":[{"role":"user","content":"1"},{"type":"function_call","call_id":"a"},{"type":"function_call_output","call_id":"b","output":"ok"}]}`, ""},
		{"full history", `{"input":[{"role":"user","content":"1"},{"type":"reasoning"},{"type":"function_call","call_id":"a"},{"type":"function_call_output","call_id":"a","output":"ok"}]}`, "fill_template"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := []byte(tc.input)
			out, rule := applyOpenAIPromptCache(account, model, original)
			require.Equal(t, tc.rule, rule)
			require.Equal(t, tc.input, string(original))
			if tc.rule == "" {
				require.Equal(t, original, out)
				return
			}
			require.Equal(t, openAIPromptCacheInstructions, gjson.GetBytes(out, "instructions").Str)
			require.Equal(t, "developer", gjson.GetBytes(out, "input.0.role").Str)
			again, rule := applyOpenAIPromptCache(account, model, out)
			require.Empty(t, rule)
			require.Equal(t, out, again)
		})
	}
	require.True(t, openAIPromptCacheEnabled(account, "openai/gpt-6.3-astra-high"))
	require.False(t, openAIPromptCacheEnabled(account, "gpt-6.3-astra-other"))
	require.False(t, openAIPromptCacheEnabled(instructionsEchoOAuthAccount(false), model))
	account.Extra[openAIPromptCacheModelsKey] = []string{"new-model"}
	for _, input := range []string{`{"input":"hello"}`, `{"input":[{"role":"developer","content":"a"}]}`} {
		_, rule := applyOpenAIPromptCache(account, "new-model", []byte(input))
		require.Equal(t, gjson.Get(input, "input").IsArray(), rule != "")
	}
}

func TestOpenAIPromptCacheAccountCompatibility(t *testing.T) {
	account := promptCacheTestAccount()
	account.Extra[openAIPromptCacheModelsKey] = []string{"gpt-6.3-astra", "gpt-6.2-sol"}
	const input = `{"input":[{"type":"configuration_update"},{"type":"additional_tools","id":"t"},{"role":"user","content":"one"}]}`
	for _, legacy := range []bool{false, true} {
		account.Extra[OpenAIPromptCacheLegacyCompatExtraKey] = legacy
		for _, model := range []string{"gpt-6.3-astra", "openai/gpt-6.2-sol-high"} {
			out, rule := applyOpenAIPromptCache(account, model, []byte(input))
			require.Equal(t, "fill_template", rule)
			require.Equal(t, "configuration_update", gjson.GetBytes(out, "input.0.type").Str)
			require.Equal(t, "t", gjson.GetBytes(out, "input.1.id").Str)
			require.Equal(t, "developer", gjson.GetBytes(out, "input.2.role").Str)
			require.Equal(t, openAIPromptCacheTemplate(model), promptCacheMessageText(gjson.GetBytes(out, "input.2")))
			expected := ""
			if legacy {
				expected = openAIPromptCacheInstructions
			}
			require.Equal(t, gjson.String, gjson.GetBytes(out, "instructions").Type)
			require.Equal(t, expected, gjson.GetBytes(out, "instructions").Str)
			again, _ := applyOpenAIPromptCache(account, model, out)
			require.Equal(t, out, again)
			withTop, err := sjson.SetBytes(out, "instructions", openAIPromptCacheTemplate(model))
			require.NoError(t, err)
			dedup, _ := applyOpenAIPromptCache(account, model, withTop)
			require.Equal(t, out, dedup)
		}
		untouched, rule := applyOpenAIPromptCache(account, "gpt-6.2-astra", []byte(input))
		require.Empty(t, rule)
		require.Equal(t, input, string(untouched))
	}
}

func TestOpenAIPromptCachePreservesCustomInstructionsAndOrder(t *testing.T) {
	account := promptCacheTestAccount()
	const original = `{"instructions":"  custom  ","input":[{"type":"configuration_update"},{"role":"system","content":"first"},{"role":"user","content":"test"},{"type":"message","role":"system","content":"second"},{"type":"function_call","arguments":{"id":9007199254740993,"role":"system"}}]}`
	for _, legacy := range []bool{false, true} {
		account.Extra[OpenAIPromptCacheLegacyCompatExtraKey] = legacy
		body := []byte(original)
		out, rule := applyOpenAIPromptCache(account, "gpt-6.3-astra", body)
		require.Equal(t, "convert_system", rule)
		require.Equal(t, original, string(body))
		require.Equal(t, strings.Replace(original, `"role":"system"`, `"role":"developer"`, 2), string(out))
	}
}

func TestOpenAIPromptCacheReplayString(t *testing.T) {
	account := promptCacheTestAccount()
	const model = "gpt-6.3-astra"
	first, _ := applyOpenAIPromptCache(account, model, []byte(`{"input":"one"}`))
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	bridge := func(history string) ([]byte, string) {
		raw := []byte(history)
		out, _, rule := prepareOpenAIWSBridgePromptCache(c, account, raw, raw, false, promptCacheConfirmed, nil)
		return out, rule
	}
	out, rule := bridge(`{"model":"gpt-6.3-astra","input":["one",{"type":"reasoning"},"two"]}`)
	require.Equal(t, "fill_template", rule)
	require.True(t, strings.HasPrefix(gjson.GetBytes(out, "input").Raw, strings.TrimSuffix(gjson.GetBytes(first, "input").Raw, "]")+","))
	require.Equal(t, "user", gjson.GetBytes(out, "input.3.role").Str)
	require.Equal(t, "two", gjson.GetBytes(out, "input.3.content").Str)
	out, rule = bridge(`{"model":"gpt-6.3-astra","instructions":"custom","input":["one","two"]}`)
	require.Empty(t, rule)
	require.Equal(t, "custom", gjson.GetBytes(out, "instructions").Str)
	require.JSONEq(t, `[{"role":"user","content":"one"},{"role":"user","content":"two"}]`, gjson.GetBytes(out, "input").Raw)
	out, rule = bridge(`{"model":"gpt-6.3-astra","input":["one",{"type":"compaction_summary"},"two"]}`)
	require.Empty(t, rule)
	require.False(t, gjson.GetBytes(out, "instructions").Exists())
}

func TestOpenAIPromptCacheTemplatePlacement(t *testing.T) {
	const model = "gpt-6.3-astra"
	account := promptCacheTestAccount()
	template := openAIPromptCacheTemplate(model)
	body := []byte(`{"input":[{"type":"additional_tools","id":"a"},{"type":"compaction","encrypted_content":"cipher"},{"role":"user","content":"hi"},{"type":"function_call","arguments":{"id":9007199254740993}}]}`)
	body, err := sjson.SetBytes(body, "instructions", template)
	require.NoError(t, err)
	out, rule := applyOpenAIPromptCache(account, model, body)
	require.Equal(t, "move_template", rule)
	require.Equal(t, "a", gjson.GetBytes(out, "input.0.id").Str)
	require.Equal(t, "cipher", gjson.GetBytes(out, "input.1.encrypted_content").Str)
	require.Equal(t, template, gjson.GetBytes(out, "input.2.content.0.text").Str)
	require.Equal(t, "9007199254740993", gjson.GetBytes(out, "input.4.arguments.id").Raw)
	for _, role := range []string{"system", "developer"} {
		existing, err := sjson.SetBytes(out, "input.2.role", role)
		require.NoError(t, err)
		existing, err = sjson.SetBytes(existing, "instructions", template)
		require.NoError(t, err)
		dedup, _ := applyOpenAIPromptCache(account, model, existing)
		require.JSONEq(t, string(out), string(dedup))
	}
}

func TestOpenAIPromptCacheForward(t *testing.T) {
	const model = "gpt-6.3-astra"
	for _, passthrough := range []bool{false, true} {
		for _, stream := range []bool{false, true} {
			account := promptCacheTestAccount()
			account.Extra["openai_passthrough"] = passthrough
			requested := model
			if !passthrough {
				requested = "client-model"
				account.Credentials["model_mapping"] = map[string]any{requested: model}
			}
			req, err := json.Marshal(map[string]any{"model": requested, "stream": stream, "input": "test", "prompt_cache_key": "cache_abc"})
			require.NoError(t, err)
			upstream := instructionsEchoUpstream(`"UPSTREAM-ECHOED-INSTRUCTIONS"`)
			_, rec, err := instructionsEchoForward(t, account, upstream, string(req))
			require.NoError(t, err)
			require.Equal(t, model, gjson.GetBytes(upstream.lastBody, "model").Str)
			require.Equal(t, openAIPromptCacheInstructions, gjson.GetBytes(upstream.lastBody, "instructions").Str)
			require.Equal(t, openAIPromptCacheTemplate(model), gjson.GetBytes(upstream.lastBody, "input.0.content.0.text").Str)
			require.Equal(t, "test", gjson.GetBytes(upstream.lastBody, "input.1.content").Str)
			require.Equal(t, "cache_abc", gjson.GetBytes(upstream.lastBody, "prompt_cache_key").Str)
			require.NotContains(t, rec.Body.String(), instructionsEchoMarker)
			require.Contains(t, rec.Body.String(), `"instructions":null`)
			// 旧上游的补写条件是顶层为空，短句应能阻止再次注入。
			require.False(t, newOpenAIRequestView(upstream.lastBody).InstructionsEmpty)
			oauth := instructionsEchoUpstream(`"upstream"`)
			_, _, err = instructionsEchoForward(t, instructionsEchoOAuthAccount(false), oauth, string(upstream.lastBody))
			require.NoError(t, err)
			require.Len(t, gjson.GetBytes(oauth.lastBody, "input").Array(), 2)
			require.Equal(t, openAIPromptCacheInstructions, gjson.GetBytes(oauth.lastBody, "instructions").Str)
			delete(account.Extra, openAIPromptCacheModelsKey)
			off := instructionsEchoUpstream("null")
			_, _, err = instructionsEchoForward(t, account, off, string(req))
			require.NoError(t, err)
			require.False(t, gjson.GetBytes(off.lastBody, "instructions").Exists())
			require.Equal(t, "test", gjson.GetBytes(off.lastBody, "input").Str)
		}
	}
}

func TestOpenAIPromptCacheOAuthDefault(t *testing.T) {
	for _, model := range []string{"gpt-6.3-astra", "gpt-6.2-astra", "gpt-6.2-sol"} {
		template := openAIPromptCacheTemplate(model)
		for _, role := range []string{"", "developer", "system"} {
			input := []any{map[string]string{"role": "user", "content": "ok"}}
			if role != "" {
				input = append([]any{map[string]string{"role": role, "content": template}}, input...)
			}
			body, err := json.Marshal(map[string]any{"input": input, "stream": true, "model": model})
			require.NoError(t, err)
			upstream := instructionsEchoUpstream(`""`)
			_, _, err = instructionsEchoForward(t, instructionsEchoOAuthAccount(false), upstream, string(body))
			require.NoError(t, err)
			require.Empty(t, gjson.GetBytes(upstream.lastBody, "instructions").Str)
			items := gjson.GetBytes(upstream.lastBody, "input").Array()
			require.Len(t, items, 2)
			require.Equal(t, "developer", items[0].Get("role").Str)
			require.Equal(t, template, promptCacheMessageText(items[0]))
		}
	}
	event := []byte(`{"response":{"instructions":"other","input":[{"role":"developer","content":"gateway"}]}}`)
	orig := []byte(`{
"input":"hi",
"instructions":" \n"}`)
	restored := restoreOpenAIPromptCacheEvent(event, orig)
	require.NotContains(t, string(restored), "\n")
	require.Equal(t, "hi", gjson.GetBytes(restored, "response.input").Str)
	require.Equal(t, " \n", gjson.GetBytes(restored, "response.instructions").Str)
	empty := []byte(`{"response":{"input":null}}`)
	require.Equal(t, empty, restoreOpenAIPromptCacheEvent(empty, orig))
}

func TestOpenAIPromptCacheOAuthInputEcho(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	original := []byte(`{"instructions":"","input":"original"}`)
	c.Set(openAIPromptCacheInputKey, original)
	event := `{"response":{"instructions":"","input":[{"role":"developer","content":"gateway"}]}}`
	sse := restoreOpenAIResponsesInstructionsEchoInSSEBody(c, "data: "+event+"\n\n")
	require.Equal(t, "data: {\"response\":{\"instructions\":\"\",\"input\":\"original\"}}\n\n", sse)
	require.Equal(t, original, prepareOpenAIHTTPWSPromptCache(c, instructionsEchoOAuthAccount(false), "gpt-6.3-astra", nil, false))
	rememberOpenAIResponsesClientInstructions(c, []byte(`{"input":"next"}`))
	require.Nil(t, originalPromptCacheBody(c))
}

func TestOpenAIPromptCacheCompatibilityRoutes(t *testing.T) {
	const model = "gpt-6.3-astra"
	for _, path := range []string{"/v1/messages", "/v1/chat/completions"} {
		t.Run(path, func(t *testing.T) {
			body := []byte(`{"model":"gpt-6.3-astra","stream":true,"max_tokens":16,"messages":[{"role":"user","content":"hello"}]}`)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
			c.Request.Header.Set("Content-Type", "application/json")
			account := promptCacheTestAccount()
			upstream := instructionsEchoUpstream("null")
			svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
			var err error
			if path == "/v1/messages" {
				_, err = svc.ForwardAsAnthropic(t.Context(), c, account, body, "stable", model)
			} else {
				_, err = svc.ForwardAsChatCompletions(t.Context(), c, account, body, "stable", model)
			}
			require.NoError(t, err)
			require.Equal(t, model, gjson.GetBytes(upstream.lastBody, "model").Str)
			require.Equal(t, openAIPromptCacheInstructions, gjson.GetBytes(upstream.lastBody, "instructions").Str)
			want := openAIPromptCacheTemplate(model)
			if path == "/v1/messages" {
				// Messages 转换已写入前置 developer，应复用它。
				want = openAICompatClaudeCodeTodoGuardText
			}
			require.Equal(t, want, promptCacheMessageText(gjson.GetBytes(upstream.lastBody, "input.0")))
			require.Len(t, gjson.GetBytes(upstream.lastBody, "input").Array(), 2)
		})
	}
}

func TestOpenAIPromptCacheDoesNotFillAfterAccountBoundHistoryRetry(t *testing.T) {
	const body = `{"model":"gpt-6.3-astra","input":[{"type":"compaction","encrypted_content":"cipher"},{"role":"user","content":"continue"}]}`
	for _, passthrough := range []bool{false, true} {
		account := promptCacheTestAccount()
		account.Extra["openai_passthrough"] = passthrough
		upstream := &httpUpstreamRecorder{responses: []*http.Response{
			accountBoundHistoryResponse(http.StatusBadRequest, accountBoundHistoryUpstreamBody),
			accountBoundHistoryResponse(http.StatusOK, accountBoundHistoryOKBody),
		}}
		_, _, err := instructionsEchoForward(t, account, upstream, body)
		require.NoError(t, err)
		require.Len(t, upstream.bodies, 2)
		require.Equal(t, "compaction", gjson.GetBytes(upstream.bodies[0], "input.0.type").Str)
		require.JSONEq(t, `[{"role":"user","content":"continue"}]`, gjson.GetBytes(upstream.bodies[1], "input").Raw)
		require.False(t, gjson.GetBytes(upstream.bodies[1], "instructions").Exists())
	}
}
