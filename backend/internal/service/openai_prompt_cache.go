package service

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	openAIPromptCacheModelsKey    = "openai_prompt_cache_models"
	openAIPromptCacheInstructions = "Follow the developer instructions in input."
	openAIPromptCacheInputKey     = "openai_prompt_cache_original_input"
)

func openAIPromptCacheModelID(model string) string {
	if id := openai.GPT63ModelID(model); id != "" {
		return id
	}
	if id := openai.GPT62ModelID(model); id != "" {
		return id
	}
	return strings.TrimSpace(model)
}

// CodexBaseInstructionsForModel 对未知模型会回退。不能用回退内容判断是否可迁移。
// 内置描述固定，避免每轮重新解码整份模型 JSON。
var openAIPromptCacheTemplates = func() map[string]string {
	templates := make(map[string]string)
	for _, id := range []string{"gpt-6.2-astra", "gpt-6.2-sol", "gpt-6.3-astra"} {
		templates[id] = strings.TrimSpace(openai.CodexBaseInstructionsForModel(id))
	}
	return templates
}()

func openAIPromptCacheTemplate(model string) string {
	return openAIPromptCacheTemplates[openAIPromptCacheModelID(model)]
}

func openAIPromptCacheEnabled(account *Account, model string) bool {
	if account == nil || !account.IsOpenAIApiKey() || account.Extra[openAIPromptCacheModelsKey] == nil {
		return false
	}
	id := openAIPromptCacheModelID(model)
	if id == "" {
		return false
	}
	for _, item := range openAIPromptCacheModels(account) {
		if openAIPromptCacheModelID(item) == id {
			return true
		}
	}
	return false
}

func openAIPromptCacheModels(account *Account) []string {
	if account == nil {
		return nil
	}
	switch list := account.Extra[openAIPromptCacheModelsKey].(type) {
	case []string:
		return list
	case []any:
		models := make([]string, 0, len(list))
		for _, item := range list {
			if name, ok := item.(string); ok {
				models = append(models, name)
			}
		}
		return models
	}
	return nil
}

// 不把出站副本写回请求视图，重试时继续使用原始 input。
func openAIPromptCacheHTTPBody(c *gin.Context, account *Account, model string, body []byte, compact bool) ([]byte, bool) {
	if compact || account == nil || !account.IsOpenAIApiKey() {
		return body, false
	}
	out, rule := applyOpenAIPromptCache(account, model, body)
	if c != nil {
		if rule != "" {
			c.Set(openAIPromptCacheInputKey, body)
		} else if _, ok := c.Get(openAIPromptCacheInputKey); ok {
			c.Set(openAIPromptCacheInputKey, nil)
		}
	}
	return out, rule != ""
}

func promptCachePrefixItem(typ string) bool {
	switch typ {
	case "additional_tools", "compaction", "compaction_summary":
		return true
	}
	return false
}

// 只有纯文本消息可用于确认模板。不得把混合输入中的一个文本块当成整条指令。
func promptCacheMessageText(item gjson.Result) string {
	if typ := item.Get("type"); typ.Exists() && typ.Str != "message" {
		return ""
	}
	content := item.Get("content")
	if content.Type == gjson.String {
		return strings.TrimSpace(content.Str)
	}
	if !content.IsArray() {
		return ""
	}
	var text strings.Builder
	role := item.Get("role").Str
	for _, part := range content.Array() {
		kind, value := part.Get("type").Str, part.Get("text")
		textPart := kind == "input_text" || kind == "text" || (kind == "output_text" && role == "assistant")
		if value.Type != gjson.String || !textPart {
			return ""
		}
		_, _ = text.WriteString(value.Str)
	}
	return strings.TrimSpace(text.String())
}

func promptCachePlainDialogue(input gjson.Result, items []gjson.Result) bool {
	if input.Type == gjson.String {
		return strings.TrimSpace(input.Str) != ""
	}
	user := false
	for _, item := range items {
		role := item.Get("role").Str
		if (role != "user" && role != "assistant") || promptCacheMessageText(item) == "" {
			return false
		}
		user = user || role == "user"
	}
	return user
}

func promptCacheDeveloper(text string) map[string]any {
	return map[string]any{"type": "message", "role": "developer", "content": []any{map[string]any{"type": "input_text", "text": text}}}
}

// OAuth 直接对接 Codex，无需防止下一跳网关补写的短句。保留必需的字符串字段。
func applyCodexPromptCacheDefault(req map[string]any, model string) bool {
	if value := req["instructions"]; value != nil {
		if text, ok := value.(string); !ok || strings.TrimSpace(text) != "" {
			return false
		}
	}
	if items, ok := req["input"].([]any); ok {
		for _, item := range items {
			if message, ok := item.(map[string]any); ok && message["type"] == "compaction_trigger" {
				req["instructions"] = defaultCodexSynthInstructions(model)
				return true
			}
		}
	}
	changed := req["instructions"] != ""
	req["instructions"] = ""
	if req["previous_response_id"] != nil || req["conversation"] != nil {
		return changed
	}
	var input []any
	switch value := req["input"].(type) {
	case []any:
		input = value
	case string:
		if strings.TrimSpace(value) == "" {
			return changed
		}
		input = []any{map[string]any{"type": "message", "role": "user", "content": value}}
	default:
		return changed
	}
	template := openAIPromptCacheTemplate(model)
	pos := 0
	for ; pos < len(input); pos++ {
		item, _ := input[pos].(map[string]any)
		typ, _ := item["type"].(string)
		if promptCachePrefixItem(typ) {
			continue
		}
		text, ok := extractLosslessTextFromContent(item["content"])
		if ok && strings.TrimSpace(text) == template && (typ == "" || typ == "message") {
			switch item["role"] {
			case "developer":
				return changed
			case "system":
				item["role"] = "developer"
				return true
			}
		}
		break
	}
	if pos == len(input) {
		return changed
	}
	req["input"] = slices.Insert(input, pos, any(promptCacheDeveloper(template)))
	return true
}

