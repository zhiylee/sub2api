//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIAccountFastPolicyHTTPAndWS(t *testing.T) {
	for _, accountType := range []string{AccountTypeOAuth, AccountTypeSetupToken, AccountTypeAPIKey} {
		for _, transport := range []string{"http", "ws"} {
			t.Run(accountType+"/"+transport, func(t *testing.T) {
				account := &Account{Platform: PlatformOpenAI, Type: accountType, Extra: map[string]any{OpenAIForceFastExtraKey: true}}
				svc := newOpenAIGatewayServiceWithSettings(t, DefaultOpenAIFastPolicySettings())
				for _, tier := range []string{"", "default", "auto", "flex", "fast", "priority", "ultrafast"} {
					body := `{"type":"response.create","model":"gpt-5.6-sol","input":[]`
					if tier != "" {
						body += `,"service_tier":"` + tier + `"`
					}
					body += `}`
					var updated []byte
					var err error
					if transport == "http" {
						updated, err = svc.applyOpenAIFastPolicyToBody(context.Background(), account, "gpt-5.6-sol", []byte(body))
					} else {
						var blocked *OpenAIFastBlockedError
						updated, blocked, err = svc.applyOpenAIFastPolicyToWSResponseCreate(context.Background(), account, "gpt-5.6-sol", []byte(body))
						require.Nil(t, blocked)
					}
					require.NoError(t, err)
					require.Equal(t, "priority", gjson.GetBytes(updated, "service_tier").String(), "client tier: %q", tier)
				}

				for _, action := range []string{BetaPolicyActionFilter, BetaPolicyActionBlock} {
					svc := newOpenAIGatewayServiceWithSettings(t, &OpenAIFastPolicySettings{Rules: []OpenAIFastPolicyRule{{
						ServiceTier: OpenAIFastTierPriority, Scope: BetaPolicyScopeAll, Action: action,
					}}})
					body := []byte(`{"type":"response.create","model":"gpt-5.6-sol","input":[]}`)
					var updated []byte
					var blocked *OpenAIFastBlockedError
					if transport == "http" {
						var err error
						updated, err = svc.applyOpenAIFastPolicyToBody(context.Background(), account, "gpt-5.6-sol", body)
						if action == BetaPolicyActionBlock {
							require.ErrorAs(t, err, &blocked)
						} else {
							require.NoError(t, err)
						}
					} else {
						var err error
						updated, blocked, err = svc.applyOpenAIFastPolicyToWSResponseCreate(context.Background(), account, "gpt-5.6-sol", body)
						require.NoError(t, err)
					}
					if action == BetaPolicyActionBlock {
						require.NotNil(t, blocked)
					} else {
						require.False(t, gjson.GetBytes(updated, "service_tier").Exists())
					}
				}
			})
		}
	}
}

func TestOpenAIAccountFastForwardAttemptsKeepClientBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	// Reuse the same ingress body as the handler does on account failover.
	body := []byte(`{"model":"gpt-6.1-sol","stream":true,"input":"hi"}`)
	original := bytes.Clone(body)
	for _, passthrough := range []bool{false, true} {
		for _, tc := range []struct{ key, tier string }{
			{OpenAIForceFastExtraKey, OpenAIFastTierPriority},
			{OpenAIForceUltrafastExtraKey, OpenAIFastTierUltrafast},
			{},
		} {
			svc := newOpenAIGatewayServiceWithSettings(t, DefaultOpenAIFastPolicySettings())
			svc.cfg = &config.Config{}
			upstream := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader("data: [DONE]\n\n")),
			}}
			svc.httpUpstream = upstream
			account := &Account{
				ID: 123, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Concurrency: 1,
				Credentials: map[string]any{"access_token": "oauth-token", "chatgpt_account_id": "chatgpt-acc"},
				Extra: map[string]any{"openai_passthrough": passthrough,
					"openai_oauth_responses_websockets_v2_mode": OpenAIWSIngressModeOff},
				Status: StatusActive, Schedulable: true, RateMultiplier: f64p(1),
			}
			if tc.key != "" {
				account.Extra[tc.key] = true
			}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			c.Request.Header.Set("User-Agent", "codex_cli_rs/0.144.1")
			result, err := svc.Forward(context.Background(), c, account, body)
			require.NoError(t, err)
			require.NotNil(t, result)
			if tc.tier == "" {
				require.False(t, gjson.GetBytes(upstream.lastBody, "service_tier").Exists())
				require.Nil(t, result.ServiceTier)
			} else {
				require.Equal(t, tc.tier, gjson.GetBytes(upstream.lastBody, "service_tier").String())
				require.NotNil(t, result.ServiceTier)
				require.Equal(t, tc.tier, *result.ServiceTier)
			}
			require.Equal(t, original, body, "account-specific rewrites must not mutate ingress bytes")
		}
	}
}

