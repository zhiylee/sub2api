package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/requestshape"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGatewayRequestStructureLogAdmission(t *testing.T) {
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	defer sink.Close()
	stop := requestshape.Start(sink.URL, "test-token", "test", "test")
	defer stop()

	router := newGatewayRoutesTestRouterWithGroup(allowlistGroup(service.PlatformOpenAI, true, "gpt-5.4"))
	checkAdmission := func() {
		t.Helper()
		// An unlisted model is rejected before duplicate detection. When
		// both candidates are allowed the conflict scanner must still run.
		for _, tc := range []struct {
			path, body string
			status     int
		}{
			{"/v1/responses", `{"model":"gpt-5.4","model":"gpt-4.1"}`, http.StatusNotFound},
			{"/responses", `{"model":"gpt-5.4","model":"gpt-5.4"}`, http.StatusBadRequest},
		} {
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, tc.status, rec.Code, tc.path)
		}
	}

	checkAdmission()
	require.Zero(t, requestshape.CurrentStatus().QueueDepth)
	requestshape.Apply(requestshape.Settings{Enabled: true, Scope: "selected_groups", GroupIDs: []int64{2}})
	checkAdmission()
	require.Zero(t, requestshape.CurrentStatus().QueueDepth)
	requestshape.Apply(requestshape.Settings{Enabled: true, Scope: "selected_groups", GroupIDs: []int64{1}})
	checkAdmission()
	require.Equal(t, 2, requestshape.CurrentStatus().QueueDepth)
}
