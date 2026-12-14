package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"strings"
	"testing"

	"ai-edr/internal/analyzer"
	"ai-edr/internal/config"
	"ai-edr/internal/desktop"
	"ai-edr/internal/mcp"
	"ai-edr/internal/tools"
)

type desktopFixtureBackend struct{ calls int }

type queryOnlyBackend struct {
	desktopFixtureBackend
	queries, inputs, releases int
}

func (b *queryOnlyBackend) Status(context.Context) (desktop.State, error) {
	return desktop.State{Ready: true, Width: 40, Height: 30, Foreground: "private-title", AppID: "test", WindowID: "1"}, nil
}

func (b *queryOnlyBackend) Query(context.Context, desktop.Request) (desktop.ElementQueryResult, error) {
	b.queries++
	return desktop.ElementQueryResult{Elements: []desktop.Element{{Index: 27, Role: "Button", Name: "取消", Value: "private-editor-value", Path: "0", W: 10, H: 10}}, VisitedNodes: 2}, nil
}
func (b *queryOnlyBackend) Input(context.Context, desktop.Request) error { b.inputs++; return nil }
func (b *queryOnlyBackend) Release(context.Context) error                { b.releases++; return nil }

func (b *desktopFixtureBackend) Status(context.Context) (desktop.State, error) {
	return desktop.State{Ready: true, Width: 40, Height: 30, Foreground: "fixture"}, nil
}
func (b *desktopFixtureBackend) Capture(_ context.Context, p string) error {
	b.calls++
	f, e := os.Create(p)
	if e != nil {
		return e
	}
	defer f.Close()
	return png.Encode(f, image.NewRGBA(image.Rect(0, 0, 40, 30)))
}
func (b *desktopFixtureBackend) Input(context.Context, desktop.Request) error { return nil }
func (b *desktopFixtureBackend) Release(context.Context) error                { return nil }
func (b *desktopFixtureBackend) Elements(context.Context) (string, []desktop.Element, error) {
	return "vision", nil, nil
}
func (b *desktopFixtureBackend) Query(context.Context, desktop.Request) (desktop.ElementQueryResult, error) {
	return desktop.ElementQueryResult{Elements: []desktop.Element{{Index: 0, Role: "Button", Name: "Cancel", Press: true, Path: "0", W: 10, H: 10}}, VisitedNodes: 2}, nil
}

func TestComputerUseQueryDoesNotPrepareEmptyImageAttachment(t *testing.T) {
	oldService, oldConfig := desktop.Default, config.GlobalConfig
	t.Cleanup(func() { desktop.Default = oldService; config.GlobalConfig = oldConfig })
	backend := &desktopFixtureBackend{}
	desktop.Default = desktop.New(backend, t.TempDir())
	config.GlobalConfig.VisionMode = "enabled"
	step := &StepContext{SessionID: "query-test"}
	res := handleComputerUse(step, &AgentAction{ToolArgs: map[string]string{"action": "query", "text": "Cancel"}})
	if backend.calls != 0 || len(res.Attachments) != 0 || !strings.Contains(res.Output, `"ok":true`) || strings.Contains(res.Output, "image_attachment_failed") {
		t.Fatalf("query treated as broken screenshot: %+v", res)
	}
	handleComputerUse(step, &AgentAction{ToolArgs: map[string]string{"action": "release"}})
}

func TestComputerUseAlreadyStoppedSkipsCapture(t *testing.T) {
	oldService, oldConfig := desktop.Default, config.GlobalConfig
	t.Cleanup(func() { desktop.Default = oldService; config.GlobalConfig = oldConfig })
	backend := &desktopFixtureBackend{}
	desktop.Default = desktop.New(backend, t.TempDir())
	config.GlobalConfig.VisionMode = "enabled"
	stop := make(chan struct{})
	close(stop)
	step := &StepContext{SessionID: "stopped-desktop", Stop: stop}
	got := handleComputerUse(step, &AgentAction{ToolArgs: map[string]string{"action": "observe"}})
	if backend.calls != 0 || !strings.Contains(got.Output, `"category":"cancelled"`) {
		t.Fatalf("pre-cancelled step captured screen: %+v", got)
	}
}

