package analyzer

import (
	"slices"
	"sort"
	"strings"
)

// Masking can expand a tiny field into many aliases. Apply the final limit
// after masking, leaving room for the role and the separators. Allocate short
// fields first so a large report cannot crowd out the goal or a correction.
func boundedSummaryText(parts []string, budget int) string {
	text := strings.Join(parts, "\n\n")
	if budget <= 0 {
		return text
	}
	available := budget - EstimateMessagesTokens([]Message{{Role: "system"}})
	if available <= 0 {
		return ""
	}
	if EstimateTextTokens(text) <= available {
		return text
	}
	limit := max(4, available/48)
	if len(parts) > limit {
		parts[limit-1] = strings.Join(parts[limit-1:], "\n\n")
		parts = parts[:limit]
	}
	available -= len(parts) - 1
	if available < len(parts) {
		return trimContextTextToTokens(text, budget-EstimateMessagesTokens([]Message{{Role: "system"}}))
	}
	order := make([]int, len(parts))
	costs := make([]int, len(parts))
	for i, p := range parts {
		order[i], costs[i] = i, EstimateTextTokens(p)
	}
	sort.SliceStable(order, func(i, j int) bool { return costs[order[i]] < costs[order[j]] })
	for k, i := range order {
		share := available / (len(order) - k)
		if costs[i] > share {
			parts[i] = trimContextTextToTokens(parts[i], share)
		}
		available -= EstimateTextTokens(parts[i])
	}
	return strings.Join(parts, "\n\n")
}

func prependSummary(summary Message, tail []Message, budget int) []Message {
	if summary.Content == "" || budget > 0 && EstimateMessagesTokens([]Message{summary})+EstimateMessagesTokens(tail) > budget {
		return tail
	}
	return append([]Message{summary}, tail...)
}

// Walk backwards by whole native call groups. A keepRecent boundary may
// expand by a few messages so that the newest batch stays usable. Summaries
// consume an oversized group in full. Only the no-model fallback trims it.
func recentHistoryTail(history []Message, keepRecent, budget int, fallback bool) (start int, tail []Message) {
	start = len(history)
	limit := max(0, len(history)-keepRecent)
	for start > limit && budget != 0 {
		i := start - 1
		if history[i].Role == "tool" {
			for i > 0 && history[i-1].Role == "tool" {
				i--
			}
			if i > 0 && history[i-1].Role == "assistant" && len(history[i-1].ToolCalls) > 0 {
				i--
			}
		}
		unit := history[i:start]
		if len(unit[0].ToolCalls) > 0 || unit[0].Role == "tool" {
			unit = completeNativeGroup(unit)
		}
		if budget > 0 {
			cost := EstimateMessagesTokens(unit)
			if cost > budget {
				if !fallback {
					break
				}
				unit = fitRecentUnit(unit, budget)
				if len(unit) == 0 {
					break
				}
				cost = EstimateMessagesTokens(unit)
			}
			budget -= cost
		}
		start = i
		for j := len(unit) - 1; j >= 0; j-- {
			tail = append(tail, unit[j])
		}
	}
	slices.Reverse(tail)
	return start, tail
}

// A checkpoint may have interrupted or unmatched results. Only replay
// native messages when their call IDs are unambiguous and paired.
func completeNativeGroup(unit []Message) []Message {
	pending := make(map[string]bool, len(unit[0].ToolCalls))
	for _, call := range unit[0].ToolCalls {
		if call.ID == "" || pending[call.ID] {
			return toolFeedback(unit)
		}
		pending[call.ID] = true
	}
	if unit[0].Role != "assistant" {
		return toolFeedback(unit)
	}
	for _, m := range unit[1:] {
		if !pending[m.ToolCallID] {
			return toolFeedback(unit)
		}
		delete(pending, m.ToolCallID)
	}
	if len(pending) != 0 {
		return PatchDanglingToolCalls(unit)
	}
	return unit
}

// Preserve each result's own masking map, even when a provider's required
// reasoning or call arguments cannot fit. Never cut JSON or fake a call ID.
func toolFeedback(unit []Message) []Message {
	out := make([]Message, 0, len(unit))
	for _, m := range unit {
		if m.Role == "assistant" && len(unit) > 1 {
			continue
		}
		m.Role, m.Synthetic = "user", true
		m.ID, m.Name, m.ToolCallID, m.ToolCalls, m.ReasoningContent = "", "", "", nil, ""
		m.Content = "Output:\n【工具调用记录已省略】\n" + m.Content
		out = append(out, m)
	}
	return out
}

func fitRecentUnit(unit []Message, budget int) []Message {
	out := slices.Clone(unit)
	for i := range out {
		out[i].Content = ""
	}
	overhead := EstimateMessagesTokens(out)
	if overhead+len(out) > budget {
		// Omit oversized images first. Keep native role pairs if the
		// remaining metadata fits.
		unit = slices.Clone(unit)
		for i := range out {
			if len(out[i].Attachments) > 0 {
				out[i].Attachments = nil
				unit[i].Attachments = nil
				unit[i].Content += "\n【图片因上下文预算不足已省略】"
			}
		}
		overhead = EstimateMessagesTokens(out)
	}
	if overhead+len(out) > budget {
		if len(unit[0].ToolCalls) > 0 {
			feedback := toolFeedback(unit)
			_, tail := recentHistoryTail(feedback, len(feedback), budget, true)
			return tail
		}
		// Ordinary text can be retained without the hidden reasoning.
		out[0].ReasoningContent = ""
		overhead = EstimateMessagesTokens(out)
		if overhead+len(out) > budget || strings.TrimSpace(unit[0].Content) == "" {
			return nil
		}
	}
	available := budget - overhead
	for i, m := range unit {
		out[i].Content = trimContextTextToTokens(m.Content, available/(len(out)-i))
		available -= EstimateTextTokens(out[i].Content)
	}
	return out
}
