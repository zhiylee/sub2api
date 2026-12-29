package requestshape

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/MoeForge/moego/ojson"
)

// ResponseShape belongs to one side of one turn. Read and write sides must
// each observe their own payloads, particularly when a client disconnects.
type ResponseShape struct {
	ResponseShapeData    string `json:"response_shape_data,omitempty"`
	ResponseCaptureState string `json:"response_capture_state"`
	ResponseID           string `json:"response_id,omitempty"`
	TerminalEvent        string `json:"terminal_event,omitempty"`
	Terminal             string `json:"terminal,omitempty"`
	UsageSource          string `json:"usage_source,omitempty"`
	InputTokens          *int64 `json:"-"`
	CachedTokens         *int64 `json:"-"`
	OutputTokens         *int64 `json:"-"`
	CacheCreationTokens  *int64 `json:"-"`

	output    []outputItem
	positions map[int]int
	blocks    int
	errorType string
}

type outputItem struct {
	Index   int           `json:"index"`
	Type    string        `json:"type"`
	Role    string        `json:"role,omitempty"`
	Content []outputBlock `json:"content,omitempty"`
}

type outputBlock struct {
	Index int    `json:"index"`
	Type  string `json:"type"`
	Bytes int    `json:"bytes"`
}

// Bound memory by the number of distinct logical blocks, independent of
// stream duration or user-controlled (possibly sparse) indices.
const maxOutputBlocks = 512

func (s *ResponseShape) item(index int, kind string) *outputItem {
	if i, ok := s.positions[index]; ok {
		return &s.output[i]
	}
	if len(s.output) >= maxOutputBlocks {
		s.ResponseCaptureState = "partial"
		return nil
	}
	if s.positions == nil {
		s.positions = make(map[int]int)
	}
	s.positions[index] = len(s.output)
	item := outputItem{Index: index, Type: kind}
	if kind == "message" {
		item.Role = "assistant"
	}
	s.output = append(s.output, item)
	return &s.output[len(s.output)-1]
}

// Only scalar lengths are retained. A complete snapshot replaces earlier
// deltas for the same block. Repeated terminal snapshots must not add bytes.
func (s *ResponseShape) block(item *outputItem, index int, kind string, n int, delta bool) bool {
	if item == nil {
		return n > 0
	}
	for i := len(item.Content) - 1; i >= 0; i-- {
		b := &item.Content[i]
		if b.Index == index && b.Type == kind {
			if delta {
				b.Bytes += n
			} else {
				b.Bytes = n
			}
			return n > 0
		}
	}
	if s.blocks >= maxOutputBlocks {
		s.ResponseCaptureState = "partial"
		return n > 0
	}
	s.blocks++
	item.Content = append(item.Content, outputBlock{Index: index, Type: kind, Bytes: n})
	return n > 0
}

// ObserveEventPrefix recognizes a terminal event when a fragmented SSE
// payload exceeds the HTTP scratch buffer. A prefix is insufficient to
// extract any identifiers, counts or other user-controlled data.
func (s *ResponseShape) ObserveEventPrefix(payload []byte) {
	s.ResponseCaptureState = "partial"
	root := borrowedJSON(payload[:min(len(payload), prefixBytes)])
	if root.IsObject() {
		s.event(root.Get("type").Str)
	}
}

// Observe accepts one JSON object or a single SSE data payload, without the
// "data:" line prefix. It reports effective output, excluding protocol setup,
// keepalives, usage-only chunks and terminal signals.
func (s *ResponseShape) Observe(payload []byte) bool {
	// Do not walk a multi-megabyte media frame, even to trim whitespace.
	if len(payload) > MaxRequestBytes {
		s.ObserveEventPrefix(payload)
		return false
	}
	payload = bytes.TrimSpace(payload)
	if len(payload) == 0 || payload[0] == ':' {
		return false
	}
	if string(payload) == "[DONE]" {
		s.end("[DONE]", "completed")
		return false
	}
	if payload[0] != '{' || payload[len(payload)-1] != '}' || !ojson.ValidBytes(payload) {
		s.ResponseCaptureState = "partial"
		return false
	}
	return s.observeObject(payload)
}

