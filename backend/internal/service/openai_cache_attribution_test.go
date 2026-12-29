package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// 多轮实测中的一轮，保留 token 计数，替换上游标识。
const cacheAttributionSample = `{"input_tokens":8648,"input_tokens_details":{"cached_tokens":6941},"output_tokens":5,"total_tokens":8653,"attribution":{
  "items":{
    "a.b":{"input_tokens":4130,"cached_tokens":4130},
    "c:d":{"input_tokens":3475,"cached_tokens":3475},
    "z":{"input_tokens":294,"cached_tokens":294},
    "b":{"input_tokens":474,"cached_tokens":474},
    "123":{"input_tokens":56,"cached_tokens":56},
    "#":{"input_tokens":175,"cached_tokens":147},
    "f":{"input_tokens":12,"cached_tokens":0},
    "g":{"input_tokens":7,"cached_tokens":0},
    "h":{"input_tokens":12,"cached_tokens":0},
    "i":{"input_tokens":2,"cached_tokens":0}
  },
  "request_fields":{"instructions":{"input_tokens":11,"cached_tokens":0}}
}}`

func TestOpenAICacheAttributionSample(t *testing.T) {
	usage := gjson.GetBytes([]byte(`{"response":{"usage":`+cacheAttributionSample+`}}`), "response.usage")
	a := parseOpenAICacheAttribution(usage)
	require.Equal(t, "valid", a.Status)
	require.Equal(t, 8648, a.InputTokens)
	require.Equal(t, 6941, a.CachedTokens)
	require.Equal(t, 8576, *a.AttributedCachedTokens)
	require.Equal(t, 11, *a.InstructionsTokens)
	require.Zero(t, *a.InstructionsCachedTokens)

	var checked []int
	billed := a.subsidizedCachedTokens(openAICacheSubsidy{limitPercent: 91}, func(n int) bool {
		checked = append(checked, n)
		return true
	})
	require.Equal(t, []int{7605}, checked)
	require.Equal(t, 7605, billed)
	result, err := a.rewriteUsage(usage, billed)
	require.NoError(t, err)
	want := strings.NewReplacer("6941", "7605", `"cached_tokens":294`, `"cached_tokens":0`,
		`"cached_tokens":474`, `"cached_tokens":0`, `"cached_tokens":56`, `"cached_tokens":0`,
		`"cached_tokens":147`, `"cached_tokens":0`).Replace(cacheAttributionSample)
	require.Equal(t, want, result)

	for _, tc := range []struct{ percent, affordable, want int }{
		{80, 8576, 6941}, {91, 7604, 6941}, {100, 7605, 7605}, {100, 8350, 7899},
		{100, 8500, 8429}, {100, 8576, 8576}, {0, 8576, 6941}, {101, 8576, 6941},
	} {
		billed := a.subsidizedCachedTokens(openAICacheSubsidy{limitPercent: tc.percent}, func(n int) bool {
			require.Greater(t, n, a.CachedTokens)
			return n <= tc.affordable
		})
		require.Equal(t, tc.want, billed)
		result, err := a.rewriteUsage(usage, billed)
		require.NoError(t, err)
		parsed := parseOpenAICacheAttribution(gjson.Parse(result))
		require.Equal(t, "valid", parsed.Status)
		require.Equal(t, billed, parsed.CachedTokens)
		require.Equal(t, billed, *parsed.AttributedCachedTokens)
	}
	require.Equal(t, 6941, a.subsidizedCachedTokens(openAICacheSubsidy{limitPercent: 91}, nil))
	_, err = a.rewriteUsage(usage, 8577)
	require.Error(t, err)
}

func TestOpenAICacheAttributionWireOrder(t *testing.T) {
	usage := gjson.Parse(`{"attribution":{"request_fields":{"instructions":{"input_tokens":20,"cached_tokens":20},"tools":{"input_tokens":12,"cached_tokens":12}},"extra":"keep","items":[{"id":"abc","input_tokens":68,"cached_tokens":64,"foo":true}]},"input_tokens":100,"input_tokens_details":{"cached_tokens":21}}`)
	a := parseOpenAICacheAttribution(usage)
	require.Equal(t, 32, a.subsidizedCachedTokens(openAICacheSubsidy{limitPercent: 32}, func(int) bool { return true }))
	require.Equal(t, 21, a.subsidizedCachedTokens(openAICacheSubsidy{limitPercent: 21}, func(int) bool { t.Fatal("already at cap"); return true }))
	raw, err := a.rewriteUsage(usage, 21)
	require.NoError(t, err)
	require.Equal(t, strings.NewReplacer(`"cached_tokens":12`, `"cached_tokens":1`, `"cached_tokens":64`, `"cached_tokens":0`).Replace(usage.Raw), raw)
	raw, err = a.rewriteUsage(usage, 32)
	require.NoError(t, err)
	require.Equal(t, strings.NewReplacer(`"cached_tokens":21`, `"cached_tokens":32`, `"cached_tokens":64`, `"cached_tokens":0`).Replace(usage.Raw), raw)
}