func TestOpenAIAccountFastWSLeavesOtherFramesAndAccountsAlone(t *testing.T) {
	svc := newOpenAIGatewayServiceWithSettings(t, DefaultOpenAIFastPolicySettings())
	for _, platform := range []string{PlatformOpenAI, PlatformGrok} {
		for _, force := range []bool{true, false} {
			account := &Account{Platform: platform, Extra: map[string]any{OpenAIForceFastExtraKey: force}}
			for _, frameType := range []string{"response.create", "response.cancel", "session.update"} {
				frame := []byte(`{"type":"` + frameType + `","model":"gpt-5.6-sol"}`)
				updated, blocked, err := svc.applyOpenAIFastPolicyToWSResponseCreate(context.Background(), account, "gpt-5.6-sol", frame)
				require.NoError(t, err)
				require.Nil(t, blocked)
				wantFast := platform == PlatformOpenAI && force && frameType == "response.create"
				require.Equal(t, wantFast, gjson.GetBytes(updated, "service_tier").Exists())
			}
		}
	}
}

func TestOpenAIAccountFastGroupSettingsStillApply(t *testing.T) {
	account := &Account{Platform: PlatformOpenAI, Extra: map[string]any{OpenAIForceFastExtraKey: false, OpenAIFreeFastExtraKey: false}}
	group := &Group{ID: 7, Platform: PlatformComposite, Status: StatusActive, Hydrated: true, ForceOpenAIFast: true, FreeOpenAIFast: true}
	ctx := context.WithValue(context.Background(), ctxkey.Group, group)
	require.Equal(t, OpenAIFastTierPriority, openAIRequestForcedServiceTier(ctx, account, "gpt-5.6-sol"))
	require.True(t, billsOpenAIFastAtStandard(&APIKey{Group: group}, account, "priority"))
	for _, tier := range []string{"", "default", "auto", "flex", "ultrafast"} {
		require.False(t, billsOpenAIFastAtStandard(&APIKey{Group: group}, account, tier))
	}
	require.Empty(t, openAIRequestForcedServiceTier(ctx, &Account{Platform: PlatformGrok, Extra: account.Extra}, "gpt-5.6-sol"))
	account.Extra[OpenAIFreeFastExtraKey] = true
	require.Empty(t, openAIRequestForcedServiceTier(context.Background(), account, "gpt-5.6-sol"), "Free Fast must not request priority by itself")
	require.True(t, billsOpenAIFastAtStandard(nil, account, "priority"))
	require.False(t, billsOpenAIFastAtStandard(nil, account, "ultrafast"))
}

func TestOpenAIAccountFastUltrafastDiscountMatchesOnlyUltrafast(t *testing.T) {
	account := &Account{Platform: PlatformOpenAI, Extra: map[string]any{OpenAIFreeUltrafastExtraKey: true}}
	require.Empty(t, openAIRequestForcedServiceTier(context.Background(), account, "gpt-6-astra"))
	require.True(t, billsOpenAIFastAtStandard(nil, account, OpenAIFastTierUltrafast))
	for _, tier := range []string{"", "priority", "fast", "flex", "default"} {
		require.False(t, billsOpenAIFastAtStandard(nil, account, tier))
	}
	require.False(t, billsOpenAIFastAtStandard(nil, &Account{Platform: PlatformGrok, Extra: account.Extra}, OpenAIFastTierUltrafast))
}

