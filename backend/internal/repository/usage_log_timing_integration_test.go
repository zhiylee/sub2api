//go:build integration

package repository

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/usagetiming"
	"github.com/google/uuid"
)

func (s *UsageLogRepoSuite) TestTimingBatchRoundTrip() {
	user := mustCreateUser(s.T(), s.client, &service.User{Email: "usage-timing@example.invalid"})
	key := mustCreateApiKey(s.T(), s.client, &service.APIKey{UserID: user.ID, Key: "sk-usage-timing", Name: "k"})
	account := mustCreateAccount(s.T(), s.client, &service.Account{Name: "acc-usage-timing"})
	want := []*usagetiming.Snapshot{
		nil,
		{UpstreamWriteMs: new(0), StreamOutcome: new(int16(4))},
		{
			IngressBodyBytes: new(int64(20 << 20)), IngressReadMs: new(37), SlotWaitMs: new(0),
			PriorAttemptsMs: new(130), UpstreamAcquireMs: new(3), UpstreamWriteMs: new(21),
			UpstreamFirstOutputMs: new(80), GatewayFirstOutputMs: new(273),
			UpstreamAttemptCount: new(int16(2)), StreamOutcome: new(int16(1)),
		},
	}
	prepared := make([]usageLogInsertPrepared, 0, len(want))
	for _, timing := range want {
		prepared = append(prepared, prepareUsageLogInsert(&service.UsageLog{
			UserID: user.ID, APIKeyID: key.ID, AccountID: account.ID, RequestID: uuid.NewString(),
			Model: "gpt-5", Stream: true, InputTokens: 5, ActualCost: 0.1, Timing: timing,
		}))
	}
	// Execute the batch statement directly so a fallback to single inserts cannot mask errors.
	query, args := buildUsageLogBestEffortInsertQuery(prepared)
	_, err := s.tx.ExecContext(s.ctx, query, args...)
	s.Require().NoError(err)
	logs, _, err := s.repo.ListByAPIKey(s.ctx, key.ID, pagination.PaginationParams{Page: 1, PageSize: 10})
	s.Require().NoError(err)
	s.Require().Len(logs, len(want))
	got := make(map[string]*usagetiming.Snapshot)
	for _, log := range logs {
		got[log.RequestID] = log.Timing
	}
	for i, row := range prepared {
		s.Require().Contains(got, row.requestID)
		s.Require().Equal(want[i], got[row.requestID])
	}
}
