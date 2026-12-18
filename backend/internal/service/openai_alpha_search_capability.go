package service

import (
	"context"
	"errors"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	OpenAIAlphaSearchModeExtraKey  = "openai_alpha_search_mode"
	OpenAIAlphaSearchProbeExtraKey = "openai_alpha_search_probe"

	// A relay can add Alpha Search without changing its connection settings.
	// Re-admit the account after this interval so real traffic can verify recovery.
	OpenAIAlphaSearchUnsupportedTTL = 24 * time.Hour
)

type OpenAIAlphaSearchMode string

const (
	OpenAIAlphaSearchModeAuto     OpenAIAlphaSearchMode = "auto"
	OpenAIAlphaSearchModeDisabled OpenAIAlphaSearchMode = "disabled"
)

type OpenAIAlphaSearchProbeVerdict string

const (
	OpenAIAlphaSearchProbeUnknown     OpenAIAlphaSearchProbeVerdict = "unknown"
	OpenAIAlphaSearchProbeSupported   OpenAIAlphaSearchProbeVerdict = "supported"
	OpenAIAlphaSearchProbeUnsupported OpenAIAlphaSearchProbeVerdict = "unsupported"
)

type OpenAIAlphaSearchProbe struct {
	Verdict    OpenAIAlphaSearchProbeVerdict `json:"verdict"`
	CheckedAt  time.Time                     `json:"checked_at"`
	Model      string                        `json:"model,omitempty"`
	HTTPStatus int                           `json:"http_status,omitempty"`
	Reason     string                        `json:"reason,omitempty"`
}

var ErrOpenAIAlphaSearchProbeStale = errors.New("alpha search probe configuration or observation changed")

type OpenAIAlphaSearchProbeRepository interface {
	UpdateOpenAIAlphaSearchProbe(context.Context, *Account, OpenAIAlphaSearchProbe) error
}

func SupportsOpenAIAlphaSearchMode(platform, accountType string) bool {
	return platform == PlatformOpenAI && (accountType == AccountTypeAPIKey || accountType == AccountTypeOAuth)
}

func (a *Account) OpenAIAlphaSearchMode() OpenAIAlphaSearchMode {
	if a != nil && SupportsOpenAIAlphaSearchMode(a.Platform, a.Type) &&
		a.Extra[OpenAIAlphaSearchModeExtraKey] == string(OpenAIAlphaSearchModeDisabled) {
		return OpenAIAlphaSearchModeDisabled
	}
	return OpenAIAlphaSearchModeAuto
}

func (a *Account) IsOpenAIAlphaSearchProbeAccount() bool {
	return a != nil && a.Platform == PlatformOpenAI && a.Type == AccountTypeAPIKey && !a.IsShadow()
}

func (a *Account) OpenAIAlphaSearchProbe() *OpenAIAlphaSearchProbe {
	if a == nil {
		return nil
	}
	data, ok := a.Extra[OpenAIAlphaSearchProbeExtraKey].(map[string]any)
	if !ok {
		return nil
	}
	verdict, _ := data["verdict"].(string)
	p := OpenAIAlphaSearchProbe{
		Verdict:   OpenAIAlphaSearchProbeVerdict(verdict),
		CheckedAt: parseExtraTime(data["checked_at"]),
	}
	switch p.Verdict {
	case OpenAIAlphaSearchProbeUnknown, OpenAIAlphaSearchProbeSupported, OpenAIAlphaSearchProbeUnsupported:
	default:
		return nil
	}
	if p.CheckedAt.IsZero() {
		return nil
	}
	p.Model, _ = data["model"].(string)
	p.Reason, _ = data["reason"].(string)
	p.HTTPStatus = parseExtraInt(data["http_status"])
	return &p
}

func (p *OpenAIAlphaSearchProbe) ExcludesAccount(now time.Time) bool {
	return p.CurrentVerdict(now) == OpenAIAlphaSearchProbeUnsupported
}

func (p *OpenAIAlphaSearchProbe) CurrentVerdict(now time.Time) OpenAIAlphaSearchProbeVerdict {
	if p != nil && p.CheckedAt.Add(OpenAIAlphaSearchUnsupportedTTL).After(now) {
		return p.Verdict
	}
	return OpenAIAlphaSearchProbeUnknown
}

// ValidateOpenAIAPIKeyEndpointSelection checks the administrator's selection.
// A temporary negative probe does not change which endpoints were selected.
func (a *Account) ValidateOpenAIAPIKeyEndpointSelection() error {
	if a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey || a.OpenAIAlphaSearchMode() != OpenAIAlphaSearchModeDisabled {
		return nil
	}
	configured, found := a.openAIEndpointCapabilitySet()
	if !found || configured[string(OpenAIEndpointCapabilityChatCompletions)] ||
		configured[string(OpenAIEndpointCapabilityEmbeddings)] || configured[string(OpenAIEndpointCapabilitySeedance)] {
		return nil
	}
	return infraerrors.BadRequest("OPENAI_ENDPOINT_CAPABILITIES_REQUIRED", "Select at least one endpoint capability")
}

// Account settings own the mode. The probe observation is written only by its
// repository method and never accepted from a stale or hand-edited admin form.
func normalizeOpenAIAlphaSearchModeExtra(platform, accountType string, extra map[string]any) (*OpenAIAlphaSearchMode, error) {
	delete(extra, OpenAIAlphaSearchProbeExtraKey)
	raw, provided := extra[OpenAIAlphaSearchModeExtraKey]
	if !provided {
		return nil, nil
	}
	if !SupportsOpenAIAlphaSearchMode(platform, accountType) {
		return nil, infraerrors.BadRequest("INVALID_OPENAI_ALPHA_SEARCH_ACCOUNT", "Alpha Search settings require an OpenAI API key or OAuth account")
	}
	value, _ := raw.(string)
	mode := OpenAIAlphaSearchMode(value)
	if mode != OpenAIAlphaSearchModeAuto && mode != OpenAIAlphaSearchModeDisabled {
		return nil, infraerrors.BadRequest("INVALID_OPENAI_ALPHA_SEARCH_MODE", "openai_alpha_search_mode must be auto or disabled")
	}
	return &mode, nil
}
