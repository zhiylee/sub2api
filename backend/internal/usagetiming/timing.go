// Package usagetiming records one gateway request or one WebSocket turn.
// It never retains a request, its body, or a list of previous attempts.
package usagetiming

import (
	"context"
	"math"
	"sync"
	"time"
)

const (
	Completed int16 = iota + 1
	Interrupted
	UpstreamFailed
	ClientDisconnected
)

func StreamOutcome(terminal string, disconnected, failed, interrupted bool) int16 {
	if disconnected {
		return ClientDisconnected
	}
	if failed {
		return UpstreamFailed
	}
	switch terminal {
	case "response.failed", "error":
		return UpstreamFailed
	case "response.incomplete", "response.cancelled", "response.canceled":
		return Interrupted
	case "response.completed", "response.done", "[DONE]":
		return Completed
	}
	if interrupted {
		return Interrupted
	}
	return 0
}

// Snapshot is immutable once handed to the usage worker. A nil field means
// unobserved, while zero is a real measurement (including a sub-ms interval).
type Snapshot struct {
	IngressBodyBytes      *int64 `json:"ingress_body_bytes,omitempty"`
	IngressReadMs         *int   `json:"ingress_read_ms,omitempty"`
	SlotWaitMs            *int   `json:"slot_wait_ms,omitempty"`
	PriorAttemptsMs       *int   `json:"prior_attempts_ms,omitempty"`
	UpstreamAcquireMs     *int   `json:"upstream_acquire_ms,omitempty"`
	UpstreamWriteMs       *int   `json:"upstream_write_ms,omitempty"`
	UpstreamFirstOutputMs *int   `json:"upstream_first_output_ms,omitempty"`
	GatewayFirstOutputMs  *int   `json:"gateway_first_output_ms,omitempty"`
	UpstreamAttemptCount  *int16 `json:"upstream_attempt_count,omitempty"`
	StreamOutcome         *int16 `json:"stream_outcome,omitempty"`
}

type contextKey struct{}

func WithTracker(ctx context.Context, t *Tracker) context.Context {
	return context.WithValue(ctx, contextKey{}, t)
}

func From(ctx context.Context) *Tracker {
	if ctx == nil {
		return nil
	}
	t, _ := ctx.Value(contextKey{}).(*Tracker)
	return t
}

// CopyForUsage detaches the scalar measurements from the mutable request
// before queueing, then carries that same snapshot to the worker's context.
func CopyForUsage(parent, base context.Context) context.Context {
	if s := ForUsage(parent); s != nil {
		return context.WithValue(base, contextKey{}, s)
	}
	return base
}

func ForUsage(ctx context.Context) *Snapshot {
	if ctx != nil {
		switch v := ctx.Value(contextKey{}).(type) {
		case *Snapshot:
			return v
		case *Tracker:
			return v.Snapshot()
		}
	}
	return nil
}

type Tracker struct {
	mu                              sync.Mutex // also guards transport callbacks on Attempt
	start, readEnd, output, flushed time.Time
	bodyBytes                       int64
	read, wait, prior               time.Duration
	waitUnknown, priorUnknown       bool
	count                           int
	last                            *Attempt
	outcome                         int16
}

type Attempt struct {
	t               *Tracker
	start, end      time.Time
	get, got, wrote time.Time
	invalid         bool
}

func NewHTTP() *Tracker { return &Tracker{start: time.Now()} }

// WSRead travels with the received message until it is accepted as a new turn.
// Do not retain the payload or start a turn for a control message.
type WSRead struct {
	StartedAt, CompletedAt time.Time
	Bytes                  int
}

func NewWS(r WSRead) *Tracker {
	return &Tracker{
		start: r.StartedAt, readEnd: r.CompletedAt,
		read: r.CompletedAt.Sub(r.StartedAt), bodyBytes: int64(r.Bytes),
	}
}