func TestComputerUseTextOnlyQueryIsReadOnly(t *testing.T) {
	oldService, oldConfig := desktop.Default, config.GlobalConfig
	t.Cleanup(func() { desktop.Default = oldService; config.GlobalConfig = oldConfig })
	backend := &queryOnlyBackend{}
	desktop.Default = desktop.New(backend, t.TempDir())
	config.GlobalConfig.VisionMode = "disabled"
	step := &StepContext{SessionID: "query-only"}
	action := &AgentAction{Type: ActionTool, ToolName: "computer_use", ToolArgs: map[string]string{"action": "query", "text": "取消", "wait_ms": "1000"}}
	for _, session := range []string{"query-only", "next-session"} {
		step.SessionID = session
		res := handleComputerUse(step, action)
		var reply computerUseReply
		if err := json.Unmarshal([]byte(res.Output), &reply); err != nil || !reply.OK || reply.Observation == nil || len(reply.Observation.Elements) != 1 {
			t.Fatalf("query failed: %v %s", err, res.Output)
		}
		if len(res.Attachments) != 0 || reply.Observation.ID != "" || reply.Observation.Elements[0].Index != 27 ||
			reply.Observation.Query == nil || !reply.Observation.Query.ReadOnly || !reply.Observation.Query.Stable ||
			!strings.Contains(res.Output, "取消") || strings.Contains(res.Output, "private-editor-value") || strings.Contains(res.Output, "private-title") {
			t.Fatal("read-only query lost the target or exposed an input binding or value")
		}
	}
	for _, mode := range []string{"observe", "wait", "click", "click_element", "set_value", "type", "key", "scroll", "drag", "double_click", "move"} {
		got := handleComputerUse(step, &AgentAction{ToolArgs: map[string]string{"action": mode}})
		if len(got.Attachments) > 0 || !strings.Contains(got.Output, "vision_required") {
			t.Fatalf("%s reached the desktop", mode)
		}
	}
	if backend.queries < 2 || backend.inputs != 0 || backend.releases != 0 || backend.calls != 0 {
		t.Fatalf("unexpected desktop operations: %+v", backend)
	}
}

func TestComputerUseKeepsBoundedStructuredReceipt(t *testing.T) {
	agent := &DeepAgent{
		State:      NewAgentStateWithSession(t.TempDir(), "desktop_feedback"),
		Middleware: []Middleware{NewContextMiddleware()},
	}
	action := &AgentAction{Type: ActionTool, ToolName: "computer_use", ToolCallID: "test"}
	for _, large := range []bool{false, true} {
		obs := &desktop.Observation{ID: "current", Query: &desktop.ElementQueryResult{VisitedNodes: 151, Truncated: true, StopReason: "limit"}}
		for i := range 80 {
			label := fmt.Sprintf("目标%d", i)
			if large {
				label += strings.Repeat("中文<>&", 100)
			}
			obs.Elements = append(obs.Elements, desktop.Element{Index: 2*i + 1, Name: label, Role: "Button", Value: "password=private-fixture", W: 9, H: 4})
		}
		response := desktop.Result{OK: true, Observation: obs, InputDispatched: true, InputMethod: "pointer", Aim: &desktop.AimPoint{X: 82, Y: 60}, Replayed: true}
		out := agent.prepareActionOutput(1, action, computerUseOutput(response, false))
		if len(out) < 8000 || len(out) > computerUseInlineLimit || strings.Contains(out, "private-fixture") {
			t.Fatalf("feedback was offloaded, oversized or unredacted: %d bytes", len(out))
		}
		var history []analyzer.Message
		appendActionResultHistory(&history, *action, &ActionResult{Output: out})
		var got computerUseReply
		if err := json.Unmarshal([]byte(history[1].Content), &got); err != nil || got.OutputTruncated != large || got.Observation == nil ||
			len(got.Observation.Elements) != 80 || got.Observation.ID != "current" || got.Observation.Query == nil || !got.Observation.Query.Truncated ||
			got.Observation.Query.VisitedNodes != 151 || !got.InputDispatched || !got.Replayed || got.Aim == nil || got.Aim.X != 82 || got.InputMethod != "pointer" {
			t.Fatalf("lost feedback fields (large=%v): %v", large, err)
		}
		for i, el := range got.Observation.Elements {
			if el.Index != 2*i+1 || !strings.HasPrefix(el.Name, fmt.Sprintf("目标%d", i)) || obs.Elements[i].Value != "password=private-fixture" {
				t.Fatal("lost an element index, label or mutated the source observation")
			}
		}
	}
}

