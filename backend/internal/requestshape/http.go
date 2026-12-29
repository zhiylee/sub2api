package requestshape

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
)

// KnownRequest accepts already validated JSON. Never reserialize a decoded
// payload or read the live Body for diagnostics.
func (s *Span) KnownRequest(body []byte, protocol string) {
	if s != nil {
		s.setRequest(s.t.NewRequestShape().extractKnownRequest(body), protocol, int64(len(body)))
	}
}

type observedKey struct{}

// MarkHTTP skips the repository hook when the service observes the final
// logical body itself, before optional compression or plugin dispatch.
func (s *Span) MarkHTTP(req *http.Request) *http.Request {
	return req.WithContext(context.WithValue(req.Context(), observedKey{}, s))
}

func HTTPAttempt(req *http.Request, accountID, proxyID int64) *Span {
	if req == nil || (req.Method != http.MethodPost && req.Method != http.MethodPatch) {
		return nil
	}
	t := From(req.Context())
	if t == nil || req.Context().Value(observedKey{}) != nil {
		return nil
	}
	s := t.Attempt(accountID, proxyID, "gateway_send")
	if s == nil {
		return nil
	}
	s.readSession(req.Header)
	s.row.Protocol = Protocol(req.URL.Path)
	if req.ContentLength >= 0 {
		n := req.ContentLength
		s.row.BodyBytes = &n
	}
	if req.GetBody == nil || req.Header.Get("Content-Encoding") != "" || strings.HasPrefix(req.Header.Get("Content-Type"), "multipart/") {
		return s
	}
	// net/http builds GetBody for bytes.Reader. WriteTo exposes the final
	// immutable bytes directly, avoiding a second body allocation or stream read.
	reader, err := req.GetBody()
	if err != nil || reader == nil {
		return s
	}
	defer func() { _ = reader.Close() }()
	if wt, ok := reader.(io.WriterTo); ok {
		target := &requestView{span: s, length: req.ContentLength}
		_, _ = wt.WriteTo(target)
	}
	return s
}

type requestView struct {
	span   *Span
	length int64
}

func (w *requestView) Write(p []byte) (int, error) {
	if int64(len(p)) == w.length && len(p) > 0 {
		w.span.KnownRequest(p, "")
		return len(p), nil
	}
	return 0, io.ErrShortWrite
}

// HTTPRules contains fixed rule codes from the actual forwarding branches.
type HTTPRules struct{ Cache, Model, Parameter string }

func (s *Span) Rules(r HTTPRules) {
	if s != nil {
		s.row.PromptCacheRule = r.Cache
		s.row.ModelRule = r.Model
		s.row.ParameterRule = r.Parameter
	}
}

func (s *Span) Plugin() {
	if s != nil {
		s.row.Boundary = "plugin"
	}
}

func HTTPTransport(contentType string) string {
	contentType = strings.ToLower(strings.TrimSpace(contentType))
	switch {
	case strings.HasPrefix(contentType, "text/event-stream"):
		return "sse"
	case strings.Contains(contentType, "json"):
		return "json"
	default:
		return ""
	}
}

// WrapHTTP observes only bytes actually read by the gateway. A failed or
// unconsumed body is not drained on the logging path.
func (s *Span) WrapHTTP(resp *http.Response, err error, id string) {
	if s == nil {
		return
	}
	if resp == nil || err != nil {
		s.End(errorTerminal(err))
		return
	}
	if id == "" {
		id = resp.Header.Get("X-Request-Id")
	}
	if id == "" {
		id = resp.Header.Get("Request-Id")
	}
	tr := HTTPTransport(resp.Header.Get("Content-Type"))
	s.Headers(resp.StatusCode, tr, id)
	if resp.Body == nil {
		s.End("")
		return
	}
	resp.Body = &observedBody{ReadCloser: resp.Body, capture: Capture{Span: s, transport: tr}}
}

func errorTerminal(err error) string {
	var n net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &n) && n.Timeout():
		return "timeout"
	default:
		return "transport_error"
	}
}

// Timeout records the gateway's explicit timeout decision before it closes
// a body. Closing the transport alone looks like a cancelled read.
func Timeout(resp *http.Response) {
	if resp == nil {
		return
	}
	if body, ok := resp.Body.(*observedBody); ok {
		body.capture.Finish("timeout")
	} else if resp.Request != nil {
		if span, ok := resp.Request.Context().Value(observedKey{}).(*Span); ok {
			span.End("timeout")
		}
	}
}
