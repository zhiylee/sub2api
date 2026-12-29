package handler

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const codexPrewarmFrame = `{"type":"response.create","model":"gpt-5.1","generate":false,"client_metadata":{"x-codex-turn-metadata":"{\"request_kind\":\"prewarm\"}"},"input":[]}`

func TestOpenAIResponsesWebSocket_RejectCodexPrewarmBeforeUserSlot(t *testing.T) {
	var acquired atomic.Bool
	h := newOpenAIHandlerForPreviousResponseIDValidation(t, &concurrencyCacheMock{
		acquireUserSlotFn: func(context.Context, int64, int, string) (bool, error) {
			acquired.Store(true)
			return false, nil
		},
	})
	settings := service.NewSettingService(&contentModerationHandlerSettingRepo{}, nil)
	ctx := context.Background()
	require.NoError(t, settings.UpdateSettings(ctx, &service.SystemSettings{RejectCodexPrewarm: true}))
	t.Cleanup(func() { require.NoError(t, settings.UpdateSettings(ctx, &service.SystemSettings{})) })
	h.gatewayService = service.NewOpenAIGatewayService(
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, settings, nil,
	)
	server := newOpenAIWSHandlerTestServer(t, h, middleware.AuthSubject{UserID: 1, Concurrency: 1})
	defer server.Close()

	conn := dialOpenAIWSUserSlotTestClient(t, "ws"+strings.TrimPrefix(server.URL, "http")+"/openai/v1/responses")
	writeOpenAIWSUserSlotTestMessage(t, conn, codexPrewarmFrame)
	event, err := readOpenAIWSUserSlotTestEvent(conn)
	require.NoError(t, err)
	require.Equal(t, "error", gjson.GetBytes(event, "type").String())
	require.Equal(t, int64(400), gjson.GetBytes(event, "status").Int())
	require.Equal(t, "invalid_request_error", gjson.GetBytes(event, "error.type").String())
	require.Equal(t, "unsupported_parameter", gjson.GetBytes(event, "error.code").String())
	require.Equal(t, "generate", gjson.GetBytes(event, "error.param").String())
	_, err = readOpenAIWSUserSlotTestEvent(conn)
	require.Equal(t, coderws.StatusNormalClosure, coderws.CloseStatus(err))
	require.False(t, acquired.Load())
}

func TestOpenAIResponsesWebSocket_ForwardsCodexPrewarmByDefault(t *testing.T) {
	got := runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
		firstPayload:  codexPrewarmFrame,
		secondPayload: `{"type":"response.create","model":"gpt-5.1","previous_response_id":"resp_usage_e2e_1","input":[{"role":"user","content":"next"}]}`,
	})
	require.Len(t, got.upstreamPayloads, 2)
	require.Equal(t, gjson.False, gjson.GetBytes(got.upstreamPayloads[0], "generate").Type)
	require.Equal(t, "resp_usage_e2e_1", gjson.GetBytes(got.upstreamPayloads[1], "previous_response_id").String())
	require.Len(t, got.logs, 2)
}
