package usagetiming

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestTimingMeasuresOnlyFinalAttemptAndCopiesScalars(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := NewHTTP()
		ctx := WithTracker(t.Context(), tr)
		req := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		start := time.Now()
		time.Sleep(time.Second)
		tr.ReadBody(start, 20<<20)
		tr.ReadBody(time.Now(), 42)
		start = time.Now()
		time.Sleep(200 * time.Millisecond)
		tr.Wait(start)
		old, first := TraceHTTP(ctx, req)
		time.Sleep(50 * time.Second)
		tr.SetOutcome(UpstreamFailed)
		first.End()
		time.Sleep(time.Second) // backoff is not part of either attempt
		next, final := TraceHTTP(ctx, req)
		trace := httptrace.ContextClientTrace(next)
		trace.GetConn("example.org")
		time.Sleep(100 * time.Millisecond)
		trace.GotConn(httptrace.GotConnInfo{})
		time.Sleep(700 * time.Millisecond)
		trace.WroteRequest(httptrace.WroteRequestInfo{})
		httptrace.ContextClientTrace(old).WroteRequest(httptrace.WroteRequestInfo{Err: errors.New("late")})
		time.Sleep(7 * time.Second)
		tr.FirstOutput()
		tr.Flushed()
		tr.SetOutcome(Completed)
		final.End()
		queued := CopyForUsage(ctx, context.Background())
		tr.BeginWS()
		worker := CopyForUsage(queued, t.Context())
		require.Nil(t, From(worker))
		require.Equal(t, &Snapshot{
			IngressBodyBytes: new(int64(20 << 20)), IngressReadMs: new(1000),
			SlotWaitMs: new(200), PriorAttemptsMs: new(50000), UpstreamAttemptCount: new(int16(2)),
			UpstreamAcquireMs: new(100), UpstreamWriteMs: new(700), UpstreamFirstOutputMs: new(7000),
			GatewayFirstOutputMs: new(60000), StreamOutcome: new(Completed),
		}, ForUsage(worker))
	})
}

func TestHTTPUnobservedStagesStayUnknown(t *testing.T) {
	tr := NewHTTP()
	ctx := WithTracker(t.Context(), tr)
	_, probe := TraceHTTP(ctx, httptest.NewRequest(http.MethodPost, "/oauth/token", nil))
	require.Nil(t, probe)
	require.Nil(t, tr.Snapshot())
	req := httptest.NewRequest(http.MethodPost, "/backend-api/codex/responses", nil)
	for _, name := range []string{"duplicate", "error", "missing", "overlap"} {
		t.Run(name, func(t *testing.T) {
			tr := NewHTTP()
			next, attempt := TraceHTTP(WithTracker(t.Context(), tr), req)
			trace := httptrace.ContextClientTrace(next)
			trace.GetConn("example.org")
			trace.GotConn(httptrace.GotConnInfo{})
			switch name {
			case "duplicate":
				trace.GetConn("example.org")
				trace.WroteRequest(httptrace.WroteRequestInfo{})
			case "error":
				trace.WroteRequest(httptrace.WroteRequestInfo{Err: context.Canceled})
			case "overlap":
				tr.FirstOutput()
				trace.WroteRequest(httptrace.WroteRequestInfo{})
			}
			tr.FirstOutput()
			attempt.End()
			s := tr.Snapshot()
			require.Nil(t, s.UpstreamFirstOutputMs)
			require.Nil(t, s.GatewayFirstOutputMs)
			require.Nil(t, s.StreamOutcome)
			require.Equal(t, new(int16(1)), s.UpstreamAttemptCount)
		})
	}
}

func TestUsageTimingWSBoundaries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Hour) // idle before the data frame
		start := time.Now()
		time.Sleep(54 * time.Second)
		tr := NewWS(WSRead{StartedAt: start, CompletedAt: time.Now(), Bytes: 20 << 20})
		a := tr.BeginWS()
		time.Sleep(5 * time.Millisecond)
		a.WroteWS()
		time.Sleep(10 * time.Millisecond)
		tr.FirstOutput()
		time.Sleep(3 * time.Millisecond)
		tr.Flushed()
		time.Sleep(time.Minute)
		tr.FirstOutput()
		tr.Flushed()
		a.End()
		s := tr.Snapshot()
		require.Equal(t, new(int64(20<<20)), s.IngressBodyBytes)
		require.Equal(t, new(54000), s.IngressReadMs)
		require.Nil(t, s.UpstreamAcquireMs)
		require.Equal(t, new(5), s.UpstreamWriteMs)
		require.Equal(t, new(10), s.UpstreamFirstOutputMs)
		require.Equal(t, new(54018), s.GatewayFirstOutputMs)
	})
}

func TestStreamOutcome(t *testing.T) {
	require.Equal(t, Completed, StreamOutcome("response.completed", false, false, false))
	require.Equal(t, Interrupted, StreamOutcome("response.incomplete", false, false, false))
	require.Equal(t, UpstreamFailed, StreamOutcome("response.failed", false, true, false))
	require.Equal(t, ClientDisconnected, StreamOutcome("response.completed", true, false, false))
	require.Zero(t, StreamOutcome("", false, false, false))
}
