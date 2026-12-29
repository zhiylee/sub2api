package service

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func promptCacheCompatResponse(t *testing.T, itemTokens, hit, instructions int) io.ReadCloser {
	t.Helper()
	fields := ""
	if instructions >= 0 {
		fields = fmt.Sprintf(`"request_fields":{"instructions":{"input_tokens":%d,"cached_tokens":0}},`, instructions)
	}
	usage := fmt.Sprintf(`{"input_tokens":%d,"output_tokens":5,"input_tokens_details":{"cached_tokens":%d},"attribution":{%s"items":[{"input_tokens":%d,"cached_tokens":%d}]}}`,
		itemTokens+max(instructions, 0), hit, fields, itemTokens, hit)
	event, err := sjson.SetRaw(strings.TrimPrefix(promptCacheCompleted, "data: "), "response.usage", usage)
	require.NoError(t, err)
	require.True(t, gjson.Valid(event))
	return io.NopCloser(strings.NewReader("data: " + event + "\n\n"))
}

func TestOpenAIPromptCacheProbeCompat(t *testing.T) {
	for _, tc := range []struct {
		name             string
		emptyInstruction [3]int
		emptyHit         [3]int
		want             string
	}{
		{"stable hits", [3]int{0, 0, 0}, [3]int{0, 3328, 3328}, "disable"},
		{"injected instructions", [3]int{3500, 3500, 3500}, [3]int{0, 3328, 3328}, "enable"},
		{"missing instructions attribution", [3]int{-1, -1, -1}, [3]int{0, 3328, 3328}, "inconclusive"},
		{"mixed instructions", [3]int{3500, 0, 3500}, [3]int{0, 3328, 3328}, "inconclusive"},
		{"empty arm cache miss", [3]int{0, 0, 0}, [3]int{0, 3328, 0}, "inconclusive"},
		{"empty arm cache regression", [3]int{0, 0, 0}, [3]int{0, 3200, 3200}, "inconclusive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, account, upstream := newPromptCacheTest([]string{"other"})
			account.Extra[OpenAIPromptCacheLegacyCompatExtraKey] = false
			for i, hit := range [...]int{0, 3328, 3328} {
				upstream.responses[2*i].Body = promptCacheCompatResponse(t, 3500+16*i, tc.emptyHit[i], tc.emptyInstruction[i])
				upstream.responses[2*i+1].Body = promptCacheCompatResponse(t, 3500+16*i, hit, 11)
			}
			result := testPromptCacheSSE(t.Context(), svc, "compat", "")
			require.Contains(t, result, `"type":"test_complete"`)
			require.Contains(t, result, `"recommendation":"`+tc.want+`"`)
			require.Contains(t, result, `"legacy_compat":false`)
			require.Equal(t, 3, strings.Count(result, `"arm":"empty"`))
			require.Equal(t, 3, strings.Count(result, `"arm":"short"`))
			require.Equal(t, 6, strings.Count(result, `"rule":"reuse_developer"`))
			require.Equal(t, []string{"other"}, openAIPromptCacheModels(account))
			require.False(t, openAIPromptCacheLegacyCompat(account))
			require.Len(t, upstream.bodies, 6)
			emptySession := gjson.GetBytes(upstream.bodies[0], "prompt_cache_key").String()
			shortSession := gjson.GetBytes(upstream.bodies[1], "prompt_cache_key").String()
			require.NotEmpty(t, emptySession)
			require.NotEmpty(t, shortSession)
			require.NotEqual(t, emptySession, shortSession)
			for i := range 3 {
				empty := gjson.ParseBytes(upstream.bodies[2*i])
				short := gjson.ParseBytes(upstream.bodies[2*i+1])
				require.Equal(t, `""`, empty.Get("instructions").Raw)
				require.Equal(t, openAIPromptCacheInstructions, short.Get("instructions").Str)
				require.Equal(t, emptySession, empty.Get("prompt_cache_key").Str)
				require.Equal(t, shortSession, short.Get("prompt_cache_key").Str)
				require.Equal(t, empty.Get("input").Raw, short.Get("input").Raw)
				require.Equal(t, "developer", empty.Get("input.0.role").Str)
				require.Equal(t, openAIPromptCacheTemplate("gpt-6.3-astra"), promptCacheMessageText(empty.Get("input.0")))
			}
		})
	}
}

