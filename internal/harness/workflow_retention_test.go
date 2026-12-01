package harness

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWebInspectWorkflowResumesAtTheNextNode(t *testing.T) {
	state := NewAgentState("")
	step := &StepContext{State: state}
	start := handleTaskContext(step, &AgentAction{ToolArgs: map[string]string{"action": "start_workflow", "name": "web_inspect", "goal": "检查示例站点"}})
	if !strings.Contains(start.Output, "当前") || !strings.Contains(start.Output, "fetch") || !strings.Contains(start.Output, "检查示例站点") {
		t.Fatalf("workflow did not start at fetch: %s", start.Output)
	}
	again := handleTaskContext(step, &AgentAction{ToolArgs: map[string]string{"action": "start_workflow", "name": "web_inspect"}})
	if !strings.Contains(again.Output, "仍在进行") {
		t.Fatalf("second start replaced the active workflow: %s", again.Output)
	}
	done := handleTaskContext(step, &AgentAction{ToolArgs: map[string]string{"action": "complete_node", "evidence": "/tmp/page.txt"}})
	if !strings.Contains(done.Output, "已完成") || !strings.Contains(done.Output, "下一步只做 verify") || !strings.Contains(done.Output, "/tmp/page.txt") {
		t.Fatalf("node did not advance: %s", done.Output)
	}

	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var restored AgentState
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	resumed := handleTaskContext(&StepContext{State: &restored}, &AgentAction{ToolArgs: map[string]string{"action": "read"}})
	if !strings.Contains(resumed.Output, "下一步只做 verify") || strings.Contains(resumed.Output, "下一步只做 fetch") {
		t.Fatalf("checkpoint resume restarted the workflow: %s", resumed.Output)
	}
}

func TestSmallOutputRewriteStaysInline(t *testing.T) {
	agent := &DeepAgent{Middleware: []Middleware{NewContextMiddleware()}, State: NewAgentState(t.TempDir())}
	modest := strings.Repeat("a", 9000)
	if got := agent.offloadLargeOutput(1, "file_tail", modest); strings.Contains(got, "artifact") || got != modest {
		t.Fatalf("small compression gain was rewritten: %s", got[:min(180, len(got))])
	}
	large := strings.Repeat("b", 20000)
	if got := agent.offloadLargeOutput(2, "execute", large); !strings.Contains(got, "artifact") || strings.Contains(got, strings.Repeat("b", 8000)) {
		t.Fatal("large execute output was not offloaded")
	}
}
