package requestshape

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unsafe"

	"github.com/MoeForge/moego/ojson"
)

// Callers reading a copy of a request should read one extra byte so oversized
// bodies are distinguishable from complete ones. Never consume the live reader.
const MaxRequestBytes = 1 << 20

const (
	maxShapeNodes = 4096
	maxShapeDepth = 5
	maxIDBytes    = 4096
	prefixBytes   = 16 << 10
)

// borrowedJSON is valid only for this synchronous observation. Like the
// gateway's parseRawJSONView, it avoids copying whole multimodal payloads.
// All strings retained in the result must be constants or cloned.
func borrowedJSON(b []byte) ojson.Result {
	return ojson.Parse(unsafe.String(unsafe.SliceData(b), len(b)))
}

type RequestShape struct {
	ShapeData          string  `json:"shape_data,omitempty"`
	CaptureState       string  `json:"capture_state"`
	Model              string  `json:"model,omitempty"`
	Stream             *bool   `json:"stream,omitempty"`
	PromptCacheKey     *string `json:"prompt_cache_key,omitempty"`
	PreviousResponseID string  `json:"previous_response_id,omitempty"`
	SessionID          string  `json:"session_id,omitempty"`
	SessionIDSource    string  `json:"session_id_source,omitempty"`
	ServiceTier        string  `json:"service_tier,omitempty"`
	ReasoningEffort    string  `json:"reasoning_effort,omitempty"`

	fields              map[string]any
	structures          map[string][]byte
	nodes               int
	captureInstructions bool
	truncations         int
}

// requestValue visits the same whitelist on raw JSON and decoded WS maps.
// Raw sizes aren't reconstructed for decoded fields.
type requestValue struct {
	raw     ojson.Result
	decoded any
}

func (v requestValue) text() string {
	if s, ok := v.decoded.(string); ok {
		return s
	}
	return v.raw.Str
}

func (v requestValue) members(f func(string, requestValue) bool) {
	if obj, ok := v.decoded.(map[string]any); ok {
		for key, value := range obj {
			if !f(key, requestValue{decoded: value}) {
				break
			}
		}
	} else if v.raw.IsObject() {
		v.raw.ForEach(func(k, child ojson.Result) bool {
			return f(k.Str, requestValue{raw: child})
		})
	}
}

func (v requestValue) get(field string) requestValue {
	if obj, ok := v.decoded.(map[string]any); ok {
		return requestValue{decoded: obj[field]}
	}
	if !v.raw.IsObject() {
		return requestValue{}
	}
	return requestValue{raw: v.raw.Get(field)}
}

func ExtractRequest(body []byte) RequestShape {
	return RequestShape{}.extractRequest(body)
}

func (s RequestShape) extractRequest(body []byte) RequestShape {
	if len(body) <= MaxRequestBytes && !ojson.ValidBytes(body) {
		return RequestShape{CaptureState: "unobserved"}
	}
	return s.extractKnownRequest(body)
}

// ExtractKnownRequest is for callers that have already validated the body.
func ExtractKnownRequest(body []byte) RequestShape {
	return RequestShape{}.extractKnownRequest(body)
}

func (s RequestShape) extractKnownRequest(body []byte) RequestShape {
	if len(body) > MaxRequestBytes {
		// Only complete fields before the first cut value can be observed.
		body = body[:prefixBytes]
		s.CaptureState = "partial"
		// Never infer a complete instruction from a truncated message.
		s.captureInstructions = false
	}
	root := borrowedJSON(body)
	if !root.IsObject() {
		return RequestShape{CaptureState: "unobserved"}
	}
	s.observeObject(requestValue{raw: root})
	s.Finish()
	return s
}

func ExtractRequestMap(payload map[string]any) RequestShape {
	return RequestShape{}.extractRequestMap(payload)
}

func (s RequestShape) extractRequestMap(payload map[string]any) RequestShape {
	if payload == nil {
		return RequestShape{CaptureState: "unobserved"}
	}
	s.CaptureState = "partial"
	s.observeObject(requestValue{decoded: payload})
	s.Finish()
	return s
}

