package tui

import (
	"fmt"
	"strconv"
	"strings"
)

func renderPrivacyDetails(line logLine, timestamp string, width int) string {
	heading := timestamp + line.content
	if len(line.privacyDetails) == 0 {
		return renderWrapped(styleInfo, heading, width)
	}
	if line.collapsed {
		kinds, places := map[string]bool{}, 0
		for _, row := range line.privacyDetails {
			kinds[row.Category] = true
			places += row.Occurrences
		}
		heading = fmt.Sprintf("%s智能脱敏 · %d 类 · %d 个值 · %d 处", timestamp, len(kinds), len(line.privacyDetails), places)
		if _, notice, found := strings.Cut(line.content, "\n"); found {
			heading += "\n" + notice
		}
		return renderWrapped(styleInfo, heading+"\n[e 展开脱敏映射 · Tab 切换浏览 · 原文仅本机]", width)
	}
	rows := [][]string{{"分类", "原文", "替换为（发给模型）", "次数"}}
	for _, entry := range line.privacyDetails {
		// Quote literal values, never interpret Markdown/ANSI from a password,
		// URL, multiline secret or custom replacement as terminal formatting.
		rows = append(rows, []string{strconv.Quote(entry.Category), strconv.Quote(entry.Original), strconv.Quote(entry.Replacement), strconv.Itoa(entry.Occurrences)})
	}
	var body strings.Builder
	body.WriteString(renderWrapped(styleInfo, heading+"\n脱敏映射 · 本条记录对应的请求 · 原文仅在本机内存中显示", width))
	body.WriteByte('\n')
	widths := markdownTableWidths(rows, max(1, width))
	if width >= 88 && tableTotalWidth(widths) <= width && !markdownTableWouldTruncate(rows, widths) {
		body.WriteString(tableBorderLine("top", widths) + "\n")
		body.WriteString(tableRow(rows[0], widths, true) + "\n")
		body.WriteString(tableBorderLine("mid", widths) + "\n")
		for _, row := range rows[1:] {
			body.WriteString(tableRow(row, widths, false) + "\n")
		}
		body.WriteString(tableBorderLine("bottom", widths) + "\n")
	} else {
		for i, row := range rows[1:] {
			text := fmt.Sprintf("%d. %s · %s 处\n原文: %s\n替换为: %s", i+1, row[0], row[3], row[1], row[2])
			body.WriteString(renderWrapped(styleInfo, text, width) + "\n\n")
		}
	}
	body.WriteString(renderWrapped(styleInfo, "[e 折叠映射 · Tab 返回输入]", width))
	return body.String()
}

// Expanding older cards above the current request can otherwise push its local
// mapping out of view. Keep the latest mapping visible when opening from tail.
func (m *AgentModel) focusExpandedPrivacyDetails() bool {
	for i := len(m.lines) - 1; i >= 0; i-- {
		line := m.lines[i]
		if line.kind == "privacy" && len(line.privacyDetails) > 0 && !line.collapsed {
			if at := strings.LastIndex(m.viewportPlain, "脱敏映射"); at >= 0 {
				m.viewport.SetYOffset(strings.Count(m.viewportPlain[:at], "\n"))
				return true
			}
			return false
		}
		if line.kind == "settings_result" || line.kind == "user" {
			return false
		}
	}
	return false
}