func TestOpenAIAccountFastRespectsGroupUltrafastEntitlements(t *testing.T) {
	group := &Group{ID: 7, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true, ForceOpenAIUltrafast: true}
	ctx := context.WithValue(context.Background(), ctxkey.Group, group)
	svc := newOpenAIGatewayServiceWithSettings(t, DefaultOpenAIFastPolicySettings())
	for _, tc := range []struct {
		model string
		want  string
	}{
		{model: "gpt-6.2-sol", want: OpenAIFastTierUltrafast},
		{model: "gpt-6.2-astra", want: OpenAIFastTierPriority},
		{model: "gpt-5.6-sol", want: OpenAIFastTierPriority},
	} {
		t.Run(tc.model, func(t *testing.T) {
			account := &Account{
				Platform:    PlatformOpenAI,
				Type:        AccountTypeOAuth,
				Credentials: map[string]any{"plan_type": "pro"},
				Extra:       map[string]any{OpenAIForceFastExtraKey: true, OpenAIFreeFastExtraKey: true},
			}
			body := []byte(`{"type":"response.create","model":"` + tc.model + `","input":[]}`)
			httpBody, err := svc.applyOpenAIFastPolicyToBody(ctx, account, tc.model, body)
			require.NoError(t, err)
			wsFrame, blocked, err := svc.applyOpenAIFastPolicyToWSResponseCreate(ctx, account, tc.model, body)
			require.NoError(t, err)
			require.Nil(t, blocked)
			require.Equal(t, tc.want, gjson.GetBytes(httpBody, "service_tier").String())
			require.Equal(t, tc.want, gjson.GetBytes(wsFrame, "service_tier").String())
			require.Equal(t, tc.want == OpenAIFastTierPriority, billsOpenAIFastAtStandard(nil, account, tc.want))
		})
	}
}

func TestOpenAIAccountFastForceUltrafastHTTPAndWS(t *testing.T) {
	ctx := context.Background()
	groupFastCtx := context.WithValue(ctx, ctxkey.Group, &Group{
		ID: 7, Platform: PlatformComposite, Status: StatusActive, Hydrated: true, ForceOpenAIFast: true,
	})
	for _, tc := range []struct {
		name     string
		model    string
		platform string
		ctx      context.Context
		fast     bool
		action   string
		want     string
	}{
		{name: "overrides account Fast", model: "gpt-6.2-sol-max", platform: PlatformOpenAI, ctx: ctx, fast: true, want: OpenAIFastTierUltrafast},
		{name: "overrides group Fast", model: "gpt-6.2-sol", platform: PlatformOpenAI, ctx: groupFastCtx, want: OpenAIFastTierUltrafast},
		{name: "ineligible plan follows client", model: "gpt-6.2-astra", platform: PlatformOpenAI, ctx: ctx, want: OpenAIFastTierFlex},
		{name: "ineligible plan falls back to Fast", model: "gpt-6.2-astra", platform: PlatformOpenAI, ctx: ctx, fast: true, want: OpenAIFastTierPriority},
		{name: "unsupported model follows client", model: "gpt-5.6-sol", platform: PlatformOpenAI, ctx: ctx, want: OpenAIFastTierFlex},
		{name: "other platform follows client", model: "gpt-6.1-sol", platform: PlatformGrok, ctx: ctx, want: OpenAIFastTierFlex},
		{name: "global policy filters Ultra Fast", model: "gpt-6.1-sol", platform: PlatformOpenAI, ctx: ctx, action: BetaPolicyActionFilter},
		{name: "global policy rewrites Ultra Fast", model: "gpt-6.1-sol", platform: PlatformOpenAI, ctx: ctx, action: OpenAIFastPolicyActionForcePriority, want: OpenAIFastTierPriority},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := DefaultOpenAIFastPolicySettings()
			if tc.action != "" {
				settings.Rules = []OpenAIFastPolicyRule{{
					ServiceTier: OpenAIFastTierUltrafast, Scope: BetaPolicyScopeAll, Action: tc.action,
				}}
			}
			svc := newOpenAIGatewayServiceWithSettings(t, settings)
			account := &Account{
				Platform:    tc.platform,
				Type:        AccountTypeOAuth,
				Credentials: map[string]any{"plan_type": "pro"},
				Extra:       map[string]any{OpenAIForceUltrafastExtraKey: true, OpenAIForceFastExtraKey: tc.fast},
			}
			body := []byte(`{"type":"response.create","model":"` + tc.model + `","service_tier":"flex"}`)
			httpBody, err := svc.applyOpenAIFastPolicyToBody(tc.ctx, account, tc.model, body)
			require.NoError(t, err)
			wsFrame, blocked, err := svc.applyOpenAIFastPolicyToWSResponseCreate(tc.ctx, account, tc.model, body)
			require.NoError(t, err)
			require.Nil(t, blocked)
			for _, payload := range [][]byte{httpBody, wsFrame} {
				tier := gjson.GetBytes(payload, "service_tier")
				require.Equal(t, tc.want != "", tier.Exists())
				require.Equal(t, tc.want, tier.String())
			}
			require.False(t, billsOpenAIFastAtStandard(nil, account, tc.want))
		})
	}
}

