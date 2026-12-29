//go:build unit

package handler

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type openAIResponsesFirstOutputRetryUpstream struct {
	service.HTTPUpstream
	accountIDs   []int64
	timeouts     int
	firstHTTP504 bool
	onFirstDo    func()
}

func (u *openAIResponsesFirstOutputRetryUpstream) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.accountIDs = append(u.accountIDs, accountID)
	if len(u.accountIDs) == 1 && u.onFirstDo != nil {
		u.onFirstDo()
	}
	if len(u.accountIDs) == 1 && u.firstHTTP504 {
		return &http.Response{
			StatusCode: http.StatusGatewayTimeout,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"upstream gateway timeout"}}`)),
		}, nil
	}
	if len(u.accountIDs) <= u.timeouts {
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-time.After(4 * time.Second):
			return nil, fmt.Errorf("first output deadline did not cancel the header wait")
		}
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(
			"data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\n" +
				"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_ok\",\"status\":\"completed\"}}\n\n",
		)),
	}, nil
}

func TestOpenAIResponsesRetriesFirstOutputTimeoutOnOriginalAccount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name                string
		timeouts            int
		maxSwitches         int
		retry               bool
		firstHTTP504        bool
		disconnect          bool
		hostedImageTool     bool
		originalUnavailable bool
		wantAccounts        []int64
		wantStatus          int
	}{
		{name: "disabled", timeouts: 1, wantAccounts: []int64{1, 2}, wantStatus: http.StatusOK},
		{name: "original account wins over new priority", timeouts: 1, retry: true, wantAccounts: []int64{1, 1}, wantStatus: http.StatusOK},
		{name: "second timeout switches account", timeouts: 2, retry: true, wantAccounts: []int64{1, 1, 2}, wantStatus: http.StatusOK},
		{name: "retry preserves two configured switches", timeouts: 3, maxSwitches: 2, retry: true, wantAccounts: []int64{1, 1, 2, 3}, wantStatus: http.StatusOK},
		{name: "unavailable original skips retry", timeouts: 2, retry: true, originalUnavailable: true, wantAccounts: []int64{1, 2}, wantStatus: http.StatusBadGateway},
		{name: "upstream HTTP 504 switches account", firstHTTP504: true, retry: true, wantAccounts: []int64{1, 2}, wantStatus: http.StatusOK},
		{name: "disconnected client ends request", timeouts: 1, retry: true, disconnect: true, wantAccounts: []int64{1}, wantStatus: statusClientClosedRequest},
		{name: "optional hosted image tool skips retry", timeouts: 1, retry: true, hostedImageTool: true, wantAccounts: []int64{1, 2}, wantStatus: http.StatusOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{
				RunMode: config.RunModeSimple,
				Gateway: config.GatewayConfig{
					OpenAIFirstOutputTimeoutSeconds:     1,
					OpenAIFirstOutputTimeoutMaxSwitches: tc.maxSwitches,
				},
			}
			settings := service.NewSettingService(&toggleSettingRepo{values: map[string]string{}}, cfg)
			if tc.retry {
				require.NoError(t, settings.SetOpenAIHTTPFirstOutputSettings(context.Background(), service.OpenAIHTTPFirstOutputSettings{RetrySameAccountOnce: true}))
			}
			accounts := openAIResponsesFailoverTestAccounts()
			third := accounts.accounts[1]
			third.ID, third.Name, third.Priority = 3, "responses-account-3", 2
			third.Credentials = map[string]any{"access_token": "token-3"}
			accounts.accounts = append(accounts.accounts, third)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			upstream := &openAIResponsesFirstOutputRetryUpstream{
				timeouts:     tc.timeouts,
				firstHTTP504: tc.firstHTTP504,
				onFirstDo: func() {
					accounts.accounts[0].Priority = 5
					accounts.accounts[0].Schedulable = !tc.originalUnavailable
					if tc.disconnect {
						cancel()
					}
				},
			}
			handler := newOpenAIResponsesFailoverTestHandlerWithSettings(t, upstream, accounts, cfg, settings)
			c, rec := newOpenAIResponsesFailoverTestContext(t, ctx)
			body := `{"model":"gpt-5.1","stream":true,"input":"hello"}`
			if tc.hostedImageTool {
				apiKey, ok := middleware2.GetAPIKeyFromContext(c)
				require.True(t, ok)
				apiKey.Group.AllowImageGeneration = true
				body = `{"model":"gpt-5.1","stream":true,"input":"hello","tools":[{"type":"image_generation"}],"tool_choice":"auto"}`
			}
			c.Request.Body = io.NopCloser(strings.NewReader(body))
			c.Request.ContentLength = int64(len(body))

			handler.Responses(c)

			require.Equal(t, tc.wantAccounts, upstream.accountIDs)
			require.Equal(t, tc.wantStatus, c.Writer.Status(), rec.Body.String())
			if tc.wantStatus == http.StatusOK {
				require.Equal(t, 1, strings.Count(rec.Body.String(), `"response.completed"`))
			}
		})
	}
}
