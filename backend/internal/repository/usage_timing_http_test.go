package repository

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/usagetiming"
	"github.com/stretchr/testify/require"
)

// Exercise the actual attempt context, including connection reuse, detached
// client cancellation and Close-based accounting on an unsuccessful attempt.
func TestUsageTimingHTTPDispatch(t *testing.T) {
	for _, protocol := range []string{"HTTP/1.1", "HTTP/2.0"} {
		t.Run(protocol, func(t *testing.T) {
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if r.URL.Query().Has("retry") {
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, "data: hello\n\n")
			}))
			server.EnableHTTP2 = protocol == "HTTP/2.0"
			server.StartTLS()
			defer server.Close()
			tr := usagetiming.NewHTTP()
			ctx := pkghttputil.DetachUpstreamContext(usagetiming.WithTracker(t.Context(), tr))
			for _, suffix := range []string{"?retry", ""} {
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/v1/responses"+suffix, strings.NewReader("{}"))
				require.NoError(t, err)
				resp, err := doUpstreamRequest(server.Client(), req)
				require.NoError(t, err)
				require.Equal(t, protocol, resp.Proto)
				require.Nil(t, tr.Snapshot().UpstreamFirstOutputMs)
				_, err = io.ReadAll(resp.Body)
				require.NoError(t, err)
				if resp.StatusCode == http.StatusOK {
					tr.FirstOutput()
				}
				require.NoError(t, resp.Body.Close())
			}
			s := tr.Snapshot()
			require.Equal(t, new(int16(2)), s.UpstreamAttemptCount)
			require.NotNil(t, s.PriorAttemptsMs)
			require.NotNil(t, s.UpstreamAcquireMs)
			require.NotNil(t, s.UpstreamWriteMs)
			require.NotNil(t, s.UpstreamFirstOutputMs)
			require.Nil(t, s.GatewayFirstOutputMs)
		})
	}
}
