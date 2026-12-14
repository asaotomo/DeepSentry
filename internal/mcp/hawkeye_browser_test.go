package mcp

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Exercise serialization and cancellation with the real SDK transport, no
// extension, live browser, OS input, or model credentials required.
func browserTestConnection(t *testing.T, handler sdkmcp.ToolHandler) *sdkConnection {
	t.Helper()
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "hx0-hawkeye-mcp", Version: "1.0.15"}, nil)
	schema := map[string]any{"type": "object", "properties": map[string]any{
		"max_elements":  map[string]any{"type": "integer"},
		"viewport_only": map[string]any{"type": "boolean"},
		"maxResults":    map[string]any{"type": "integer"},
	}}
	for _, name := range []string{"browser_click", "browser_type", "browser_snapshot", "browser_wait_for", "browser_find", "browser_tabs", "browser_action_demo"} {
		server.AddTool(&sdkmcp.Tool{Name: name, InputSchema: schema}, handler)
	}
	a, b := sdkmcp.NewInMemoryTransports()
	sc, err := server.Connect(t.Context(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil)
	cc, err := client.Connect(t.Context(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cc.Close(); _ = sc.Close() })
	return &sdkConnection{ctx: t.Context(), session: cc, hawkEye: true, snapshotSchema: schema, toolTimeout: 4 * time.Second, toolTimeoutExplicit: true}
}

func TestHawkEyeUncertainInputReadsOnceAndNeverReplays(t *testing.T) {
	var clicks, snapshots atomic.Int32
	conn := browserTestConnection(t, func(_ context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		data := map[string]any{"ok": true}
		switch req.Params.Name {
		case "browser_snapshot":
			n := snapshots.Add(1)
			controls := []any{map[string]any{"ref": "f0:e1", "role": "button", "name": "保存", "value": "never-echo"}}
			if n > 1 {
				controls = append(controls, map[string]any{"ref": "f0:e2", "role": "button", "name": "返回列表"},
					map[string]any{"ref": "f0:e3", "role": "textbox", "type": "password", "name": "private-field"})
			}
			data["elements"] = controls
		case "browser_click":
			data["inputDispatched"] = true
			data["outcomeVerified"] = clicks.Add(1) > 1
		}
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: "ok"}}, StructuredContent: data}, nil
	})
	call := func(name string, args map[string]string) string {
		t.Helper()
		out, err := conn.callTool(t.Context(), name, conn.snapshotSchema, args)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := call("browser_snapshot", nil); !strings.Contains(out, "页面 r1") {
		t.Fatal(out)
	}
	out := call("browser_click", map[string]string{"ref": "f0:e1"})
	for _, want := range []string{"页面 r2", "返回列表", "outcomeVerified=false", "变化 1 个"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
	for _, secret := range []string{"private-field", "never-echo", "f0:e1"} {
		if strings.Contains(out, secret) {
			t.Errorf("readback contained %q", secret)
		}
	}
	call("browser_wait_for", map[string]string{"time": "0.01"})
	call("browser_snapshot", map[string]string{"page_token": strings.Repeat("X", 32)})
	if out = call("browser_click", nil); !strings.Contains(out, "未发送") || clicks.Load() != 1 || snapshots.Load() != 3 {
		t.Fatal(out, clicks.Load(), snapshots.Load())
	}
	call("browser_wait_for", map[string]string{"text": "保存完成"})
	call("browser_click", nil)
	if clicks.Load() != 2 || snapshots.Load() != 3 {
		t.Fatal("confirmed input should not read again")
	}
}

func TestHawkEyeNoHiddenReadWhenDisabledOrAlreadyIncluded(t *testing.T) {
	var reads atomic.Int32
	conn := browserTestConnection(t, func(_ context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		data := map[string]any{"ok": true, "inputDispatched": true}
		if req.Params.Name == "browser_snapshot" {
			reads.Add(1)
		}
		if req.Params.Name == "browser_type" {
			data["elements"] = []any{}
		}
		return &sdkmcp.CallToolResult{StructuredContent: data}, nil
	})
	if _, err := conn.callTool(t.Context(), "browser_type", nil, nil); err != nil {
		t.Fatal(err)
	}
	conn.config.DisabledTools = []string{"browser_snapshot"}
	if _, err := conn.callTool(t.Context(), "browser_find", nil, map[string]string{"text": "按钮"}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.callTool(t.Context(), "browser_click", nil, nil); err != nil {
		t.Fatal(err)
	}
	if reads.Load() != 0 {
		t.Fatalf("unexpected hidden read: %d", reads.Load())
	}
}

func TestHawkEyeRegistryStopCancelsQueueAndInFlightCall(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	var clicks atomic.Int32
	conn := browserTestConnection(t, func(ctx context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		if req.Params.Name == "browser_wait_for" {
			close(started)
			<-ctx.Done()
			close(stopped)
			return nil, ctx.Err()
		}
		clicks.Add(1)
		return &sdkmcp.CallToolResult{StructuredContent: map[string]any{"ok": true, "outcomeVerified": true}}, nil
	})
	r := NewRegistry()
	var handlers []serverToolHandler
	for _, name := range []string{"browser_wait_for", "browser_click"} {
		handlers = append(handlers, serverToolHandler{tool: ExternalTool{Server: "hawkeye", Name: name},
			runContext: func(ctx context.Context, args map[string]string) (string, error) {
				return conn.callTool(ctx, name, nil, args)
			}})
	}
	r.replaceServerHandlers("hawkeye", handlers)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := r.RunContext(ctx, "browser_wait_for", nil); done <- err }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("not started")
	}
	blocked, stop := context.WithTimeout(t.Context(), 80*time.Millisecond)
	defer stop()
	if _, err := r.RunContext(blocked, "hawkeye__browser_click", nil); !errors.Is(err, context.DeadlineExceeded) || clicks.Load() != 0 {
		t.Fatal("queue did not respect deadline", err)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("missing cancellation")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("wait not cancelled")
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("MCP server did not receive cancellation")
	}
	if _, err := r.Run("browser_click", nil); err != nil || clicks.Load() != 1 {
		t.Fatal("browser remained busy", err)
	}
}

