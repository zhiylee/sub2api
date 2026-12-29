package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsCodexPrewarm(t *testing.T) {
	const marker = `{"request_kind":"prewarm"}`
	const warmup = `{"type":"response.create","generate":false}`
	for _, tc := range []struct {
		name   string
		header string
		frame  string
		reject bool
	}{
		{"handshake", marker, warmup, true},
		{"frame with tools", "", `{"type":"response.create","generate":false,"client_metadata":{"x-codex-turn-metadata":"{\"request_kind\":\"prewarm\"}"},"input":[{"type":"additional_tools"}]}`, true},
		{"explicit turn overrides handshake", marker, `{"type":"response.create","generate":false,"client_metadata":{"x-codex-turn-metadata":"{\"request_kind\":\"turn\"}"}}`, false},
		{"no Codex marker", "", warmup, false},
		{"malformed metadata", "{", warmup, false},
		{"normal turn", marker, `{"type":"response.create","input":[]}`, false},
		{"generate true", marker, `{"type":"response.create","generate":true}`, false},
		{"generate string", marker, `{"type":"response.create","generate":"false"}`, false},
		{"continuation", marker, `{"type":"response.create","generate":false,"previous_response_id":"resp_real"}`, false},
		{"other event", marker, `{"type":"session.update","generate":false}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newOpenAIWSExecutionScopeTestContext(map[string]string{openAIWSTurnMetadataHeader: tc.header})
			require.Equal(t, tc.reject, isCodexPrewarm(c, []byte(tc.frame)))
		})
	}
}

func TestGlobalCodexPrewarmPolicy(t *testing.T) {
	const warmup = `{"type":"response.create","generate":false}`
	c := newOpenAIWSExecutionScopeTestContext(map[string]string{openAIWSTurnMetadataHeader: `{"request_kind":"prewarm"}`})
	for _, value := range []string{"", "false", "true", "invalid"} {
		t.Run("stored="+value, func(t *testing.T) {
			resetGatewayForwardingSettingsCacheForTest(t)
			repo := &gatewayTTLSettingRepo{data: map[string]string{SettingKeyRejectCodexPrewarm: value}}
			svc := &OpenAIGatewayService{settingService: NewSettingService(repo, nil)}
			require.Equal(t, value == "true", svc.ShouldRejectCodexPrewarm(c, []byte(warmup)))
			require.Equal(t, value == "true", svc.ShouldRejectCodexPrewarm(c, []byte(warmup)), "cache hit")
			require.False(t, svc.ShouldRejectCodexPrewarm(c, []byte(`{"type":"response.create","input":[]}`)))
		})
	}
}
