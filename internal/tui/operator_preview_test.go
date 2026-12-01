package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func TestOperatorConversationReviewFrames(t *testing.T) {
	dir := os.Getenv("DEEPSENTRY_UI_REVIEW_DIR")
	if dir == "" {
		t.Skip("visual review export not requested")
	}
	t.Setenv("DEEPSENTRY_FANCY", "1")
	t.Setenv("DEEPSENTRY_COLOR", "1")
	t.Setenv("DEEPSENTRY_PLAIN", "")
	t.Setenv("TERM", "xterm-256color")
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(old); applyTerminalPalette(darkTerminalPalette()) })
	for _, theme := range []string{"dark", "light"} {
		if theme == "dark" {
			applyTerminalPalette(darkTerminalPalette())
		} else {
			applyTerminalPalette(lightTerminalPalette())
		}
		for _, size := range [][2]int{{72, 28}, {135, 41}} {
			m := NewAgentModel(nil, "deepseek / fixture", "local", 30, true, false, StartupInfo{})
			m.width, m.height = size[0], size[1]
			m.recalcLayout()
			m.appendSubmittedUserLine("/settings 以后模型超时改成三分钟", false, "", nil)
			m.appendLine("settings_result", "已保存模型请求超时 · 180 秒", "")
			m.appendSubmittedUserLine("/ask 帮我解释智能脱敏是怎样工作的", false, "", nil)
			m.appendLine("answer", "## 请求在本机脱敏后发送\n\n**原始敏感值留在本机**，模型只接收替代标记。\n\n1. 识别地址、账号、口令和自定义格式。\n2. 将敏感值替换为占位符，再提交模型。\n3. 收到回复后，在本机还原对应的值。\n\n### 配置方式\n\n直接输入想改的设置，或使用 `/settings`。例如：\n\n```text\n以后把 EDGE- 加四位数字这种设备标签也遮住\n```\n\n- 日常提问：直接在输入框发送\n- 单轮问答：可选用 `/ask`，不会执行工具", "")
			m.refreshViewport()
			m.viewport.GotoTop()
			_, frame := stripFrameMarkers([]byte(m.View()))
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-%dx%d-operator.ansi", theme, size[0], size[1])), frame, 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// Uses the production reply renderer and synthetic values to review the
// screenshot's keycap/code boundary without retaining personal input.
func TestNumberedReplyLayoutReviewFrames(t *testing.T) {
	dir := os.Getenv("DEEPSENTRY_UI_REVIEW_DIR")
	if dir == "" {
		t.Skip("visual review export not requested")
	}
	old := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(old); applyTerminalPalette(darkTerminalPalette()) })
	const body = "收到顺序如下（第 1 条最早）：\n\n1️⃣密码 → `sample-value-01`\n2️⃣「刚才那个密码更正一下」 → `sample-value-02`\n3️⃣手机号 → `13800138000`\n\n### 倒序输出（最新 → 最早）\n\n3️⃣`13800138000`\n2️⃣`sample-value-02`\n1️⃣`sample-value-01`\n\n**结论：** 已按最新到最早的顺序整理。编号和正文分列，较长的说明按正文起点换行。\n\n✅**配置已生效**，详细记录仍可向上滚动查看。"
	for _, mode := range []string{"dark", "light", "legacy", "plain"} {
		t.Setenv("DEEPSENTRY_LEGACY_CONSOLE", "")
		t.Setenv("DEEPSENTRY_FANCY", "1")
		t.Setenv("DEEPSENTRY_COLOR", "1")
		t.Setenv("DEEPSENTRY_NO_COLOR", "")
		t.Setenv("TERM", "xterm-256color")
		lipgloss.SetColorProfile(termenv.TrueColor)
		theme := mode
		if mode == "legacy" || mode == "plain" {
			theme = "dark"
			t.Setenv("DEEPSENTRY_FANCY", "")
			t.Setenv("DEEPSENTRY_LEGACY_CONSOLE", "1")
			lipgloss.SetColorProfile(termenv.ANSI)
		}
		if mode == "plain" {
			t.Setenv("DEEPSENTRY_COLOR", "")
			t.Setenv("DEEPSENTRY_NO_COLOR", "1")
		}
		ConfigureTerminalPreferences(theme)
		for _, size := range [][2]int{{40, 40}, {60, 34}, {100, 28}} {
			rendered := renderOperatorReply(body, "模型回复", "[23:43:21]", size[0])
			if mode == "plain" {
				rendered = stripANSIForTest(rendered)
			}
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-%dx%d-numbered-reply.ansi", mode, size[0], size[1])), []byte(rendered), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