// observeObject receives a validated, length-bounded JSON object.
func (s *ResponseShape) observeObject(payload []byte) bool {
	root := borrowedJSON(payload)
	event := root.Get("type").Str
	s.event(event)
	switch event {
	case "ping", "response.in_progress", "content_block_stop":
		return false
	case "response.content_part.added", "response.content_part.done":
		return s.responsePart(s.item(int(root.Get("output_index").Int()), "message"), int(root.Get("content_index").Int()), root.Get("part"), false)
	case "response.reasoning_summary_part.added", "response.reasoning_summary_part.done":
		return s.responsePart(s.item(int(root.Get("output_index").Int()), "reasoning"), int(root.Get("summary_index").Int()), root.Get("part"), true)
	case "response.output_text.delta", "response.output_text.done", "response.refusal.delta",
		"response.reasoning_summary_text.delta", "response.reasoning_summary_text.done", "response.reasoning_text.delta", "response.reasoning_text.done",
		"response.function_call_arguments.delta", "response.function_call_arguments.done", "response.custom_tool_call_input.delta", "response.custom_tool_call_input.done",
		"response.audio_transcript.delta", "response.audio_transcript.done", "response.image_generation_call.partial_image":
		kind, part, field, pos := "message", "output_text", "text", "content_index"
		switch event {
		case "response.refusal.delta":
			part = "refusal"
		case "response.reasoning_summary_text.delta", "response.reasoning_summary_text.done":
			kind, part, pos = "reasoning", "reasoning", "summary_index"
		case "response.reasoning_text.delta", "response.reasoning_text.done":
			kind, part = "reasoning", "reasoning"
		case "response.function_call_arguments.delta", "response.function_call_arguments.done":
			kind, part, field = "function_call", "arguments", "arguments"
		case "response.custom_tool_call_input.delta", "response.custom_tool_call_input.done":
			kind, part, field = "custom_tool_call", "arguments", "input"
		case "response.audio_transcript.delta", "response.audio_transcript.done":
			part = "transcript"
		case "response.image_generation_call.partial_image":
			kind, part, field = "image_generation_call", "image", "partial_image_b64"
		}
		delta := strings.HasSuffix(event, ".delta")
		if delta {
			field = "delta"
		}
		item := s.item(int(root.Get("output_index").Int()), kind)
		return s.block(item, int(root.Get(pos).Int()), part, len(root.Get(field).Str), delta)
	case "response.output_item.done", "response.output_item.added":
		return s.snapshot(int(root.Get("output_index").Int()), root.Get("item"))
	case "content_block_start", "content_block_delta":
		block := root.Get("delta")
		if event == "content_block_start" {
			block = root.Get("content_block")
		}
		return s.part(s.item(0, "message"), int(root.Get("index").Int()), block, event == "content_block_delta")
	case "message_start":
		root = root.Get("message")
	case "response.created", "response.completed", "response.done", "response.incomplete", "response.cancelled", "response.canceled", "response.failed":
		if r := root.Get("response"); r.IsObject() {
			root = r
		}
	}
	if strings.HasPrefix(event, "response.") && strings.HasSuffix(event, ".delta") {
		return root.Get("delta").String() != ""
	}
	visible := s.document(root, event)
	if strings.HasPrefix(event, "response.") {
		return visible && (event == "response.completed" || event == "response.done")
	}
	return visible
}

func (s *ResponseShape) end(event, terminal string) {
	// Codex may send a provisional error followed by an authoritative
	// Responses terminal. A bare [DONE] alone cannot reverse a failure.
	if s.TerminalEvent == "error" && strings.HasPrefix(event, "response.") {
		s.errorType = ""
	} else if s.Terminal != "" && (s.Terminal != "completed" || event == "[DONE]" && strings.HasPrefix(s.TerminalEvent, "response.")) {
		return
	}
	s.TerminalEvent = event
	s.Terminal = terminal
}

func (s *ResponseShape) event(event string) {
	switch event {
	case "response.completed", "response.done", "message_stop":
		s.end(strings.Clone(event), "completed")
	case "response.failed", "error":
		s.end(strings.Clone(event), "failed")
	case "response.incomplete", "response.cancelled", "response.canceled":
		s.end(strings.Clone(event), "interrupted")
	}
}

