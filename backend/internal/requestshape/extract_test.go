package requestshape

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type requestNode struct {
	Type       string
	Role       string
	Bytes      int
	Arguments  *requestNode
	Output     *requestNode
	Parameters *requestNode
}

func TestExtractRequestRedactsContent(t *testing.T) {
	src := []byte(`{"model":"gpt-test","service_tier":"priority","stream":true,"reasoning":{"effort":"high"},
      "prompt_cache_key":"  key  ","previous_response_id":"prev","session_id":"sid","instructions":"SECRET",
      "input":[{"role":"developer","content":[{"type":"input_text","text":"SECRET"}]},
        {"type":"function_call","name":"SECRET","arguments":"SECRET","call_id":"SECRET"},
        {"type":"function_call_output","output":"SECRET"},{"role":"SECRET","type":"SECRET","SECRET":"SECRET"}],
      "tools":[{"type":"function","name":"SECRET","description":"SECRET","parameters":{"SECRET":"SECRET"}}],
      "metadata":{"user_id":"SECRET"},"SECRET":"SECRET"}`)
	got := ExtractRequest(src)
	require.Equal(t, got, ExtractKnownRequest(src))
	var payload map[string]any
	require.NoError(t, json.Unmarshal(src, &payload))
	clear(src)
	require.Equal(t, "complete", got.CaptureState)
	for _, shape := range []RequestShape{got, ExtractRequestMap(map[string]any{"response": payload})} {
		require.Equal(t, "gpt-test", shape.Model)
		require.Equal(t, "priority", shape.ServiceTier)
		require.True(t, *shape.Stream)
		require.Equal(t, "high", shape.ReasoningEffort)
		require.Equal(t, "  key  ", *shape.PromptCacheKey)
		require.Equal(t, "prev", shape.PreviousResponseID)
		require.Equal(t, "sid", shape.SessionID)
		require.Equal(t, "session_id", shape.SessionIDSource)
		fields, err := json.Marshal(shape)
		require.NoError(t, err)
		require.NotContains(t, string(fields), "SECRET")
		require.Nil(t, shape.fields)
		var data struct {
			Input []requestNode `json:"input"`
			Tools []requestNode `json:"tools"`
		}
		require.NoError(t, json.Unmarshal([]byte(shape.ShapeData), &data))
		require.Len(t, data.Input, 4)
		require.Equal(t, "developer", data.Input[0].Role)
		require.Equal(t, "function_call", data.Input[1].Type)
		require.Equal(t, "function_call_output", data.Input[2].Type)
		require.Equal(t, "other", data.Input[3].Role)
		require.Equal(t, "other", data.Input[3].Type)
		require.Equal(t, "object", data.Tools[0].Parameters.Type)
		if shape.CaptureState == "complete" {
			require.Equal(t, 8, data.Input[1].Arguments.Bytes)
			require.Equal(t, 8, data.Input[2].Output.Bytes)
		} else {
			require.Equal(t, "partial", shape.CaptureState)
		}
	}
}

func TestExtractRequestBounded(t *testing.T) {
	var s RequestShape
	s.ObserveRawField("input", make([]byte, MaxRequestBytes+1))
	s.ObserveRawField("prompt_cache_key", []byte(`"SECRET`))
	s.ObserveRawField("previous_response_id", []byte(`{"wrong":"SECRET"}`))
	s.ObserveRawField("stream", []byte("false"))
	s.ObserveRawField("model", []byte(`"visible"`))
	s.Finish()
	require.Equal(t, "partial", s.CaptureState)
	require.Nil(t, s.PromptCacheKey)
	require.Empty(t, s.PreviousResponseID)
	require.Equal(t, "visible", s.Model)
	require.False(t, *s.Stream)
	require.Equal(t, "unobserved", ExtractRequest([]byte(`{"prompt_cache_key":"SECRET"`)).CaptureState)
	oversized := ExtractRequest([]byte(`{"prompt_cache_key":"raw", "input":"` + strings.Repeat("X", MaxRequestBytes) + `"}`))
	require.Equal(t, "partial", oversized.CaptureState)
	require.Equal(t, "raw", *oversized.PromptCacheKey)
	require.NotContains(t, oversized.ShapeData, "input")
	many := ExtractRequest([]byte(`{"messages":[` + strings.Repeat(`{},`, maxShapeNodes) + `{}],"prompt_cache_key":""}`))
	require.Equal(t, "partial", many.CaptureState)
	require.Equal(t, "", *many.PromptCacheKey)
	require.Equal(t, maxShapeNodes, many.nodes)
}

