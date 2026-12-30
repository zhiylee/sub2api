package service

import (
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/usagetiming"
	"github.com/stretchr/testify/require"
)

func TestOpenAIWSRelayUsageTimingRetainsTurnAcrossRetry(t *testing.T) {
	session := NewOpenAIWSUsageTiming(time.Now().Add(-time.Hour))
	first := &openAIWSRelayTiming{session: session}
	require.Nil(t, first.begin(false), "control frames are not model requests")
	first.begin(true).WroteWS()
	first.end()

	replay := &openAIWSRelayTiming{session: session}
	replay.begin(true).WroteWS()
	active := replay.active.Load()
	active.wsContent("response.output_text.delta", []byte(`{"delta":""}`))
	active.flushed()
	require.Nil(t, active.tracker.Snapshot().GatewayFirstOutputMs)
	active.wsContent("response.output_item.added", []byte(`{"item":{"type":"function_call","arguments":"{}"}}`))
	active.flushed()

	// The final snapshot must refer to this dispatch even if admission has
	// already moved the session to its next turn.
	session.next(time.Now())
	completed := replay.snapshot("response.completed")
	require.Equal(t, new(usagetiming.Completed), completed.StreamOutcome)
	require.Equal(t, int16(2), *completed.UpstreamAttemptCount)
	require.NotNil(t, completed.PriorAttemptsMs)
	require.NotNil(t, completed.UpstreamFirstOutputMs)
	require.GreaterOrEqual(t, *completed.GatewayFirstOutputMs, int(time.Hour.Milliseconds()))
	require.Nil(t, session.tracker().Snapshot())

	replay.begin(true).WroteWS()
	replay.active.Load().wsContent("response.completed", []byte(`{"response":{"output":[{"result":"image"}]}}`))
	terminalOnly := replay.snapshot("response.completed")
	require.Equal(t, int16(1), *terminalOnly.UpstreamAttemptCount)
	require.NotNil(t, terminalOnly.UpstreamFirstOutputMs)
	require.Nil(t, terminalOnly.GatewayFirstOutputMs, "the terminal write has not occurred at settlement")
}
