package requestshape

import "encoding/json"

const (
	maxInstructionBytes = 64 << 10
	// shape_data is escaped again in the 4 MB HTTP batch. Leave room for
	// request and response structures even with many escaped instructions.
	maxInstructionJSON = 1 << 20
)

func instructionField(key string) bool {
	switch key {
	case "instructions", "system", "systemInstruction", "system_instruction", "input", "messages", "contents":
		return true
	}
	return false
}

// One entry per instruction. Indexes refer to the original message and
// content arrays, including skipped media and non-text blocks.
type instruction struct {
	Field    string            `json:"field"`
	Index    *int              `json:"index,omitempty"`
	Text     *string           `json:"text,omitempty"`
	Template string            `json:"template,omitempty"`
	Parts    []instructionPart `json:"parts,omitempty"`
	Omitted  string            `json:"omitted,omitempty"`
}

type instructionPart struct {
	Index    int     `json:"index"`
	Text     *string `json:"text,omitempty"`
	Template string  `json:"template,omitempty"`
}

func instructionBlockText(block requestValue, gemini bool) (string, bool) {
	typ := block.get("type")
	plainGeminiPart := gemini && !typ.raw.Exists() && typ.decoded == nil
	if !plainGeminiPart && typ.text() != "text" && typ.text() != "input_text" {
		return "", false
	}
	thought := block.get("thought")
	if block.get("role").text() != "" || thought.raw.Bool() || thought.decoded == true {
		return "", false
	}
	text := block.get("text")
	return text.text(), valueKind(text) == "string"
}

func (entry *instruction) readParts(content requestValue, gemini bool) bool {
	n, size := 0, 0
	content.elements(func(block requestValue) bool {
		if text, ok := instructionBlockText(block, gemini); ok {
			size += len(text)
			if size > maxInstructionBytes {
				entry.Parts = nil
				entry.Omitted = "too_large"
				return false
			}
			entry.Parts = append(entry.Parts, instructionPart{Index: n, Text: &text})
		}
		n++
		return true
	})
	if len(entry.Parts) == 0 {
		return entry.Omitted != ""
	}
	if len(entry.Parts) == n {
		if id := instructionPartsTemplate(entry.Parts, size); id != "" {
			entry.Template = id
			entry.Parts = nil
			return true
		}
	}
	for i := range entry.Parts {
		part := &entry.Parts[i]
		if id := instructionTemplate(*part.Text); id != "" {
			part.Template, part.Text = id, nil
		}
	}
	return true
}

// Only called on complete, structurally bounded subtrees. Encode while the
// request buffer is still valid. Never queue a borrowed string or raw block.
func (s *RequestShape) addInstruction(field string, index int, content requestValue, gemini bool) {
	if s.fields["instruction_data_omitted"] != nil {
		return
	}
	entry := instruction{Field: field}
	if index >= 0 {
		entry.Index = &index
	}
	switch valueKind(content) {
	case "string":
		text := content.text()
		if len(text) > maxInstructionBytes {
			entry.Omitted = "too_large"
		} else if entry.Template = instructionTemplate(text); entry.Template == "" {
			entry.Text = &text
		}
	case "array":
		if !entry.readParts(content, gemini) {
			return
		}
	default:
		return
	}

	data := s.structures["instruction_data"]
	row, err := json.Marshal(entry)
	if err != nil || len(data)+len(row)+2 > maxInstructionJSON {
		s.fields["instruction_data_omitted"] = "record_limit"
		return
	}
	if len(data) == 0 {
		data = append(data, '[')
	} else {
		data = append(data, ',')
	}
	s.structures["instruction_data"] = append(data, row...)
}