// ObserveRawField reuses a top-level value boundary seen in the gateway's
// scanner. Values containing identifiers need independent validation because
// an aborted scan can expose an incomplete string. The same applies to
// instruction-bearing fields when text collection is enabled.
func (s *RequestShape) ObserveRawField(key string, raw []byte) {
	if len(raw) > MaxRequestBytes {
		s.CaptureState = "partial"
		return
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		s.CaptureState = "partial"
		return
	}
	if s.captureInstructions && instructionField(key) && (raw[0] != '"' || key == "instructions" || key == "system") {
		if !ojson.ValidBytes(raw) {
			s.CaptureState = "partial"
			return
		}
		s.field(key, requestValue{raw: borrowedJSON(raw)})
		return
	}
	switch key {
	case "model", "session_id", "conversation_id", "previous_response_id", "prompt_cache_key", "response", "request":
		if !ojson.ValidBytes(raw) {
			s.CaptureState = "partial"
			return
		}
	}
	// A top-level text field (instructions, prompt or input) needs only
	// the existing byte boundary. Avoid decoding long escaped strings.
	if raw[0] == '"' {
		switch key {
		case "model", "session_id", "conversation_id", "previous_response_id", "prompt_cache_key", "service_tier", "reasoning_effort", "tool_choice", "prompt_cache_retention":
			// These protocol scalars require their decoded value.
		default:
			s.field(key, requestValue{raw: ojson.Result{Raw: unsafe.String(unsafe.SliceData(raw), len(raw)), Type: ojson.String}})
			return
		}
	}
	s.field(key, requestValue{raw: borrowedJSON(raw)})
}

func (s *RequestShape) observeObject(v requestValue) {
	v.members(func(k string, v requestValue) bool {
		s.field(k, v)
		return true
	})
}

