package service

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync/atomic"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// WS 透传的读写分别在两个 goroutine 中执行。每个连接只保留当前轮的回显原文，
// 完成后只保留能证明下一轮已有前置 developer 的响应 ID、账号和模型。
type openAIWSPromptCache struct {
	turn atomic.Pointer[openAIWSPromptCacheTurn]
}

type openAIWSPromptCacheTurn struct {
	original    []byte
	accountID   int64
	model       string
	rule        string
	confirmedID string
	inFlight    bool
}

func (cache *openAIWSPromptCache) rule() string {
	if turn := cache.turn.Load(); turn != nil {
		return turn.rule
	}
	return ""
}

func (cache *openAIWSPromptCache) prepare(c *gin.Context, account *Account, model string, body, original []byte) []byte {
	previous := cache.turn.Swap(nil)
	if !openAIPromptCacheEnabled(account, model) || isExplicitOpenAICompactRequest(c, body) {
		return body
	}
	if kind := gjson.GetBytes(body, "type").Str; kind != "" && kind != "response.create" {
		return body
	}
	out, rule := applyOpenAIPromptCache(account, model, body)
	var confirmedID string
	if rule == "" {
		// 仅同一连接上已确认的续链可省略整段 developer。保留当轮自定义覆盖。
		if previous == nil || previous.confirmedID == "" || previous.accountID != account.ID || previous.model != model ||
			gjson.GetBytes(body, "previous_response_id").Str != previous.confirmedID ||
			gjson.GetBytes(body, "conversation").Type != gjson.Null {
			return body
		}
		// 写入或读取上游失败后，重试同一轮仍然可以确认父响应。
		confirmedID = previous.confirmedID
		top := gjson.GetBytes(body, "instructions")
		if top.Type != gjson.Null && (top.Type != gjson.String || strings.TrimSpace(top.Str) != "") {
			original = nil
		} else {
			var err error
			out, err = sjson.SetBytes(body, "instructions", openAIPromptCacheInstructionValue(account))
			if err != nil {
				return body
			}
			rule = "continuation"
		}
	}
	cache.turn.Store(&openAIWSPromptCacheTurn{
		accountID: account.ID, model: model, rule: rule, original: original,
		confirmedID: confirmedID, inFlight: true,
	})
	return out
}

func (cache *openAIWSPromptCache) restore(event []byte) []byte {
	turn := cache.turn.Load()
	if turn == nil || !turn.inFlight {
		return event
	}
	if bytes.Contains(event, []byte(`"response"`)) {
		kind, id, _ := parseOpenAIWSEventEnvelope(event)
		if isOpenAIWSTerminalEvent(kind) {
			var next *openAIWSPromptCacheTurn
			if (kind == "response.completed" || kind == "response.done") && id != "" {
				next = &openAIWSPromptCacheTurn{accountID: turn.accountID, model: turn.model, confirmedID: id}
			}
			cache.turn.CompareAndSwap(turn, next)
		}
	}
	return restoreOpenAIPromptCacheEvent(event, turn.original)
}

// HTTP bridge 每轮重新提交完整输入。只在本地确实重建了历史时按完整请求处理，
// 不把用来路由到原账号的首轮 previous_response_id 当作已知的历史。
func prepareOpenAIWSBridgePromptCache(c *gin.Context, account *Account, body, original []byte, incomplete bool, replay promptCacheReplay, write func([]byte) error) ([]byte, func([]byte) error, string) {
	if incomplete || account.Extra[openAIPromptCacheModelsKey] == nil {
		return body, write, ""
	}
	model := openAIWSPayloadStringFromRaw(body, "model")
	if !openAIPromptCacheEnabled(account, model) || isExplicitOpenAICompactRequest(c, body) {
		return body, write, ""
	}
	full, _, err := dropPreviousResponseIDFromRawPayload(body)
	if err != nil {
		return body, write, ""
	}
	// 桥接历史保留各轮原始字符串 input。拼成列表后，带当轮自定义指令时也要还原为 user 消息。
	normalized := false
	if input := parseRawJSONView(full).Get("input"); replay != promptCacheStandalone && input.IsArray() {
		items := input.Array()
		for i, item := range items {
			if item.Type == gjson.String {
				items[i] = promptCacheUser(item.Str)
				normalized = true
			}
		}
		if normalized {
			full, err = sjson.SetRawBytes(full, "input", promptCacheInput(items, 0, ""))
			if err != nil {
				return body, write, ""
			}
		}
	}
	out, rule := applyOpenAIPromptCacheWithReplay(account, model, full, replay)
	if rule == "" && !normalized {
		return body, write, ""
	}
	return out, func(event []byte) error {
		return write(restoreOpenAIPromptCacheEvent(event, original))
	}, rule
}

// HTTP → WS 的 payload 为每次重试单独建立的浅拷贝，预热和实际生成共用同一份前缀。
func prepareOpenAIHTTPWSPromptCache(c *gin.Context, account *Account, model string, payload map[string]any, droppedParent bool) []byte {
	if account.UsesOpenAICodexProtocol() {
		return originalPromptCacheBody(c)
	}
	if droppedParent || !openAIPromptCacheEnabled(account, model) {
		return nil
	}
	original := payloadAsJSONBytes(payload)
	if isExplicitOpenAICompactRequest(c, original) {
		return nil
	}
	out, rule := applyOpenAIPromptCache(account, model, original)
	if rule == "" {
		return nil
	}
	fields := gjson.GetManyBytes(out, "instructions", "input")
	payload["instructions"] = fields[0].Str
	payload["input"] = json.RawMessage(fields[1].Raw)
	if b := httpCacheBilling(c); b != nil {
		b.rule = rule
	}
	return original
}
