package analyzer

import "strings"

const (
	summaryHeader   = "【分层上下文摘要】"
	fallbackHeader  = "【前情提要】"
	goalHeader      = "【原始用户目标】"
	directiveHeader = "【最新用户补充/修正】"
)

// HistoryUserGoal returns the original goal as stored, including any masking.
// The first retained user turn after compaction may only be a correction.
func HistoryUserGoal(history []Message) string {
	return firstHistoryUserGoal(history)
}

// HistoryLatestDirective returns the latest user turn, even if it now lives
// in a compacted summary. It never promotes model or tool output to a turn.
func HistoryLatestDirective(history []Message) string {
	return latestHistoryUserDirective(history)
}

func historyInstructions(history []Message) (goal, latest Message) {
	for _, m := range history {
		if IsRealUserTurn(m) {
			latest = instructionMessage(m, m.Content)
			if goal.Content == "" {
				goal = latest
			}
			continue
		}
		if m.Role != "system" {
			continue
		}
		// Only read the reserved opening fields. The model's free-form summary,
		// arbitrary system notes and tool output must never supply a new goal.
		header, body, ok := strings.Cut(strings.TrimSpace(m.Content), "\n")
		if !ok || header != summaryHeader && !strings.HasPrefix(header, fallbackHeader+"(摘要服务不可用") {
			continue
		}
		body = strings.TrimSpace(body)
		if !strings.HasPrefix(body, goalHeader+"\n") {
			continue
		}
		field, rest := splitInstruction(body[len(goalHeader)+1:])
		if goal.Content == "" {
			goal = instructionMessage(m, field)
		}
		latest = goal
		if strings.HasPrefix(rest, directiveHeader+"\n") {
			field, _ = splitInstruction(rest[len(directiveHeader)+1:])
			latest = instructionMessage(m, field)
		}
	}
	return goal, latest
}

func splitInstruction(text string) (string, string) {
	// Pre-envelope fallback snapshots ended the final field with this note.
	text, _, _ = strings.Cut(text, "\n较早原始对话已省略；以上固定信息与最近步骤继续有效。")
	// User instructions often have their own 【限制】 or 【输出】 headings.
	// Only the known fields of the envelope can terminate an instruction.
	for offset := 0; offset < len(text); {
		i := strings.Index(text[offset:], "\n【")
		if i < 0 {
			break
		}
		offset += i + 1
		rest := text[offset:]
		for _, marker := range []string{directiveHeader, "【结构化线索】", "【已加载 Skill】", "【原始记录引用】", "【上一次有效摘要】", fallbackHeader} {
			if strings.HasPrefix(rest, marker) {
				return strings.TrimSpace(text[:offset]), rest
			}
		}
	}
	return strings.TrimSpace(text), ""
}

// Keep the redaction mapping when reusing a field in another summary.
func instructionMessage(source Message, text string) Message {
	return Message{Role: "system", Content: strings.TrimSpace(text), ProtectedReport: source.ProtectedReport, privacyReferences: source.privacyReferences, semanticData: true}
}

// Keep each field separate through masking so aliases in an older protected
// summary are carried forward without restoring raw values into the checkpoint.
func historyEnvelope(header string, goal, latest Message, pinned string) []Message {
	parts := []Message{{Role: "system", Content: header}}
	distinct := latest.Content != goal.Content
	if goal.Content != "" {
		goal.Content = goalHeader + "\n" + trimContextText(goal.Content, summaryGoalBudgetBytes)
		parts = append(parts, goal)
	}
	if distinct && latest.Content != "" {
		latest.Content = directiveHeader + "\n" + trimContextText(latest.Content, summaryDirectiveBudgetBytes)
		parts = append(parts, latest)
	}
	if strings.TrimSpace(pinned) != "" {
		parts = append(parts, Message{Role: "system", Content: "【结构化线索】\n" + trimContextText(pinned, 8000), semanticData: true})
	}
	return parts
}