func TestOpenAIAccountFastMessagesChatFallback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, action := range []string{BetaPolicyActionPass, BetaPolicyActionFilter, BetaPolicyActionBlock} {
		t.Run(action, func(t *testing.T) {
			account := forceChatMessagesFallbackAccount()
			account.Extra[OpenAIForceFastExtraKey] = true
			upstream := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(`{"id":"chatcmpl_fast","model":"gpt-5.4","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`)),
			}}
			svc := newOpenAIGatewayServiceWithSettings(t, &OpenAIFastPolicySettings{Rules: []OpenAIFastPolicyRule{{
				ServiceTier: OpenAIFastTierPriority, Scope: BetaPolicyScopeAll, Action: action,
			}}})
			svc.cfg, svc.httpUpstream = rawChatCompletionsTestConfig(), upstream
			body := []byte(`{"model":"gpt-5.4","max_tokens":32,"messages":[{"role":"user","content":"hello"}],"stream":false}`)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))
			result, err := svc.ForwardAsAnthropic(context.Background(), c, account, body, "", "")
			if action == BetaPolicyActionBlock {
				var blocked *OpenAIFastBlockedError
				require.ErrorAs(t, err, &blocked)
				require.Equal(t, http.StatusForbidden, rec.Code)
				require.Nil(t, upstream.lastReq)
				return
			}
			require.NoError(t, err)
			if action == BetaPolicyActionPass {
				require.Equal(t, "priority", gjson.GetBytes(upstream.lastBody, "service_tier").String())
				require.Equal(t, "priority", *result.ServiceTier)
			} else {
				require.False(t, gjson.GetBytes(upstream.lastBody, "service_tier").Exists())
				require.Nil(t, result.ServiceTier)
			}
		})
	}
}

