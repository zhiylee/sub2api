package handler

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/usagetiming"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUsageTimingKeepsCompressedBodySizeAcrossPrereadAndQueue(t *testing.T) {
	const payload = `{"input":"hello"}`
	var raw bytes.Buffer
	gz := gzip.NewWriter(&raw)
	_, err := gz.Write([]byte(payload))
	require.NoError(t, err)
	require.NoError(t, gz.Close())
	length := int64(raw.Len())
	router := gin.New()
	router.Use(middleware.RequestBodyLimit(1<<20, pkghttputil.NewBodyMemoryBudget(0)))
	var run func(context.Context)
	router.POST("/v1/responses", func(c *gin.Context) {
		body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
		require.NoError(t, err)
		require.Equal(t, payload, string(body))
		c.Request.Body = pkghttputil.NewPrereadBody(body)
		_, err = pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
		require.NoError(t, err)
		ctx := c.Request.Context()
		run, _ = wrapUsageRecordTaskContext(ctx, func(worker context.Context) {
			require.Nil(t, usagetiming.From(worker))
			timing := usagetiming.ForUsage(worker)
			require.NotNil(t, timing)
			require.Equal(t, &length, timing.IngressBodyBytes)
			require.NotNil(t, timing.IngressReadMs)
			require.Nil(t, timing.StreamOutcome)
		})
		usagetiming.From(ctx).SetOutcome(usagetiming.Completed)
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", &raw)
	req.Header.Set("Content-Encoding", "gzip")
	req.ContentLength = -1
	router.ServeHTTP(httptest.NewRecorder(), req)
	require.NotNil(t, run)
	run(t.Context())
}
