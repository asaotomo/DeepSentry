package harness

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ai-edr/internal/analyzer"
	"ai-edr/internal/collector"
	"ai-edr/internal/config"
	"ai-edr/internal/harness/subagent"
)

func TestOrderedSubAgentQueueAndCancel(t *testing.T) {
	stop := make(chan struct{})
	var order []int
	runSubAgentJobs(100, 1, stop, func(i int) {
		order = append(order, i)
		if i == 2 {
			close(stop)
		}
	})
	if !slices.Equal(order, []int{0, 1, 2}) {
		t.Fatal(order)
	}
	var calls atomic.Int32
	runSubAgentJobs(100, 4, stop, func(int) { calls.Add(1) })
	if calls.Load() != 0 {
		t.Fatal("started queued work after cancellation")
	}
}

func TestNestedWorkersShareModelLimit(t *testing.T) {
	parent := &DeepAgent{State: NewAgentState(t.TempDir()), budgetPolicy: config.ExecutionBudgetConfig{SubagentConcurrency: 2}}
	var live, peak, finished atomic.Int32
	started := make(chan struct{}, 12)
	release := make(chan struct{})
	var wg sync.WaitGroup
	for range 12 {
		r := NewSubAgentRunner(parent)
		r.StepFn = func(analyzer.StepOptions) (analyzer.AgentResponse, error) {
			n := live.Add(1)
			for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
			}
			started <- struct{}{}
			<-release
			live.Add(-1)
			return analyzer.AgentResponse{Action: "finish", FinalReport: "证据 /test 不确定项 无"}, nil
		}
		wg.Go(func() {
			if _, err := r.Run(subagent.Spec{Name: "worker", MaxSteps: 2}, "read", collector.SystemContext{}, false); err != nil {
				t.Error(err)
			}
			finished.Add(1)
		})
	}
	for range 2 {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			close(release)
			wg.Wait()
			t.Fatal("parallel workers not started")
		}
	}
	close(release)
	wg.Wait()
	if peak.Load() != 2 || finished.Load() != 12 || len(parent.childModelSlots()) != 0 {
		t.Fatalf("peak %d, finished %d", peak.Load(), finished.Load())
	}
}