func TestExtractRequestProtocols(t *testing.T) {
	for _, tc := range []struct {
		input string
		parts []string
	}{
		{`{"messages":[{"role":"assistant","tool_calls":[{"type":"function","function":{"name":"SECRET","arguments":"SECRET"}}]}]}`, []string{"tool_calls", "arguments"}},
		{`{"system":[{"type":"text","text":"SECRET","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":[{"type":"tool_result","content":"SECRET"}]}]}`, []string{"ephemeral", "tool_result"}},
		{`{"systemInstruction":{"parts":[{"text":"SECRET"}]},"contents":[{"role":"model","parts":[{"functionCall":{"name":"SECRET"}},{"inlineData":{"data":"SECRET"}}]}]}`, []string{"function_call", "inline_data", "parts"}},
		{`{"input":[],"instructions":null,"messages":"","tools":[]}`, []string{`"input":[]`, `"instructions":{"type":"null"`, `"messages":{"type":"string","bytes":2}`, `"tools":[]`}},
	} {
		shape := ExtractRequest([]byte(tc.input))
		require.NotContains(t, shape.ShapeData, "SECRET")
		require.Equal(t, "complete", shape.CaptureState)
		for _, part := range tc.parts {
			require.Contains(t, shape.ShapeData, part)
		}
	}
}

func TestExtractResponseSnapshots(t *testing.T) {
	var s ResponseShape
	require.False(t, s.Observe([]byte(`{"type":"response.created","response":{"id":"resp_1"}}`)))
	require.True(t, s.Observe([]byte(`{"type":"response.output_text.delta","delta":"SECRET"}`)))
	require.True(t, s.Observe([]byte(`{"type":"response.output_text.delta","delta":"好"}`)))
	src := []byte(`{"type":"response.completed","response":{"id":"resp_1","output":[{"role":"assistant","type":"message","content":[{"type":"output_text","text":"SECRET好"}]}],"usage":{"input_tokens":35,"input_tokens_details":{"cached_tokens":0},"output_tokens":5}}}`)
	s.Observe(src)
	clear(src)
	s.Observe([]byte("[DONE]"))
	s.Finish()
	require.Equal(t, "resp_1", s.ResponseID)
	require.Equal(t, "response.completed", s.TerminalEvent)
	require.Equal(t, "completed", s.Terminal)
	require.Equal(t, "complete", s.ResponseCaptureState)
	require.Equal(t, "terminal", s.UsageSource)
	require.EqualValues(t, 35, *s.InputTokens)
	require.EqualValues(t, 0, *s.CachedTokens)
	require.EqualValues(t, 5, *s.OutputTokens)
	require.Nil(t, s.CacheCreationTokens)
	require.JSONEq(t, `{"output":[{"type":"message","index":0,"role":"assistant","content":[{"type":"output_text","index":0,"bytes":9}]}]}`, s.ResponseShapeData)
}

func TestExtractResponseProtocols(t *testing.T) {
	for _, tc := range []struct {
		name     string
		events   []string
		terminal string
		want     string
	}{
		{"anthropic", []string{
			`{"type":"message_start","message":{"id":"msg1","usage":{"input_tokens":10,"output_tokens":0}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"SECRET"}}`,
			`{"type":"message_delta","usage":{"output_tokens":9}}`, `{"type":"message_stop"}`}, "completed", `"bytes":6`},
		{"chat", []string{
			`{"id":"chatcmpl1","choices":[{"delta":{"role":"assistant","tool_calls":[{"index":0,"function":{"name":"SECRET","arguments":"SEC"}}]}}]}`,
			`{"id":"chatcmpl1","choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"RET"}}]},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":9}}`, "[DONE]"}, "completed", `"bytes":6`},
		{"gemini", []string{`{"candidates":[{"content":{"role":"model","parts":[{"text":"SECRET"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":9}}`}, "completed", `"bytes":6`},
		{"failure", []string{`{"type":"response.failed","response":{"error":{"type":"SECRET","message":"SECRET"}}}`, "[DONE]"}, "failed", `"type":"other"`},
		{"nonstream", []string{`{"error":{"type":"rate_limit_error","message":"SECRET"}}`}, "failed", "rate_limit_error"},
		{"interrupted", []string{`{"type":"response.output_text.delta","delta":"SECRET"}`}, "", `"bytes":6`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s ResponseShape
			for _, e := range tc.events {
				s.Observe([]byte(e))
			}
			s.Finish()
			require.Equal(t, tc.terminal, s.Terminal)
			require.Contains(t, s.ResponseShapeData, tc.want)
			require.NotContains(t, s.ResponseShapeData, "SECRET")
			if tc.terminal == "completed" {
				require.EqualValues(t, 10, *s.InputTokens)
				require.EqualValues(t, 9, *s.OutputTokens)
			}
		})
	}
}

