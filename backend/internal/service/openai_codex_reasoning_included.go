package service

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	codexReasoningHeader = "X-Reasoning-Included"
	codexReasoningSSEKey = "openai_codex_reasoning_included_sse"
)

// PrepareCodexReasoningIncluded 只信任已核实整个分组的配置。WS 在读取模型和选账号之前
// 就要发 101，且同一连接可以换号。Codex 只检查头是否存在，不能用 false 表示关闭。
func (s *OpenAIGatewayService) PrepareCodexReasoningIncluded(c *gin.Context, key *APIKey) {
	if s.cfg == nil || s.cfg.UsesSharedSimpleModePool() ||
		key == nil || key.GroupID == nil || !IsGroupContextValid(key.Group) || !key.Group.IsActive() ||
		key.Group.Platform != PlatformOpenAI || key.Group.ID != *key.GroupID ||
		!key.Group.CodexModelsManifestConfig.ReasoningIncluded {
		return
	}
	if isOpenAIResponsesLiteHeader(c.GetHeader(responsesLiteHeader)) ||
		!openai.IsCodexOfficialClientByHeaders(c.GetHeader("User-Agent"), c.GetHeader("originator")) {
		return
	}
	header := http.Header{codexReasoningHeader: {"true"}}
	if len(responseheaders.FilterHeaders(header, s.responseHeaderFilter)) == 0 {
		return
	}
	switch GetOpenAIClientTransport(c) {
	case OpenAIClientTransportWS:
		if len(c.Writer.Header().Values(codexReasoningHeader)) == 0 {
			c.Header(codexReasoningHeader, "true")
		}
	case OpenAIClientTransportHTTP:
		c.Set(codexReasoningSSEKey, key.Group.ID)
	}
}

// SkipCodexReasoningIncluded 在网关已剥离加密历史时，保守地停用本次请求的 SSE 补头。
func SkipCodexReasoningIncluded(c *gin.Context) {
	if c.GetInt64(codexReasoningSSEKey) != 0 {
		// 保留键以便后续尝试继续隔离上游原生头，零值只停用补头。
		c.Set(codexReasoningSSEKey, int64(0))
	}
}

// SSE 的信号只在本次上游尝试中有效。all_turns 是额外的检查条件，无法单独
// 证明计量口径；首个输出之后才出现的移除记录也无法撤回已经发出的响应头。
type codexReasoningAttempt struct {
	native   []string
	eligible bool
	allTurns bool
}

// 从已过滤的响应头中暂存上游标记，心跳可能先写出 HTTP 200，随后仍允许换号。
func stageCodexReasoningHeader(c *gin.Context, account *Account, filtered http.Header) codexReasoningAttempt {
	value, enabled := c.Get(codexReasoningSSEKey)
	if !enabled || account == nil || account.Platform != PlatformOpenAI || c.Writer.Written() {
		return codexReasoningAttempt{}
	}
	if values := filtered.Values(codexReasoningHeader); len(values) > 0 {
		filtered.Del(codexReasoningHeader)
		return codexReasoningAttempt{native: values}
	}
	groupID, _ := value.(int64)
	return codexReasoningAttempt{eligible: groupID > 0 && account.matchesSchedulingGroup(&groupID)}
}

func (a *codexReasoningAttempt) observe(data []byte, eventType string) {
	if !a.eligible {
		return
	}
	switch eventType {
	case "error", "response.failed", "response.incomplete":
		a.eligible = false
	case "response.created", "response.in_progress", "response.completed", "response.done":
		if gjson.GetBytes(data, "response.input_transformations.#").Int() > 0 {
			a.eligible = false
			return
		}
		if mode := gjson.GetBytes(data, "response.reasoning.context"); mode.Exists() {
			a.allTurns = mode.String() == "all_turns"
			a.eligible = a.allTurns
		}
	}
}

func (a *codexReasoningAttempt) apply(w gin.ResponseWriter) {
	if !a.eligible && len(a.native) == 0 {
		return
	}
	if w.Written() || len(w.Header().Values(codexReasoningHeader)) > 0 {
		return
	}
	if len(a.native) > 0 {
		w.Header()[codexReasoningHeader] = a.native
	} else if a.eligible && a.allTurns {
		w.Header().Set(codexReasoningHeader, "true")
	}
	a.eligible = false
}