func TestComputerUseKeepsLastFrameWithinToolBatch(t *testing.T) {
	history := []analyzer.Message{{Role: "user", Attachments: []analyzer.ImageAttachment{
		{Path: "/reports/computer-use/screen-1.png"}, {Path: "/reports/hawkeye/page.png"}, {Path: "/reports/computer-use/screen-2.png"},
	}}}
	retainLatestDesktopShot(&history)
	got := history[0].Attachments
	if len(got) != 2 || !strings.HasSuffix(got[0].Path, "page.png") || !strings.HasSuffix(got[1].Path, "screen-2.png") {
		t.Fatalf("unexpected batch images: %#v", got)
	}
}

func TestSubAgentDesktopAndHawkEyeFeedback(t *testing.T) {
	registry := mcp.NewRegistry()
	for _, server := range []string{"hawkeye", "other"} {
		name := server + "__browser_snapshot"
		registry.RegisterHandler(name, mcp.ExternalTool{Name: name, OriginalName: "browser_snapshot", Server: server}, func(map[string]string) (string, error) {
			t.Fatal("feedback classification should not invoke a browser")
			return "", nil
		})
	}
	agent := &DeepAgent{Middleware: []Middleware{&ToolsMiddleware{Registry: registry}}}
	body := strings.Repeat("页面", 1500) + "ref=last"
	for _, name := range []string{"computer_use", "mcp:hawkeye__browser_snapshot", "other__browser_snapshot", "process_list"} {
		summary, feedback := agent.subAgentFeedback(AgentAction{Type: ActionTool, ToolName: name}, body)
		if len(summary) > 4100 || strings.Contains(summary, "ref=last") {
			t.Fatalf("sub-agent summary expanded for %s", name)
		}
		preserve := name == "computer_use" || name == "mcp:hawkeye__browser_snapshot"
		if preserve && feedback != body || !preserve && feedback != summary {
			t.Fatalf("unexpected retention for %s", name)
		}
	}
	_, oversized := agent.subAgentFeedback(AgentAction{Type: ActionTool, ToolName: "hawkeye__browser_snapshot"}, strings.Repeat(body, 10))
	if len(oversized) > 72<<10 || !strings.HasSuffix(oversized, "ref=last") || !strings.Contains(oversized, "中间输出省略") {
		t.Fatal("oversized browser output lost its receipt or exceeded its bound")
	}
}
func TestComputerUseImageReachesAgentAndVisionIsRequired(t *testing.T) {
	oldService, oldConfig := desktop.Default, config.GlobalConfig
	t.Cleanup(func() { desktop.Default = oldService; config.GlobalConfig = oldConfig })
	backend := &desktopFixtureBackend{}
	desktop.Default = desktop.New(backend, t.TempDir())
	step := &StepContext{SessionID: "desktop-test"}
	action := &AgentAction{Type: ActionTool, ToolName: "computer_use", ToolArgs: map[string]string{"action": "observe"}}
	config.GlobalConfig.VisionMode = "disabled"
	denied := handleComputerUse(step, action)
	if backend.calls != 0 || len(denied.Attachments) != 0 {
		t.Fatal("text-only model captured desktop")
	}
	config.GlobalConfig.VisionMode = "enabled"
	result, handled, err := NewToolsMiddleware(nil).HandleAction(step, action)
	if err != nil || !handled || len(result.Attachments) != 1 {
		t.Fatalf("screenshot not attached: %#v %v", result, err)
	}
	attachment := result.Attachments[0]
	if attachment.Detail != "original" || attachment.SHA256 == "" {
		t.Fatal("missing image integrity/detail")
	}
	// Clean up the real OS file lock and idle timer created by observation.
	handleComputerUse(step, &AgentAction{ToolArgs: map[string]string{"action": "release"}})
}
func TestComputerUseRiskAndSchema(t *testing.T) {
	for _, action := range []string{"status", "apps", "observe", "query", "stop", "release", "wait"} {
		risk, _ := classifyToolRisk(AgentAction{Type: ActionTool, ToolName: "computer_use", ToolArgs: map[string]string{"action": action}})
		if risk != tools.RiskLow {
			t.Fatalf("%s risk %s", action, risk)
		}
	}
	args := map[string]string{"action": "click", "x": "0", "y": "0", "action_id": "click-0001", "observation_id": "obs"}
	risk, _ := classifyToolRisk(AgentAction{Type: ActionTool, ToolName: "computer_use", ToolArgs: args})
	if risk != tools.RiskHigh {
		t.Fatal("desktop input bypasses approval")
	}
	delete(args, "observation_id")
	if tools.ValidateCall("computer_use", args) == nil {
		t.Fatal("schema permits input without screenshot")
	}
	if tools.ValidateCall("computer_use", map[string]string{"action": "click_element", "action_id": "element-01"}) == nil {
		t.Fatal("schema permits element click without a screenshot")
	}
	if tools.ValidateCall("computer_use", map[string]string{"action": "query"}) == nil {
		t.Fatal("query must require text and/or role")
	}
	for _, args := range []map[string]string{{"action": "query", "text": "Send"}, {"action": "query", "role": "Button"}} {
		if err := tools.ValidateCall("computer_use", args); err != nil {
			t.Fatalf("valid query rejected: %v", err)
		}
	}
}