func TestExtractResponseBounded(t *testing.T) {
	var s ResponseShape
	require.False(t, s.Observe([]byte(`{"type":"response.completed","response":{"output":"`+strings.Repeat("x", MaxRequestBytes)+`"}}`)))
	s.Finish()
	require.Equal(t, "completed", s.Terminal)
	require.Equal(t, "partial", s.ResponseCaptureState)
	var delta ResponseShape
	require.False(t, delta.Observe([]byte(`{"type":"response.created","response":{"id":"SECRET"}`)))
	require.Empty(t, delta.ResponseID)
	for i := 0; i < 2000; i++ {
		delta.Observe([]byte(`{"type":"response.output_text.delta","output_index":2147483647,"delta":"X"}`))
	}
	require.Len(t, delta.output, 1)
	require.Len(t, delta.output[0].Content, 1)
	require.Equal(t, 2000, delta.output[0].Content[0].Bytes)
}

func TestExtractObserveRawFieldDetached(t *testing.T) {
	var s RequestShape
	for key, value := range map[string]string{"model": `"test-model"`, "prompt_cache_key": `"  key  "`, "previous_response_id": `"prev"`, "session_id": `"session"`, "service_tier": `"priority"`, "reasoning": `{"effort":"high"}`, "input": `[{"role":"user","content":"SECRET"}]`, "instructions": `"SECRET"`, "tools": `[{"type":"function","name":"SECRET","parameters":{"SECRET":"SECRET"}}]`} {
		raw := []byte(value)
		s.ObserveRawField(key, raw)
		clear(raw)
	}
	s.Finish()
	require.True(t, json.Valid([]byte(s.ShapeData)))
	require.Equal(t, "test-model", s.Model)
	require.Equal(t, "  key  ", *s.PromptCacheKey)
	require.Equal(t, "prev", s.PreviousResponseID)
	require.Equal(t, "session", s.SessionID)
	require.Equal(t, "session_id", s.SessionIDSource)
	require.Equal(t, "priority", s.ServiceTier)
	require.Equal(t, "high", s.ReasoningEffort)
	require.NotContains(t, s.ShapeData, "SECRET")
	require.Contains(t, s.ShapeData, `"role":"user"`)
	require.Nil(t, s.fields)
	require.Nil(t, s.structures)
}

func TestExtractTerminalPrefix(t *testing.T) {
	var s ResponseShape
	raw := []byte(`{"type":"response.completed","response":{"id":"SECRET","output":[`)
	s.ObserveEventPrefix(raw)
	clear(raw)
	s.Finish()
	require.Equal(t, "completed", s.Terminal)
	require.Equal(t, "response.completed", s.TerminalEvent)
	require.Equal(t, "partial", s.ResponseCaptureState)
	require.Empty(t, s.ResponseID)
}

func TestExtractResponseCacheCounts(t *testing.T) {
	var s ResponseShape
	s.Observe([]byte(`{"type":"message_start","message":{"id":"msg","usage":{"input_tokens":24,"cache_creation_input_tokens":12,"cache_read_input_tokens":0,"output_tokens":1}}}`))
	s.Observe([]byte(`{"type":"message_delta","usage":{"output_tokens":12}}`))
	s.Observe([]byte(`{"type":"message_stop"}`))
	s.Finish()
	require.EqualValues(t, 24, *s.InputTokens)
	require.EqualValues(t, 12, *s.OutputTokens)
	require.EqualValues(t, 12, *s.CacheCreationTokens)
	require.EqualValues(t, 0, *s.CachedTokens)
	require.Equal(t, "terminal", s.UsageSource)
}

