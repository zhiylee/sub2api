package service

import (
	"encoding/json"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const OpenAICacheSubsidyExtraKey = "openai_cache_subsidy"

type openAICacheSubsidy struct {
	limitPercent, minMarginPercent, missingAttributionPercent int
}

// 缺少毛利率不能按 0 处理。界面提供默认值，存量或异常配置一律不自动开启。
func openAICacheSubsidyRule(value any) (openAICacheSubsidy, bool) {
	percent := func(value any) int {
		switch n := value.(type) {
		case int, int64:
			return parseExtraInt(n)
		case float64:
			if n == float64(int(n)) {
				return int(n)
			}
		case json.Number:
			if v, err := n.Int64(); err == nil {
				return int(v)
			}
		}
		return -1
	}
	m, _ := value.(map[string]any)
	rule := openAICacheSubsidy{
		limitPercent:     percent(m["limit_percent"]),
		minMarginPercent: percent(m["min_margin_percent"]),
	}
	if v, ok := m["missing_attribution_percent"]; ok {
		rule.missingAttributionPercent = percent(v)
	}
	return rule, rule.limitPercent >= 1 && rule.limitPercent <= 100 &&
		rule.minMarginPercent >= 0 && rule.minMarginPercent <= 100 &&
		rule.missingAttributionPercent >= 0 && rule.missingAttributionPercent <= 100
}

func validateOpenAIBillingExtra(extra map[string]any) error {
	if err := ValidateOpenAIAccountFastExtra(extra); err != nil {
		return err
	}
	if v, exists := extra[OpenAIPromptCacheLegacyCompatExtraKey]; exists {
		if _, ok := v.(bool); !ok {
			return infraerrors.BadRequest("OPENAI_PROMPT_CACHE_COMPAT_INVALID", OpenAIPromptCacheLegacyCompatExtraKey+" must be a boolean")
		}
	}
	value, supplied := extra[OpenAICacheSubsidyExtraKey]
	if !supplied {
		return nil
	}
	rules, ok := value.(map[string]any)
	if !ok {
		return infraerrors.BadRequest("OPENAI_CACHE_SUBSIDY_INVALID", "openai_cache_subsidy must be an object keyed by model")
	}
	seen := make(map[string]bool, len(rules))
	for model, rule := range rules {
		key := openAIPromptCacheModelID(model)
		if _, valid := openAICacheSubsidyRule(rule); !valid || key == "" || strings.TrimSpace(model) != model || strings.ContainsAny(model, "*\r\n") {
			return infraerrors.BadRequest("OPENAI_CACHE_SUBSIDY_INVALID", "Expected an exact model, integer limit_percent (1–100), min_margin_percent (0–100) and optional missing_attribution_percent (0–100)")
		}
		if seen[key] {
			return infraerrors.BadRequest("OPENAI_CACHE_SUBSIDY_INVALID", "Duplicate cache subsidy for model "+key)
		}
		seen[key] = true
	}
	return nil
}

func openAICacheSubsidyFor(account *Account, model string) (openAICacheSubsidy, bool) {
	if !openAIPromptCacheEnabled(account, model) {
		return openAICacheSubsidy{}, false
	}
	rules, _ := account.Extra[OpenAICacheSubsidyExtraKey].(map[string]any)
	id := openAIPromptCacheModelID(model)
	if rule, found := rules[id]; found {
		return openAICacheSubsidyRule(rule)
	}
	for name, rule := range rules {
		if openAIPromptCacheModelID(name) == id {
			return openAICacheSubsidyRule(rule)
		}
	}
	return openAICacheSubsidy{}, false
}

// 账号编辑表单按优化列表中的原名读写规则。API 分别保存两项配置时可能用了同一模型的不同别名。
func (a *Account) OpenAICacheSubsidiesForEdit() map[string]any {
	rules, _ := a.Extra[OpenAICacheSubsidyExtraKey].(map[string]any)
	if len(rules) == 0 {
		return rules
	}
	names := make(map[string]string)
	for _, name := range openAIPromptCacheModels(a) {
		names[openAIPromptCacheModelID(name)] = strings.TrimSpace(name)
	}
	aligned := make(map[string]any, len(rules))
	for name, rule := range rules {
		if selected := names[openAIPromptCacheModelID(name)]; selected != "" {
			name = selected
		}
		aligned[name] = rule
	}
	return aligned
}

// OpenAIPromptCacheModelUpdates 供诊断页在同一事务里关闭优化和对应补贴，避免重新开启优化时恢复旧补贴。
func OpenAIPromptCacheModelUpdates(account *Account, models []string) map[string]any {
	updates := map[string]any{openAIPromptCacheModelsKey: models}
	if rules, ok := account.Extra[OpenAICacheSubsidyExtraKey].(map[string]any); ok {
		retained := make(map[string]any)
		next := &Account{Platform: account.Platform, Type: account.Type, Extra: updates}
		for name, rule := range rules {
			if openAIPromptCacheEnabled(next, name) && openAIPromptCacheEnabled(account, name) {
				retained[name] = rule
			}
		}
		updates[OpenAICacheSubsidyExtraKey] = retained
	}
	return updates
}
