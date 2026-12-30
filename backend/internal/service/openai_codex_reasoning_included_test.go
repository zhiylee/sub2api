package service

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func reasoningTestRequest(transport OpenAIClientTransport) (*gin.Context, *httptest.ResponseRecorder, *APIKey, *config.Config) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Request.Header.Set("User-Agent", "Codex Desktop/0.177.3")
	SetOpenAIClientTransport(c, transport)
	groupID := int64(17)
	key := &APIKey{GroupID: &groupID, Group: &Group{ID: groupID, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true}}
	key.Group.CodexModelsManifestConfig.ReasoningIncluded = true
	return c, rec, key, &config.Config{}
}

func TestCodexReasoningIncludedGate(t *testing.T) {
	for _, name := range []string{"enabled", "default", "pinned only", "missing group", "stale group", "composite", "shared pool", "forced CLI", "lite", "filtered"} {
		t.Run(name, func(t *testing.T) {
			c, _, key, cfg := reasoningTestRequest(OpenAIClientTransportWS)
			switch name {
			case "default":
				key.Group.CodexModelsManifestConfig = GroupCodexModelsManifestConfig{}
			case "pinned only":
				key.Group.CodexModelsManifestConfig = GroupCodexModelsManifestConfig{Enabled: true, AccountIDs: []int64{1}}
			case "missing group":
				key.Group = nil
			case "stale group":
				*key.GroupID = 18
			case "composite":
				key.Group.Platform = PlatformComposite
			case "shared pool":
				cfg.RunMode = config.RunModeSimple
			case "forced CLI":
				cfg.Gateway.ForceCodexCLI = true
				c.Request.Header.Set("User-Agent", "other")
			case "lite":
				c.Request.Header.Set(responsesLiteHeader, "true")
			case "filtered":
				cfg.Security.ResponseHeaders = config.ResponseHeaderConfig{Enabled: true, ForceRemove: []string{"x-reasoning-included"}}
			}
			svc := &OpenAIGatewayService{cfg: cfg, responseHeaderFilter: compileResponseHeaderFilter(cfg)}
			svc.PrepareCodexReasoningIncluded(c, key)
			if name == "enabled" {
				require.Equal(t, []string{"true"}, c.Writer.Header().Values(codexReasoningHeader))
			} else {
				require.NotContains(t, c.Writer.Header(), codexReasoningHeader)
			}
		})
	}
}

func TestCodexReasoningIncludedSSE(t *testing.T) {
	const created = `data: {"type":"response.created","response":{"reasoning":{"context":"all_turns"}}}` + "\n\n"
	const success = `data: {"type":"response.output_text.delta","delta":"ok"}` + "\n\n" +
		`data: {"type":"response.completed","response":{"id":"resp_ok","status":"completed","usage":{"input_tokens":89,"output_tokens":3,"total_tokens":92}}}` + "\n\n"
	const failed = `data: {"type":"response.failed","response":{"status":"failed","error":{"code":"account_disabled","message":"Your account is disabled"}}}` + "\n\n"
	for _, path := range []string{"native", "passthrough"} {
		for _, tt := range []struct {
			name, prelude, upstream string
			want                    []string
		}{
			{"enabled", created, "", []string{"true"}},
			{"native header", created, "1", []string{"1"}},
			{"unknown", "", "", nil},
			{"current turn", strings.Replace(created, "all_turns", "current_turn", 1), "", nil},
			{"removed", created + `data: {"type":"response.in_progress","response":{"input_transformations":[{"action":"removed"}]}}` + "\n\n", "", nil},
			{"stripped", created, "", nil},
			{"heartbeat", created, "", nil},
			{"other group", created, "", nil},
			{"failover", "", "", nil},
			{"stripped failover", created, "", nil},
		} {
			t.Run(path+"/"+tt.name, func(t *testing.T) {
				c, rec, key, cfg := reasoningTestRequest(OpenAIClientTransportHTTP)
				svc := &OpenAIGatewayService{cfg: cfg, responseHeaderFilter: compileResponseHeaderFilter(cfg)}
				svc.PrepareCodexReasoningIncluded(c, key)
				require.NotContains(t, c.Writer.Header(), codexReasoningHeader)
				account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, GroupIDs: []int64{key.Group.ID}}
				serve := func(body, header string, passthrough bool) (*OpenAIUsage, error) {
					resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body))}
					if header != "" {
						resp.Header.Set(codexReasoningHeader, header)
					}
					if passthrough {
						result, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), "gpt-5", "gpt-5")
						if err != nil {
							return nil, err
						}
						return result.usage, nil
					}
					result, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "gpt-5", "gpt-5")
					if err != nil {
						return nil, err
					}
					return result.usage, nil
				}
				switch tt.name {
				case "stripped":
					SkipCodexReasoningIncluded(c)
				case "heartbeat":
					_, err := c.Writer.WriteString(": ping\n\n")
					require.NoError(t, err)
					c.Writer.Flush()
				case "other group":
					account.GroupIDs = []int64{18}
				case "failover", "stripped failover":
					if tt.name == "stripped failover" {
						SkipCodexReasoningIncluded(c)
					}
					_, err := serve(created+failed, "1", path != "passthrough")
					var failover *UpstreamFailoverError
					require.ErrorAs(t, err, &failover)
					require.False(t, c.Writer.Written())
					require.NotContains(t, c.Writer.Header(), codexReasoningHeader)
					account.ID++
				}
				usage, err := serve(tt.prelude+success, tt.upstream, path == "passthrough")
				require.NoError(t, err)
				require.Equal(t, tt.want, rec.Result().Header.Values(codexReasoningHeader))
				require.Equal(t, tt.want, c.Writer.Header().Values(codexReasoningHeader))
				require.Contains(t, rec.Body.String(), "response.completed")
				require.EqualValues(t, 89, usage.InputTokens)
				require.EqualValues(t, 3, usage.OutputTokens)
			})
		}
	}
}