func TestOpenAIAccountFastUsageBillsSelectedAccount(t *testing.T) {
	for _, tt := range []struct {
		name           string
		tier           string
		free           bool
		shadow         bool
		parentFree     bool
		groupFree      bool
		missingPricing bool
		billingErr     error
	}{
		{name: "account free", tier: OpenAIFastTierPriority, free: true},
		{name: "account paid", tier: OpenAIFastTierPriority},
		{name: "shadow free", tier: OpenAIFastTierPriority, free: true, shadow: true},
		{name: "shadow does not inherit parent", tier: OpenAIFastTierPriority, shadow: true, parentFree: true},
		{name: "ultrafast account free", tier: OpenAIFastTierUltrafast, free: true},
		{name: "ultrafast account paid", tier: OpenAIFastTierUltrafast},
		{name: "ultrafast shadow free", tier: OpenAIFastTierUltrafast, free: true, shadow: true},
		{name: "ultrafast shadow does not inherit parent", tier: OpenAIFastTierUltrafast, shadow: true, parentFree: true},
		{name: "group free", tier: OpenAIFastTierPriority, groupFree: true},
		{name: "group free with missing pricing", tier: OpenAIFastTierPriority, groupFree: true, missingPricing: true},
		{name: "unsettled ultrafast", tier: OpenAIFastTierUltrafast, free: true, billingErr: errors.New("billing failed")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
			userRepo := &openAIRecordUsageUserRepoStub{}
			svc := newOpenAIRecordUsageServiceForTest(usageRepo, userRepo, &openAIRecordUsageSubRepoStub{}, nil)
			if tt.billingErr != nil {
				svc.usageBillingRepo = &openAIRecordUsageBillingRepoStub{err: tt.billingErr}
			}
			svc.resolver = NewModelPricingResolver(nil, svc.billingService)
			const pricedModel = "gpt-6-astra"
			model := pricedModel
			if tt.missingPricing {
				model = "pricing-missing-test-model"
			}
			inputPrice, outputPrice, tierMultiplier := 0.001, 0.002, 3.0
			groupID := int64(77)
			apiKey := &APIKey{ID: 1020, GroupID: &groupID, Group: &Group{
				ID: groupID, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true, RateMultiplier: 0.5,
				FreeOpenAIFast: tt.groupFree,
				ModelPricing: []ChannelModelPricing{{Models: []string{pricedModel}, BillingMode: BillingModeToken,
					InputPrice: &inputPrice, OutputPrice: &outputPrice, FastMultiplier: &tierMultiplier, UltrafastMultiplier: &tierMultiplier}},
			}}
			setting := OpenAIFreeFastExtraKey
			if tt.tier == OpenAIFastTierUltrafast {
				setting = OpenAIFreeUltrafastExtraKey
			}
			account := &Account{ID: 3020, Platform: PlatformOpenAI, Type: AccountTypeOAuth,
				Extra: map[string]any{setting: tt.free}}
			if tt.shadow {
				parentID := int64(9001)
				account.ParentAccountID = &parentID
				svc.accountRepo = &openAIRecordUsageAccountRepoStub{account: &Account{
					ID: parentID, Platform: PlatformOpenAI, Type: AccountTypeOAuth,
					Extra: map[string]any{setting: tt.parentFree},
				}}
			}
			err := svc.RecordUsage(context.Background(), &OpenAIRecordUsageInput{
				Result: &OpenAIForwardResult{RequestID: "resp_account_fast", Model: model, ServiceTier: &tt.tier,
					UpstreamResponseServiceTier: "default", Usage: OpenAIUsage{InputTokens: 100, OutputTokens: 50}, Duration: time.Second},
				APIKey: apiKey, User: &User{ID: 2020}, Account: account,
			})
			require.ErrorIs(t, err, tt.billingErr)
			require.NotNil(t, usageRepo.lastLog)
			require.Equal(t, tt.tier, *usageRepo.lastLog.ServiceTier)
			standardTotal := 100*inputPrice + 50*outputPrice
			if tt.missingPricing {
				standardTotal = 0
			}
			require.InDelta(t, standardTotal*tierMultiplier, usageRepo.lastLog.TotalCost, 1e-10)
			wantCharge := standardTotal * tierMultiplier * 0.5
			switch {
			case tt.billingErr != nil:
				require.Nil(t, usageRepo.lastLog.ActualCostBeforeDiscount)
				wantCharge = 0
			case (tt.free || tt.groupFree) && !tt.missingPricing:
				require.NotNil(t, usageRepo.lastLog.ActualCostBeforeDiscount)
				require.InDelta(t, wantCharge, *usageRepo.lastLog.ActualCostBeforeDiscount, 1e-10)
				wantCharge = standardTotal * 0.5
			default:
				require.Nil(t, usageRepo.lastLog.ActualCostBeforeDiscount)
			}
			require.InDelta(t, wantCharge, usageRepo.lastLog.ActualCost, 1e-10)
			require.InDelta(t, wantCharge, userRepo.lastAmount, 1e-10)
		})
	}
}

