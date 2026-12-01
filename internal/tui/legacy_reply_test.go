package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func TestLegacyOperatorRepliesUseSafeFramesAndFitSmallWindows(t *testing.T) {
	t.Setenv("DEEPSENTRY_LEGACY_CONSOLE", "1")
	t.Setenv("DEEPSENTRY_FANCY", "")
	t.Setenv("DEEPSENTRY_EMOJI", "")
	old := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(old); applyTerminalPalette(darkTerminalPalette()) })
	const body = "## ✅排查结论\n\n**服务正常**，保留原始证据。\n\n| 项目 | 结果 |\n|---|---|\n| 中文日志路径 | C:\\运维记录\\系统排查\\结果.md |\n\n- 👩‍💻下一步：检查日志\n\n```powershell\nGet-Content C:\\运维记录\\系统排查\\结果.md\n```"
	for _, profile := range []termenv.Profile{termenv.ANSI, termenv.ANSI256, termenv.TrueColor} {
		lipgloss.SetColorProfile(profile)
		for _, theme := range []string{"dark", "light"} {
			t.Setenv("DEEPSENTRY_COLOR", "1")
			ConfigureTerminalPreferences(theme)
			for _, width := range []int{24, 40, 60, 80, 120} {
				rendered := renderOperatorReply(body, "模型回复", "[12:34:56]", width)
				plain := stripANSIForTest(rendered)
				if strings.ContainsAny(plain, "│╭╰👩✅") {
					t.Fatalf("legacy reply has unsupported decorations: %q", plain)
				}
				if profile != termenv.TrueColor && (strings.Contains(rendered, "38;2") || strings.Contains(rendered, "48;2")) {
					t.Fatal("low-color terminal received RGB")
				}
				for _, line := range strings.Split(rendered, "\n") {
					if displayWidth(line) > width {
						t.Fatalf("reply width=%d exceeded %d", displayWidth(line), width)
					}
				}
				flat := strings.ReplaceAll(plain, "\n", "")
				for _, want := range []string{"12:34:56", "服务正常", "Get-Content"} {
					if !strings.Contains(flat, want) {
						t.Fatalf("reply lost %q", want)
					}
				}
			}
		}
	}
	t.Setenv("DEEPSENTRY_COLOR", "")
	t.Setenv("DEEPSENTRY_NO_COLOR", "1")
	ConfigureTerminalPreferences("dark")
	if rendered := renderOperatorReply("内容", "模型回复", "[12:34:56]", 40); strings.Contains(rendered, "38;") || strings.Contains(rendered, "48;") {
		t.Fatal("colorless reply introduced colors")
	}
}

func TestLegacyConversationReviewFrames(t *testing.T) {
	dir := os.Getenv("DEEPSENTRY_UI_REVIEW_DIR")
	if dir == "" {
		t.Skip("visual review export not requested")
	}
	t.Setenv("DEEPSENTRY_LEGACY_CONSOLE", "1")
	t.Setenv("DEEPSENTRY_FANCY", "")
	t.Setenv("DEEPSENTRY_EMOJI", "")
	t.Setenv("DEEPSENTRY_COLOR", "1")
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.ANSI)
	t.Cleanup(func() { lipgloss.SetColorProfile(old); applyTerminalPalette(darkTerminalPalette()) })
	for _, theme := range []string{"dark", "light"} {
		ConfigureTerminalPreferences(theme)
		for _, size := range [][2]int{{60, 20}, {80, 25}, {120, 30}} {
			m := NewAgentModel(nil, "deepseek / deepseek-flash", "local", 30, true, false, StartupInfo{})
			m.width, m.height = size[0], size[1]
			m.recalcLayout()
			m.appendSubmittedUserLine("/settings 以后等模型三分钟再超时", false, "", nil)
			m.appendLine("settings_result", "已保存模型请求超时 · 180 秒", "")
			m.appendSubmittedUserLine("/ask 帮我看一下当前的检查结果", false, "", nil)
			m.appendLine("answer", "## ✅ 检查结果\n\n**服务正常**，没有发现异常。\n\n- 配置已保存，后续请求使用新超时\n- 中文日志与代码按窗口宽度换行\n- 旧终端使用兼容边框与低色彩\n\n```powershell\nGet-Service | Select-Object Name, Status\n```", "")
			m.refreshViewport()
			m.viewport.GotoTop()
			_, frame := stripFrameMarkers([]byte(m.View()))
			frame = []byte(conhostSymbols.Replace(string(frame)))
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-%dx%d-legacy.ansi", theme, size[0], size[1])), frame, 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestLegacyStyledIconSpacingKeepsLiteralCode(t *testing.T) {
	t.Setenv("DEEPSENTRY_LEGACY_CONSOLE", "1")
	t.Setenv("DEEPSENTRY_FANCY", "")
	t.Setenv("DEEPSENTRY_EMOJI", "")
	if got := stripANSIForTest(renderTerminalInlineMarkdown("✅**已完成**")); got != "[OK] 已完成" {
		t.Fatalf("legacy styled icon is crowded: %q", got)
	}
	const literal = "printf '1️⃣密码✅value'"
	if got := stripANSIForTest(renderMarkdownBlocks("```sh\n"+literal+"\n```", 80)); !strings.Contains(got, literal) {
		t.Fatal("legacy prose decoration changed literal code")
	}
	if got := stripANSIForTest(renderInlineMarkdown("`1️⃣原样✅value`")); got != "1️⃣原样✅value" {
		t.Fatalf("inline code changed: %q", got)
	}
}
