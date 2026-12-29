package service

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	OpenAIPromptCacheLegacyCompatExtraKey = "openai_prompt_cache_legacy_compat"
	openAIPromptCacheModelsKey            = "openai_prompt_cache_models"
	openAIPromptCacheInstructions         = "Follow the developer instructions in input."
	openAIPromptCacheInputKey             = "openai_prompt_cache_original_input"
)

// 旧版上游会在 instructions 为空时补整段模板。只有显式关闭兼容才发送空字符串。
func openAIPromptCacheLegacyCompat(account *Account) bool {
	return account == nil || account.Extra[OpenAIPromptCacheLegacyCompatExtraKey] != false
}

func openAIPromptCacheInstructionValue(account *Account) string {
	if openAIPromptCacheLegacyCompat(account) {
		return openAIPromptCacheInstructions
	}
	return ""
}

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
func openAIPromptCacheHTTPBody(c *gin.Context, account *Account, model string, body []byte, compact bool, replay promptCacheReplay) ([]byte, bool) {
	if compact || account == nil || !account.IsOpenAIApiKey() {
		return body, false
	}
	out, rule := applyOpenAIPromptCacheWithReplay(account, model, body, replay)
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
	case "additional_tools", responsesConfigurationUpdate, "compaction", "compaction_summary":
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

type promptCacheReplay uint8

const (
	promptCacheStandalone promptCacheReplay = iota
	promptCacheConfirmed                    // HTTP bridge 已在同一模型的完整父链上补过模板。
	promptCacheNoFill                       // 重建了历史，但不能证明父链使用过这个模板。
)

// 完整请求只为文本对话或带成对工具调用的文本历史补模板。
// 已确认的桥接历史可包含其他输出，但不能跨越压缩边界或缺失的工具调用。
func promptCacheCanFill(body []byte, items []gjson.Result, replay promptCacheReplay) bool {
	if replay == promptCacheNoFill {
		return false
	}
	if len(items) == 0 || items[0].Get("role").Str != "user" || promptCacheMessageText(items[0]) == "" {
		return false
	}
	hasTool := false
	for _, item := range items[1:] {
		typ := item.Get("type").Str
		switch {
		case typ == "compaction" || typ == "compaction_summary":
			return false
		case isCodexToolCallContextItemType(typ), isCodexToolCallOutputItemType(typ), typ == "reasoning":
			hasTool = true
		case replay == promptCacheConfirmed, typ == responsesConfigurationUpdate, typ == "additional_tools":
			continue
		default:
			role := item.Get("role").Str
			if (role != "user" && role != "assistant") || promptCacheMessageText(item) == "" {
				return false
			}
		}
	}
	if hasTool {
		coverage := AnalyzeToolCallOutputContextCoverageBytes(body)
		if replay == promptCacheConfirmed && !coverage.HasFunctionCallOutput {
			return true
		}
		return coverage.HasFunctionCallOutput && coverage.ContextCoversAllCallIDs
	}
	return true
}

func promptCacheDeveloper(text string) map[string]any {
	return map[string]any{"type": "message", "role": "developer", "content": []any{map[string]any{"type": "input_text", "text": text}}}
}

// 在单个消息上改 role，避免每条 system 都复制整份历史。保留其他字段的原始 JSON。
func convertPromptCacheSystems(items []gjson.Result) (bool, error) {
	changed := false
	for i, item := range items {
		if item.Get("role").Str != "system" {
			continue
		}
		if typ := item.Get("type"); typ.Exists() && typ.Str != "message" {
			continue
		}
		raw, err := sjson.Set(item.Raw, "role", "developer")
		if err != nil {
			return false, err
		}
		items[i] = gjson.Parse(raw)
		changed = true
	}
	return changed, nil
}

func promptCacheUser(text string) gjson.Result {
	raw, _ := json.Marshal(map[string]string{"role": "user", "content": text})
	return gjson.ParseBytes(raw)
}

// 只拼接改动后的项，不重新解码工具参数中的大整数。
func promptCacheInput(items []gjson.Result, pos int, prefix string) []byte {
	if prefix != "" {
		developer, _ := json.Marshal(promptCacheDeveloper(prefix))
		items = slices.Insert(items, pos, gjson.ParseBytes(developer))
	}
	size := 2
	for _, item := range items {
		size += len(item.Raw) + 1
	}
	out := make([]byte, 0, size)
	out = append(out, '[')
	for i, item := range items {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, item.Raw...)
	}
	return append(out, ']')
}

// applyOpenAIPromptCache 只生成当前账号、当前轮次的出站副本。重试、续链及换号均使用未改写的原文。
func applyOpenAIPromptCache(account *Account, model string, body []byte) ([]byte, string) {
	return applyOpenAIPromptCacheWithReplay(account, model, body, promptCacheStandalone)
}

func applyOpenAIPromptCacheWithReplay(account *Account, model string, body []byte, replay promptCacheReplay) ([]byte, string) {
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
	continuation := values[2].Type != gjson.Null || values[3].Type != gjson.Null
	var items []gjson.Result
	if input.IsArray() {
		items = input.Array()
	} else {
		items = []gjson.Result{promptCacheUser(input.Str)}
	}
	pos := 0
	compacted := false
	for pos < len(items) && promptCachePrefixItem(items[pos].Get("type").Str) {
		typ := items[pos].Get("type").Str
		compacted = compacted || typ == "compaction" || typ == "compaction_summary"
		pos++
	}
	converted := false
	var err error
	if template != "" && !continuation {
		converted, err = convertPromptCacheSystems(items)
		if err != nil {
			return body, ""
		}
	}
	var first gjson.Result
	if pos < len(items) {
		first = items[pos]
	}
	leadingDeveloper := first.Get("role").Str == "developer" && promptCacheMessageText(first) != ""
	instructions := openAIPromptCacheInstructionValue(account)
	var prefix, rule string
	switch {
	case explicit != "" && explicit != template:
		if !converted {
			return body, ""
		}
		instructions, rule = top.Str, "convert_system"
	case explicit == "" && leadingDeveloper:
		rule = "reuse_developer"
		if converted {
			rule = "convert_system"
		}
	case continuation || template == "":
		return body, ""
	case explicit != "":
		rule = "move_template"
		prefix = top.Str
		for _, item := range items[pos:] {
			if item.Get("role").Str != "developer" {
				break
			}
			if promptCacheMessageText(item) == template {
				prefix = ""
				if converted {
					rule = "convert_system"
				}
				break
			}
		}
	case !compacted && promptCacheCanFill(body, items[pos:], replay):
		prefix, rule = template, "fill_template"
	case converted:
		rule = "convert_system"
	default:
		return body, ""
	}
	out := body
	if prefix != "" || converted {
		out, err = sjson.SetRawBytes(body, "input", promptCacheInput(items, pos, prefix))
	}
	if err == nil {
		out, err = sjson.SetBytes(out, "instructions", instructions)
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