func TestHawkEyeModernFindLimit(t *testing.T) {
	schema := map[string]any{"properties": map[string]any{"limit": map[string]any{}, "maxResults": map[string]any{}}}
	for _, tc := range []struct{ key, val string }{{"maxResults", "7"}, {"limit", "30"}, {"", ""}} {
		args := map[string]string{"text": "按钮"}
		if tc.key != "" {
			args[tc.key] = tc.val
		}
		got := applyHawkEyeCallDefaultsForSchema("browser_find", schema, args)
		if len(got) != 2 || (tc.key == "" && got["maxResults"] != "12") || (tc.key != "" && got[tc.key] != tc.val) {
			t.Fatal(got)
		}
	}
}

func TestHawkEyeTabSwitchRequiresFreshTargetAndRealObservation(t *testing.T) {
	var clicks atomic.Int32
	conn := browserTestConnection(t, func(_ context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		if req.Params.Name == "browser_click" {
			clicks.Add(1)
		}
		return &sdkmcp.CallToolResult{StructuredContent: map[string]any{"ok": true, "outcomeVerified": true}}, nil
	})
	run := func(name string, args map[string]string) string {
		t.Helper()
		out, err := conn.callTool(t.Context(), name, nil, args)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	run("browser_tabs", map[string]string{"action": "select", "tabId": "7"})
	run("browser_snapshot", map[string]string{"page_token": strings.Repeat("Z", 32)})
	if out := run("browser_click", map[string]string{"target": "f0:e2"}); !strings.Contains(out, "旧 ref") || clicks.Load() != 0 {
		t.Fatal(out)
	}
	if !browserUsesRef(map[string]any{"fields": []any{map[string]any{"ref": "e5"}}}) || browserUsesRef(map[string]any{"target": "getByLabel('用户名')"}) {
		t.Fatal("bad ref detection")
	}
	run("browser_find", map[string]string{"text": "保存"})
	run("browser_click", map[string]string{"ref": "f0:e2"})
	if clicks.Load() != 1 {
		t.Fatal("fresh observation did not allow input")
	}
	if _, err := conn.callTool(t.Context(), "browser_click", nil, map[string]string{"exact": "true", "ref": "e3"}); err == nil || clicks.Load() != 1 {
		t.Fatal("bad exact click reached extension")
	}
	if _, err := conn.callTool(t.Context(), "browser_find", nil, map[string]string{"text": "A", "regex": "B"}); err == nil {
		t.Fatal("ambiguous find")
	}
}

func TestHawkEyeVerifiedConcurrentInputCannotUseQueuedOldState(t *testing.T) {
	var clicks atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	conn := browserTestConnection(t, func(ctx context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		if clicks.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &sdkmcp.CallToolResult{StructuredContent: map[string]any{"ok": true, "outcomeVerified": true}}, nil
	})
	done := make(chan string, 2)
	run := func(ctx context.Context) {
		out, err := conn.callTool(ctx, "browser_click", nil, nil)
		if err != nil {
			out = err.Error()
		}
		done <- out
	}
	go run(t.Context())
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("no input")
	}
	// Done() is evaluated by enter's select only after recording the page
	// generation. Observe that point without guessing scheduler timing.
	waiting := &browserWaitingContext{Context: t.Context(), queued: make(chan struct{})}
	go func() {
		out, err := conn.callBrowser(waiting, "browser_click", nil, nil)
		if err != nil {
			out = err.Error()
		}
		done <- out
	}()
	select {
	case <-waiting.queued:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not queue")
	}
	close(release)
	if out := (<-done) + (<-done); clicks.Load() != 1 || !strings.Contains(out, "排队期间") {
		t.Fatal(clicks.Load(), out)
	}
}

type browserWaitingContext struct {
	context.Context
	queued    chan struct{}
	signalled atomic.Bool
}

func (c *browserWaitingContext) Done() <-chan struct{} {
	if c.signalled.CompareAndSwap(false, true) {
		close(c.queued)
	}
	return c.Context.Done()
}

func TestHawkEyeObservationDoesNotSuggestActions(t *testing.T) {
	r := NewRegistry()
	for _, name := range []string{"browser_snapshot", "browser_find", "browser_read_text"} {
		r.RegisterHandler("hawkEye__"+name, ExternalTool{Server: "hawkeye", OriginalName: name}, nil)
	}
	for _, prompt := range []string{r.FormatNativePrompt(), r.FormatPrompt()} {
		if !strings.Contains(prompt, "只读观察") || strings.Contains(prompt, "browser_click") || strings.Contains(prompt, "browser_press_key") {
			t.Fatal(prompt)
		}
	}
}
