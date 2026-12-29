package requestshape

import (
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/stretchr/testify/require"
)

func TestInstructionTemplate(t *testing.T) {
	for _, model := range append(openai.DefaultModelIDs(), "gpt-5.1", "gpt-5-codex") {
		raw := openai.CodexBaseInstructionsForModel(model)
		require.NotEmpty(t, instructionTemplate(raw), model)
		require.NotEmpty(t, instructionTemplate(strings.TrimSpace(raw)), model)
	}

	raw := openai.CodexBaseInstructionsForModel("gpt-6.2-astra")
	require.Equal(t, "codex:sha256:aa47d2dee261594c", instructionTemplate(raw))
	require.Equal(t, "codex:sha256:6c8bdad0f92784f9", instructionTemplate(strings.TrimSpace(raw)))
	require.Equal(t, instructionTemplate(raw), instructionTemplate(openai.CodexBaseInstructionsForModel("gpt-6.2-sol")))
	for _, custom := range []string{"", "SECRET", " " + raw, raw + "\n", raw + "SECRET", "X" + raw[1:]} {
		require.Empty(t, instructionTemplate(custom))
	}
}