func TestOpenAIAccountFastUsagePreservesCacheWriteTTL(t *testing.T) {
	for _, accountType := range []string{AccountTypeOAuth, AccountTypeAPIKey} {
		for _, free := range []bool{false, true} {
			name := accountType + "/paid"
			if free {
				name = accountType + "/free"
			}
			t.Run(name, func(t *testing.T) {
				usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
				userRepo := &openAIRecordUsageUserRepoStub{}
				svc := newOpenAIRecordUsageServiceForTest(usageRepo, userRepo, &openAIRecordUsageSubRepoStub{}, nil)
				svc.resolver = NewModelPricingResolver(nil, svc.billingService)
				inputPrice, outputPrice, shortPrice, longPrice, fastMultiplier := 0.001, 0.002, 0.00125, 0.0025, 3.0
				groupID := int64(77)
				apiKey := &APIKey{ID: 1020, GroupID: &groupID, Group: &Group{
					ID: groupID, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true, RateMultiplier: 0.5,
					ModelPricing: []ChannelModelPricing{{Models: []string{"gpt-5.6-sol"}, BillingMode: BillingModeToken,
						InputPrice: &inputPrice, OutputPrice: &outputPrice, CacheWritePrice: &shortPrice,
						CacheWrite12hPrice: &longPrice, FastMultiplier: &fastMultiplier}},
				}}
				account := &Account{ID: 3020, Platform: PlatformOpenAI, Type: accountType,
					Extra: map[string]any{OpenAIFreeFastExtraKey: free}}
				tier := "priority"
				err := svc.RecordUsage(context.Background(), &OpenAIRecordUsageInput{
					Result: &OpenAIForwardResult{RequestID: "resp_account_fast_ttl", Model: "gpt-5.6-sol", ServiceTier: &tier,
						UpstreamResponseServiceTier: "default", Usage: OpenAIUsage{
							InputTokens: 140, OutputTokens: 50, CacheCreationInputTokens: 40,
							CacheCreation30mInputTokens: 10, CacheCreation12hInputTokens: 30,
						}, Duration: time.Second},
					APIKey: apiKey, User: &User{ID: 2020}, Account: account,
				})
				require.NoError(t, err)
				log := usageRepo.lastLog
				require.NotNil(t, log)
				require.Equal(t, "priority", *log.ServiceTier)
				require.Equal(t, 100, log.InputTokens)
				require.Equal(t, 40, log.CacheCreationTokens)
				require.Equal(t, 10, log.CacheCreation30mTokens)
				require.Equal(t, 30, log.CacheCreation12hTokens)
				standardTotal := 100*inputPrice + 50*outputPrice + 10*shortPrice + 30*longPrice
				require.InDelta(t, standardTotal*fastMultiplier, log.TotalCost, 1e-10)
				wantCharge := standardTotal * 0.5
				if !free {
					wantCharge *= fastMultiplier
				}
				require.InDelta(t, wantCharge, log.ActualCost, 1e-10)
				require.InDelta(t, wantCharge, userRepo.lastAmount, 1e-10)
			})
		}
	}
}

func TestOpenAIAccountFastValidation(t *testing.T) {
	for _, key := range []string{OpenAIForceFastExtraKey, OpenAIFreeFastExtraKey, OpenAIForceUltrafastExtraKey, OpenAIFreeUltrafastExtraKey} {
		for _, value := range []any{nil, "true", 1, map[string]any{}} {
			extra := map[string]any{key: value}
			require.Error(t, ValidateOpenAIAccountFastExtra(extra))
			_, err := buildAccountForCreate(&CreateAccountInput{}, extra)
			require.Error(t, err)
			svc := &adminServiceImpl{}
			require.Error(t, svc.UpdateAccountExtra(context.Background(), 1, extra))
			_, err = svc.BulkUpdateAccounts(context.Background(), &BulkUpdateAccountsInput{Extra: extra})
			require.Error(t, err)
		}
	}
	require.NoError(t, ValidateOpenAIAccountFastExtra(nil))
	require.NoError(t, ValidateOpenAIAccountFastExtra(map[string]any{OpenAIForceFastExtraKey: true, OpenAIFreeFastExtraKey: false}))
}

func TestOpenAIAccountFastAdminUpdate(t *testing.T) {
	repo := &upstreamBillingProbeAccountRepo{accounts: map[int64]*Account{
		1: {ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive},
	}}
	svc := &adminServiceImpl{accountRepo: repo}
	ctx := context.Background()
	for _, enabled := range []bool{true, false} {
		updated, err := svc.UpdateAccount(ctx, 1, &UpdateAccountInput{Extra: map[string]any{
			OpenAIForceFastExtraKey: enabled, OpenAIFreeFastExtraKey: enabled,
			OpenAIForceUltrafastExtraKey: enabled, OpenAIFreeUltrafastExtraKey: enabled, "custom": "keep",
		}})
		require.NoError(t, err)
		require.Equal(t, enabled, updated.Extra[OpenAIForceFastExtraKey])
		require.Equal(t, enabled, updated.Extra[OpenAIFreeFastExtraKey])
		require.Equal(t, enabled, updated.Extra[OpenAIForceUltrafastExtraKey])
		require.Equal(t, enabled, updated.Extra[OpenAIFreeUltrafastExtraKey])
		require.Equal(t, "keep", updated.Extra["custom"])
	}
	for _, key := range []string{OpenAIForceFastExtraKey, OpenAIForceUltrafastExtraKey} {
		_, err := svc.UpdateAccount(ctx, 1, &UpdateAccountInput{Extra: map[string]any{key: "true"}})
		require.Error(t, err)
		require.Equal(t, false, repo.accounts[1].Extra[key])
	}
}

