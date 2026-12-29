package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenAIHTTPFirstOutputTiming(t *testing.T) {
	ctx := context.Background()
	cfg := &config.Config{Gateway: config.GatewayConfig{
		OpenAIFirstOutputTimeoutSeconds:           30,
		OpenAIHighEffortFirstOutputTimeoutSeconds: 120,
	}}
	settings := NewSettingService(&panelRateLimitSettingRepo{}, cfg)
	svc := &OpenAIGatewayService{cfg: cfg, settingService: settings}
	require.NoError(t, settings.SetOpenAIHTTPFirstOutputSettings(ctx, OpenAIHTTPFirstOutputSettings{
		TimeoutSeconds: new(60), RetrySameAccountOnce: true,
	}))
	requestCtx := svc.WithOpenAIHTTPFirstOutputPolicy(ctx)
	require.NoError(t, settings.SetOpenAIHTTPFirstOutputSettings(ctx, OpenAIHTTPFirstOutputSettings{
		TimeoutSeconds: new(0), HighEffortTimeoutSeconds: new(240),
	}))
	require.Zero(t, svc.openAIHTTPFirstOutputTiming(svc.WithOpenAIHTTPFirstOutputPolicy(ctx), nil, "high").timeout)
	require.Equal(t, 120*time.Second, svc.openAIFirstOutputTimeout("high"), "WS reads startup settings")

	tests := []struct {
		name   string
		body   string
		model  string
		effort string
		want   openAIHTTPFirstOutputTiming
	}{
		{"text", `{"input":"hello"}`, "gpt-5.5", "low", openAIHTTPFirstOutputTiming{timeout: time.Minute, retrySameAccount: true}},
		{"persistent", `{"input":"hello"}`, "gpt-6.3", "persistent", openAIHTTPFirstOutputTiming{timeout: 2 * time.Minute, retrySameAccount: true}},
		{"passive Codex tool", `{"tools":[{"type":"namespace","name":"image_gen"}]}`, "gpt-5.5", "xhigh", openAIHTTPFirstOutputTiming{timeout: 2 * time.Minute, retrySameAccount: true}},
		{"forced image tool", `{"tools":[{"type":"image_generation"}],"tool_choice":{"type":"image_generation"}}`, "gpt-5.5", "high", openAIHTTPFirstOutputTiming{imageStream: true}},
		{"sole required tool is an image tool", `{"tools":[{"type":"image_generation"}],"tool_choice":"required"}`, "gpt-5.5", "high", openAIHTTPFirstOutputTiming{imageStream: true}},
		{"allowed tools require image generation", `{"tools":[{"type":"image_generation"},{"type":"web_search"}],"tool_choice":{"type":"allowed_tools","mode":"required","tools":[{"type":"image_generation"}]}}`, "gpt-5.5", "high", openAIHTTPFirstOutputTiming{imageStream: true}},
		{"mapped image model", `{"model":"gpt-5.5"}`, "gpt-image-2", "low", openAIHTTPFirstOutputTiming{imageStream: true}},
		{"optional hosted image tool", `{"tools":[{"type":"image_generation"}],"tool_choice":"auto"}`, "gpt-5.5", "low", openAIHTTPFirstOutputTiming{timeout: time.Minute}},
		{"disabled hosted image tool", `{"tools":[{"type":"image_generation"}],"tool_choice":"none"}`, "gpt-5.5", "low", openAIHTTPFirstOutputTiming{timeout: time.Minute, retrySameAccount: true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := svc.openAIHTTPFirstOutputTiming(requestCtx, []byte(tc.body), tc.effort, tc.model)
			require.Equal(t, tc.want, got)
		})
	}
	require.False(t, OpenAIHTTPFirstOutputRetryEligible(&UpstreamFailoverError{
		StatusCode: http.StatusGatewayTimeout, SafeToFailoverAfterWrite: true,
	}))
}

func TestOpenAIHTTPFirstOutputTimingControlsResponsesStream(t *testing.T) {
	svc := &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{ImageStreamDataIntervalTimeout: 900}}}
	account := &Account{ID: 1, Platform: PlatformOpenAI}
	startTime := time.Now().Add(-2 * time.Second)
	t.Run("expired text attempt reports a retry-eligible timeout", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		reader, writer := io.Pipe()
		defer func() { _ = writer.Close() }()
		defer func() { _ = reader.Close() }()
		resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: reader}
		timing := openAIHTTPFirstOutputTiming{timeout: time.Second, retrySameAccount: true}
		_, err := svc.handleStreamingResponseWithTiming(c.Request.Context(), resp, c, account, startTime, "gpt-5.5", "gpt-5.5", "", timing)
		require.True(t, OpenAIHTTPFirstOutputRetryEligible(err))
		require.Empty(t, rec.Body.String())
	})
	t.Run("image attempt can finish after the text window", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		const event = `data: {"type":"response.completed","response":{"id":"resp_image","output":[{"type":"image_generation_call","id":"ig_1","result":"aW1hZ2U="}]}}`
		resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(event + "\n\n"))}
		timing := openAIHTTPFirstOutputTiming{imageStream: true}
		_, err := svc.handleStreamingResponseWithTiming(c.Request.Context(), resp, c, account, startTime, "gpt-5.5", "gpt-5.5", "", timing)
		require.NoError(t, err)
		require.Contains(t, rec.Body.String(), "image_generation_call")
	})
}
