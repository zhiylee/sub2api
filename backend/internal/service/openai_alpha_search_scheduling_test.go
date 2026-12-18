package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSelectAccountForAlphaSearch(t *testing.T) {
	for _, scheduler := range []struct {
		name      string
		advanced  string
		loadBatch bool
	}{
		{name: "legacy"},
		{name: "load aware", loadBatch: true},
		{name: "advanced weighted", advanced: "true"},
	} {
		t.Run(scheduler.name, func(t *testing.T) {
			rateLimits := newOpenAIAdvancedSchedulerRateLimitService(scheduler.advanced, "true")
			t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
			for _, tc := range []struct {
				name        string
				owner       int64
				preferred   int64
				excluded    int64
				blocked     int64
				full        int64
				probeModel  string
				want        int64
				wantWaiting bool
			}{
				{name: "conversation preference", preferred: 1, want: 1},
				{name: "confirmed ahead of better ordinary priority", want: 2},
				{name: "wrong probe model stays unconfirmed", probeModel: "gpt-5.2", want: 1},
				{name: "busy preference falls through", preferred: 1, full: 1, want: 2},
				{name: "disabled preference falls through", preferred: 1, blocked: 1, want: 2},
				{name: "excluded preference falls through", preferred: 1, excluded: 1, want: 2},
				{name: "unknown when confirmed excluded", excluded: 2, want: 1},
				{name: "strict owner before eligible preference", owner: 2, preferred: 1, want: 2},
				{name: "strict owner can queue", owner: 2, preferred: 1, full: 2, want: 2, wantWaiting: true},
				{name: "disabled owner has no fallback", owner: 2, preferred: 1, blocked: 2},
			} {
				t.Run(tc.name, func(t *testing.T) {
					cfg := newSchedulerTestSubscriptionPriorityConfig()
					cfg.Gateway.Scheduling.LoadBatchEnabled = scheduler.loadBatch
					cfg.Gateway.Scheduling.StickySessionWaitTimeout = time.Second
					cfg.Gateway.Scheduling.StickySessionMaxWaiting = 2
					groupID := int64(23)
					probeModel := tc.probeModel
					if probeModel == "" {
						probeModel = "gpt-5.4"
					}
					accounts := []Account{
						{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, GroupIDs: []int64{groupID}, Concurrency: 2, Priority: 1},
						{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, GroupIDs: []int64{groupID}, Concurrency: 2, Priority: 20,
							Credentials: map[string]any{"model_mapping": map[string]any{"gpt-5.5": "gpt-5.4"}},
							Extra: map[string]any{OpenAIAlphaSearchProbeExtraKey: map[string]any{
								"verdict": string(OpenAIAlphaSearchProbeSupported), "checked_at": time.Now().UTC().Format(time.RFC3339), "model": probeModel,
							}},
						},
					}
					if tc.blocked > 0 {
						account := &accounts[tc.blocked-1]
						if account.Extra == nil {
							account.Extra = make(map[string]any)
						}
						account.Extra[OpenAIAlphaSearchModeExtraKey] = string(OpenAIAlphaSearchModeDisabled)
					}
					var attempted []int64
					cache := &schedulerTestGatewayCache{sessionBindings: map[string]int64{"openai:conversation": 1}}
					svc := &OpenAIGatewayService{
						accountRepo: schedulerTestOpenAIAccountRepo{accounts: accounts}, cache: cache, cfg: cfg,
						rateLimitService: rateLimits,
						concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{
							acquireResults: map[int64]bool{1: tc.full != 1, 2: tc.full != 2}, acquiredIDs: &attempted,
						}),
					}
					excluded := make(map[int64]struct{})
					if tc.excluded > 0 {
						excluded[tc.excluded] = struct{}{}
					}
					result, err := svc.SelectAccountForAlphaSearch(context.Background(), &groupID, "gpt-5.5", excluded, tc.owner, tc.preferred)
					if tc.want == 0 {
						require.ErrorIs(t, err, ErrNoAvailableAccounts)
						require.Empty(t, attempted)
					} else {
						require.NoError(t, err)
						require.NotNil(t, result)
						require.Equal(t, tc.want, result.Account.ID)
						if tc.wantWaiting {
							require.False(t, result.Acquired)
							require.Equal(t, tc.want, result.WaitPlan.AccountID)
						} else {
							require.True(t, result.Acquired)
							result.ReleaseFunc()
						}
					}
					require.Equal(t, map[string]int64{"openai:conversation": 1}, cache.sessionBindings)
					require.Empty(t, cache.deletedSessions)
				})
			}
		})
	}
}
