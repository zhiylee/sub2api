package service

import "context"

// TryRetryOpenAIHTTPResponsesAccount revalidates the account selected for the previous
// attempt and tries its concurrency slot immediately. The caller handles normal
// failover if the account or its slot is unavailable.
func (s *OpenAIGatewayService) TryRetryOpenAIHTTPResponsesAccount(
	ctx context.Context,
	previous *AccountSelectionResult,
	groupID *int64,
	platform, model string,
	capability OpenAIEndpointCapability,
	previousResponseID string,
) *AccountSelectionResult {
	if previous == nil || previous.Account == nil || s.accountRepo == nil || ctx.Err() != nil {
		return nil
	}
	ctx = ContextWithSelectionProfitGate(ctx, previous)
	ctx = s.withOpenAIQuotaAutoPauseContext(ctx)
	ctx = s.withOpenAIGroupPrivacyRequirement(ctx, groupID)
	if s.checkChannelPricingRestriction(ctx, groupID, model) {
		return nil
	}

	account := previous.Account
	if s.schedulerSnapshot == nil {
		// Without a snapshot the regular recheck assumes it received a fresh account.
		var err error
		account, err = s.accountRepo.GetByID(ctx, account.ID)
		if err != nil {
			return nil
		}
	}
	account = s.recheckSelectedOpenAIAccountFromDBBeforeProfit(ctx, account, groupID, platform, model, false, capability)
	if account == nil || !account.IsOpenAI() || !s.openAIAccountMatchesSchedulingGroup(account, groupID) ||
		account.IsOpenAIPassthroughEnabled() ||
		s.resolveUpstreamProtocolFor(ctx, account, APIProtocolResponses, "") != APIProtocolResponses {
		return nil
	}
	if previousResponseID != "" {
		if !account.IsOpenAIApiKey() {
			return nil
		}
		// Reuse continuation state only while it still belongs to this account.
		ownerID, err := s.getOpenAIWSStateStore().GetResponseAccount(ctx, derefGroupID(groupID), previousResponseID)
		if err != nil || ownerID != account.ID {
			return nil
		}
	}
	scheduler := defaultOpenAIAccountScheduler{service: s}
	if !scheduler.isAccountRequestCompatible(ctx, account, OpenAIAccountScheduleRequest{
		GroupID:            groupID,
		Platform:           platform,
		RequestedModel:     model,
		RequiredCapability: capability,
	}) {
		return nil
	}
	result, err := s.tryAcquireAccountSlot(ctx, account.ID, account.Concurrency)
	if err != nil || result == nil || !result.Acquired {
		return nil
	}
	return attachSelectionProfitGate(ctx, &AccountSelectionResult{
		Account:     account,
		Acquired:    true,
		ReleaseFunc: result.ReleaseFunc,
	})
}