func TestOpenAIAccountFreeFastOnlyDiscountsEligibleTurns(t *testing.T) {
	account := &Account{Platform: PlatformOpenAI, Extra: map[string]any{OpenAIFreeUltrafastExtraKey: true}}
	free := func(tier string) bool { return billsOpenAIFastAtStandard(nil, account, tier) }
	result := &OpenAIForwardResult{TurnUsages: []OpenAIUsage{
		{HasBillingServiceTier: true, BillingServiceTier: "ultrafast"},
		{HasBillingServiceTier: true, BillingServiceTier: "priority"},
	}}
	require.True(t, resultBillsOpenAIFastAtStandard(result, "priority", free))
	require.Empty(t, resolveTurnBillingServiceTier(result.TurnUsages[0], "", free))
	require.Equal(t, "priority", resolveTurnBillingServiceTier(result.TurnUsages[1], "", free))
}

func TestOpenAIVideoReservationUsesPaidAccountTiers(t *testing.T) {
	s := &OpenAIGatewayService{cfg: &config.Config{}}
	s.cfg.Gateway.CodexVideoReadBridgeEnabled = true
	account := newOAuthVideoAccount(1, map[string]any{OpenAIForceFastExtraKey: true})
	account.Credentials["plan_type"] = "pro"
	tiers := func() []string {
		return s.videoReservationTiers(t.Context(), &APIKey{}, "gpt-6.2-sol", "", []Account{*account})
	}
	require.Equal(t, []string{OpenAIFastTierPriority}, tiers())
	account.Extra[OpenAIForceUltrafastExtraKey] = true
	require.Equal(t, []string{OpenAIFastTierUltrafast}, tiers())
	account.Extra[OpenAIFreeUltrafastExtraKey] = true
	require.Equal(t, []string{""}, tiers())
}

