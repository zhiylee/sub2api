package service

import (
	"context"
	"errors"
	"time"
)

const openAIHTTPFirstOutputRetryReason GatewayFailureReason = "first_output_timeout"

type openAIHTTPFirstOutputPolicy struct {
	timeoutSeconds           int
	highEffortTimeoutSeconds int
	retrySameAccountOnce     bool
}

type openAIHTTPFirstOutputPolicyKey struct{}

// WithOpenAIHTTPFirstOutputPolicy snapshots the policy before selecting the first account.
func (s *OpenAIGatewayService) WithOpenAIHTTPFirstOutputPolicy(ctx context.Context) context.Context {
	if _, ok := openAIHTTPFirstOutputPolicyFromContext(ctx); ok {
		return ctx
	}
	var policy openAIHTTPFirstOutputPolicy
	if s.cfg != nil {
		policy.timeoutSeconds = s.cfg.Gateway.OpenAIFirstOutputTimeoutSeconds
		policy.highEffortTimeoutSeconds = s.cfg.Gateway.OpenAIHighEffortFirstOutputTimeoutSeconds
	}
	if s.settingService != nil {
		settings := s.settingService.GetOpenAIHTTPFirstOutputSettingsCached(ctx)
		if settings.TimeoutSeconds != nil {
			policy.timeoutSeconds = *settings.TimeoutSeconds
		}
		if settings.HighEffortTimeoutSeconds != nil {
			policy.highEffortTimeoutSeconds = *settings.HighEffortTimeoutSeconds
		}
		policy.retrySameAccountOnce = settings.RetrySameAccountOnce
	}
	return context.WithValue(ctx, openAIHTTPFirstOutputPolicyKey{}, policy)
}

func openAIHTTPFirstOutputPolicyFromContext(ctx context.Context) (openAIHTTPFirstOutputPolicy, bool) {
	policy, ok := ctx.Value(openAIHTTPFirstOutputPolicyKey{}).(openAIHTTPFirstOutputPolicy)
	return policy, ok
}

type openAIHTTPFirstOutputTiming struct {
	timeout          time.Duration
	imageStream      bool
	retrySameAccount bool
}

func (s *OpenAIGatewayService) openAIHTTPFirstOutputTiming(ctx context.Context, body []byte, reasoningEffort string, models ...string) openAIHTTPFirstOutputTiming {
	policy, ok := openAIHTTPFirstOutputPolicyFromContext(ctx)
	if !ok {
		return openAIHTTPFirstOutputTiming{timeout: s.openAIFirstOutputTimeout(reasoningEffort)}
	}
	for _, model := range models {
		if isOpenAIImageGenerationModel(model) {
			return openAIHTTPFirstOutputTiming{imageStream: true}
		}
	}
	timing := openAIHTTPFirstOutputTiming{
		timeout:          openAIFirstOutputTimeoutForEffort(policy.timeoutSeconds, policy.highEffortTimeoutSeconds, reasoningEffort),
		retrySameAccount: policy.retrySameAccountOnce,
	}
	if !openAIBodyMayDeclareImageGeneration(body) {
		return timing
	}
	request := parseRawJSONView(body)
	choice := request.Get("tool_choice")
	if openAIJSONToolChoiceSelectsExplicitImageGeneration(choice) {
		return openAIHTTPFirstOutputTiming{imageStream: true}
	}
	tools := request.Get("tools")
	if choice.Get("type").String() == "allowed_tools" {
		tools = choice.Get("tools")
		choice = choice.Get("mode")
	}
	if choice.String() == "required" && tools.Get("#").Int() == 1 && openAIJSONToolsContainNativeImageGeneration(tools) {
		return openAIHTTPFirstOutputTiming{imageStream: true}
	}
	// When the upstream can choose the hosted image tool, it may start a billable
	// generation before sending a semantic event. Keep the timer, but skip the extra replay.
	if timing.retrySameAccount && choice.String() != "none" && openAIJSONToolsContainNativeImageGeneration(tools) {
		timing.retrySameAccount = false
	}
	return timing
}

func (timing openAIHTTPFirstOutputTiming) markRetryEligible(err *UpstreamFailoverError) *UpstreamFailoverError {
	if timing.retrySameAccount {
		err.Reason = openAIHTTPFirstOutputRetryReason
	}
	return err
}

// OpenAIHTTPFirstOutputRetryEligible identifies gateway deadlines from replay-eligible HTTP attempts.
func OpenAIHTTPFirstOutputRetryEligible(err error) bool {
	var failover *UpstreamFailoverError
	return errors.As(err, &failover) && failover != nil && failover.Reason == openAIHTTPFirstOutputRetryReason
}
