package service

import (
	"context"
	"sync/atomic"

	"github.com/Wei-Shaw/sub2api/internal/usagetiming"
)

// OpenAIWSUsageTiming follows one client across account and transport changes.
// Only receiving a new client request resets the clock, never replay or retry.
type OpenAIWSUsageTiming struct {
	current atomic.Pointer[usagetiming.Tracker]
}

func NewOpenAIWSUsageTiming(read usagetiming.WSRead) *OpenAIWSUsageTiming {
	t := &OpenAIWSUsageTiming{}
	t.next(read)
	return t
}

func (h *OpenAIWSIngressHooks) usageTiming() *OpenAIWSUsageTiming {
	if h == nil {
		return nil
	}
	return h.UsageTiming
}

func (t *OpenAIWSUsageTiming) next(read usagetiming.WSRead) {
	if t != nil {
		t.current.Store(usagetiming.NewWS(read))
	}
}

func (t *OpenAIWSUsageTiming) tracker() *usagetiming.Tracker {
	if t == nil {
		return nil
	}
	return t.current.Load()
}

// Context binds slot waits and HTTP bridge dispatches to the same turn.
func (t *OpenAIWSUsageTiming) Context(ctx context.Context) context.Context {
	if t == nil {
		return ctx
	}
	return usagetiming.WithTracker(ctx, t.tracker())
}

func (m *responseStreamTiming) wsContent(event string, message []byte) {
	if m.tracker == nil || m.seen || openAIStreamEventIsMetadata(event) {
		return
	}
	if openAIStreamDataStartsVisibleOutput(openAIWSPayloadStringView(message), event) {
		m.content()
	}
}

func wsUsageSnapshot(t *usagetiming.Tracker, terminal string, disconnected, interrupted bool) *usagetiming.Snapshot {
	t.SetOutcome(usagetiming.StreamOutcome(terminal, disconnected, false, interrupted))
	return t.Snapshot()
}

// The relay writes requests and consumes responses on separate goroutines.
// Publish before WriteFrame so even an immediate response belongs to this
// attempt. Only the response consumer changes the content/flush flags.
type openAIWSRelayTiming struct {
	session      *OpenAIWSUsageTiming
	active       atomic.Pointer[openAIWSRelayAttempt]
	disconnected atomic.Bool
}

type openAIWSRelayAttempt struct {
	responseStreamTiming
	attempt *usagetiming.Attempt
}

func (r *openAIWSRelayTiming) begin(isCreate bool) *usagetiming.Attempt {
	if r == nil || r.session == nil || !isCreate {
		return nil
	}
	t := r.session.tracker()
	a := t.BeginWS()
	r.active.Store(&openAIWSRelayAttempt{responseStreamTiming: responseStreamTiming{tracker: t}, attempt: a})
	return a
}

func (r *openAIWSRelayTiming) end() {
	if current := r.active.Swap(nil); current != nil {
		current.attempt.End()
	}
}

func (r *openAIWSRelayTiming) snapshot(terminal string) *usagetiming.Snapshot {
	// Passthrough settles before the terminal write. When the first content
	// is the terminal itself, leave gateway output unobserved in this snapshot.
	current := r.active.Swap(nil)
	if current == nil {
		return nil
	}
	current.attempt.End()
	return wsUsageSnapshot(current.tracker, terminal, r.disconnected.Load(), false)
}
