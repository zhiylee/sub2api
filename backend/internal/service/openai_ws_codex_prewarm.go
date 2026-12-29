package service

import (
	"context"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// ShouldRejectCodexPrewarm 只在 WS 首帧调用。先确认是预热，避免普通请求触发设置加载。
func (s *OpenAIGatewayService) ShouldRejectCodexPrewarm(c *gin.Context, firstMessage []byte) bool {
	if s.settingService == nil || !isCodexPrewarm(c, firstMessage) {
		return false
	}
	return s.settingService.getGatewayForwardingSettingsCached(c.Request.Context()).rejectCodexPrewarm
}

func isCodexPrewarm(c *gin.Context, firstMessage []byte) bool {
	if gjson.GetBytes(firstMessage, "generate").Type != gjson.False ||
		gjson.GetBytes(firstMessage, "type").Str != "response.create" ||
		gjson.GetBytes(firstMessage, "previous_response_id").String() != "" {
		return false
	}
	// 以本帧为准，未声明请求类型时再读握手头。
	metadata := openAIWSExecutionTurnMetadata(nil, firstMessage)
	if metadata.RequestKind == "" {
		metadata = openAIWSExecutionTurnMetadata(c, nil)
	}
	return metadata.RequestKind == openAIWSRequestKindPrewarm
}

// WriteCodexPrewarmRejection 通知 Codex 预热失败，让首轮在新连接中发送完整输入。
// 返回虚构的响应 ID 会让客户端只发送增量，丢失预热帧中的指令和工具。
func WriteCodexPrewarmRejection(ctx context.Context, conn *coderws.Conn, requestLog *OpenAIWSRequestLog) {
	event := []byte(`{"type":"error","status":400,"error":{"type":"invalid_request_error","code":"unsupported_parameter","param":"generate","message":"Prewarming is not supported."}}`)
	writeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	err := conn.Write(writeCtx, coderws.MessageText, event)
	requestLog.wrote(event, err)
}
