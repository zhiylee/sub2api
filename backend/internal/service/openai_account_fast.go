package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/tidwall/gjson"
)

const (
	OpenAIForceFastExtraKey        = "openai_force_fast"
	OpenAIFreeFastExtraKey         = "openai_free_fast"
	OpenAIUpstreamFreeFastExtraKey = "openai_upstream_free_fast"
	OpenAIForceUltrafastExtraKey   = "openai_force_ultrafast"
	OpenAIFreeUltrafastExtraKey    = "openai_free_ultrafast"
)

// ValidateOpenAIAccountFastExtra validates explicitly supplied account settings.
// Missing keys keep existing behavior; only OpenAI accounts consume these flags.
func ValidateOpenAIAccountFastExtra(extra map[string]any) error {
	for _, key := range []string{OpenAIForceFastExtraKey, OpenAIFreeFastExtraKey, OpenAIUpstreamFreeFastExtraKey, OpenAIForceUltrafastExtraKey, OpenAIFreeUltrafastExtraKey} {
		if value, exists := extra[key]; exists {
			if _, ok := value.(bool); !ok {
				return infraerrors.BadRequest("OPENAI_ACCOUNT_FAST_INVALID", key+" must be a boolean")
			}
		}
	}
	return nil
}

func upstreamBillsOpenAIFastAtStandard(account *Account, serviceTier string) bool {
	if account == nil || !account.IsOpenAIApiKey() || !accountOpenAIFastEnabled(account, OpenAIUpstreamFreeFastExtraKey) {
		return false
	}
	switch normalizeBillingServiceTier(serviceTier) {
	case "priority", "fast":
		return true
	}
	return false
}

func accountOpenAIFastEnabled(account *Account, key string) bool {
	if account == nil || !account.IsOpenAI() {
		return false
	}
	enabled, _ := account.Extra[key].(bool)
	return enabled
}

func catalogIncludesUltrafast(metadata UpstreamModelMetadata) bool {
	return gjson.GetBytes(metadata.CodexToolCapabilities["service_tiers"], `#(id=="ultrafast")`).Exists()
}

// GPT62UltrafastCatalogGrants keeps only the workspace grants needed before
// account selection. Plan entitlements are derived from plan_type separately.
func (a *Account) GPT62UltrafastCatalogGrants() *UpstreamModelMetadataSnapshot {
	if !a.IsOpenAIOAuth() {
		return nil
	}
	catalog := a.GetUpstreamModelMetadataSnapshot()
	if catalog == nil {
		return nil
	}
	var grants *UpstreamModelMetadataSnapshot
	for _, model := range []string{"gpt-6.2-sol", "gpt-6.2-astra"} {
		if !catalogIncludesUltrafast(catalog.Models[model]) {
			continue
		}
		if grants == nil {
			grants = &UpstreamModelMetadataSnapshot{Models: make(map[string]UpstreamModelMetadata)}
		}
		grants.Models[model] = UpstreamModelMetadata{
			ID: model,
			CodexToolCapabilities: map[string]json.RawMessage{
				"service_tiers": json.RawMessage(`[{"id":"ultrafast"}]`),
			},
		}
	}
	return grants
}

func openAIAccountSupportsUltrafast(account *Account, model string) bool {
	if account == nil || !account.IsOpenAI() || !openAIModelSupportsUltrafast(model) {
		return false
	}
	// GPT-6.2 subscription access comes from the Pro plan or the account's model catalog.
	base := openai.GPT62ModelID(model)
	if base == "" || !account.IsOpenAIOAuthLike() || gpt62PlanIncludesUltrafast(account, base) {
		return true
	}
	metadata, ok := account.GetUpstreamModelMetadata(base)
	return ok && catalogIncludesUltrafast(metadata)
}

// openAIRequestForcedServiceTier gives eligible account or group Ultrafast
// precedence over account or group Fast before the global policy runs.
func openAIRequestForcedServiceTier(ctx context.Context, account *Account, model string) string {
	if accountOpenAIFastEnabled(account, OpenAIForceUltrafastExtraKey) && openAIAccountSupportsUltrafast(account, model) {
		return OpenAIFastTierUltrafast
	}
	if tier := openAIGroupForcedServiceTier(ctx, account, model); tier != "" {
		return tier
	}
	if accountOpenAIFastEnabled(account, OpenAIForceFastExtraKey) {
		return OpenAIFastTierPriority
	}
	return ""
}

