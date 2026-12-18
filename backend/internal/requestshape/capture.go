package requestshape

import (
	"bytes"
	"errors"
	"io"
	"sync"
	"unsafe"

	"github.com/MoeForge/moego/ojson"
)

type observedBody struct {
	io.ReadCloser
	capture   Capture
	closeOnce sync.Once
	closeErr  error
}

func (b *observedBody) Read(p []byte) (int, error) {
	// Never lock around the underlying Read. Close must remain able to
	// interrupt a blocked upstream request.
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.capture.Write(p[:n], "")
	}
	if err != nil {
		terminal := ""
		if !errors.Is(err, io.EOF) {
			terminal = errorTerminal(err)
		}
		b.capture.Finish(terminal)
	}
	return n, err
}

func (b *observedBody) Close() error {
	b.closeOnce.Do(func() {
		b.closeErr = b.ReadCloser.Close()
		b.capture.Finish("")
	})
	return b.closeErr
}

// Capture follows one HTTP side. A buffered fragment lives only until its
// data line or JSON value completes. It is never attached to a record.
type Capture struct {
	Span         *Span
	mu           sync.Mutex
	transport    string
	pending      []byte
	skip         bool
	done         bool
	jsonObserved bool
	sniffing     bool
}

const maxFragment = 64 << 10

// WriteString borrows a read-only view of the successfully written data.
// Write copies only fragments and never mutates the caller's buffer.
func (c *Capture) WriteString(p, contentType string) {
	c.Write(unsafe.Slice(unsafe.StringData(p), len(p)), contentType)
}

func (c *Capture) Write(p []byte, contentType string) {
	if len(p) == 0 || c.Span == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.Span.t.run.valid() {
		c.done = true
		c.pending = nil
		return
	}
	if c.done || c.skip && c.transport != "sse" {
		return
	}
	if c.transport == "" {
		c.transport = HTTPTransport(contentType)
		if c.transport == "" {
			p = bytes.TrimLeft(p, " \t\n\r")
			if len(p) == 0 {
				return
			}
			// Even the SSE field name can be split across HTTP reads.
			switch p[0] {
			case '{':
				c.transport = "json"
			case 'd', 'e', 'i', 'r', ':':
				c.transport = "sse"
				c.sniffing = true
			default:
				c.skip = true
				return
			}
		}
	}
	switch c.transport {
	case "json":
		if c.jsonObserved {
			if len(bytes.TrimSpace(p)) != 0 {
				c.partial(nil)
			}
			return
		}
		// Most downstream JSON responses arrive in a single write. A
		// nested object's closing brace may also coincide with a read
		// boundary, so check the document before committing this fast path.
		if !c.skip && len(c.pending) == 0 {
			trimmed := bytes.TrimSpace(p)
			if len(trimmed) == 0 {
				return
			}
			if len(trimmed) <= MaxRequestBytes && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}' && ojson.ValidBytes(trimmed) {
				c.Span.observe(trimmed, true)
				c.jsonObserved = true
				return
			}
		}
		c.buffer(p)
	case "sse":
		for len(p) > 0 {
			line, rest, ok := bytes.Cut(p, []byte{'\n'})
			if !ok {
				c.buffer(p)
				return
			}
			if len(c.pending) > 0 {
				c.buffer(line)
				line = c.pending
			}
			if !c.skip {
				c.line(line)
			}
			c.pending = c.pending[:0]
			c.skip = false
			p = rest
		}
	}
}

func (c *Capture) line(line []byte) {
	if c.sniffing {
		field, _, found := bytes.Cut(line, []byte{':'})
		if found {
			switch string(field) {
			case "", "data", "event", "id", "retry":
				c.sniffing = false
			}
		}
	}
	if data, ok := bytes.CutPrefix(line, []byte("data:")); ok {
		c.Span.Observe(data)
	}
}

func (c *Capture) partial(prefix []byte) {
	s := c.Span
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	s.row.ResponseCaptureState = "partial"
	if c.transport == "sse" {
		if data, ok := bytes.CutPrefix(prefix, []byte("data:")); ok {
			c.sniffing = false
			s.row.ObserveEventPrefix(data)
		}
	}
}

func (c *Capture) buffer(p []byte) {
	if c.skip {
		return
	}
	if len(p) > maxFragment-len(c.pending) {
		c.skip = true
		// Responses may repeat the entire output in the terminal SSE
		// event. Preserve its event type without buffering the rest.
		if c.transport == "sse" && len(c.pending) < prefixBytes {
			c.pending = append(c.pending, p[:prefixBytes-len(c.pending)]...)
		}
		c.partial(c.pending)
		c.pending = nil
		return
	}
	c.pending = append(c.pending, p...)
}

// Finish can run from EOF, cancellation or a concurrent Close. Only the first
// caller may emit the unfinished last line and end the span.
func (c *Capture) Finish(terminal string) {
	if c.Span == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.done {
		return
	}
	c.done = true
	if !c.skip && len(c.pending) > 0 {
		if c.transport == "sse" {
			c.line(c.pending)
		} else {
			c.Span.Observe(c.pending)
		}
	}
	c.pending = nil
	s := c.Span
	s.mu.Lock()
	if !s.ended && !c.sniffing && s.row.ResponseTransport == "" {
		s.row.ResponseTransport = c.transport
	}
	s.mu.Unlock()
	s.End(terminal)
}