func (s *ResponseShape) document(root ojson.Result, event string) bool {
	var usage ojson.Result
	visible := false
	root.ForEach(func(k, v ojson.Result) bool {
		switch k.Str {
		case "response_id", "responseId", "id":
			if v.Type == ojson.String && len(v.Str) <= maxIDBytes && s.ResponseID != v.Str {
				s.ResponseID = strings.Clone(v.Str)
			}
		case "usage", "usageMetadata":
			usage = v
		case "status":
			switch v.Str {
			case "failed":
				s.end("", "failed")
			case "completed":
				if s.Terminal == "" {
					s.end("", "completed")
				}
			case "cancelled", "canceled", "incomplete":
				s.end("", "interrupted")
			}
		case "error":
			if v.Type != ojson.Null {
				s.errorType = enum(v.Get("type").Str, "rate_limit_error", "invalid_request_error", "authentication_error", "overloaded_error", "permission_error", "api_error", "server_error", "not_found_error")
				s.end("", "failed")
			}
		case "output":
			if v.IsArray() {
				v.ForEach(func(i, item ojson.Result) bool {
					if i.Num >= maxOutputBlocks {
						s.ResponseCaptureState = "partial"
						return false
					}
					visible = s.snapshot(int(i.Num), item) || visible
					return true
				})
			}
		case "content":
			if v.IsArray() {
				visible = s.parts(s.item(0, "message"), v, false) || visible
			}
		case "choices", "candidates":
			if v.IsArray() {
				v.ForEach(func(i, choice ojson.Result) bool {
					if i.Num >= maxOutputBlocks {
						s.ResponseCaptureState = "partial"
						return false
					}
					visible = s.choice(int(i.Num), choice, k.Str == "candidates") || visible
					return true
				})
			}
		}
		return true
	})
	if usage.IsObject() {
		if s.Terminal == "" && root.Get("choices").IsArray() {
			s.end("usage", "completed")
		}
		s.usage(usage, s.Terminal != "" || event == "message" || event == "message_delta" || event == "" && root.Get("output").IsArray())
	}
	return visible && event != "message_start" && event != "response.created"
}

func (s *ResponseShape) snapshot(index int, obj ojson.Result) bool {
	kind := blockKind(obj.Get("type").Str)
	item := s.item(index, kind)
	if item == nil {
		return false
	}
	if !obj.IsObject() {
		s.ResponseCaptureState = "partial"
		return false
	}
	if role := obj.Get("role").Str; role != "" {
		item.Role = enum(role, "assistant", "model", "tool")
	}
	visible := false
	obj.ForEach(func(k, v ojson.Result) bool {
		switch k.Str {
		case "content", "summary":
			if v.IsArray() {
				v.ForEach(func(i, p ojson.Result) bool {
					if i.Num >= maxOutputBlocks {
						s.ResponseCaptureState = "partial"
						return false
					}
					visible = s.responsePart(item, int(i.Num), p, k.Str == "summary") || visible
					return true
				})
			}
		case "arguments", "input", "result":
			if v.Type == ojson.Null {
				return true
			}
			part := "arguments"
			if k.Str == "result" {
				part = "result"
				if kind == "image_generation_call" {
					part = "image"
				}
			}
			visible = s.block(item, 0, part, len(v.String()), false) || visible
		}
		return true
	})
	return visible
}

// Keep the visible-output criterion consistent with the gateway's
// openAIStreamDataStartsVisibleOutput, including snapshots without deltas.
func (s *ResponseShape) responsePart(item *outputItem, index int, part ojson.Result, summary bool) bool {
	kind := blockKind(part.Get("type").Str)
	if summary {
		kind = "reasoning"
	}
	text := part.Get("text").Str
	if text == "" {
		if transcript := part.Get("transcript").Str; transcript != "" {
			kind, text = "transcript", transcript
		}
	}
	if kind == "refusal" {
		s.block(item, index, kind, len(part.Get("refusal").Str), false)
		return text != ""
	}
	return s.block(item, index, kind, len(text), false)
}

func (s *ResponseShape) parts(item *outputItem, list ojson.Result, delta bool) bool {
	visible := false
	list.ForEach(func(k, v ojson.Result) bool {
		if k.Num >= maxOutputBlocks {
			s.ResponseCaptureState = "partial"
			return false
		}
		visible = s.part(item, int(k.Num), v, delta) || visible
		return true
	})
	return visible
}

func (s *ResponseShape) part(item *outputItem, index int, v ojson.Result, delta bool) bool {
	kind := v.Get("type").Str
	switch kind {
	case "text", "text_delta", "output_text", "summary_text":
		if kind == "text_delta" {
			kind = "text"
		}
		return s.block(item, index, blockKind(kind), len(v.Get("text").Str), delta)
	case "thinking", "thinking_delta":
		return s.block(item, index, "thinking", len(v.Get("thinking").Str), delta)
	case "input_json_delta":
		return s.block(item, index, "tool_use", len(v.Get("partial_json").Str), delta)
	case "signature_delta":
		return false
	case "tool_use", "server_tool_use":
		size := len(v.Get("input").Raw)
		if size == 2 && v.Get("input").Raw == "{}" {
			size = 0
		}
		s.block(item, index, blockKind(kind), size, false)
		return true
	case "refusal":
		return s.block(item, index, "refusal", len(v.Get("refusal").Str), delta)
	case "":
		if text := v.Get("text"); text.Type == ojson.String {
			kind = "text"
			if v.Get("thought").Bool() {
				kind = "thinking"
			}
			return s.block(item, index, kind, len(text.Str), delta)
		}
		if v.Get("functionCall").Exists() {
			return s.block(item, index, "function_call", len(v.Raw), delta)
		}
		if v.Get("inlineData").Exists() {
			return s.block(item, index, "inline_data", len(v.Raw), delta)
		}
	}
	return s.block(item, index, blockKind(kind), len(v.Raw), delta)
}

