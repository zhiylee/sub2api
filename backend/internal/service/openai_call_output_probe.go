package service

import (
	"bytes"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/codexcontext"
	"github.com/tidwall/gjson"
)

// NormalizeCodexUntrustedContext shares the agent context rewrite between HTTP
// Responses and WebSocket turns bridged to HTTP.
func NormalizeCodexUntrustedContext(body []byte) ([]byte, bool) {
	if !mayContainCodexAgentContext(body) {
		return body, false
	}
	return codexcontext.NormalizeUntrustedContext(body)
}

// mayContainCodexAgentContext is the cheap gate for agent context outputs.
// Names are not enumerated: Codex keeps adding context tools, and any agent
// namespace output without a call_id is injected context, not a tool result.
// The type and namespace are JSON strings, which appear literally unless a
// \u escape spells their letters; without either the body cannot match.
func mayContainCodexAgentContext(body []byte) bool {
	if !JSONMayEscapePlainASCII(body) &&
		(!bytes.Contains(body, []byte("function_call_output")) || !bytes.Contains(body, []byte("agent"))) {
		return false
	}
	return ResponsesInputHasAgentFunctionCallOutput(body)
}

// ResponsesInputHasAgentFunctionCallOutput reports whether the top-level input
// array holds a function_call_output item in the "agent" namespace without a
// call_id. Codex injects external agent context this way, including context
// tools this gateway does not know by name. Keys and string values are compared
// after JSON unescaping, through a zero-copy view of body. When a member is
// duplicated, the first occurrence is read; callers that decode the body treat
// duplicate members separately.
func ResponsesInputHasAgentFunctionCallOutput(body []byte) bool {
	input := parseRawJSONView(body).Get("input")
	if !input.IsArray() {
		return false
	}
	found := false
	input.ForEach(func(_, item gjson.Result) bool {
		if !item.IsObject() || item.Get("type").String() != "function_call_output" || item.Get("namespace").String() != "agent" {
			return true
		}
		if strings.TrimSpace(item.Get("call_id").String()) != "" {
			return true
		}
		found = true
		return false
	})
	return found
}

// ResponsesInputHasFunctionCallOutputNamed reports whether the top-level input
// array holds an object item whose type is "function_call_output" and whose
// name starts with one of namePrefixes. Keys and string values are compared
// after JSON unescaping, through a zero-copy view of body. When a member is
// duplicated, the first occurrence is read; callers that decode the body
// treat duplicate members separately.
func ResponsesInputHasFunctionCallOutputNamed(body []byte, namePrefixes ...string) bool {
	input := parseRawJSONView(body).Get("input")
	if !input.IsArray() {
		return false
	}
	found := false
	input.ForEach(func(_, item gjson.Result) bool {
		if !item.IsObject() || item.Get("type").String() != "function_call_output" {
			return true
		}
		name := item.Get("name").String()
		for _, prefix := range namePrefixes {
			if strings.HasPrefix(name, prefix) {
				found = true
				return false
			}
		}
		return true
	})
	return found
}
