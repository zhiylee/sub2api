package requestshape

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func startSink(t *testing.T, h http.HandlerFunc) func() {
	t.Helper()
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	stop := Start(server.URL, "send-only", "test", "demo")
	t.Cleanup(stop)
	return stop
}

func TestDeliveryDisableAndRestart(t *testing.T) {
	sent := make(chan []byte, 4)
	stop := startSink(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent <- body
		w.WriteHeader(204)
	})
	require.False(t, Enabled())
	require.Nil(t, Begin(nil, 0, 0, 0, ""))
	cfg := Settings{Enabled: true, Scope: "selected_groups", GroupIDs: []int64{7}}
	Apply(cfg)
	cfg.GroupIDs[0] = 9
	require.Nil(t, Begin(nil, 0, 0, 9, ""))
	active := Begin(nil, 0, 0, 7, "/v1/responses")
	require.NotNil(t, active)
	capture := Capture{Span: active.Ingress()}
	capture.WriteString("data: {\"type\":", "text/event-stream")
	for range 64 {
		Begin(nil, 1, 1, 7, "").End("failed")
	}
	require.Equal(t, 64, CurrentStatus().QueueDepth)
	Apply(Settings{Scope: "all"})
	select {
	case <-active.run.done:
	case <-time.After(2 * time.Second):
		t.Fatal("delivery did not stop")
	}
	require.Empty(t, active.run.queue)
	require.Zero(t, active.run.bytes.Load())
	require.EqualValues(t, 64, CurrentStatus().Dropped)
	require.Nil(t, active.Attempt(1, 1, "gateway_send"))
	Apply(Settings{Enabled: true, Scope: "all"})
	capture.WriteString("\"response.completed\"}\n", "text/event-stream")
	require.Empty(t, capture.pending)
	active.Ingress().Observe([]byte(`{"type":"response.completed"}`))
	require.Empty(t, active.ingress.row.Terminal)
	active.End("completed")
	fresh := Begin(nil, 1, 1, 7, "")
	fresh.End("failed")
	fresh.End("failed")
	stop()
	require.Len(t, sent, 1)
	rows := string(<-sent)
	require.Contains(t, rows, fresh.base.TraceID)
	require.NotContains(t, rows, active.base.TraceID)
}

func TestDeliveryBoundedAndStale(t *testing.T) {
	stop := startSink(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected delivery") })
	Apply(Settings{Enabled: true, Scope: "all"})
	e := current.Load()
	d := e.snapshot.Load().run
	d.bytes.Store(queueBudget - 1)
	d.submit(&record{V: 1})
	require.EqualValues(t, 1, CurrentStatus().Dropped)
	require.Zero(t, CurrentStatus().QueueDepth)
	stale := *e.snapshot.Load()
	stale.refreshed = time.Now().Add(-maxAge)
	e.snapshot.Store(&stale)
	require.Nil(t, Begin(nil, 1, 1, 1, ""))
	require.False(t, CurrentStatus().Active)
	Apply(Settings{Enabled: true, Scope: "all"})
	require.True(t, Enabled())
	require.NotSame(t, d, e.snapshot.Load().run)
	stop()
}

func TestDeliveryTestEventAndRetry(t *testing.T) {
	var attempts atomic.Int32
	data := make(chan string, 2)
	startSink(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer send-only" || r.Header.Get("Content-Type") != "application/json" || r.Method != http.MethodPost {
			t.Error("invalid HTTP request")
		}
		body, _ := io.ReadAll(r.Body)
		data <- string(body)
		if attempts.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(204)
	})
	trace, err := Test(context.Background())
	require.NoError(t, err)
	require.False(t, Enabled())
	require.NotNil(t, CurrentStatus().LastSuccessAt)
	require.Len(t, data, 2)
	first := <-data
	require.Equal(t, first, <-data)
	var payload []map[string]any
	require.NoError(t, json.Unmarshal([]byte(first), &payload))
	require.Len(t, payload, 1)
	require.Equal(t, "test", payload[0]["origin"])
	require.Equal(t, trace, payload[0]["trace_id"])
	require.NotContains(t, first, "send-only")
	require.NotContains(t, first, "user_id")
}

func TestDeliveryBatchLimitAndFailure(t *testing.T) {
	var total atomic.Int32
	var calls atomic.Int32
	stop := startSink(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if len(body) > batchLimit {
			t.Error("oversized batch")
		}
		var rows []json.RawMessage
		if err := json.Unmarshal(body, &rows); err != nil {
			t.Error(err)
		}
		calls.Add(1)
		total.Add(int32(len(rows)))
		w.WriteHeader(http.StatusBadRequest)
	})
	Apply(Settings{Enabled: true, Scope: "all"})
	e := current.Load()
	d := e.snapshot.Load().run
	payload := strings.Repeat("a", 225000)
	for range 20 {
		d.submit(&record{RequestShape: RequestShape{ShapeData: payload}})
	}
	stop()
	require.EqualValues(t, 20, total.Load())
	require.EqualValues(t, 2, calls.Load())
	require.EqualValues(t, 20, e.dropped.Load())
	require.Nil(t, e.success.Load())
}

func TestDeliveryInvalidDestination(t *testing.T) {
	for _, endpoint := range []string{"https://example.org", "https://id.ingest.cloudflare.com.example.org", "http://id.ingest.cloudflare.com", "https://id.ingest.cloudflare.com/?secret=unused"} {
		stop := Start(endpoint, "demo", "", "")
		require.False(t, CurrentStatus().Configured)
		stop()
	}
}