func (s *ResponseShape) choice(index int, choice ojson.Result, gemini bool) bool {
	if i := choice.Get("index"); i.Type == ojson.Number {
		index = int(i.Int())
	}
	if gemini {
		if choice.Get("finishReason").Str != "" {
			s.end("finishReason", "completed")
		}
		if list := choice.Get("content.parts"); list.IsArray() {
			item := s.item(index, "message")
			if item != nil {
				item.Role = "model"
			}
			return s.parts(item, list, true)
		}
		return false
	}
	if choice.Get("finish_reason").Str != "" {
		s.end("finish_reason", "completed")
	}
	msg := choice.Get("delta")
	delta := msg.IsObject()
	if !delta {
		msg = choice.Get("message")
	}
	if !msg.IsObject() {
		return false
	}
	item := s.item(index, "message")
	visible := false
	msg.ForEach(func(k, v ojson.Result) bool {
		switch k.Str {
		case "content", "reasoning_content", "reasoning", "refusal":
			if v.IsArray() {
				visible = s.parts(item, v, delta) || visible
			} else if v.Type == ojson.String {
				typ := "text"
				switch k.Str {
				case "reasoning_content", "reasoning":
					typ = "reasoning"
				case "refusal":
					typ = "refusal"
				}
				visible = s.block(item, 0, typ, len(v.Str), delta) || visible
			}
		case "tool_calls":
			if !v.IsArray() {
				break
			}
			v.ForEach(func(i, call ojson.Result) bool {
				if i.Num >= maxOutputBlocks {
					s.ResponseCaptureState = "partial"
					return false
				}
				pos := int(i.Num)
				if idx := call.Get("index"); idx.Type == ojson.Number {
					pos = int(idx.Int())
				}
				s.block(item, pos, "function_call", len(call.Get("function.arguments").Str), delta)
				visible = true
				return true
			})
		}
		return true
	})
	return visible
}

// Usage values are snapshots. A missing field never overwrites a known
// count, and a reported zero must stay distinguishable from missing.
func (s *ResponseShape) usage(v ojson.Result, terminal bool) {
	observed := false
	read := func(n ojson.Result, dst **int64) {
		if !n.Exists() {
			return
		}
		if n.Type != ojson.Number {
			s.ResponseCaptureState = "partial"
			return
		}
		count, err := strconv.ParseInt(n.Raw, 10, 64)
		if err != nil || count < 0 {
			s.ResponseCaptureState = "partial"
			return
		}
		*dst = &count
		observed = true
	}
	v.ForEach(func(k, v ojson.Result) bool {
		switch k.Str {
		case "input_tokens", "prompt_tokens", "promptTokenCount":
			read(v, &s.InputTokens)
		case "output_tokens", "completion_tokens", "candidatesTokenCount":
			read(v, &s.OutputTokens)
		case "cache_read_input_tokens", "cached_tokens", "cachedContentTokenCount":
			read(v, &s.CachedTokens)
		case "cache_creation_input_tokens":
			read(v, &s.CacheCreationTokens)
		case "input_tokens_details", "prompt_tokens_details":
			read(v.Get("cached_tokens"), &s.CachedTokens)
		}
		return true
	})
	if observed {
		s.UsageSource = "intermediate"
		if terminal {
			s.UsageSource = "terminal"
		}
	}
}

// Finish serializes the bounded summary once. Transport errors and missing
// protocol terminators are decided by the caller, not inferred from HTTP 200.
func (s *ResponseShape) Finish() {
	if s.ResponseShapeData != "" {
		return
	}
	if len(s.output) == 0 && s.errorType == "" {
		if s.ResponseCaptureState == "" {
			s.ResponseCaptureState = "unobserved"
		}
		return
	}
	shape := map[string]any{}
	if len(s.output) > 0 {
		shape["output"] = s.output
	}
	if s.errorType != "" {
		shape["error"] = map[string]string{"type": s.errorType}
	}
	data, err := json.Marshal(shape)
	if err != nil {
		s.ResponseCaptureState = "unobserved"
	} else {
		s.ResponseShapeData = string(data)
		if s.ResponseCaptureState == "" {
			s.ResponseCaptureState = "complete"
		}
	}
	s.output = nil
	s.positions = nil
}
