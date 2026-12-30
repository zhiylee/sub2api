package service

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/usagetiming"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUsageTimingResponsesStream(t *testing.T) {
	const preamble = ": heartbeat\n\n" +
		"data: " + `{"type":"response.created","response":{"id":"resp_test"}}` + "\n\n" +
		"data: " + `{"type":"response.output_text.delta","delta":""}` + "\n\n"
	const done = "data: " + `{"type":"response.completed","response":{"id":"resp_test","usage":{"input_tokens":2,"output_tokens":1}}}` + "\n\n"
	const text = "data: " + `{"type":"response.output_text.delta","delta":"hello"}` + "\n\n"
	for _, mode := range []string{"native", "passthrough"} {
		for _, tc := range []struct {
			name, data  string
			wantContent bool
			outcome     int16
		}{
			{"only-metadata", preamble + done, false, usagetiming.Completed},
			{"content", preamble + text + done, true, usagetiming.Completed},
			{"disconnect", text + done, true, usagetiming.ClientDisconnected},
			{"missing-terminal", preamble + text, true, usagetiming.Interrupted},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				tr := usagetiming.NewHTTP()
				ctx := usagetiming.WithTracker(t.Context(), tr)
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				if tc.outcome == usagetiming.ClientDisconnected {
					c.Writer = &failWriteResponseWriter{ResponseWriter: c.Writer}
				}
				c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/responses", nil)
				upstream, attempt := usagetiming.TraceHTTP(ctx, c.Request)
				defer attempt.End()
				trace := httptrace.ContextClientTrace(upstream)
				trace.GetConn("example.org")
				trace.GotConn(httptrace.GotConnInfo{})
				trace.WroteRequest(httptrace.WroteRequestInfo{})
				resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tc.data))}
				svc := &OpenAIGatewayService{cfg: &config.Config{}}
				account := &Account{ID: 1, Platform: PlatformOpenAI}
				var err error
				if mode == "native" {
					_, err = svc.handleStreamingResponseWithTiming(ctx, resp, c, account, time.Now(), "gpt-5", "gpt-5", "", openAIHTTPFirstOutputTiming{})
				} else {
					_, err = svc.handleStreamingResponsePassthrough(ctx, resp, c, account, time.Now(), "gpt-5", "gpt-5")
				}
				if tc.outcome == usagetiming.Interrupted {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
				}
				s := tr.Snapshot()
				require.Equal(t, tc.wantContent, s.UpstreamFirstOutputMs != nil)
				require.Equal(t, tc.wantContent && tc.outcome != usagetiming.ClientDisconnected, s.GatewayFirstOutputMs != nil)
				require.Equal(t, &tc.outcome, s.StreamOutcome)
			})
		}
	}
}