func (s *RequestShape) field(key string, v requestValue) {
	// HTTP to WS prompt caching inserts the rewritten input as raw JSON.
	// Use the same bounded scan as ingress without re-encoding the frame.
	if raw, ok := v.decoded.(json.RawMessage); ok && key == "input" {
		s.ObserveRawField(key, raw)
		return
	}
	if s.fields == nil {
		s.fields = make(map[string]any)
	}
	switch key {
	case "response", "request":
		// Responses WS and Gemini envelopes. Do not recursively interpret
		// arbitrary nested objects as requests.
		v.members(func(k string, child requestValue) bool {
			if k != "response" && k != "request" {
				s.field(k, child)
			}
			return true
		})
	case "model":
		s.Model = safeModel(v.text())
	case "stream":
		if b, ok := v.decoded.(bool); ok {
			s.Stream = &b
		} else if v.raw.IsBool() {
			b := v.raw.Bool()
			s.Stream = &b
		}
	case "prompt_cache_key", "previous_response_id", "session_id", "conversation_id":
		if key == "prompt_cache_key" {
			s.fields["prompt_cache_key_present"] = true
		}
		if key == "previous_response_id" {
			s.fields["previous_response_id_present"] = true
		}
		_, isString := v.decoded.(string)
		if (!isString && v.raw.Type != ojson.String) || len(v.text()) > maxIDBytes {
			s.CaptureState = "partial"
			return
		}
		value := strings.Clone(v.text())
		switch key {
		case "prompt_cache_key":
			s.PromptCacheKey = &value
		case "previous_response_id":
			s.PreviousResponseID = value
		default:
			if s.SessionIDSource == "" || key == "session_id" {
				s.SessionID = value
				s.SessionIDSource = strings.Clone(key)
			}
		}
	case "service_tier":
		s.ServiceTier = enum(v.text(), "auto", "default", "standard", "priority", "flex", "scale", "premium", "standard_only")
	case "reasoning", "output_config", "reasoning_effort":
		if key != "reasoning_effort" {
			v = v.get("effort")
		}
		if v.text() != "" && (s.ReasoningEffort == "" || key == "reasoning") {
			s.ReasoningEffort = enum(v.text(), "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "auto", "adaptive")
		}
	case "instructions", "system", "systemInstruction", "system_instruction", "input", "messages", "contents", "tools", "prompt":
		// Reserve a small fraction of large lists. A base64 image can be
		// much larger than the entire structure that represents it.
		if s.structures == nil {
			s.structures = make(map[string][]byte)
		}
		var buf []byte
		if v.raw.IsArray() && s.nodes < maxShapeNodes {
			buf = make([]byte, 0, min(64<<10, len(v.raw.Raw)/10))
		}
		section := ""
		if s.captureInstructions && (key == "input" || key == "messages" || key == "contents") {
			section = key
		}
		before := s.truncations
		s.structures[strings.Clone(key)] = s.outline(buf, v, 1, section)
		if s.captureInstructions && before == s.truncations {
			switch key {
			case "instructions", "system":
				s.addInstruction(key, -1, v, false)
			case "systemInstruction", "system_instruction":
				// Antigravity wraps system instructions in a user-labelled
				// Content. The dedicated field determines the role here.
				s.addInstruction(key, -1, v.get("parts"), true)
			}
		}
	case "max_tokens", "max_output_tokens", "max_completion_tokens":
		n := v.raw.Num
		switch x := v.decoded.(type) {
		case float64:
			n = x
		case int:
			n = float64(x)
		default:
			if v.raw.Type != ojson.Number {
				return
			}
		}
		if n >= 0 && n <= 1<<31 && n == float64(int64(n)) {
			s.fields[strings.Clone(key)] = int64(n)
		}
	case "parallel_tool_calls", "store":
		if v.raw.IsBool() {
			s.fields[strings.Clone(key)] = v.raw.Bool()
		} else if b, ok := v.decoded.(bool); ok {
			s.fields[strings.Clone(key)] = b
		}
	case "tool_choice":
		if v.text() == "" {
			v = v.get("type")
		}
		s.fields["tool_choice"] = enum(v.text(), "auto", "none", "required", "function", "tool", "any", "allowed_tools")
	case "prompt_cache_retention":
		s.fields["prompt_cache_retention"] = enum(v.text(), "in_memory", "24h")
	case "response_format", "text":
		if key == "text" {
			v = v.get("format")
		}
		if typ := v.get("type").text(); typ != "" {
			s.fields["output_format"] = enum(typ, "text", "json_schema", "json_object")
		}
	case "cache_control":
		s.fields["cache_control"] = enum(v.get("type").text(), "ephemeral")
	}
}

func (s *RequestShape) Finish() {
	if s.fields == nil {
		if s.CaptureState == "" {
			s.CaptureState = "unobserved"
		}
		return
	}
	if s.CaptureState == "" {
		s.CaptureState = "complete"
	}
	if s.CaptureState == "complete" {
		s.fields["prompt_cache_key_present"] = s.PromptCacheKey != nil
		if _, ok := s.fields["previous_response_id_present"]; !ok {
			s.fields["previous_response_id_present"] = false
		}
	}
	if data := s.structures["instruction_data"]; len(data) != 0 {
		s.structures["instruction_data"] = append(data, ']')
	}
	data, err := json.Marshal(s.fields)
	if err != nil {
		s.CaptureState = "unobserved"
	} else if len(s.structures) == 0 {
		s.ShapeData = string(data)
	} else {
		// Every section was encoded by the allowlisted writer above. Avoid
		// a second validation and copy of potentially thousands of nodes.
		var b strings.Builder
		size := len(data)
		keys := make([]string, 0, len(s.structures))
		for key, section := range s.structures {
			size += len(key) + len(section) + 4
			keys = append(keys, key)
		}
		slices.Sort(keys)
		b.Grow(size)
		_, _ = b.Write(data[:len(data)-1])
		for _, k := range keys {
			if b.Len() > 1 {
				_ = b.WriteByte(',')
			}
			_ = b.WriteByte('"')
			_, _ = b.WriteString(k)
			_, _ = b.WriteString(`":`)
			_, _ = b.Write(s.structures[k])
		}
		_ = b.WriteByte('}')
		s.ShapeData = b.String()
	}
	s.fields = nil
	s.structures = nil
}

// enum returns a constant, never a substring of the original body.
func enum(value string, choices ...string) string {
	for _, allowed := range choices {
		if value == allowed {
			return allowed
		}
	}
	return "other"
}

func safeModel(name string) string {
	if len(name) > 160 || strings.Contains(name, "://") {
		return "other"
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune(".-_/+:@", r) {
			continue
		}
		return "other"
	}
	return strings.Clone(name)
}

func blockKind(kind string) string {
	return enum(kind, "message", "input_text", "output_text", "text", "input_image", "image_url", "image", "input_audio", "audio", "input_file", "file", "document", "video", "video_url",
		"reasoning", "thinking", "redacted_thinking", "refusal", "summary_text", "compaction", "item_reference", "function", "function_call", "function_call_output",
		"tool_use", "tool_result", "server_tool_use", "custom", "custom_tool_call", "custom_tool_call_output", "web_search", "web_search_preview", "web_search_call", "file_search", "file_search_call",
		"code_interpreter", "code_interpreter_call", "computer", "computer_call", "computer_call_output", "image_generation", "image_generation_call", "mcp", "mcp_call", "mcp_list_tools", "mcp_approval_request", "mcp_approval_response")
}

// For free-form values (including tool schemas and arguments), retain only
// their JSON kind and the boundary we already have. Never descend into them.
func valueKind(v requestValue) string {
	switch v.decoded.(type) {
	case string:
		return "string"
	case []any, []map[string]any:
		return "array"
	case map[string]any:
		return "object"
	case bool:
		return "boolean"
	case nil:
		switch {
		case v.raw.IsArray():
			return "array"
		case v.raw.IsObject():
			return "object"
		case v.raw.IsBool():
			return "boolean"
		case v.raw.Type == ojson.String:
			return "string"
		case v.raw.Type == ojson.Number:
			return "number"
		default:
			return "null"
		}
	default:
		return "number"
	}
}

// Assemble structural tokens as we visit each item, avoiding a second tree
// with per-item allocations in long conversations.
func appendSize(dst []byte, v requestValue) []byte {
	kind, n := valueKind(v), len(v.raw.Raw)
	dst = append(dst, `{"type":"`...)
	dst = append(dst, kind...)
	dst = append(dst, '"')
	if n > 0 {
		dst = append(dst, `,"bytes":`...)
		dst = strconv.AppendInt(dst, int64(n), 10)
	}
	return append(dst, '}')
}

func (s *RequestShape) outline(dst []byte, v requestValue, depth int, section string) []byte {
	if depth > maxShapeDepth || s.nodes >= maxShapeNodes {
		s.CaptureState = "partial"
		s.truncations++
		return appendSize(dst, v)
	}
	if valueKind(v) != "array" {
		return s.node(dst, v, depth, "", 0)
	}
	dst = append(dst, '[')
	index := 0
	add := func(item requestValue) bool {
		if s.nodes >= maxShapeNodes {
			s.CaptureState = "partial"
			s.truncations++
			return false
		}
		if dst[len(dst)-1] != '[' {
			dst = append(dst, ',')
		}
		dst = s.node(dst, item, depth, section, index)
		index++
		return true
	}
	v.elements(add)
	return append(dst, ']')
}

func (v requestValue) elements(add func(requestValue) bool) {
	switch list := v.decoded.(type) {
	case []any:
		for _, entry := range list {
			if !add(requestValue{decoded: entry}) {
				break
			}
		}
	case []map[string]any:
		for _, entry := range list {
			if !add(requestValue{decoded: entry}) {
				break
			}
		}
	default:
		v.raw.ForEach(func(_, child ojson.Result) bool { return add(requestValue{raw: child}) })
	}
}

func (s *RequestShape) node(dst []byte, v requestValue, depth int, section string, index int) []byte {
	s.nodes++
	kind := valueKind(v)
	if kind != "object" {
		return appendSize(dst, v)
	}
	before := s.truncations
	dst = append(dst, '{')
	if len(v.raw.Raw) > 0 {
		dst = append(dst, `"bytes":`...)
		dst = strconv.AppendInt(dst, int64(len(v.raw.Raw)), 10)
	}
	role := ""
	field := func(key string) {
		if dst[len(dst)-1] != '{' {
			dst = append(dst, ',')
		}
		dst = append(dst, '"')
		dst = append(dst, key...)
		dst = append(dst, `":`...)
	}
	members := 0
	v.members(func(k string, a requestValue) bool {
		members++
		if members > 64 {
			s.CaptureState = "partial"
			s.truncations++
			return false
		}
		switch k {
		case "role":
			role = enum(a.text(), "user", "assistant", "developer", "system", "model", "tool", "function")
		case "type":
			kind = blockKind(a.text())
		case "parts", "content", "tool_calls":
			field(k)
			dst = s.outline(dst, a, depth+1, "")
		case "functionDeclarations", "function_declarations":
			kind = "function"
			field("functionDeclarations")
			dst = s.outline(dst, a, depth+1, "")
		case "function":
			for _, name := range []string{"arguments", "parameters"} {
				if x := a.get(name); x.decoded != nil || x.raw.Exists() {
					field(name)
					dst = appendSize(dst, x)
				}
			}
		case "arguments", "input":
			field("arguments")
			dst = appendSize(dst, a)
		case "output":
			field("output")
			dst = appendSize(dst, a)
		case "parameters", "input_schema":
			field("parameters")
			dst = appendSize(dst, a)
		case "cache_control":
			field("cache_control")
			dst = ojson.AppendJSONString(dst, enum(a.get("type").text(), "ephemeral"))
		case "text":
			if kind == "object" {
				kind = "text"
			}
		case "inlineData", "inline_data":
			kind = "inline_data"
		case "fileData", "file_data":
			kind = "file_data"
		case "functionCall", "function_call":
			kind = "function_call"
		case "functionResponse", "function_response":
			kind = "function_response"
		}
		return true
	})
	if kind == "object" && role != "" {
		kind = "message"
	}
	field("type")
	dst = ojson.AppendJSONString(dst, kind)
	if role != "" {
		field("role")
		dst = ojson.AppendJSONString(dst, role)
	}
	// A nested role in a tool result, schema or user message never
	// authorizes text. Only direct message items receive a section name.
	if section != "" && before == s.truncations && kind == "message" && (role == "system" || role == "developer") {
		if section == "contents" {
			s.addInstruction(section, index, v.get("parts"), true)
		} else {
			s.addInstruction(section, index, v.get("content"), false)
		}
	}
	return append(dst, '}')
}