func (t *Tracker) ReadBody(start time.Time, size int) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.readEnd.IsZero() {
		t.readEnd = time.Now()
		t.bodyBytes, t.read = int64(size), t.readEnd.Sub(start)
	}
}

func (t *Tracker) Wait(start time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.last != nil && (t.last.end.IsZero() || start.Before(t.last.end)) {
		t.waitUnknown = true
	}
	t.wait += time.Since(start)
}

func (t *Tracker) begin(start time.Time, ws bool) *Attempt {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if a := t.last; a != nil {
		if a.end.IsZero() || a.end.After(start) || a.end.Before(a.start) {
			t.priorUnknown = true
		} else {
			t.prior += a.end.Sub(a.start)
		}
	}
	t.count++
	t.last = &Attempt{t: t, start: start}
	if ws {
		// A WS write uses an already acquired connection.
		t.last.got = start
	}
	t.output, t.flushed, t.outcome = time.Time{}, time.Time{}, 0
	return t.last
}

func (t *Tracker) BeginWS() *Attempt {
	if t == nil {
		return nil
	}
	return t.begin(time.Now(), true)
}

func (a *Attempt) WroteWS() {
	if a == nil {
		return
	}
	a.t.mu.Lock()
	defer a.t.mu.Unlock()
	a.wrote = time.Now()
}

func (a *Attempt) End() {
	if a == nil {
		return
	}
	a.t.mu.Lock()
	defer a.t.mu.Unlock()
	if a.end.IsZero() {
		a.end = time.Now()
	}
}

func (t *Tracker) FirstOutput() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.output.IsZero() {
		t.output = time.Now()
	}
}

func (t *Tracker) Flushed() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.flushed.IsZero() && !t.output.IsZero() {
		t.flushed = time.Now()
	}
}

func (t *Tracker) SetOutcome(outcome int16) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.outcome = outcome
	t.mu.Unlock()
}

func ms(d time.Duration) *int {
	if d < 0 || d.Milliseconds() > math.MaxInt32 {
		return nil
	}
	n := int(d.Milliseconds())
	return &n
}

func (t *Tracker) Snapshot() *Snapshot {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.readEnd.IsZero() && t.last == nil && t.output.IsZero() && t.outcome == 0 && t.wait == 0 {
		return nil
	}
	s := &Snapshot{}
	if !t.readEnd.IsZero() {
		n := t.bodyBytes
		s.IngressBodyBytes, s.IngressReadMs = &n, ms(t.read)
	}
	if !t.waitUnknown {
		s.SlotWaitMs = ms(t.wait)
	}
	if t.outcome != 0 {
		outcome := t.outcome
		s.StreamOutcome = &outcome
	}
	if !t.flushed.IsZero() && !t.start.IsZero() {
		s.GatewayFirstOutputMs = ms(t.flushed.Sub(t.start))
	}
	a := t.last
	if a == nil {
		return s
	}
	if t.count <= math.MaxInt16 {
		count := int16(t.count)
		s.UpstreamAttemptCount = &count
	}
	if !t.priorUnknown {
		s.PriorAttemptsMs = ms(t.prior)
	}
	if a.invalid || a.got.IsZero() {
		return s
	}
	if !a.get.IsZero() {
		s.UpstreamAcquireMs = ms(a.got.Sub(a.get))
	}
	if a.wrote.IsZero() {
		return s
	}
	s.UpstreamWriteMs = ms(a.wrote.Sub(a.got))
	if !t.output.IsZero() {
		s.UpstreamFirstOutputMs = ms(t.output.Sub(a.wrote))
		// Check before truncating. Concurrent work must not turn into a
		// negative residual or a misleading breakdown in the UI.
		if !t.flushed.IsZero() && !a.get.IsZero() &&
			t.read+t.wait+t.prior+t.output.Sub(a.get) > t.flushed.Sub(t.start) {
			s.PriorAttemptsMs = nil
		}
	}
	return s
}
