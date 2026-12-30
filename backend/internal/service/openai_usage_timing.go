package service

import (
	"context"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/usagetiming"
)

// The TTFT policy may commit a structural event well before actual content.
// Observe the existing writer without changing when it flushes. All methods
// are called by the stream consumer, never by the scanner goroutine.
type responseStreamTiming struct {
	tracker       *usagetiming.Tracker
	seen, pending bool
}

func (m *responseStreamTiming) content() {
	if m.tracker != nil && !m.seen {
		m.seen, m.pending = true, true
		m.tracker.FirstOutput()
	}
}

func (m *responseStreamTiming) flushed() {
	if m.pending {
		m.tracker.Flushed()
		m.pending = false
	}
}

func (m *responseStreamTiming) finish(ctx context.Context, terminal string, disconnected, failed bool) {
	if m.tracker != nil {
		disconnected = disconnected || errors.Is(ctx.Err(), context.Canceled)
		m.tracker.SetOutcome(usagetiming.StreamOutcome(terminal, disconnected, failed, terminal == ""))
	}
}
