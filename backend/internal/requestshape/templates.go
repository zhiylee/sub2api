package requestshape

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
)

// To resolve a version, enumerate these bundled texts at the gateway's
// revision and match the first eight SHA-256 bytes. Only the gateway's
// built-ins are hashed, once at startup. Models can share identical text.
var instructionTemplates = func() map[int]map[string]string {
	byLength := make(map[int]map[string]string)
	for _, model := range []string{
		"gpt-6.3-astra", "gpt-6.2-astra", "gpt-6.2-sol",
		"gpt-6.1-sol", "gpt-6.1-terra", "gpt-6-astra", "gpt-6-sol", "gpt-6-luna",
		"gpt-5.6", "gpt-5.5", "gpt-5.2", "gpt-5.1", "gpt-5-codex",
	} {
		raw := openai.CodexBaseInstructionsForModel(model)
		// The models manifest preserves the original. Gateway synthesis
		// and prompt caching inject the trimmed form.
		for _, text := range []string{raw, strings.TrimSpace(raw)} {
			if text == "" {
				continue
			}
			if byLength[len(text)] == nil {
				byLength[len(text)] = make(map[string]string)
			}
			sum := sha256.Sum256([]byte(text))
			byLength[len(text)][text] = "codex:sha256:" + hex.EncodeToString(sum[:8])
		}
	}
	return byLength
}()

func instructionTemplate(text string) string {
	return instructionTemplates[len(text)][text]
}

// A client can split a single template across several text blocks. Compare
// them in place, preserving every space and separator.
func instructionPartsTemplate(parts []instructionPart, size int) string {
	for text, id := range instructionTemplates[size] {
		for _, part := range parts {
			suffix, ok := strings.CutPrefix(text, *part.Text)
			if !ok {
				break
			}
			text = suffix
		}
		if text == "" {
			return id
		}
	}
	return ""
}