func TestOpenAICacheAttributionRequestFieldsIndependentOfItemPrefix(t *testing.T) {
	const fields = `"request_fields":{"instructions":{"input_tokens":10,"cached_tokens":0},"tools":{"input_tokens":20,"cached_tokens":20}}`
	const items = `"items":{"a":{"input_tokens":40,"cached_tokens":25},"b":{"input_tokens":30,"cached_tokens":30}}`
	for _, groups := range []string{fields + "," + items, items + "," + fields} {
		usage := gjson.Parse(`{"input_tokens":100,"input_tokens_details":{"cached_tokens":21},"attribution":{` + groups + `}}`)
		a := parseOpenAICacheAttribution(usage)
		require.Equal(t, 75, *a.AttributedCachedTokens)
		billed := a.subsidizedCachedTokens(openAICacheSubsidy{limitPercent: 91}, func(int) bool { return true })
		require.Equal(t, 45, billed)
		raw, err := a.rewriteUsage(usage, billed)
		require.NoError(t, err)
		require.Equal(t, "25", gjson.Get(raw, "attribution.items.a.cached_tokens").Raw)
		require.Equal(t, "0", gjson.Get(raw, "attribution.items.b.cached_tokens").Raw)
		require.Equal(t, "20", gjson.Get(raw, "attribution.request_fields.tools.cached_tokens").Raw)
	}
}

func TestOpenAICacheAttributionZero(t *testing.T) {
	usage := gjson.Parse(`{"input_tokens":0,"attribution":{"items":[{"input_tokens":0,"cached_tokens":0}]},"input_tokens_details":{"cached_tokens":0}}`)
	a := parseOpenAICacheAttribution(usage)
	require.Equal(t, "valid", a.Status)
	require.Zero(t, *a.AttributedCachedTokens)
	require.Nil(t, a.InstructionsTokens)
	require.Zero(t, a.subsidizedCachedTokens(openAICacheSubsidy{limitPercent: 91}, func(int) bool { return true }))
	raw, err := a.rewriteUsage(usage, 0)
	require.NoError(t, err)
	require.Equal(t, usage.Raw, raw)
}

func TestOpenAICacheAttributionInvalid(t *testing.T) {
	for _, tc := range []struct{ name, before, after, status string }{
		{"missing", `"attribution"`, `"other"`, "missing"},
		{"missing summary", `"cached_tokens":6941`, "", "invalid"},
		{"summary overflow", "6941", "9999", "invalid"},
		{"total absent", `"input_tokens":8648,`, "", "invalid"},
		{"negative", "6941", "-1", "invalid"},
		{"fractional", `"cached_tokens":294`, `"cached_tokens":1.5`, "invalid"},
		{"overflow", "8648", "9999999999999999999999", "invalid"},
		{"missing part", `"cached_tokens":294`, `"unrelated":0`, "invalid"},
		{"cached exceeds input", `"cached_tokens":294`, `"cached_tokens":295`, "invalid"},
		{"partial sum", "8648", "8649", "input_mismatch"},
		{"excess sum", "8648", "8647", "input_mismatch"},
		{"lower cached", "6941", "8577", "cached_mismatch"},
		{"invalid fields", `"request_fields":{`, `"request_fields":[],"extra":{`, "invalid"},
		{"repeated instructions", `"instructions":`, `"instructions":{"input_tokens":0,"cached_tokens":0},"instructions":`, "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			usage := gjson.Parse(strings.Replace(cacheAttributionSample, tc.before, tc.after, 1))
			require.True(t, gjson.Valid(usage.Raw))
			a := parseOpenAICacheAttribution(usage)
			require.Equal(t, tc.status, a.Status)
			if tc.status == "cached_mismatch" {
				require.Equal(t, 8576, *a.AttributedCachedTokens)
			} else {
				require.Nil(t, a.AttributedCachedTokens)
			}
			require.Equal(t, a.CachedTokens, a.subsidizedCachedTokens(openAICacheSubsidy{limitPercent: 100}, func(int) bool { return true }))
			raw, err := a.rewriteUsage(usage, a.CachedTokens)
			require.NoError(t, err)
			require.True(t, gjson.Valid(raw))
			require.False(t, gjson.Get(raw, "attribution").Exists())
			require.Equal(t, usage.Get("input_tokens_details").Raw, gjson.Get(raw, "input_tokens_details").Raw)
		})
	}
}

func BenchmarkOpenAICacheAttribution(b *testing.B) {
	usage := gjson.Parse(cacheAttributionSample)
	b.ReportAllocs()
	for b.Loop() {
		a := parseOpenAICacheAttribution(usage)
		billed := a.subsidizedCachedTokens(openAICacheSubsidy{limitPercent: 91}, func(int) bool { return true })
		if _, err := a.rewriteUsage(usage, billed); err != nil {
			b.Fatal(err)
		}
	}
}
