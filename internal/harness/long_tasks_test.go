package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"ai-edr/internal/executor"
)

func TestWorkflowCorruptCheckpointRequiresExplicitReset(t *testing.T) {
	for name, damage := range map[string]func(*sessionWorkflow){
		"negative cursor": func(w *sessionWorkflow) { w.Cursor = -1 },
		"past end":        func(w *sessionWorkflow) { w.Cursor = len(w.Nodes) + 1 },
		"skipped":         func(w *sessionWorkflow) { w.Cursor = 1 },
		"status":          func(w *sessionWorkflow) { w.Nodes[1].Status = "done" },
		"duplicate":       func(w *sessionWorkflow) { w.Nodes[1].ID = w.Nodes[0].ID },
		"truncated":       func(w *sessionWorkflow) { w.Nodes = w.Nodes[:2] },
		"unknown":         func(w *sessionWorkflow) { w.Name = "unknown" },
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := workflowTemplate("web_inspect")
			damage(&w)
			raw, err := json.Marshal(w)
			if err != nil {
				t.Fatal(err)
			}
			s := &AgentState{WorkContext: map[string]string{workflowContextKey: string(raw)}}
			if !strings.Contains(s.workContextPrompt(), invalidWorkflowMessage) ||
				s.completeWorkflowNode("proof") != invalidWorkflowMessage ||
				s.startWorkflow("web_inspect", "", false) != invalidWorkflowMessage ||
				s.WorkContext[workflowContextKey] != string(raw) {
				t.Fatal("damaged progress silently accepted or overwritten")
			}
			if msg := s.startWorkflow("web_inspect", "", true); msg != "" || !strings.Contains(s.workContextPrompt(), "[当前] fetch") {
				t.Fatalf("explicit reset failed: %s", msg)
			}
		})
	}
}

func TestWorkflowRestoreUsesTemplateAndBoundsEvidence(t *testing.T) {
	w, _ := workflowTemplate("web_inspect")
	w.Cursor = 1
	w.Nodes[0].Status, w.Nodes[0].Evidence = "done", strings.Repeat("证", 700)
	w.Nodes[1].Title, w.Nodes[1].Evidence = "stale title", "stale evidence"
	raw, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	s := &AgentState{WorkContext: map[string]string{workflowContextKey: string(raw), "goal": strings.Repeat("字", 2500), "unrecognized": "stale field"}}
	prompt := s.workContextPrompt()
	if !strings.Contains(prompt, "[当前] verify 用截图") || strings.Contains(prompt, "stale") ||
		!strings.Contains(prompt, strings.Repeat("证", 500)) || strings.Contains(prompt, strings.Repeat("证", 501)) ||
		strings.Count(prompt, "字") != 1500 || !utf8.ValidString(prompt) {
		t.Fatal("restored workflow was not bounded or validated")
	}
}

func TestWaitStoppedBeforeReadyFileCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "complete")
	if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	close(stop)
	step := &StepContext{Stop: stop, Executor: &executor.LocalExecutor{}}
	action := &AgentAction{ToolArgs: map[string]string{"mode": "file_ready", "path": path, "expected_size": "3", "stable_sec": "0"}}
	var result struct {
		Ready  bool
		Reason string
		Checks int
	}
	out, _, _ := strings.Cut(handleTaskWait(step, action).Output, "\n")
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.Ready || result.Reason != "cancelled" || result.Checks != 0 {
		t.Fatalf("cancelled wait performed work: %s", out)
	}
}

func TestTaskContextSurvivesRestoreAndPrompt(t *testing.T) {
	state := NewAgentStateWithSession(t.TempDir(), "session_long_test")
	step := &StepContext{State: state}
	handleTaskContext(step, &AgentAction{ToolArgs: map[string]string{"action": "update", "goal": "验证下载后解压", "progress": "下载已开始", "next_step": "核验 sha256", "side_effects": "已经开始下载，勿重复", "evidence": "/tmp/output.zip"}})
	raw, e := json.Marshal(CheckpointData{State: state})
	if e != nil {
		t.Fatal(e)
	}
	var restored CheckpointData
	if e = json.Unmarshal(raw, &restored); e != nil {
		t.Fatal(e)
	}
	prompt := NewContextMiddleware().EnhancePrompt("", restored.State)
	for _, s := range []string{"核验 sha256", "勿重复", "/tmp/output.zip"} {
		if !strings.Contains(prompt, s) {
			t.Fatalf("lost context %q", s)
		}
	}
	handleTaskContext(step, &AgentAction{ToolArgs: map[string]string{"action": "update", "goal": "changed", "evidence": strings.Repeat("字", 1501)}})
	if !strings.Contains(state.workContextPrompt(), "验证下载后解压") {
		t.Fatal("invalid update partially changed state")
	}
}
func TestWaitToolStopsWithoutModelPolling(t *testing.T) {
	stop := make(chan struct{})
	close(stop)
	start := time.Now()
	r := handleTaskWait(&StepContext{Stop: stop}, &AgentAction{ToolArgs: map[string]string{"mode": "delay", "timeout_sec": "7200"}})
	if time.Since(start) > time.Second || !strings.Contains(r.Output, "cancelled") {
		t.Fatalf("stop failed: %s", r.Output)
	}
}
