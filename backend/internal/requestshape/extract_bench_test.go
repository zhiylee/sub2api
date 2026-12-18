package requestshape

import (
	"bytes"
	"fmt"
	"testing"
)

func BenchmarkExtractRequest(b *testing.B) {
	for _, count := range []int{32, 512, 2048} {
		each := bytes.Repeat([]byte("a"), (1<<19)/count)
		node := append([]byte(`{"role":"user","content":[{"type":"input_text","text":"`), each...)
		node = append(node, []byte(`"}]}`)...)
		raw := append([]byte("["), bytes.Repeat(append(node, ','), count)...)
		raw[len(raw)-1] = ']'
		payload := append([]byte(`{"model":"gpt-5","input":`), raw...)
		payload = append(payload, '}')
		b.Run(fmt.Sprintf("known-%d", count), func(b *testing.B) {
			for b.Loop() {
				ExtractKnownRequest(payload)
			}
		})
		b.Run(fmt.Sprintf("field-%d", count), func(b *testing.B) {
			for b.Loop() {
				var s RequestShape
				s.ObserveRawField("input", raw)
				s.Finish()
			}
		})
	}
}

func BenchmarkExtractDelta(b *testing.B) {
	var s ResponseShape
	payload := []byte(`{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"hello"}`)
	for b.Loop() {
		s.Observe(payload)
	}
}