func TestOpenAIVideoReservationMatchesOutboundPolicy(t *testing.T) {
	const model = "gpt-6.2-astra"
	const standard = (100 + 10 + 110 + 10) * 0.001 // Turn two replays the first output.
	for _, tc := range []struct {
		name, match, action string
		extra               map[string]any
		requested, outbound string
		forceGroup          bool
		multiplier          float64
	}{
		{name: "catalog grant", extra: map[string]any{OpenAIForceUltrafastExtraKey: true},
			match: "ultrafast", action: "pass", outbound: "ultrafast", multiplier: 3},
		{name: "free Ultra becomes paid Fast", extra: map[string]any{OpenAIForceUltrafastExtraKey: true, OpenAIFreeUltrafastExtraKey: true},
			match: "ultrafast", action: "force_priority", outbound: "priority", multiplier: 2},
		{name: "filtered group tier stays removed", forceGroup: true,
			match: "ultrafast", action: "filter", multiplier: 1},
		{name: "force missing tier", match: "missing", action: "force_priority", outbound: "priority", multiplier: 2},
		{name: "client tier is free", extra: map[string]any{OpenAIFreeUltrafastExtraKey: true},
			match: "ultrafast", action: "pass", requested: "ultrafast", outbound: "ultrafast", multiplier: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newOpenAIGatewayServiceWithSettings(t, &OpenAIFastPolicySettings{Rules: []OpenAIFastPolicyRule{{
				Scope: BetaPolicyScopeOAuth, ServiceTier: tc.match, Action: tc.action,
			}}})
			s.cfg = &config.Config{}
			s.cfg.Gateway.CodexVideoReadBridgeEnabled = true
			s.billingService = NewBillingService(s.cfg, nil)
			s.resolver = NewModelPricingResolver(nil, s.billingService)
			group := &Group{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true,
				RateMultiplier: 1, ForceOpenAIUltrafast: tc.forceGroup,
				ModelPricing: []ChannelModelPricing{{
					Models: []string{model}, InputPrice: new(0.001), OutputPrice: new(0.001),
					FastMultiplier: new(2.0), UltrafastMultiplier: new(3.0),
				}},
			}
			key := &APIKey{Group: group, GroupID: &group.ID, User: &User{ID: 1}}
			ctx := context.WithValue(t.Context(), ctxkey.Group, group)
			account := newOAuthVideoAccount(1, maps.Clone(tc.extra))
			account.Credentials["plan_type"] = "enterprise"
			account.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{Models: map[string]UpstreamModelMetadata{
				model: {ID: model, CodexToolCapabilities: map[string]json.RawMessage{"service_tiers": json.RawMessage(`[{"id":"ultrafast"}]`)}},
			}})
			candidate := *account
			candidate.Extra = maps.Clone(tc.extra)
			grants := account.GPT62UltrafastCatalogGrants()
			require.NotNil(t, grants)
			candidate.SetUpstreamModelMetadataSnapshot(*grants)
			s.schedulerSnapshot = NewSchedulerSnapshotService(&openAISnapshotCacheStub{snapshotAccounts: []*Account{&candidate}}, nil, nil, nil, s.cfg)
			req := InflightEstimateRequest{Model: model, BodyBytes: 400, MaxTokens: 10, Turns: 2, ServiceTier: tc.requested}
			amount, ok := s.EstimateInflightReservation(ctx, key, req)
			require.True(t, ok)
			require.InDelta(t, standard*tc.multiplier, amount, 1e-9)

			body := map[string]any{"model": model, "input": "hello"}
			if tc.requested != "" {
				body["service_tier"] = tc.requested
			}
			input, err := json.Marshal(body)
			require.NoError(t, err)
			c := adaptiveProtocolTestContext("/v1/responses", input)
			out, _, _, _, err := s.prepareOpenAIVideoTurnPayload(ctx, c, account, input, model, model, model, false)
			require.NoError(t, err)
			require.Equal(t, tc.outbound, gjson.GetBytes(out, "service_tier").Str)
		})
	}
}

func TestOpenAIVideoReservationUsesHighestConfiguredPrice(t *testing.T) {
	const model = "gpt-6.2-sol"
	cfg := &config.Config{}
	cfg.Gateway.CodexVideoReadBridgeEnabled = true
	s := &OpenAIGatewayService{cfg: cfg, billingService: NewBillingService(cfg, nil)}
	s.resolver = NewModelPricingResolver(nil, s.billingService)
	ultra := newOAuthVideoAccount(1, map[string]any{OpenAIForceUltrafastExtraKey: true})
	ultra.Credentials["plan_type"] = "pro"
	fast := newOAuthVideoAccount(2, map[string]any{OpenAIForceFastExtraKey: true})
	group := &Group{ID: 1, Platform: PlatformOpenAI, RateMultiplier: 1, ModelPricing: []ChannelModelPricing{{
		Models: []string{model}, InputPrice: new(0.001), OutputPrice: new(0.001),
		FastMultiplier: new(4.0), UltrafastMultiplier: new(2.0),
	}}}
	key := &APIKey{Group: group, GroupID: &group.ID, User: &User{ID: 1}}
	req := InflightEstimateRequest{Model: model, BodyBytes: 400, MaxTokens: 10, Turns: 2}
	for _, accounts := range [][]Account{{*ultra, *fast}, {*fast, *ultra}} {
		s.accountRepo = schedulerTestOpenAIAccountRepo{accounts: accounts}
		amount, ok := s.EstimateInflightReservation(t.Context(), key, req)
		require.True(t, ok)
		require.InDelta(t, (100+10+110+10)*0.001*4, amount, 1e-9)
	}

	now := time.Now()
	setAccountModelRateLimitSnapshot(fast, model, now.Add(time.Hour), "rate_limited", now)
	s.accountRepo = schedulerTestOpenAIAccountRepo{accounts: []Account{*fast, *ultra}}
	amount, ok := s.EstimateInflightReservation(t.Context(), key, req)
	require.True(t, ok)
	require.InDelta(t, (100+10+110+10)*0.001*2, amount, 1e-9)
}
