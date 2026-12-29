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

func TestAccountErrorPolicyDefaultsHandlerRoundTrip(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &SettingHandler{settingService: service.NewSettingService(&moderationEngineSettings{}, &config.Config{})}
	const path = "/api/v1/admin/settings/account-error-policy-defaults"
	router := gin.New()
	router.GET(path, h.GetAccountErrorPolicyDefaults)
	router.PUT(path, h.UpdateAccountErrorPolicyDefaults)
	request := func(method, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		return w
	}
	assertSettings := func(w *httptest.ResponseRecorder, want service.AccountErrorPolicyDefaults) {
		t.Helper()
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var payload struct {
			Data service.AccountErrorPolicyDefaults `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &payload))
		require.Equal(t, want, payload.Data)
	}

	empty := service.AccountErrorPolicyDefaults{PoolModeRetryStatusCodes: []int{}, CustomErrorCodes: []int{}}
	assertSettings(request(http.MethodGet, ""), empty)
	saved := service.AccountErrorPolicyDefaults{PoolModeRetryStatusCodes: []int{100, 599}, CustomErrorCodes: []int{429, 529}}
	assertSettings(request(http.MethodPut, `{"pool_mode_retry_status_codes":[599,100,599],"custom_error_codes":[529,429,429]}`), saved)
	for _, invalid := range []string{
		`null`,
		`{"pool_mode_retry_status_codes":[]}`,
		`{"pool_mode_retry_status_codes":null,"custom_error_codes":[]}`,
		`{"pool_mode_retry_status_codes":["429"],"custom_error_codes":[]}`,
		`{"pool_mode_retry_status_codes":[429.5],"custom_error_codes":[]}`,
		`{"pool_mode_retry_status_codes":[99],"custom_error_codes":[]}`,
		`{"pool_mode_retry_status_codes":[],"custom_error_codes":[600]}`,
	} {
		w := request(http.MethodPut, invalid)
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	}
	assertSettings(request(http.MethodGet, ""), saved)
	assertSettings(request(http.MethodPut, `{"pool_mode_retry_status_codes":[],"custom_error_codes":[]}`), empty)
	assertSettings(request(http.MethodGet, ""), empty)
}
