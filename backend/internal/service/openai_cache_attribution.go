package service

import (
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type openAICacheAttribution struct {
	InputTokens              int
	CachedTokens             int
	AttributedCachedTokens   *int
	InstructionsTokens       *int
	InstructionsCachedTokens *int
	Status                   string

	summaryStart, summaryEnd int
	parts                    []openAICachedPart
}

// 保留每项的原始命中数用于对齐汇总。补贴只按可计入的累计值选档。
type openAICachedPart struct {
	count, eligibleTotal int
	start, end           int
}

func openAICacheTokenCount(value gjson.Result) (int, bool) {
	if value.Type != gjson.Number {
		return 0, false
	}
	n, err := strconv.Atoi(value.Raw)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func parseOpenAICacheAttribution(usage gjson.Result) *openAICacheAttribution {
	total, totalOK := openAICacheTokenCount(usage.Get("input_tokens"))
	summary := usage.Get("input_tokens_details.cached_tokens")
	cached, cachedOK := openAICacheTokenCount(summary)
	a := &openAICacheAttribution{InputTokens: total, CachedTokens: cached, Status: "invalid"}
	attribution := usage.Get("attribution")
	if !attribution.Exists() {
		a.Status = "missing"
		return a
	}
	if !totalOK || !cachedOK || cached > total || !attribution.IsObject() {
		return a
	}
	a.summaryStart = summary.Index - usage.Index
	a.summaryEnd = a.summaryStart + len(summary.Raw)

	var inputSum, cachedSum, eligibleSum int
	var seen, seenItems, seenFields, invalid, mismatch bool
	// 保留两个分组及组内的响应顺序，request_fields 中的 instructions 只计一次。
	attribution.ForEach(func(group, parts gjson.Result) bool {
		switch group.Str {
		case "items":
			invalid = seenItems || (!parts.IsObject() && !parts.IsArray())
			seenItems = true
		case "request_fields":
			invalid = seenFields || !parts.IsObject()
			seenFields = true
		default:
			return true
		}
		if invalid {
			return false
		}
		// 连续前缀只约束 items。顶层字段的命中独立于消息顺序。
		prefixEnded := false
		parts.ForEach(func(key, part gjson.Result) bool {
			seen = true
			input, inputOK := openAICacheTokenCount(part.Get("input_tokens"))
			hit := part.Get("cached_tokens")
			count, countOK := openAICacheTokenCount(hit)
			if !part.IsObject() || !inputOK || !countOK || count > input {
				invalid = true
				return false
			}
			if group.Str == "request_fields" && key.Str == "instructions" {
				if a.InstructionsTokens != nil {
					invalid = true
					return false
				}
				a.InstructionsTokens, a.InstructionsCachedTokens = new(input), new(count)
			}
			if input > total-inputSum {
				mismatch = true
				return true
			}
			inputSum += input
			cachedSum += count
			if !prefixEnded {
				eligibleSum += count
			}
			if group.Str == "items" && count < input {
				prefixEnded = true
			}
			if count > 0 {
				start := hit.Index - usage.Index
				a.parts = append(a.parts, openAICachedPart{count, eligibleSum, start, start + len(hit.Raw)})
			}
			return true
		})
		return !invalid
	})
	if invalid || !seen {
		return a
	}
	if mismatch || inputSum != total {
		a.Status = "input_mismatch"
		return a
	}
	a.AttributedCachedTokens = &cachedSum
	a.Status = "valid"
	if cachedSum < cached {
		a.Status = "cached_mismatch"
	}
	return a
}

func (a *openAICacheAttribution) candidateCount(rule openAICacheSubsidy) int {
	percent := rule.limitPercent
	if a.Status == "missing" {
		percent = min(percent, rule.missingAttributionPercent)
	} else if a.Status != "valid" {
		return 0
	}
	if a.CachedTokens == 0 || percent < 1 || percent > 100 {
		return 0
	}
	limit := (a.InputTokens/100)*percent + (a.InputTokens%100)*percent/100
	if a.CachedTokens >= limit {
		return 0
	}
	if a.Status == "missing" {
		return limit - a.CachedTokens
	}
	n := sort.Search(len(a.parts), func(i int) bool { return a.parts[i].eligibleTotal > limit })
	if n == 0 || a.parts[n-1].eligibleTotal <= a.CachedTokens {
		return 0
	}
	return n
}

// 分项有效时只选完整分项，缺分项时按整数 token 选档，无需为长上下文分配逐 token 的候选列表。
func (a *openAICacheAttribution) candidateTokens(i int) int {
	if a.Status == "missing" {
		return a.CachedTokens + i + 1
	}
	return a.parts[i].eligibleTotal
}

// 先试上限内最高档，毛利不足再二分回退。
func (a *openAICacheAttribution) subsidizedCachedTokens(rule openAICacheSubsidy, eligible func(int) bool) int {
	n := a.candidateCount(rule)
	if n == 0 || eligible == nil {
		return a.CachedTokens
	}
	if top := a.candidateTokens(n - 1); eligible(top) {
		return top
	}
	firstRejected := sort.Search(n-1, func(i int) bool {
		candidate := a.candidateTokens(i)
		return candidate > a.CachedTokens && !eligible(candidate)
	})
	if firstRejected == 0 {
		return a.CachedTokens
	}
	return max(a.CachedTokens, a.candidateTokens(firstRejected-1))
}

// usage 必须是解析时的同一个用量对象。原汇总可能落在某一项内部，即使没有补贴也要截断后续值。
func (a *openAICacheAttribution) rewriteUsage(usage gjson.Result, billedCached int) (string, error) {
	if a.Status == "missing" {
		if billedCached == a.CachedTokens {
			return usage.Raw, nil
		}
		if a.CachedTokens == 0 || billedCached < a.CachedTokens || billedCached > a.InputTokens {
			return "", errors.New("billed cached tokens outside input range")
		}
		return sjson.Set(usage.Raw, "input_tokens_details.cached_tokens", billedCached)
	}
	if a.Status != "valid" {
		return sjson.Delete(usage.Raw, "attribution")
	}
	if billedCached < a.CachedTokens || billedCached > *a.AttributedCachedTokens {
		return "", errors.New("billed cached tokens outside reported attribution")
	}
	if billedCached == a.CachedTokens && billedCached == *a.AttributedCachedTokens {
		return usage.Raw, nil
	}

	// 汇总字段可在 attribution 前或后。按字节顺序一次写出全部变动，长会话不重复复制分项。
	var b strings.Builder
	summary := strconv.Itoa(billedCached)
	b.Grow(len(usage.Raw) + len(summary))
	var from int
	copyUntil := func(end int) {
		if from <= a.summaryStart && a.summaryStart < end {
			_, _ = b.WriteString(usage.Raw[from:a.summaryStart])
			_, _ = b.WriteString(summary)
			from = a.summaryEnd
		}
		_, _ = b.WriteString(usage.Raw[from:end])
	}
	remaining := billedCached
	var previous int
	for _, part := range a.parts {
		// 无补贴时保留上游汇总，补贴时跳过前缀中断后的消息，避免挤占顶层字段。
		count := part.count
		if billedCached > a.CachedTokens {
			count = part.eligibleTotal - previous
			previous = part.eligibleTotal
		}
		count = min(count, remaining)
		remaining -= count
		if count != part.count {
			copyUntil(part.start)
			_, _ = b.WriteString(strconv.Itoa(count))
			from = part.end
		}
	}
	if remaining != 0 {
		return "", errors.New("billed cached tokens exceed eligible attribution")
	}
	copyUntil(len(usage.Raw))
	return b.String(), nil
}