func TestSubAgentSharesParentDesktopSession(t *testing.T) {
	for in, want := range map[string]string{
		"session_abc":                "session_abc",
		"session_abc-sub-3":          "session_abc",
		"session_abc-sub-3-sub-9":    "session_abc",
		"session_abc-sub-note":       "session_abc-sub-note",
		"session_abc-sub-note-sub-4": "session_abc-sub-note",
		"session_abc-sub-3-debug":    "session_abc-sub-3-debug",
		"":                           "",
	} {
		if got := desktopSession(in); got != want {
			t.Fatalf("%q -> %q want %q", in, got, want)
		}
	}
}

func TestBatchModeStillConfirmsDesktopInput(t *testing.T) {
	t.Setenv(computerUseUnattendedEnv, "")
	click := AgentAction{Type: ActionTool, ToolName: "computer_use", ToolArgs: map[string]string{"action": "click"}}
	if !needsAttendedDesktopApproval(click) {
		t.Fatal("batch mode would click without confirmation")
	}
	observe := AgentAction{Type: ActionTool, ToolName: "computer_use", ToolArgs: map[string]string{"action": "observe"}}
	if needsAttendedDesktopApproval(observe) {
		t.Fatal("read-only observe should not need confirmation")
	}
	t.Setenv(computerUseUnattendedEnv, "1")
	if needsAttendedDesktopApproval(click) {
		t.Fatal("explicit unattended opt-in ignored")
	}
}

func TestLatestDesktopScreenshotReplacesOlderFrames(t *testing.T) {
	history := []analyzer.Message{{
		Role: "user", Content: "old",
		Attachments: []analyzer.ImageAttachment{{Path: "/tmp/reports/computer-use/screen-old.png"}},
	}, {
		Role: "user", Content: "mine",
		Attachments: []analyzer.ImageAttachment{{Path: "/tmp/photo.png"}},
	}}
	appendActionResultHistory(&history, AgentAction{}, &ActionResult{
		Output:      "new",
		Attachments: []analyzer.ImageAttachment{{Path: "/tmp/reports/computer-use/screen-new.png"}},
	})
	shots := 0
	kept := ""
	photo := false
	for _, msg := range history {
		for _, attachment := range msg.Attachments {
			if isDesktopShot(attachment.Path) {
				shots++
				kept = attachment.Path
			}
			if strings.HasSuffix(attachment.Path, "photo.png") {
				photo = true
			}
		}
	}
	if shots != 1 || !strings.Contains(kept, "screen-new.png") || !photo {
		t.Fatalf("shots=%d kept=%s photo=%v history=%#v", shots, kept, photo, history)
	}
	if !strings.Contains(history[0].Content, "较早桌面截图已省略") {
		t.Fatalf("old frame not replaced: %q", history[0].Content)
	}
}
