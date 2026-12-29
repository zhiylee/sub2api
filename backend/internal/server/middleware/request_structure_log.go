package middleware

import (
	"net/http"
	"sync/atomic"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/requestshape"
	"github.com/gin-gonic/gin"
)

// WithRequestStructureLog wraps admission after authentication so denials
// and successful responses share the original ingress group. The wrapped
// middleware calls c.Next on admission and aborts on denial.
func WithRequestStructureLog(admit gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		trace := beginRequestStructureLog(c)
		if trace == nil {
			admit(c)
			return
		}
		ctx := c.Request.Context()
		if id, _ := ctx.Value(ctxkey.ClientRequestID).(string); id != "" {
			trace.SetRequestID("client:" + id)
		}
		c.Request = c.Request.WithContext(requestshape.WithTrace(ctx, trace))
		writer := &shapeWriter{ResponseWriter: c.Writer, capture: requestshape.Capture{Span: trace.Ingress()}}
		c.Writer = writer
		finished := false
		defer func() {
			c.Writer = writer.ResponseWriter
			status := writer.Status()
			writer.capture.Span.Headers(status, requestshape.HTTPTransport(writer.Header().Get("Content-Type")), "")
			terminal := ""
			switch {
			case !finished:
				terminal = "failed"
			case ctx.Err() != nil || status == statusClientClosedRequest:
				terminal = "client_disconnected"
			case writer.failed.Load():
				terminal = "write_failed"
			}
			id, _ := ctx.Value(ctxkey.RequestID).(string)
			if id == "" {
				id = writer.Header().Get("X-Request-ID")
			}
			if id == "" {
				id, _ = ctx.Value(ctxkey.ClientRequestID).(string)
			}
			writer.capture.Span.OpsID(id)
			writer.capture.Finish(terminal)
		}()
		admit(c)
		finished = true
	}
}

func beginRequestStructureLog(c *gin.Context) *requestshape.Trace {
	if (c.Request.Method != http.MethodPost && c.Request.Method != http.MethodPatch) || !requestshape.Enabled() {
		return nil
	}
	key, ok := GetAPIKeyFromContext(c)
	if !ok || key == nil {
		return nil
	}
	var groupID int64
	if key.GroupID != nil {
		groupID = *key.GroupID
	}
	return requestshape.Begin(c.Request, key.UserID, key.ID, groupID, c.FullPath())
}

func scanRequestFields(c *gin.Context, body []byte) (string, bool) {
	contentType := c.GetHeader("Content-Type")
	trace := requestshape.From(c.Request.Context())
	if trace == nil {
		return requestmodel.ConflictingField(contentType, body)
	}
	shape := trace.NewRequestShape()
	field, conflict := requestmodel.ConflictingFieldObserved(contentType, body, shape.ObserveRawField)
	if conflict {
		// The scan stopped early. Discard any content from the ambiguous body.
		shape = requestshape.RequestShape{CaptureState: "partial"}
	}
	trace.Ingress().ScannedRequest(shape, len(body))
	return field, conflict
}

type shapeWriter struct {
	gin.ResponseWriter
	capture requestshape.Capture
	failed  atomic.Bool
}

func (w *shapeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *shapeWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if err == nil && n == len(p) {
		w.capture.Write(p, w.Header().Get("Content-Type"))
	} else {
		w.failed.Store(true)
	}
	return n, err
}

func (w *shapeWriter) WriteString(p string) (int, error) {
	n, err := w.ResponseWriter.WriteString(p)
	if err == nil && n == len(p) {
		w.capture.WriteString(p, w.Header().Get("Content-Type"))
	} else {
		w.failed.Store(true)
	}
	return n, err
}