func FuzzRequestShapeStructure(f *testing.F) {
	for _, example := range []string{`[]`, `{"role":"user","content":[{"type":"SECRET","text":"SECRET"}]}`, `{"a":"x","cache_control":"SECRET"}`, `"SECRET"`, `[1,null,"SECRET"]`, `{"parts":[{"functionCall":{"name":"SECRET"}}]}`} {
		f.Add(example)
	}
	f.Fuzz(func(t *testing.T, v string) {
		if len(v) > 65536 || !json.Valid([]byte(v)) {
			return
		}
		var s RequestShape
		s.ObserveRawField("input", []byte(v))
		s.Finish()
		require.True(t, json.Valid([]byte(s.ShapeData)))
		require.NotContains(t, s.ShapeData, "SECRET")
	})
}

func TestExtractResponseVisibleEvents(t *testing.T) {
	for _, tc := range []struct {
		event   string
		visible bool
	}{
		{`{"type":"response.output_item.added","item":{"type":"function_call","arguments":"","name":"SECRET"}}`, false},
		{`{"type":"response.output_item.done","item":{"type":"function_call","arguments":"SECRET"}}`, true},
		{`{"type":"response.output_item.added","item":{"type":"custom_tool_call","input":""}}`, false},
		{`{"type":"response.output_item.added","item":{"type":"web_search_call","status":"in_progress"}}`, false},
		{`{"type":"response.output_item.added","item":{"type":"image_generation_call"}}`, false},
		{`{"type":"response.output_item.done","item":{"type":"image_generation_call","result":"SECRET"}}`, true},
		{`{"type":"response.image_generation_call.partial_image","partial_image_b64":"SECRET"}`, true},
		{`{"type":"response.content_part.added","part":{"type":"output_text","text":""}}`, false},
		{`{"type":"response.content_part.done","part":{"type":"output_text","text":"SECRET"}}`, true},
		{`{"type":"response.content_part.done","part":{"type":"audio","transcript":"SECRET"}}`, true},
		{`{"type":"response.reasoning_summary_part.done","part":{"type":"summary_text","text":"SECRET"}}`, true},
		{`{"type":"response.output_item.done","item":{"type":"reasoning","content":[],"summary":[{"type":"summary_text","text":"SECRET"}]}}`, true},
		{`{"type":"response.output_text.done","text":"SECRET"}`, true},
		{`{"type":"response.reasoning_text.done","text":"SECRET"}`, true},
		{`{"type":"response.reasoning_summary_text.done","text":"SECRET"}`, true},
		{`{"type":"response.audio_transcript.done","text":"SECRET"}`, true},
		{`{"type":"response.function_call_arguments.done","arguments":"SECRET"}`, true},
		{`{"type":"response.custom_tool_call_input.done","input":"SECRET"}`, true},
		{`{"type":"response.completed","response":{"output":[]}}`, false},
		{`{"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":"SECRET"}]}]}}`, true},
	} {
		var s ResponseShape
		require.Equal(t, tc.visible, s.Observe([]byte(tc.event)), tc.event)
		s.Finish()
		require.NotContains(t, s.ResponseShapeData, "SECRET")
	}
}

func TestExtractResponseProvisionalError(t *testing.T) {
	for _, tc := range []struct{ event, terminal string }{
		{"response.completed", "completed"}, {"response.done", "completed"}, {"response.failed", "failed"},
	} {
		var s ResponseShape
		s.Observe([]byte(`{"type":"error","error":{"type":"server_error","message":"SECRET"}}`))
		s.Observe([]byte(`{"type":"` + tc.event + `","response":{"id":"resp","usage":{"output_tokens":3}}}`))
		s.Observe([]byte("[DONE]"))
		s.Finish()
		require.Equal(t, tc.terminal, s.Terminal)
		require.Equal(t, tc.event, s.TerminalEvent)
		require.EqualValues(t, 3, *s.OutputTokens)
		require.NotContains(t, s.ResponseShapeData, "server_error")
	}
	var failure ResponseShape
	failure.Observe([]byte(`{"type":"error","error":{"type":"server_error"}}`))
	failure.Observe([]byte("[DONE]"))
	failure.Finish()
	require.Equal(t, "failed", failure.Terminal)
	require.Equal(t, "error", failure.TerminalEvent)
	require.Contains(t, failure.ResponseShapeData, "server_error")
}
