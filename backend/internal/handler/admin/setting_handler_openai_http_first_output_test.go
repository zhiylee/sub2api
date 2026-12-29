package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenAIHTTPFirstOutputSettingsHandlerRoundTrip(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	cfg.Gateway.OpenAIFirstOutputTimeoutSeconds = 90
	cfg.Gateway.OpenAIHighEffortFirstOutputTimeoutSeconds = 240
	h := &SettingHandler{settingService: service.NewSettingService(&moderationEngineSettings{}, cfg)}
	router := gin.New()
	path := "/api/v1/admin/settings/openai-first-output-timeout"
	router.GET(path, h.GetOpenAIHTTPFirstOutputSettings)
	router.PUT(path, h.UpdateOpenAIHTTPFirstOutputSettings)
	request := func(method, body string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		return w
	}
	assertSettings := func(w *httptest.ResponseRecorder, timeoutSeconds, highEffortTimeoutSeconds *int, retrySameAccount bool) {
		t.Helper()
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var body struct {
			Data openAIHTTPFirstOutputSettingsResponse `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		require.Equal(t, timeoutSeconds, body.Data.TimeoutSeconds)
		require.Equal(t, highEffortTimeoutSeconds, body.Data.HighEffortTimeoutSeconds)
		require.Equal(t, retrySameAccount, body.Data.RetrySameAccountOnce)
		require.Equal(t, 90, body.Data.InheritedTimeoutSeconds)
		require.Equal(t, 240, body.Data.InheritedHighEffortTimeoutSeconds)
	}
	assertSettings(request(http.MethodGet, ""), nil, nil, false)
	assertSettings(request(http.MethodPut, `{"timeout_seconds":0,"high_effort_timeout_seconds":300,"retry_same_account_once":true}`), new(0), new(300), true)

	for _, invalid := range []string{
		`null`,
		`{"timeout_seconds":29,"high_effort_timeout_seconds":null,"retry_same_account_once":false}`,
		`{"timeout_seconds":601,"high_effort_timeout_seconds":null,"retry_same_account_once":false}`,
		`{"timeout_seconds":30,"high_effort_timeout_seconds":-1,"retry_same_account_once":false}`,
		`{"timeout_seconds":30,"high_effort_timeout_seconds":1801,"retry_same_account_once":false}`,
	} {
		w := request(http.MethodPut, invalid)
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	}
	assertSettings(request(http.MethodGet, ""), new(0), new(300), true)
	assertSettings(request(http.MethodPut, `{"timeout_seconds":null,"high_effort_timeout_seconds":0,"retry_same_account_once":false}`), nil, new(0), false)
	assertSettings(request(http.MethodGet, ""), nil, new(0), false)
}
