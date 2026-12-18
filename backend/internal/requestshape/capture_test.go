package requestshape

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func captureSpan(ingress bool) *Span {
	owner := new(exporter)
	d := &delivery{ctx: context.Background(), owner: owner}
	owner.snapshot.Store(&snapshot{refreshed: time.Now(), run: d})
	trace := &Trace{run: d}
	trace.ingress = &Span{t: trace}
	if ingress {
		return trace.ingress
	}
	return trace.Attempt(7, 2, "gateway_send")
}

func TestCaptureHTTPStream(t *testing.T) {
	for _, mime := range []string{"text/event-stream; charset=utf-8", ""} {
		for _, ingress := range []bool{false, true} {
			span := captureSpan(ingress)
			c := Capture{Span: span}
			body := "event: response.created\r\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp123\"}}\r\n\r\n: ping\n\n"
			for i := range len(body) {
				c.WriteString(body[i:i+1], mime)
			}
			require.Zero(t, span.row.FirstVisibleMS)
			require.Zero(t, span.row.FirstOutputMS)
			c.WriteString("da", mime)
			c.WriteString("ta: {\"type\":\"response.output_text.delta\",\"delta\":\"SECRET\"}\n\n", mime)
			if ingress {
				require.NotZero(t, span.row.FirstVisibleMS)
				require.Zero(t, span.row.FirstOutputMS)
			} else {
				require.NotZero(t, span.row.FirstOutputMS)
				require.Zero(t, span.row.FirstVisibleMS)
			}
			c.WriteString("data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":4}}}", mime)
			span.Headers(http.StatusOK, "", "")
			c.Finish("")
			c.Finish("write_failed")
			c.WriteString("data: [DONE]\n", mime)
			require.Equal(t, "completed", span.row.Terminal)
			require.Equal(t, "response.completed", span.row.TerminalEvent)
			require.Equal(t, "resp123", span.row.ResponseID)
			require.Equal(t, "sse", span.row.ResponseTransport)
			require.EqualValues(t, 4, *span.row.InputTokens)
			require.Contains(t, span.row.ResponseShapeData, `"bytes":6`)
			require.NotContains(t, span.row.ResponseShapeData, "SECRET")
			require.Nil(t, c.pending)
		}
	}
}

func TestCaptureFragments(t *testing.T) {
	for _, fragments := range [][]string{
		{`{"id":"a","choices":[{"message":{"content":"SECRET"}}]}`},
		{`{"id":"a","choices":[{"message":{"content":"SECRET"}`, `}]}`},
		{`{"id":"a","choices":[{"message":{"content":"SEC`, `RET"}}]}`},
	} {
		s := captureSpan(true)
		c := Capture{Span: s}
		for _, part := range fragments {
			c.WriteString(part, "")
		}
		if len(fragments) == 1 {
			require.Nil(t, c.pending)
		}
		s.Headers(http.StatusOK, "", "")
		c.Finish("")
		require.Equal(t, "completed", s.row.Terminal)
		require.Equal(t, "complete", s.row.ResponseCaptureState)
		require.Equal(t, "json", s.row.ResponseTransport)
		require.Equal(t, "a", s.row.ResponseID)
		require.NotZero(t, s.row.FirstVisibleMS)
		require.Contains(t, s.row.ResponseShapeData, `"bytes":6`)
		require.Nil(t, c.pending)
	}
}

func TestCaptureOversizedFragments(t *testing.T) {
	for _, event := range []string{"response.completed", "response.failed"} {
		s := captureSpan(false)
		c := Capture{Span: s}
		c.WriteString(`data: {"type":"`+event+`","response":{"id":"SECRET","output":"`, "text/event-stream")
		c.WriteString(strings.Repeat("x", maxFragment+1), "")
		require.Nil(t, c.pending)
		c.WriteString("\"}}\n\n", "")
		c.Finish("")
		require.Equal(t, "partial", s.row.ResponseCaptureState)
		require.Empty(t, s.row.ResponseID)
		require.Equal(t, event, s.row.TerminalEvent)
		if event == "response.completed" {
			require.Equal(t, "completed", s.row.Terminal)
		} else {
			require.Equal(t, "failed", s.row.Terminal)
		}
	}
	s := captureSpan(true)
	c := Capture{Span: s}
	c.WriteString("data: "+strings.Repeat("z", maxFragment+1), "")
	c.WriteString("\n\ndata: [DONE]\n\n", "")
	c.Finish("")
	require.Equal(t, "partial", s.row.ResponseCaptureState)
	require.Equal(t, "completed", s.row.Terminal)
}

func TestCaptureUnobservedBodyEnds(t *testing.T) {
	s := captureSpan(false)
	c := Capture{Span: s}
	c.WriteString("<html>SECRET</html>", "text/html")
	s.Headers(http.StatusBadGateway, "", "")
	c.Finish("")
	require.True(t, s.ended)
	require.Equal(t, "failed", s.row.Terminal)
	require.Equal(t, "unobserved", s.row.ResponseCaptureState)
}

func TestObservedBodyDataThenEOF(t *testing.T) {
	s := captureSpan(false)
	source := "data: {\"type\":\"response.failed\"}"
	resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(source))}
	s.WrapHTTP(resp, nil, "req1")
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, source, string(data))
	require.Equal(t, "failed", s.row.Terminal)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, "failed", s.row.Terminal)
}

type captureBlockingReader struct {
	reading chan struct{}
	closed  chan struct{}
}

func (r *captureBlockingReader) Read([]byte) (int, error) {
	close(r.reading)
	<-r.closed
	return 0, errors.New("closed")
}

func (r *captureBlockingReader) Close() error { close(r.closed); return nil }

func TestObservedBodyCloseUnblocksRead(t *testing.T) {
	source := &captureBlockingReader{reading: make(chan struct{}), closed: make(chan struct{})}
	s := captureSpan(false)
	body := &observedBody{ReadCloser: source, capture: Capture{Span: s, transport: "sse"}}
	var wg sync.WaitGroup
	wg.Go(func() { _, _ = body.Read(make([]byte, 32)) })
	<-source.reading
	for range 3 {
		wg.Go(func() { _ = body.Close() })
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
		require.True(t, s.ended)
	case <-time.After(2 * time.Second):
		t.Fatal("concurrent Close failed to unblock Read")
	}
}

func TestStreamCloseDoesNotReplaceTerminal(t *testing.T) {
	for _, event := range []string{"response.completed", "response.failed"} {
		s := captureSpan(false)
		c := Capture{Span: s}
		c.WriteString("data: {\"type\":\""+event+"\"}\n\n", "text/event-stream")
		c.Finish("cancelled")
		require.Equal(t, event, s.row.TerminalEvent)
		require.Equal(t, strings.TrimPrefix(event, "response."), s.row.Terminal)
	}
	s := captureSpan(false)
	resp := &http.Response{Body: io.NopCloser(strings.NewReader("")), StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}}
	s.WrapHTTP(resp, nil, "")
	Timeout(resp)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, "timeout", s.row.Terminal)
}