func TestOpenAIPromptCacheProbeCompatStopsOnFailure(t *testing.T) {
	svc, _, upstream := newPromptCacheTest(nil)
	upstream.responses[2].StatusCode = 429
	result := testPromptCacheSSE(t.Context(), svc, "compat", "")
	require.Contains(t, result, `"type":"error"`)
	require.Contains(t, result, "upstream HTTP 429")
	require.NotContains(t, result, "recommendation")
	require.Len(t, upstream.bodies, 3)
}

func TestOpenAIPromptCacheProbeCompatNeedsTemplate(t *testing.T) {
	svc, account, upstream := newPromptCacheTest(nil)
	account.Extra["openai_passthrough"] = true
	result := testPromptCacheSSE(t.Context(), svc, "compat", "")
	require.Contains(t, result, "no built-in Codex template")
	require.NotContains(t, result, "recommendation")
	require.Empty(t, upstream.bodies)
}

func TestOpenAIPromptCacheProbeSaveCompat(t *testing.T) {
	svc, account, upstream := newPromptCacheTest([]string{"other"})
	rule := map[string]any{"limit_percent": 91, "min_margin_percent": 15}
	subsidies := map[string]any{"other": rule}
	account.Extra[OpenAICacheSubsidyExtraKey] = map[string]any{"other": rule, "gpt-6.3-astra": rule}
	info, err := inspectPromptCacheModel(account, "alias")
	require.NoError(t, err)
	require.True(t, info.LegacyCompat)
	save := func(version string, enabled bool, compat *bool) (*OpenAIPromptCacheSettings, error) {
		return svc.UpdateOpenAIPromptCacheModel(t.Context(), account.ID, "alias", info.FinalModel, version, enabled, compat)
	}

	first, err := save(info.Version, true, new(false))
	require.NoError(t, err)
	require.False(t, first.LegacyCompat)
	require.Equal(t, []string{"other", "gpt-6.3-astra"}, first.Models)
	require.Equal(t, subsidies, first.Subsidies)
	require.Equal(t, subsidies, account.Extra[OpenAICacheSubsidyExtraKey])
	_, err = save(info.Version, true, new(true))
	require.ErrorIs(t, err, ErrPromptCacheSettingsChanged)

	for _, action := range []string{"saved", "on"} {
		require.Contains(t, testPromptCacheSSE(t.Context(), svc, action, "dev"), `"type":"test_complete"`)
	}
	for _, body := range upstream.bodies {
		require.Equal(t, `""`, gjson.GetBytes(body, "instructions").Raw)
	}

	second, err := save(first.Version, true, new(true))
	require.NoError(t, err)
	require.NotEqual(t, first.Version, second.Version)
	require.True(t, second.LegacyCompat)
	require.Equal(t, first.Models, second.Models)
	require.Equal(t, subsidies, account.Extra[OpenAICacheSubsidyExtraKey])
	current, err := inspectPromptCacheModel(account, "alias")
	require.NoError(t, err)
	require.Equal(t, current.Version, second.Version)

	_, err = save(first.Version, false, nil)
	require.ErrorIs(t, err, ErrPromptCacheSettingsChanged)
	third, err := save(second.Version, true, new(false))
	require.NoError(t, err)
	removed, err := save(third.Version, false, nil)
	require.NoError(t, err)
	require.False(t, removed.LegacyCompat)
	require.Equal(t, []string{"other"}, removed.Models)
	require.Equal(t, subsidies, account.Extra[OpenAICacheSubsidyExtraKey])
}