// Use the selected account so shadow accounts can set their own billing policy.
func billsOpenAIFastAtStandard(apiKey *APIKey, account *Account, serviceTier string) bool {
	switch normalizeBillingServiceTier(serviceTier) {
	case "priority", "fast":
		return accountOpenAIFastEnabled(account, OpenAIFreeFastExtraKey) ||
			groupBillsOpenAIFastAtStandard(apiKey, account, serviceTier)
	case OpenAIFastTierUltrafast:
		return accountOpenAIFastEnabled(account, OpenAIFreeUltrafastExtraKey)
	default:
		return false
	}
}

// Resolve the outbound tier identically for the reservation and each video turn.
func (s *OpenAIGatewayService) videoServiceTier(ctx context.Context, account *Account, model, requested string) (string, *OpenAIFastBlockedError) {
	raw := strings.TrimSpace(requested)
	if forced := openAIRequestForcedServiceTier(ctx, account, model); forced != "" {
		raw = forced
	}
	if raw == "" {
		if s.shouldForceOpenAIFastPriorityForMissingTier(ctx, account, model) {
			return OpenAIFastTierPriority, nil
		}
		return "", nil
	}
	tier := normalizedOpenAIServiceTierValue(raw)
	if tier == "" {
		return requested, nil
	}
	action, message := s.evaluateOpenAIFastPolicy(ctx, account, model, tier)
	switch action {
	case BetaPolicyActionBlock:
		if message == "" {
			message = fmt.Sprintf("openai service_tier=%s is not allowed for model %s", tier, model)
		}
		return "", &OpenAIFastBlockedError{Message: message}
	case BetaPolicyActionFilter:
		return "", nil
	case OpenAIFastPolicyActionForcePriority:
		return OpenAIFastTierPriority, nil
	default:
		return tier, nil
	}
}

// Fast and Ultrafast can have independently configured prices. Price each
// distinct customer tier only once, regardless of the number of candidates.
func (s *OpenAIGatewayService) videoReservationTiers(ctx context.Context, apiKey *APIKey, model, requested string, accounts []Account) []string {
	ctx = s.withOpenAIVideoSchedulingChannelContext(ctx, apiKey.GroupID)
	ctx = s.withOpenAIQuotaAutoPauseContext(ctx)
	checkUpstream := s.needsUpstreamChannelRestrictionCheck(ctx, apiKey.GroupID)
	if s.settingService != nil && openAIFastPolicySettingsFromContext(ctx) == nil {
		settings, err := s.settingService.GetOpenAIFastPolicySettings(ctx)
		if err != nil {
			// Match evaluateOpenAIFastPolicy's pass-through on a failed lookup.
			settings = DefaultOpenAIFastPolicySettings()
		}
		ctx = withOpenAIFastPolicyContext(ctx, settings)
	}
	var tiers []string
	for i := range accounts {
		account := &accounts[i]
		if !isOpenAICompatibleAccountEligibleForRequestBeforeProfit(ctx, account, PlatformOpenAI, model, false, OpenAIEndpointCapabilityCodexVideoRead) {
			continue
		}
		if checkUpstream && s.isUpstreamModelRestrictedByChannel(ctx, *apiKey.GroupID, account, model, false) {
			continue
		}
		channelModel := resolveOpenAIVideoReadSchedulingModel(ctx, s.channelService, apiKey.GroupID, account, model)
		_, mapped := resolveOpenAIForwardMappedModels(account, channelModel, false)
		tier, blocked := s.videoServiceTier(ctx, account, mapped, requested)
		if blocked != nil {
			continue
		}
		if billsOpenAIFastAtStandard(apiKey, account, tier) {
			tier = ""
		}
		if !slices.Contains(tiers, tier) {
			tiers = append(tiers, tier)
		}
	}
	return tiers
}
