package service

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const SettingKeyModelPlazaCalculator = "model_plaza_calculator"

type ModelPlazaCalculatorSettings struct {
	RecommendedModels []string         `json:"recommended_models"`
	DefaultGroups     map[string]int64 `json:"default_groups"`
}

func emptyPlazaCalculatorSettings() ModelPlazaCalculatorSettings {
	return ModelPlazaCalculatorSettings{RecommendedModels: []string{}, DefaultGroups: map[string]int64{}}
}

func validRecommendedModel(name string) bool {
	return name != "" && len(name) <= 512 && name == strings.TrimSpace(name) &&
		!strings.Contains(name, "*") && !strings.ContainsFunc(name, unicode.IsControl)
}

// 模型或分组可能临时下线，保存设置时只校验格式，向用户展示时再按可见范围筛选。
func (s *ModelPlazaCalculatorSettings) normalize() error {
	if len(s.RecommendedModels) > 4 {
		return infraerrors.BadRequest("INVALID_PLAZA_CALCULATOR", "at most four recommended models are allowed")
	}
	if s.RecommendedModels == nil {
		s.RecommendedModels = []string{}
	}
	if s.DefaultGroups == nil {
		s.DefaultGroups = map[string]int64{}
	}
	for i, name := range s.RecommendedModels {
		name = strings.TrimSpace(name)
		if !validRecommendedModel(name) {
			return infraerrors.BadRequest("INVALID_PLAZA_CALCULATOR", "invalid recommended model ID")
		}
		if slices.Contains(s.RecommendedModels[:i], name) {
			return infraerrors.BadRequest("INVALID_PLAZA_CALCULATOR", "duplicate recommended model ID")
		}
		s.RecommendedModels[i] = name
	}
	for platform, id := range s.DefaultGroups {
		if !domain.IsGroupPlatform(platform) || id <= 0 {
			return infraerrors.BadRequest("INVALID_PLAZA_CALCULATOR", "invalid default group platform or ID")
		}
	}
	return nil
}

func parsePlazaCalculatorSettings(raw string) ModelPlazaCalculatorSettings {
	var settings ModelPlazaCalculatorSettings
	if raw == "" || json.Unmarshal([]byte(raw), &settings) != nil || settings.normalize() != nil {
		return emptyPlazaCalculatorSettings()
	}
	return settings
}

func (m *PlazaModel) hasCalculatorPricing() bool {
	p := m.Pricing
	if p == nil || !isTokenBillingMode(p.BillingMode) {
		return false
	}
	valid := func(price *float64) bool {
		return price != nil && *price >= 0 && !math.IsInf(*price, 1)
	}
	if valid(p.InputPrice) || valid(p.OutputPrice) {
		return true
	}
	for _, tier := range p.Intervals {
		if tier.MinTokens == 0 && (valid(tier.InputPrice) || valid(tier.OutputPrice)) {
			return true
		}
	}
	return false
}

// CalculatorModels 与管理端和用户端共用同一份可估算模型列表。
func (g *PlazaGroup) CalculatorModels() []string {
	var names []string
	for i := range g.Models {
		if validRecommendedModel(g.Models[i].Name) && g.Models[i].hasCalculatorPricing() {
			names = append(names, g.Models[i].Name)
		}
	}
	// ListGroups 已按名称排序，组合分组中跨平台的同名模型只展示一次。
	return slices.Compact(names)
}

func (s ModelPlazaCalculatorSettings) ForVisibleGroups(groups []PlazaGroup) ModelPlazaCalculatorSettings {
	out := emptyPlazaCalculatorSettings()
	if len(s.RecommendedModels) == 0 && len(s.DefaultGroups) == 0 {
		return out
	}
	visible := make(map[string]bool)
	for i := range groups {
		g := &groups[i]
		names := g.CalculatorModels()
		if len(names) == 0 {
			continue
		}
		if s.DefaultGroups[g.Platform] == g.ID {
			out.DefaultGroups[g.Platform] = g.ID
		}
		for _, name := range names {
			visible[name] = true
		}
	}
	for _, name := range s.RecommendedModels {
		if visible[name] {
			out.RecommendedModels = append(out.RecommendedModels, name)
		}
	}
	return out
}
