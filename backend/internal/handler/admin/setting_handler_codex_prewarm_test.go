package admin

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUpdateSettingsRejectCodexPrewarm(t *testing.T) {
	const key = service.SettingKeyRejectCodexPrewarm
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{service.SettingKeyOpenAITTFTMode: service.OpenAITTFTModeVisible})
	update := func(fields map[string]any, want bool) {
		t.Helper()
		rec := doUpdateSettings(t, h, fields, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, strconv.FormatBool(want), repo.values[key])
		var body struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.Equal(t, want, body.Data[key])
		require.Equal(t, service.OpenAITTFTModeVisible, body.Data[service.SettingKeyOpenAITTFTMode])
	}

	update(map[string]any{key: true}, true)
	update(map[string]any{"site_name": "Example Gateway"}, true)
	invalid := doUpdateSettings(t, h, map[string]any{key: "false"}, nil)
	require.Equal(t, http.StatusBadRequest, invalid.Code)
	require.Equal(t, "true", repo.values[key])
	update(map[string]any{key: false}, false)
}

func TestSettingsAuditTracksRejectCodexPrewarm(t *testing.T) {
	before := &service.SystemSettings{}
	after := &service.SystemSettings{RejectCodexPrewarm: true}
	require.Contains(t, diffSettings(before, after, nil, nil, UpdateSettingsRequest{}), service.SettingKeyRejectCodexPrewarm)
	require.NotContains(t, diffSettings(after, after, nil, nil, UpdateSettingsRequest{}), service.SettingKeyRejectCodexPrewarm)
}
