package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/requestshape"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type structureLogGroupReader struct {
	service.DefaultSubscriptionGroupReader
}

func (structureLogGroupReader) ExistsByIDs(_ context.Context, ids []int64) (map[int64]bool, error) {
	exists := make(map[int64]bool)
	for _, id := range ids {
		exists[id] = id == 7 || id == 8
	}
	return exists, nil
}

func TestRequestStructureLogSettings(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &moderationEngineSettings{}
	h := &SettingHandler{settingService: service.NewSettingService(repo, &config.Config{})}
	const path = "/api/v1/admin/settings/request-structure-log"
	router := gin.New()
	router.GET(path, h.GetRequestStructureLog)
	router.PUT(path, h.UpdateRequestStructureLog)
	router.POST(path+"/test", h.TestRequestStructureLog)
	request := func(method, body string, code int) string {
		t.Helper()
		url := path
		if method == http.MethodPost {
			url += "/test"
		}
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		require.Equal(t, code, w.Code, w.Body.String())
		return w.Body.String()
	}

	initial := request(http.MethodGet, "", http.StatusOK)
	const defaults = `"capture_instructions":false,"instruction_scope":"selected_groups","instruction_group_ids":[]`
	require.JSONEq(t, `{"enabled":false,"scope":"all","group_ids":[],`+defaults+`}`, gjson.Get(initial, "data.settings").Raw)
	require.Equal(t, "false", gjson.Get(initial, "data.status.configured").Raw)

	repo.value = `{"enabled":true,"scope":"all","group_ids":[]}`
	legacy := request(http.MethodGet, "", http.StatusOK)
	require.JSONEq(t, `{"enabled":true,"scope":"all","group_ids":[],`+defaults+`}`, gjson.Get(legacy, "data.settings").Raw)

	request(http.MethodPut, `{"enabled":false,"scope":"selected_groups","group_ids":[9,7,9]}`, http.StatusOK)
	const selected = `{"enabled":false,"scope":"selected_groups","group_ids":[7,9],` + defaults + `}`
	require.JSONEq(t, selected, repo.value)
	for _, body := range []string{
		`{"scope":"all"}`,
		`{"enabled":true,"scope":"all"}`, // Deployment has no destination.
		`{"enabled":false,"scope":"unexpected"}`,
		`{"enabled":false,"scope":"selected_groups","group_ids":[]}`,
		`{"enabled":false,"scope":"selected_groups","group_ids":[0]}`,
		`{"enabled":false,"scope":"all","group_ids":[1]}`,
	} {
		request(http.MethodPut, body, http.StatusBadRequest)
	}
	request(http.MethodPost, "", http.StatusBadRequest)
	require.JSONEq(t, selected, gjson.Get(request(http.MethodGet, "", http.StatusOK), "data.settings").Raw)

	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(endpoint.Close)
	t.Cleanup(requestshape.Start(endpoint.URL, "test-send-token", "test", "test"))
	h.settingService.SetDefaultSubscriptionGroupReader(structureLogGroupReader{})
	request(http.MethodPost, `{"content":"example"}`, http.StatusBadRequest)
	result := request(http.MethodPost, "", http.StatusOK)
	require.NotEmpty(t, gjson.Get(result, "data.trace_id").String())
	require.NotContains(t, result, "test-send-token")
	require.NotContains(t, result, endpoint.URL)
	require.False(t, requestshape.CurrentStatus().Active)
	request(http.MethodPut, `{"enabled":true,"scope":"selected_groups","group_ids":[7,9]}`, http.StatusBadRequest)
	request(http.MethodPut, `{"enabled":true,"scope":"selected_groups","group_ids":[7]}`, http.StatusOK)
	require.True(t, requestshape.CurrentStatus().Active)

	for _, body := range []string{
		`{"enabled":true,"scope":"all","capture_instructions":true}`,
		`{"enabled":true,"scope":"all","capture_instructions":true,"instruction_scope":"unexpected"}`,
		`{"enabled":true,"scope":"all","capture_instructions":true,"instruction_scope":"all","instruction_group_ids":[7]}`,
		`{"enabled":true,"scope":"all","capture_instructions":true,"instruction_group_ids":[0]}`,
		`{"enabled":true,"scope":"all","capture_instructions":true,"instruction_group_ids":[9]}`,
	} {
		request(http.MethodPut, body, http.StatusBadRequest)
	}
	request(http.MethodPut, `{"enabled":true,"scope":"selected_groups","group_ids":[7],"capture_instructions":true,"instruction_group_ids":[8,7,8]}`, http.StatusOK)
	const instructions = `{"enabled":true,"scope":"selected_groups","group_ids":[7],"capture_instructions":true,"instruction_scope":"selected_groups","instruction_group_ids":[7,8]}`
	require.JSONEq(t, instructions, repo.value)
	require.JSONEq(t, instructions, gjson.Get(request(http.MethodGet, "", http.StatusOK), "data.settings").Raw)

	// Group 9 was deleted after the configuration was saved.
	const stale = `{"enabled":true,"scope":"selected_groups","group_ids":[7,9],"capture_instructions":true,"instruction_scope":"all"}`
	const revoked = `{"enabled":true,"scope":"selected_groups","group_ids":[7,9],"capture_instructions":false,"instruction_scope":"all","instruction_group_ids":[]}`
	repo.value = stale
	request(http.MethodPut, `{"enabled":true,"scope":"selected_groups","group_ids":[7,8,9],"capture_instructions":false}`, http.StatusBadRequest)
	request(http.MethodPut, revoked, http.StatusOK)
	require.True(t, requestshape.CurrentStatus().Active)
	request(http.MethodPut, stale, http.StatusBadRequest)
	require.JSONEq(t, revoked, repo.value)

	request(http.MethodPut, `{"enabled":true,"scope":"all","capture_instructions":false,"instruction_group_ids":[9]}`, http.StatusOK)
	request(http.MethodPut, `{"enabled":true,"scope":"all","capture_instructions":true,"instruction_scope":"all"}`, http.StatusOK)
	request(http.MethodPut, `{"enabled":false,"scope":"all","capture_instructions":true,"instruction_group_ids":[]}`, http.StatusOK)
	require.False(t, requestshape.CurrentStatus().Active)
	request(http.MethodPut, `{"enabled":false,"scope":"all"}`, http.StatusOK)
	require.JSONEq(t, gjson.Get(initial, "data.settings").Raw, repo.value)
}