// 仅拼入新消息。已有消息保留原始 JSON，包括工具参数中的大整数。
func prependPromptCacheDeveloper(input gjson.Result, items []gjson.Result, pos int, text string) []byte {
	if input.Type == gjson.String {
		raw, _ := json.Marshal([]any{promptCacheDeveloper(text), map[string]string{"role": "user", "content": input.Str}})
		return raw
	}
	developer, _ := json.Marshal(promptCacheDeveloper(text))
	out := make([]byte, 0, len(input.Raw)+len(developer)+2)
	out = append(out, '[')
	for i, item := range items {
		if i == pos {
			out = append(out, developer...)
			out = append(out, ',')
		}
		out = append(out, item.Raw...)
		out = append(out, ',')
	}
	if pos == len(items) {
		out = append(out, developer...)
	} else {
		out = out[:len(out)-1]
	}
	return append(out, ']')
}

// applyOpenAIPromptCache 只生成当前账号、当前轮次的出站副本。重试、续链及换号均使用未改写的原文。
func applyOpenAIPromptCache(account *Account, model string, body []byte) ([]byte, string) {
	if !openAIPromptCacheEnabled(account, model) || HasCompactionTriggerInInput(body) {
		return body, ""
	}
	values := gjson.GetManyBytes(body, "instructions", "input", "previous_response_id", "conversation")
	top, input := values[0], values[1]
	if (top.Type != gjson.Null && top.Type != gjson.String) || (!input.IsArray() && input.Type != gjson.String) {
		return body, ""
	}
	template := openAIPromptCacheTemplate(model)
	explicit := strings.TrimSpace(top.Str)
	if explicit != "" && explicit != template {
		return body, ""
	}
	var items []gjson.Result
	if input.IsArray() {
		items = input.Array()
	}
	pos := 0
	for pos < len(items) && promptCachePrefixItem(items[pos].Get("type").Str) {
		pos++
	}
	var first gjson.Result
	if pos < len(items) {
		first = items[pos]
	}
	leadingRole := first.Get("role").Str
	leadingText := promptCacheMessageText(first)
	continuation := values[2].Type != gjson.Null || values[3].Type != gjson.Null
	out := body
	var err error
	var rule string
	switch {
	case explicit == "" && leadingRole == "developer" && leadingText != "":
		rule = "reuse_developer"
	case continuation || template == "":
		return body, ""
	case leadingRole == "system" && leadingText == template:
		out, err = sjson.SetBytes(body, "input."+strconv.Itoa(pos)+".role", "developer")
		rule = "convert_system"
	case explicit != "":
		if leadingRole != "developer" || leadingText != template {
			out, err = sjson.SetRawBytes(body, "input", prependPromptCacheDeveloper(input, items, pos, top.Str))
		}
		rule = "move_template"
	case promptCachePlainDialogue(input, items):
		out, err = sjson.SetRawBytes(body, "input", prependPromptCacheDeveloper(input, items, 0, template))
		rule = "fill_template"
	default:
		return body, ""
	}
	if err == nil {
		out, err = sjson.SetBytes(out, "instructions", openAIPromptCacheInstructions)
	}
	if err != nil {
		return body, ""
	}
	return out, rule
}

func restoreOpenAIPromptCacheEvent(event, original []byte) []byte {
	if len(original) == 0 || (!bytes.Contains(event, openAIResponsesInstructionsFieldMarker) && !bytes.Contains(event, []byte(`"input"`))) {
		return event
	}
	if gjson.GetBytes(event, "response.instructions").Exists() {
		value := gjson.GetBytes(original, "instructions").Raw
		if value == "" {
			value = "null"
		}
		event = restoreOpenAIResponsesInstructionsAtPath(event, "response.instructions", compactOpenAIResponsesInstructionsRaw(value))
	}
	return restorePromptCacheInput(event, "response.input", original)
}

func restorePromptCacheInput(data []byte, path string, original []byte) []byte {
	if len(original) == 0 || !bytes.Contains(data, []byte(`"input"`)) || gjson.GetBytes(data, path).Type == gjson.Null {
		return data
	}
	if input := gjson.GetBytes(original, "input"); input.Exists() {
		if out, err := sjson.SetRawBytes(data, path, []byte(compactOpenAIResponsesInstructionsRaw(input.Raw))); err == nil {
			return out
		}
	}
	return data
}

func restoreHTTPPromptCacheInput(c *gin.Context, data []byte, path string) []byte {
	if c == nil || !bytes.Contains(data, []byte(`"input"`)) {
		return data
	}
	return restorePromptCacheInput(data, path, originalPromptCacheBody(c))
}

func originalPromptCacheBody(c *gin.Context) []byte {
	if c == nil {
		return nil
	}
	value, _ := c.Get(openAIPromptCacheInputKey)
	original, _ := value.([]byte)
	return original
}