func TestWorkerSlotsCancellationAndCoordinatorLimit(t *testing.T) {
	parent := &DeepAgent{State: NewAgentState(t.TempDir()), budgetPolicy: config.ExecutionBudgetConfig{SubagentConcurrency: 1}}
	child := NewSubAgentRunner(parent)
	release, ok := child.acquireModelSlot()
	if !ok {
		t.Fatal("first slot unavailable")
	}
	stop := make(chan struct{})
	waiting := NewSubAgentRunner(parent)
	waiting.Stop = stop
	ready := make(chan bool, 1)
	go func() { _, ok := waiting.acquireModelSlot(); ready <- ok }()
	close(stop)
	select {
	case accepted := <-ready:
		if accepted {
			t.Fatal("cancelled child entered")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued cancellation blocked")
	}
	release()
	mw := SubAgentMiddleware{Parent: parent}
	if got := mw.waveLimit(scheduleSubAgentWave(make([]SubAgentTaskAction, 8))); got != 1 {
		t.Fatal(got)
	}
}

func TestPartialHandoffAndStableEvidenceBudget(t *testing.T) {
	parent := &DeepAgent{State: NewAgentState(t.TempDir())}
	mw := SubAgentMiddleware{Parent: parent}
	orig := makeSubAgentRunner
	t.Cleanup(func() { makeSubAgentRunner = orig })
	makeSubAgentRunner = func(a *DeepAgent) *SubAgentRunner {
		r := orig(a)
		r.StepFn = func(opts analyzer.StepOptions) (analyzer.AgentResponse, error) {
			if strings.Contains((*opts.History)[0].Content, "pending") {
				return analyzer.AgentResponse{}, nil
			}
			return analyzer.AgentResponse{Action: "finish", FinalReport: "证据 /test 不确定项 无"}, nil
		}
		return r
	}
	act := AgentAction{Type: ActionTask, ParallelTasks: []SubAgentTaskAction{
		{TaskName: "general-purpose", TaskPrompt: "complete"},
		{TaskName: "general-purpose", TaskPrompt: "pending", TaskMaxSteps: 1},
		{TaskName: "general-purpose", TaskPrompt: "test", TargetSelector: "unmatched"},
	}}
	result, _, err := mw.HandleAction(&StepContext{State: parent.State, SubAgentMaxSteps: 1}, &act)
	if err != nil || result.incomplete == nil || !strings.Contains(result.Output, "成功 1 · 失败 0 · 未完成 2") || !strings.Contains(result.Output, "无匹配目标") {
		t.Fatalf("wave result=%+v err=%v", result, err)
	}
	l := newExecutionLease(1, false, config.ExecutionBudgetConfig{})
	l.observe(act, result, nil)
	result.Output += "different timer"
	l.observe(act, result, nil)
	if l.progress != 1 {
		t.Fatalf("repeated report or failure counted as new progress: %d", l.progress)
	}
	l.observe(AgentAction{Type: ActionToolBatch}, &ActionResult{ToolResults: []ToolCallResult{{Error: "failed"}, {Output: "new tool result"}}}, nil)
	if l.progress != 2 {
		t.Fatal("lost successful member of mixed batch")
	}
}

func TestMultiTurnStepIDsContinueAndFailedSaveNotAnnounced(t *testing.T) {
	parent := newCheckpointTestParent(t)
	parent.StartStep = 5
	history := []analyzer.Message{{Role: "user", Content: "test"}}
	ui := &runLoopCaptureUI{}
	cfg := RunLoopConfig{History: &history, UI: ui, MultiTurn: true, MaxSteps: 1, ExecutionBudget: &config.ExecutionBudgetConfig{}, ModelStep: func(analyzer.StepOptions) (analyzer.AgentResponse, error) {
		return analyzer.AgentResponse{Action: "finish", FinalReport: "done"}, nil
	}}
	for _, step := range []int{6, 7} {
		if result := parent.RunLoop(cfg); !result.Successful() || result.Step != step {
			t.Fatalf("result %+v", result)
		}
	}
	ui.events = nil
	cfg.ModelStep = func(analyzer.StepOptions) (analyzer.AgentResponse, error) {
		parent.Checkpoint.dir = filepath.Join(t.TempDir(), "missing")
		return analyzer.AgentResponse{}, errors.New("fixture")
	}
	if parent.RunLoop(cfg).Status != RunStatusFailed {
		t.Fatal("model failure hidden")
	}
	found := false
	for _, e := range ui.events {
		if e.Kind != EventCheckpoint {
			continue
		}
		if strings.Contains(e.Message, "已保存") || e.Status == "saved" {
			t.Fatal("false success")
		}
		found = found || strings.Contains(e.Message, "保存失败")
	}
	if !found {
		t.Fatal("missing checkpoint failure")
	}
}

func TestExtendedWorkerLeaseSurvivesCheckpoint(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{false: "snapshot", true: "legacy"}[legacy], func(t *testing.T) {
			parent := newCheckpointTestParent(t)
			parent.budgetPolicy = config.ExecutionBudgetConfig{Enabled: true, SubagentMaxSteps: 10, ExtensionSteps: 3, NoProgressSteps: 3}
			spec := subagent.Spec{Name: "general-purpose", MaxSteps: 2}
			first := NewSubAgentRunner(parent)
			store, _, meta, err := first.openCheckpoint(spec, "fixture")
			if err != nil {
				t.Fatal(err)
			}
			if !legacy {
				first.lease = newExecutionLease(2, true, parent.budgetPolicy)
				first.lease.observeText("prior evidence")
				if allowed, why := first.lease.allow(2); !allowed || why != "extended" {
					t.Fatal(why)
				}
				first.lease.stalled = 2
			}
			meta.Phase, meta.PendingAction = "action_pending", "fixture"
			if err := first.saveCheckpoint(store, meta, 3, []analyzer.Message{{Role: "user", Content: "fixture"}}); err != nil {
				t.Fatal(err)
			}
			second := NewSubAgentRunner(parent)
			second.MaxStepsCap = 2
			calls := 0
			second.StepFn = func(opts analyzer.StepOptions) (analyzer.AgentResponse, error) {
				calls++
				if !strings.Contains((*opts.History)[len(*opts.History)-1].Content, "不要直接重放") {
					t.Fatal("pending action was forgotten")
				}
				if !legacy {
					second.lease.observeText("prior evidence")
					if second.lease.progress != 0 || second.lease.stalled != 2 || second.lease.limit != 5 {
						t.Fatalf("bad restored budget %+v", second.lease)
					}
				}
				return analyzer.AgentResponse{Action: "finish", FinalReport: "证据: 未取证\n不确定项: 结果未确认"}, nil
			}
			if _, err := second.Run(spec, "fixture", collector.SystemContext{}, true); err != nil || calls != 1 {
				t.Fatalf("resumed calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestWorkerRestoreNeverGrantsPastCeilingOrStalledBudget(t *testing.T) {
	for _, snapshot := range []*executionLeaseSnapshot{nil, {Limit: 999, Progress: 2}} {
		lease := newExecutionLease(1, true, config.ExecutionBudgetConfig{SubagentMaxSteps: 4})
		lease.restore(snapshot, 4)
		if ok, _ := lease.allow(4); ok {
			t.Fatal("granted past hard limit")
		}
	}
	lease := newExecutionLease(1, true, config.ExecutionBudgetConfig{NoProgressSteps: 2})
	lease.restore(&executionLeaseSnapshot{Limit: 5, Stalled: 2}, 3)
	if ok, why := lease.allow(3); ok || why != "no_progress" {
		t.Fatal("forgot stalled counter")
	}
}

func TestExhaustedWorkerHandsPartialResultToParentOnResume(t *testing.T) {
	parent := newCheckpointTestParent(t)
	parent.budgetPolicy = config.ExecutionBudgetConfig{Enabled: true, SubagentMaxSteps: 2}
	first := NewSubAgentRunner(parent)
	store, _, meta, err := first.openCheckpoint(subagent.Spec{Name: "general-purpose"}, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	meta.Results = []string{"partial worker observation"}
	meta.Phase, meta.PendingAction = "action_pending", "unconfirmed fixture"
	history := []analyzer.Message{{Role: "user", Content: "fixture"}}
	if err := first.saveCheckpoint(store, meta, 2, history); err != nil {
		t.Fatal(err)
	}
	parent.resumedFromCheckpoint, parent.restoredHistoryLen = true, len(history)
	ui := &runLoopCaptureUI{}
	if err := parent.resumePendingSubAgents(RunLoopConfig{History: &history}, ui, 5); err != nil {
		t.Fatal(err)
	}
	last := history[len(history)-1]
	if !last.Synthetic || !strings.Contains(last.Content, "仍未完成") || !strings.Contains(last.Content, "partial worker observation") || !strings.Contains(last.Content, "unconfirmed fixture") {
		t.Fatalf("missing handoff %+v", last)
	}
	for _, event := range ui.events {
		if event.Kind == EventSubAgentResult && event.Status == "incomplete" {
			return
		}
	}
	t.Fatal("missing incomplete status")
}
