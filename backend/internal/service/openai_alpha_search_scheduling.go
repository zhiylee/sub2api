package service

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// SelectAccountForAlphaSearch uses the usual account gates for both an existing
// search owner and the conversation account preference. The handler owns search
// bindings and only establishes ownership after a valid response.
func (s *OpenAIGatewayService) SelectAccountForAlphaSearch(
	ctx context.Context,
	groupID *int64,
	requestedModel string,
	excludedIDs map[int64]struct{},
	ownerAccountID, preferredAccountID int64,
) (*AccountSelectionResult, error) {
	if ownerAccountID > 0 || preferredAccountID > 0 {
		if s.checkChannelPricingRestriction(ctx, groupID, requestedModel) {
			return nil, fmt.Errorf("%w supporting model: %s (channel pricing restriction)", ErrNoAvailableAccounts, requestedModel)
		}
		ctx = s.withOpenAIQuotaAutoPauseContext(ctx)
		ctx = s.withOpenAIGroupPrivacyRequirement(ctx, groupID)
		ctx = s.withOpenAIProfitControlGate(ctx, groupID)
		scheduler, _ := s.getOpenAIAccountScheduler(ctx).(*defaultOpenAIAccountScheduler)
		if scheduler == nil {
			scheduler = &defaultOpenAIAccountScheduler{service: s}
		}
		req := OpenAIAccountScheduleRequest{
			GroupID:               groupID,
			Platform:              PlatformOpenAI,
			PreserveStickyBinding: true,
			DisableStickyEscape:   ownerAccountID > 0,
			RequirePrivacySet:     s.openAIGroupRequiresPrivacySet(ctx, groupID),
			RequestedModel:        requestedModel,
			RequiredTransport:     OpenAIUpstreamTransportHTTPSSE,
			RequiredCapability:    OpenAIEndpointCapabilityAlphaSearch,
			ExcludedIDs:           excludedIDs,
		}
		if ownerAccountID > 0 {
			selection, _, err := scheduler.selectByBoundAccount(ctx, req, ownerAccountID, "")
			if err == nil && selection == nil {
				err = ErrNoAvailableAccounts
			}
			return selection, err
		}
		selection, _, err := scheduler.selectByBoundAccount(ctx, req, preferredAccountID, "")
		if err != nil || (selection != nil && selection.Acquired) {
			return selection, err
		}
		// A conversation preference uses an immediately available slot. Waiting
		// and fallback are left to ordinary search pool selection.
	}

	mapping, _ := s.ResolveChannelMappingAndRestrict(ctx, groupID, requestedModel)
	forwardModel := requestedModel
	if mapping.Mapped {
		forwardModel = mapping.MappedModel
	}
	confirmedCtx := context.WithValue(ctx, openAIAlphaSearchProbeTierKey{}, openAIAlphaSearchProbeTier{
		forwardModel: forwardModel,
		at:           time.Now(),
	})
	// The full pool still gets a chance before ordinary proxy quarantine fail-open.
	selection, _, err := s.selectAccountWithSchedulerBySize(confirmedCtx, groupID, "", "", requestedModel, excludedIDs,
		OpenAIUpstreamTransportHTTPSSE, OpenAIEndpointCapabilityAlphaSearch, "", false, PlatformOpenAI, false, false)
	if (err != nil && !errors.Is(err, ErrNoAvailableAccounts)) || (selection != nil && selection.Account != nil) {
		return selection, err
	}
	selection, _, err = s.SelectAccountWithSchedulerForCapability(ctx, groupID, "", "", requestedModel, excludedIDs,
		OpenAIUpstreamTransportHTTPSSE, OpenAIEndpointCapabilityAlphaSearch, false, false, false)
	return selection, err
}

type openAIAlphaSearchProbeTierKey struct{}

type openAIAlphaSearchProbeTier struct {
	forwardModel string
	at           time.Time
}

func matchesOpenAIAlphaSearchProbeTier(ctx context.Context, account *Account, capability OpenAIEndpointCapability) bool {
	if capability != OpenAIEndpointCapabilityAlphaSearch {
		return true
	}
	tier, confirmedOnly := ctx.Value(openAIAlphaSearchProbeTierKey{}).(openAIAlphaSearchProbeTier)
	if !confirmedOnly {
		return true
	}
	if account.Type != AccountTypeAPIKey || account.IsShadow() {
		return false
	}
	probe := account.OpenAIAlphaSearchProbe()
	return probe.CurrentVerdict(tier.at) == OpenAIAlphaSearchProbeSupported &&
		probe.Model != "" && probe.Model == normalizeOpenAIModelForUpstream(account, account.GetMappedModel(tier.forwardModel))
}
