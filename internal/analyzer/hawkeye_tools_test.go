package analyzer

import (
	"ai-edr/internal/mcp"
	"strings"
	"testing"
)

func TestDeferredHawkEyeAliasKeepsFullCatalogIdentity(t *testing.T) {
	const server = "deferred-browser-alias"
	t.Cleanup(func() { mcp.Global().UnregisterServer(server) })
	for _, name := range []string{"browser_press_key", "hawkeye_capture_state", "hawkeye_capture_history", "hawkeye_request_get"} {
		fullName := server + "__" + name
		mcp.Global().RegisterHandler(fullName, mcp.ExternalTool{Name: fullName, OriginalName: name, Server: server, InputSchema: map[string]any{"type": "object"}}, nil)
	}
	// With only one MCP schema visible, generic browser_press_key cannot
	// establish identity alone; the omitted signatures must still count.
	definitions := AgentToolDefinitionsForContextWithPinned(3, "browser_press_key", []string{server + "__browser_press_key"})
	for _, d := range definitions {
		if d.Function.Name == server+"__browser_press_key" {
			if !strings.Contains(d.Function.Description, "inputMode=trusted") {
				t.Fatal("deferred alias lost HawkEye-specific gesture contract")
			}
			return
		}
	}
	t.Fatal("pinned HawkEye function missing")
}

func TestLimitedNativeProfileSelectsTypedHawkEyeToolsByWorkflowIntent(t *testing.T) {
	tools := []mcp.ExternalTool{
		{Name: "hawkeye__browser_tabs", OriginalName: "browser_tabs", Server: "hawkeye"},
		{Name: "hawkeye__browser_snapshot", OriginalName: "browser_snapshot", Server: "hawkeye"},
		{Name: "hawkeye__hawkeye_capture_state", OriginalName: "hawkeye_capture_state", Server: "hawkeye"},
		{Name: "hawkeye__hawkeye_capture_history", OriginalName: "hawkeye_capture_history", Server: "hawkeye"},
		{Name: "hawkeye__hawkeye_request_get", OriginalName: "hawkeye_request_get", Server: "hawkeye"},
		{Name: "hawkeye__hawkeye_intercept", OriginalName: "hawkeye_intercept", Server: "hawkeye"},
		{Name: "hawkeye__hawkeye_evaluate", OriginalName: "hawkeye_evaluate", Server: "hawkeye"},
	}
	selected := selectMCPToolsForContext(tools, 12, "检查当前页面为什么抓包没有请求头和请求体", nil)
	if len(selected) == 0 || len(selected) > 6 {
		t.Fatalf("unexpected selected count: %d %#v", len(selected), selected)
	}
	names := make(map[string]bool)
	for _, tool := range selected {
		names[tool.OriginalName] = true
	}
	for _, want := range []string{"hawkeye_capture_state", "hawkeye_capture_history", "hawkeye_request_get"} {
		if !names[want] {
			t.Fatalf("capture workflow missing typed tool %s: %#v", want, names)
		}
	}
	if names["hawkeye_evaluate"] {
		t.Fatalf("raw evaluate displaced safer capture workflow tools: %#v", names)
	}
}

func TestPinnedHawkEyeToolSurvivesChangingContext(t *testing.T) {
	tools := []mcp.ExternalTool{
		{Name: "hawkeye__browser_tabs", OriginalName: "browser_tabs", Server: "hawkeye"},
		{Name: "hawkeye__hawkeye_intercept", OriginalName: "hawkeye_intercept", Server: "hawkeye"},
	}
	selected := selectMCPToolsForContext(tools, 4, "继续分析结果", []string{"hawkeye__hawkeye_intercept"})
	if len(selected) != 1 || selected[0].Name != "hawkeye__hawkeye_intercept" {
		t.Fatalf("pinned MCP tool was lost: %#v", selected)
	}
}

func TestHawkEyeIntentRoutesCompleteWorkflowSchemas(t *testing.T) {
	tools := make([]mcp.ExternalTool, 0, len(mcp.HawkEyeKnownToolNames()))
	for _, name := range mcp.HawkEyeKnownToolNames() {
		tools = append(tools, mcp.ExternalTool{Name: "browser__" + name, OriginalName: name, Server: "custom-browser"})
	}
	tests := []struct {
		query string
		want  []string
	}{
		{"Firefox 用真实手势按 F 进入全屏", []string{"browser_tabs", "browser_snapshot", "browser_click", "browser_press_key"}},
		{"打开b站播放杰克奥特曼第2集并2倍速全屏播放", []string{"browser_navigate", "browser_snapshot", "hawkeye_evaluate", "browser_press_key"}},
		{"抓包后检查 POST 的请求头和请求体", []string{"hawkeye_capture_state", "hawkeye_capture_start", "hawkeye_capture_history", "hawkeye_capture_inspect", "hawkeye_request_get"}},
		{"拦截请求、改包后放行，最后关闭拦截", []string{"hawkeye_scope", "hawkeye_intercept"}},
		{"搜索资料并深入调研页面", []string{"browser_search", "browser_fetch", "browser_research", "browser_read_text"}},
		{"识别登录页验证码并填写", []string{"browser_captcha_assist", "browser_snapshot"}},
		{"检查当前站点证书和 TLS", []string{"browser_security"}},
	}
	for _, test := range tests {
		selected := selectMCPToolsForContext(tools, 15, test.query, nil)
		got := make(map[string]bool)
		for _, tool := range selected {
			got[tool.OriginalName] = true
		}
		for _, want := range test.want {
			if !got[want] {
				t.Errorf("query %q missing %s; selected=%v", test.query, want, got)
			}
		}
		if strings.Contains(test.query, "验证码") && got["hawkeye_evaluate"] {
			t.Errorf("captcha workflow should not prefer evaluate: %v", got)
		}
	}
}

func TestCompactBrowserSelectionFollowsRequestedControl(t *testing.T) {
	var catalog []mcp.ExternalTool
	for _, name := range mcp.HawkEyeKnownToolNames() {
		catalog = append(catalog, mcp.ExternalTool{Name: "hawkeye__" + name, OriginalName: name, Server: "hawkeye"})
	}
	for _, tc := range []struct {
		request string
		want    []string
	}{
		{"填写网页表单，选择下拉框，等待保存成功", []string{"browser_fill_form", "browser_select_option", "browser_wait_for"}},
		{"浏览器悬停菜单，拖动列表项", []string{"browser_hover", "browser_drag"}},
		{"网页弹窗，返回上一页", []string{"browser_handle_dialog", "browser_go_back"}},
		{"标签页前进并刷新", []string{"browser_tabs", "browser_go_forward", "browser_reload"}},
	} {
		selected := selectMCPToolsForContext(catalog, 9, tc.request, nil)
		names := map[string]bool{}
		for _, tool := range selected {
			names[tool.OriginalName] = true
		}
		for _, name := range append(tc.want, "browser_snapshot") {
			if !names[name] {
				t.Errorf("%s missing %s in %v", tc.request, name, names)
			}
		}
	}
}

func TestToolSelectionIgnoresSyntheticBrowserOutput(t *testing.T) {
	h := []Message{{Role: "user", Content: "填写网页表单"}, {Role: "user", Content: "网页控件来自工具，不应替换任务", Synthetic: true}}
	if got := recentToolSelectionContext(h, 4096); got != h[0].Content {
		t.Fatal(got)
	}
	if got := recentToolSelectionContext(h[1:], 4096); got != "" {
		t.Fatal(got)
	}
}
