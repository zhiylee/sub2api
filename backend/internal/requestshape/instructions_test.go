package requestshape

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestInstructionAllowlist(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"responses", `{"response":{"instructions":"  a\n\"b\"  ","input":[
			{"role":"user","content":[{"role":"developer","content":"SECRET"}]},
			{"content":[{"type":"input_text","text":"rule"},{"type":"input_image","text":"SECRET"},{"type":"text","text":"next"}],"role":"developer"},
			{"type":"message","role":"system","content":"keep"},
			{"role":"assistant","content":"SECRET"},
			{"type":"function_call","role":"developer","arguments":"SECRET","content":"SECRET"},
			{"type":"function_call_output","output":"SECRET"}],
			"tools":[{"role":"system","content":"SECRET","description":"SECRET"}]}}`,
			`[{"field":"instructions","text":"  a\n\"b\"  "},{"field":"input","index":1,"parts":[{"index":0,"text":"rule"},{"index":2,"text":"next"}]},{"field":"input","index":2,"text":"keep"}]`},
		{"messages", `{"system":[{"type":"text","text":"header"},{"type":"thinking","text":"SECRET"}],"messages":[
			{"role":"developer","content":"private rule"},{"role":"tool","content":"SECRET"},
			{"role":"system","content":[{"type":"tool_result","content":"SECRET"},{"type":"text","text":"second"}]}]}`,
			`[{"field":"system","parts":[{"index":0,"text":"header"}]},{"field":"messages","index":0,"text":"private rule"},{"field":"messages","index":2,"parts":[{"index":1,"text":"second"}]}]`},
		{"gemini", `{"request":{"systemInstruction":{"role":"user","parts":[{"text":"policy"},{"thought":true,"text":"SECRET"},{"functionCall":{"args":"SECRET"}}]},"contents":[{"role":"user","parts":[{"text":"SECRET"}]}]}}`,
			`[{"field":"systemInstruction","parts":[{"index":0,"text":"policy"}]}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := []byte(tc.body)
			got := RequestShape{captureInstructions: true}.extractRequest(src)
			clear(src)
			require.True(t, json.Valid([]byte(got.ShapeData)))
			require.NotContains(t, got.ShapeData, "SECRET")
			require.JSONEq(t, tc.want, gjson.Get(got.ShapeData, "instruction_data").Raw)
			var payload map[string]any
			require.NoError(t, json.Unmarshal([]byte(tc.body), &payload))
			ws := RequestShape{captureInstructions: true}.extractRequestMap(payload)
			require.NotContains(t, ws.ShapeData, "SECRET")
			// Map iteration order may differ across top-level sections.
			require.ElementsMatch(t, gjson.Get(got.ShapeData, "instruction_data").Value(), gjson.Get(ws.ShapeData, "instruction_data").Value())
			require.NotContains(t, ExtractRequest([]byte(tc.body)).ShapeData, "instruction_data")
			require.NotContains(t, ExtractRequestMap(payload).ShapeData, "instruction_data")
		})
	}
}

func TestInstructionTemplatesAndLimits(t *testing.T) {
	template := openai.CodexBaseInstructionsForModel("gpt-6.3-astra")
	part := func(text string) map[string]any { return map[string]any{"type": "input_text", "text": text} }
	msg := func(value any) map[string]any { return map[string]any{"role": "developer", "content": value} }
	limit := strings.Repeat("界", maxInstructionBytes/3) + "a"
	require.Len(t, limit, maxInstructionBytes)
	data := RequestShape{captureInstructions: true}.extractRequestMap(map[string]any{"input": []any{
		msg(template), msg([]any{part(template[:10]), part(template[10:])}), msg([]any{part(template), part("suffix")}),
		msg(limit), msg(limit + "!"), msg([]any{part("prefix"), part(limit)}),
	}})
	items := gjson.Get(data.ShapeData, "instruction_data").Array()
	require.Len(t, items, 6)
	for _, item := range items[:2] {
		require.Equal(t, instructionTemplate(template), item.Get("template").Str)
		require.False(t, item.Get("parts").Exists() || item.Get("text").Exists())
	}
	require.Equal(t, instructionTemplate(template), items[2].Get("parts.0.template").Str)
	require.Equal(t, "suffix", items[2].Get("parts.1.text").Str)
	require.Equal(t, limit, items[3].Get("text").Str)
	for _, item := range items[4:] {
		require.Equal(t, "too_large", item.Get("omitted").Str)
		require.False(t, item.Get("parts").Exists() || item.Get("text").Exists())
	}
	scan := RequestShape{captureInstructions: true}
	raw := []byte(`"escaped\n\u4e2d"`)
	scan.ObserveRawField("instructions", raw)
	clear(raw)
	scan.ObserveRawField("system", []byte(`[{"type":"text","text":"SECRET"},{"type":"text","text":"`+limit+`"}]`))
	scan.Finish()
	require.JSONEq(t, `[{"field":"instructions","text":"escaped\n中"},{"field":"system","omitted":"too_large"}]`, gjson.Get(scan.ShapeData, "instruction_data").Raw)
	require.NotContains(t, scan.ShapeData, "SECRET")
}

func TestInstructionPartialAndRecordLimit(t *testing.T) {
	for _, field := range []string{
		`[{"role":"developer","content":"SECRET"}`,
		`[` + strings.Repeat(`{},`, maxShapeNodes-2) + `{"role":"developer","content":[{"type":"text","text":"SECRET"},{"type":"text","text":"SECRET"}]}]`,
	} {
		s := RequestShape{captureInstructions: true}
		s.ObserveRawField("messages", []byte(field))
		s.Finish()
		require.Equal(t, "partial", s.CaptureState)
		require.NotContains(t, s.ShapeData, "SECRET")
	}
	large := strings.Repeat("<", maxInstructionBytes)
	s := RequestShape{captureInstructions: true}.extractRequest([]byte(`{"messages":[` + strings.Repeat(`{"role":"system","content":"`+large+`"},`, 4) + `{"role":"user","content":"SECRET"}]}`))
	require.Equal(t, "record_limit", gjson.Get(s.ShapeData, "instruction_data_omitted").Str)
	require.Len(t, gjson.Get(s.ShapeData, "messages").Array(), 5)
	row, err := json.Marshal(s)
	require.NoError(t, err)
	require.Less(t, len(row), batchLimit)
}

func TestInstructionScopeAndRevocation(t *testing.T) {
	sent := make(chan string, 2)
	stop := startSink(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent <- string(body)
		w.WriteHeader(http.StatusNoContent)
	})
	cfg := Settings{Enabled: true, Scope: "selected_groups", GroupIDs: []int64{7, 8}, CaptureInstructions: true, InstructionScope: "selected_groups", InstructionGroupIDs: []int64{8, 9}}
	Apply(cfg)
	require.Nil(t, Begin(nil, 1, 1, 9, ""))
	other := Begin(nil, 1, 1, 7, "")
	require.False(t, other.NewRequestShape().captureInstructions)
	trace := Begin(nil, 1, 1, 8, "")
	Apply(cfg)
	require.Same(t, trace.run, current.Load().snapshot.Load().run)
	cfg.InstructionGroupIDs[0] = 7
	require.True(t, Begin(nil, 1, 1, 8, "").NewRequestShape().captureInstructions)
	span := trace.Attempt(1, 0, "gateway_send")
	span.RequestMap(map[string]any{"instructions": "withdrawn"}, "responses_ws")
	require.Contains(t, span.row.ShapeData, "withdrawn")
	span.End("completed")
	Apply(cfg)
	select {
	case <-trace.run.done:
	case <-time.After(2 * time.Second):
		t.Fatal("previous delivery still running")
	}
	require.False(t, trace.NewRequestShape().captureInstructions)
	require.Nil(t, trace.Attempt(2, 0, "gateway_send"))
	trace.End("completed")
	for _, group := range []int64{7, 8} {
		fresh := Begin(nil, 1, 1, group, "")
		fresh.Ingress().Request([]byte(`{"instructions":"active","input":"SECRET"}`), "responses_ws")
		fresh.End("completed")
	}
	stop()
	require.Len(t, sent, 1)
	rows := <-sent
	require.NotContains(t, rows, "withdrawn")
	require.NotContains(t, rows, "SECRET")
	require.Contains(t, gjson.Get(rows, "0.shape_data").Str, "active")
	require.NotContains(t, gjson.Get(rows, "1.shape_data").Str, "active")
}

func TestInstructionRawWSInput(t *testing.T) {
	template := openai.CodexBaseInstructionsForModel("gpt-6.3-astra")
	input, err := json.Marshal([]any{
		map[string]any{"role": "developer", "content": template},
		map[string]any{"role": "user", "content": "SECRET"},
	})
	require.NoError(t, err)
	payload := map[string]any{"input": json.RawMessage(input)}
	off := ExtractRequestMap(payload)
	on := RequestShape{captureInstructions: true}.extractRequestMap(payload)
	clear(input)
	for _, shape := range []RequestShape{off, on} {
		require.Equal(t, "developer", gjson.Get(shape.ShapeData, "input.0.role").Str)
		require.NotContains(t, shape.ShapeData, "SECRET")
	}
	require.NotContains(t, off.ShapeData, "instruction_data")
	require.Equal(t, instructionTemplate(template), gjson.Get(on.ShapeData, "instruction_data.0.template").Str)
}
