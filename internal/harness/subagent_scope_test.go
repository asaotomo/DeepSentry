package harness

import (
	"strings"
	"testing"

	"ai-edr/internal/analyzer"
	"ai-edr/internal/collector"
	"ai-edr/internal/config"
	"ai-edr/internal/executor"
	"ai-edr/internal/harness/subagent"
)

func TestScopedCoordinatorUsesOnlyLiveMatchingTarget(t *testing.T) {
	a := config.TargetConfig{Name: "book-a", Host: "a.invalid", Protocol: "ssh", User: "review"}
	b := config.TargetConfig{Name: "book-b", Host: "b.invalid", Protocol: "ssh", User: "review"}
	current := config.Config{Targets: []config.TargetConfig{a, b}}
	config.ActivateConnection(current)
	origExec, origRunner := newSubAgentExecutor, makeSubAgentRunner
	t.Cleanup(func() { config.ResetActiveConnection(); newSubAgentExecutor, makeSubAgentRunner = origExec, origRunner })
	parent := &DeepAgent{State: NewAgentState(t.TempDir())}
	r := NewSubAgentRunner(parent)
	r.Target = a
	var opened, prompts []string
	newSubAgentExecutor = func(target config.TargetConfig) (executor.Executor, error) {
		opened = append(opened, target.Name)
		return &checkpointCommandExecutor{}, nil
	}
	makeSubAgentRunner = func(parent *DeepAgent) *SubAgentRunner {
		child := origRunner(parent)
		child.StepFn = func(opts analyzer.StepOptions) (analyzer.AgentResponse, error) {
			if child.Target.Host != a.Host || child.Executor == nil {
				t.Error("escaped coordinator scope")
			}
			for _, m := range *opts.History {
				if m.Role == "user" {
					prompts = append(prompts, m.Content)
				}
			}
			return analyzer.AgentResponse{Action: "finish", FinalReport: "证据 /fixture 不确定项 无"}, nil
		}
		return child
	}
	for _, selector := range []string{"", "all", "name:book-b"} {
		action := AgentAction{Type: ActionTask, ParallelTasks: []SubAgentTaskAction{{TaskName: "log-analyst", TaskPrompt: "检查日志", TargetSelector: selector}}}
		text, err := r.runCoordinatorDelegation(action, collector.SystemContext{}, true)
		if err != nil || (selector == "name:book-b") != strings.Contains(text, "无匹配目标") {
			t.Fatalf("%q: %s %v", selector, text, err)
		}
	}
	if strings.Join(opened, ",") != "book-a,book-a" {
		t.Fatalf("unexpected connection %v", opened)
	}
	h := []analyzer.Message{{Role: "user", Content: "汇总运行情况"}, {Role: "user", Content: "仅读取昨天的日志"}}
	mw := &SubAgentMiddleware{Parent: parent}
	if _, _, err := mw.HandleAction(&StepContext{State: parent.State, History: &h}, &AgentAction{Type: ActionTask, TaskName: "log-analyst", TaskPrompt: "检查日志", TargetSelector: "name:book-a"}); err != nil {
		t.Fatal(err)
	}
	if len(prompts) != 3 || !strings.Contains(prompts[2], "汇总运行情况") || !strings.Contains(prompts[2], "仅读取昨天的日志") {
		t.Fatalf("missing briefing: %v", prompts)
	}
	meta := &SubAgentCheckpoint{TargetName: a.Name, TargetHost: a.Host, TargetUser: a.User, TargetProtocol: a.Protocol}
	if _, ok := subAgentTargetFromInventory(meta); !ok {
		t.Fatal("missing newly activated target")
	}
	current.Targets[0].User = "other"
	config.ActivateConnection(current)
	if _, ok := subAgentTargetFromInventory(meta); ok {
		t.Fatal("reused modified target")
	}
}

func TestCompletedChildReceiptNeedsNoConnection(t *testing.T) {
	parent := newCheckpointTestParent(t)
	r := NewSubAgentRunner(parent)
	r.Target = config.TargetConfig{Name: "removed", Host: "offline.invalid", Protocol: "ssh"}
	store, _, meta, err := r.openCheckpoint(subagent.Spec{Name: "general-purpose"}, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	history := []analyzer.Message{{Role: "user", Content: "fixture"}}
	meta.Phase, meta.Report = "complete", "completed fixture"
	if err := r.saveCheckpoint(store, meta, 1, history); err != nil {
		t.Fatal(err)
	}
	parent.resumedFromCheckpoint, parent.restoredHistoryLen = true, len(history)
	if err := parent.resumePendingSubAgents(RunLoopConfig{History: &history}, &runLoopCaptureUI{}, 1); err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || !strings.Contains(history[1].Content, "completed fixture") {
		t.Fatal("lost offline receipt")
	}
}
