package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestTryRetryOpenAIHTTPResponsesAccountChecksContinuationAndSlot(t *testing.T) {
	const accountID int64 = 7
	const responseID = "resp_previous"
	tests := []struct {
		name        string
		ownerID     int64
		slotOpen    bool
		wantAcquire bool
	}{
		{name: "owner changed", ownerID: 8, slotOpen: true},
		{name: "owner missing", slotOpen: true},
		{name: "slot full", ownerID: accountID},
		{name: "owner and slot available", ownerID: accountID, slotOpen: true, wantAcquire: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			groupID := int64(13)
			account := Account{
				ID:          accountID,
				Type:        AccountTypeAPIKey,
				Platform:    PlatformOpenAI,
				Status:      StatusActive,
				Schedulable: true,
				Concurrency: 1,
			}
			var acquired, released []int64
			svc := &OpenAIGatewayService{
				cfg:         &config.Config{RunMode: config.RunModeSimple},
				accountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{account}},
				concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{
					acquiredIDs:    &acquired,
					releasedIDs:    &released,
					acquireResults: map[int64]bool{accountID: tc.slotOpen},
				}),
			}
			if tc.ownerID > 0 {
				require.NoError(t, svc.getOpenAIWSStateStore().BindResponseAccount(ctx, groupID, responseID, tc.ownerID, time.Minute))
			}
			selection := svc.TryRetryOpenAIHTTPResponsesAccount(ctx, &AccountSelectionResult{Account: &account},
				&groupID, PlatformOpenAI, "gpt-5.1", OpenAIEndpointCapabilityResponses, responseID)
			if tc.ownerID == accountID {
				require.Equal(t, []int64{accountID}, acquired)
			} else {
				require.Empty(t, acquired)
			}
			if !tc.wantAcquire {
				require.Nil(t, selection)
				require.Empty(t, released)
				return
			}
			require.NotNil(t, selection)
			require.True(t, selection.Acquired)
			require.Equal(t, accountID, selection.Account.ID)
			selection.ReleaseFunc()
			require.Equal(t, []int64{accountID}, released)
		})
	}
}
