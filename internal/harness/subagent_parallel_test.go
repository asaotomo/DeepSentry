package harness

import (
	"ai-edr/internal/analyzer"
	"ai-edr/internal/collector"
	"ai-edr/internal/harness/subagent"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNormalizeParallelTasksFallsBackToSingleTask(t *testing.T) {
	action := &AgentAction{
		TaskName:       "log-analyst",
		TaskPrompt:     "分析登录日志",
		TargetSelector: "prod",
		TaskMaxSteps:   22,
	}
	tasks := normalizeParallelTasks(action)
	if len(tasks) != 1 {
		t.Fatalf("expected one fallback task, got %d", len(tasks))
	}
	if tasks[0].TaskName != "log-analyst" || tasks[0].TargetSelector != "prod" || tasks[0].TaskMaxSteps != 22 {
		t.Fatalf("fallback task fields lost: %#v", tasks[0])
	}
}

func TestNormalizeParallelTasksSkipsEmptyItems(t *testing.T) {
	action := &AgentAction{ParallelTasks: []SubAgentTaskAction{
		{},
		{TaskName: "log-analyst", TaskPrompt: "分析 auth.log"},
	}}
	tasks := normalizeParallelTasks(action)
	if len(tasks) != 1 || tasks[0].TaskName != "log-analyst" {
		t.Fatalf("unexpected normalized tasks: %#v", tasks)
	}
}

func TestNormalizeParallelTasksDeduplicatesEquivalentWork(t *testing.T) {
	action := &AgentAction{ParallelTasks: []SubAgentTaskAction{
		{TaskName: " log-analyst ", TaskPrompt: " 分析 auth.log ", TargetSelector: " prod "},
		{TaskName: "log-analyst", TaskPrompt: "分析 auth.log", TargetSelector: "prod"},
		{TaskName: "network-analyst", TaskPrompt: "分析连接", TargetSelector: "prod"},
	}}
	tasks := normalizeParallelTasks(action)
	if len(tasks) != 2 {
		t.Fatalf("duplicate work should run once, got %#v", tasks)
	}
}

func TestAdaptiveSubAgentConcurrencyBoundsTargetFanout(t *testing.T) {
	plain := make([]SubAgentTaskAction, 8)
	if got := adaptiveSubAgentConcurrency(plain); got != 6 {
		t.Fatalf("plain read concurrency=%d want 6", got)
	}
	plain[0].TargetSelector = "prod"
	if got := adaptiveSubAgentConcurrency(plain); got != 4 {
		t.Fatalf("target read concurrency=%d want 4", got)
	}
}

func TestScheduleKeepsChangeOutOfReadWave(t *testing.T) {
	wave := scheduleSubAgentWave([]SubAgentTaskAction{
		{TaskName: "log-analyst", TaskPrompt: "读日志"},
		{TaskName: "network-analyst", TaskPrompt: "读连接"},
		{TaskName: "server-baseline-hardener", TaskPrompt: "加固 ssh", TargetSelector: "prod"},
	})
	if wave.phase != "只读" || len(wave.run) != 2 || len(wave.deferred) != 1 || wave.concurrency != 2 {
		t.Fatalf("mixed wave = %#v", wave)
	}
	if wave.deferred[0].TaskName != "server-baseline-hardener" {
		t.Fatalf("deferred task = %#v", wave.deferred[0])
	}
}

func TestChangeWaveSerializesSameTarget(t *testing.T) {
	same := scheduleSubAgentWave([]SubAgentTaskAction{
		{TaskName: "server-baseline-hardener", TaskPrompt: "先改 ssh", TargetSelector: "prod"},
		{TaskName: "host-incident-responder", TaskPrompt: "再隔离", TargetSelector: "prod"},
	})
	if same.phase != "变更" || same.concurrency != 1 || len(same.deferred) != 0 {
		t.Fatalf("same target wave = %#v", same)
	}
	split := scheduleSubAgentWave([]SubAgentTaskAction{
		{TaskName: "server-baseline-hardener", TaskPrompt: "改甲", TargetSelector: "a"},
		{TaskName: "endpoint-baseline-hardener", TaskPrompt: "改乙", TargetSelector: "b"},
		{TaskName: "awd-defender", TaskPrompt: "改丙", TargetSelector: "c"},
	})
	if split.concurrency != 2 {
		t.Fatalf("distinct targets concurrency=%d", split.concurrency)
	}
}

func TestParallelSubAgentsDoNotStartModelAfterStop(t *testing.T) {
	parent := &DeepAgent{State: NewAgentState(t.TempDir())}
	mw := &SubAgentMiddleware{Parent: parent}
	stop := make(chan struct{})
	close(stop)
	var calls int32
	origMake := makeSubAgentRunner
	makeSubAgentRunner = func(parent *DeepAgent) *SubAgentRunner {
		runner := origMake(parent)
		runner.StepFn = func(analyzer.StepOptions) (analyzer.AgentResponse, error) {
			atomic.AddInt32(&calls, 1)
			return analyzer.AgentResponse{Action: string(ActionFinish), FinalReport: "unexpected"}, nil
		}
		return runner
	}
	defer func() { makeSubAgentRunner = origMake }()
	result, handled, err := mw.HandleAction(&StepContext{State: parent.State, Stop: stop}, &AgentAction{
		Type: ActionTask,
		ParallelTasks: []SubAgentTaskAction{
			{TaskName: "log-analyst", TaskPrompt: "one"},
			{TaskName: "network-analyst", TaskPrompt: "two"},
		},
	})
	if err != nil || !handled || result == nil {
		t.Fatalf("stop handling failed handled=%v result=%#v err=%v", handled, result, err)
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("model called %d times after stop", calls)
	}
	if !strings.Contains(result.Output, "失败 2") {
		t.Fatalf("stopped tasks not reported as failed:\n%s", result.Output)
	}
}

func TestParallelTargetWorkRequiresTargetedRiskPath(t *testing.T) {
	if !hasTargetedSubAgentWork(AgentAction{ParallelTasks: []SubAgentTaskAction{{TargetSelector: "prod"}}}) {
		t.Fatal("nested parallel target selector bypassed targeted sub-agent risk path")
	}
	if hasTargetedSubAgentWork(AgentAction{ParallelTasks: []SubAgentTaskAction{{TaskPrompt: "local analysis"}}}) {
		t.Fatal("local-only parallel work incorrectly marked target-aware")
	}
}

func TestSubAgentMiddlewareRejectsMissingTaskName(t *testing.T) {
	agent := &DeepAgent{State: NewAgentState(t.TempDir())}
	mw := &SubAgentMiddleware{Parent: agent}
	result, handled, err := mw.HandleAction(&StepContext{State: agent.State}, &AgentAction{
		Type:       ActionTask,
		TaskPrompt: "审计今天的登录日志",
	})
	if err != nil {
		t.Fatalf("missing task_name should not hard fail: %v", err)
	}
	if !handled || result == nil {
		t.Fatalf("missing task_name should be handled, result=%#v", result)
	}
	if !strings.Contains(result.Output, "task_name 为空") || strings.Contains(result.Output, "未知子 Agent") {
		t.Fatalf("expected format guidance, got:\n%s", result.Output)
	}
}

func TestParallelSubAgentMiddlewareRejectsMissingTaskName(t *testing.T) {
	agent := &DeepAgent{State: NewAgentState(t.TempDir())}
	mw := &SubAgentMiddleware{Parent: agent}
	result, handled, err := mw.HandleAction(&StepContext{State: agent.State}, &AgentAction{
		Type: ActionTask,
		ParallelTasks: []SubAgentTaskAction{
			{TaskPrompt: "审计 target-01 今天的登录日志", TargetSelector: "target-01"},
		},
	})
	if err != nil {
		t.Fatalf("missing parallel task_name should not hard fail: %v", err)
	}
	if !handled || result == nil {
		t.Fatalf("missing parallel task_name should be handled, result=%#v", result)
	}
	if !strings.Contains(result.Output, "parallel_tasks[0].task_name 为空") || strings.Contains(result.Output, "未知子 Agent") {
		t.Fatalf("expected parallel format guidance, got:\n%s", result.Output)
	}
}

func TestRunParallelSubAgentsSmokeCombinesResults(t *testing.T) {
	var calls int32
	parent := &DeepAgent{
		Middleware:     SubAgentMiddlewareStack(nil, nil),
		State:          NewAgentState(t.TempDir()),
		UseNativeTools: false,
	}
	mw := &SubAgentMiddleware{Parent: parent}
	origMake := makeSubAgentRunner
	makeSubAgentRunner = func(parent *DeepAgent) *SubAgentRunner {
		r := origMake(parent)
		r.StepFn = func(opts analyzer.StepOptions) (analyzer.AgentResponse, error) {
			n := atomic.AddInt32(&calls, 1)
			return analyzer.AgentResponse{
				Thought:     "parallel done",
				Action:      string(ActionFinish),
				FinalReport: "PARALLEL_OK_" + string(rune('0'+n)) + "\n证据: /tmp/evidence.txt\n不确定项: 无",
			}, nil
		}
		return r
	}
	defer func() { makeSubAgentRunner = origMake }()

	result, handled, err := mw.HandleAction(&StepContext{
		SysCtx:           collector.SystemContext{},
		State:            NewAgentState(t.TempDir()),
		BatchMode:        false,
		SubAgentMaxSteps: 5,
	}, &AgentAction{
		Type: ActionTask,
		ParallelTasks: []SubAgentTaskAction{
			{TaskName: "log-analyst", TaskPrompt: "日志：分析 auth.log", TaskMaxSteps: 5},
			{TaskName: "network-analyst", TaskPrompt: "网络：分析连接", TaskMaxSteps: 5},
		},
	})
	if err != nil {
		t.Fatalf("parallel sub-agent smoke failed: %v", err)
	}
	if !handled || result == nil {
		t.Fatalf("parallel task should be handled, result=%#v", result)
	}
	if !strings.Contains(result.Output, "并行子 Agent 协作结果") || !strings.Contains(result.Output, "log-analyst") || !strings.Contains(result.Output, "network-analyst") {
		t.Fatalf("combined output missing expected sections:\n%s", result.Output)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("expected 2 sub-agent calls, got %d", calls)
	}
}

func TestMixedParallelWaveDoesNotStartChangeRole(t *testing.T) {
	var calls int32
	parent := &DeepAgent{Middleware: SubAgentMiddlewareStack(nil, nil), State: NewAgentState(t.TempDir())}
	mw := &SubAgentMiddleware{Parent: parent}
	origMake := makeSubAgentRunner
	makeSubAgentRunner = func(parent *DeepAgent) *SubAgentRunner {
		runner := origMake(parent)
		runner.StepFn = func(analyzer.StepOptions) (analyzer.AgentResponse, error) {
			atomic.AddInt32(&calls, 1)
			return analyzer.AgentResponse{Action: string(ActionFinish), FinalReport: "证据: /tmp/auth.log\n不确定项: 无"}, nil
		}
		return runner
	}
	defer func() { makeSubAgentRunner = origMake }()
	result, handled, err := mw.HandleAction(&StepContext{State: parent.State, SubAgentMaxSteps: 4}, &AgentAction{
		Type: ActionTask,
		ParallelTasks: []SubAgentTaskAction{
			{TaskName: "log-analyst", TaskPrompt: "只读日志"},
			{TaskName: "server-baseline-hardener", TaskPrompt: "关闭 root 登录", TargetSelector: "prod"},
		},
	})
	if err != nil || !handled || result == nil {
		t.Fatalf("mixed wave failed handled=%v err=%v", handled, err)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("change role started, calls=%d\n%s", calls, result.Output)
	}
	for _, want := range []string{"延后变更 1", "阶段 只读", "server-baseline-hardener", "关闭 root 登录"} {
		if !strings.Contains(result.Output, want) {
			t.Fatalf("output missing %q:\n%s", want, result.Output)
		}
	}
}

func TestCoordinatorRunsReadsAndDefersChanges(t *testing.T) {
	var calls int32
	parent := &DeepAgent{State: NewAgentState(t.TempDir())}
	runner := NewSubAgentRunner(parent)
	origMake := makeSubAgentRunner
	makeSubAgentRunner = func(parent *DeepAgent) *SubAgentRunner {
		child := origMake(parent)
		child.StepFn = func(analyzer.StepOptions) (analyzer.AgentResponse, error) {
			atomic.AddInt32(&calls, 1)
			return analyzer.AgentResponse{Action: string(ActionFinish), FinalReport: "已验证事实: 证据: /tmp/auth.log 有 3 次失败\n不确定项: 样本只有摘录\nhttps://example.invalid/evidence"}, nil
		}
		return child
	}
	defer func() { makeSubAgentRunner = origMake }()

	out, err := runner.runCoordinatorDelegation(AgentAction{
		Type: ActionTask,
		ParallelTasks: []SubAgentTaskAction{
			{TaskName: "log-analyst", TaskPrompt: "只读 /tmp/auth.log"},
			{TaskName: "research-analyst", TaskPrompt: "检索已出现的文档地址"},
			{TaskName: "code-assistant", TaskPrompt: "修改 main.go 并跑测试"},
		},
	}, collector.SystemContext{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("coordinator started %d workers\n%s", calls, out)
	}
	for _, want := range []string{"证据: /tmp/auth.log", "code-assistant", "没有启动", "修改 main.go"} {
		if !strings.Contains(out, want) {
			t.Fatalf("coordinator output missing %q:\n%s", want, out)
		}
	}

	blocked, err := runner.runCoordinatorDelegation(AgentAction{
		Type: ActionTask,
		ParallelTasks: []SubAgentTaskAction{
			{TaskName: "ops-coordinator", TaskPrompt: "再拆一层"},
		},
	}, collector.SystemContext{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(blocked, "不能委派自己") || atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("nested coordinator was not refused: calls=%d\n%s", calls, blocked)
	}
}

func TestOnlyCoordinatorModePromptAllowsDelegation(t *testing.T) {
	coordinator := subAgentModePrompt(*mustSpec(t, "ops-coordinator"))
	if !strings.Contains(coordinator, "可以委派") || !strings.Contains(coordinator, "不能委派 ops-coordinator") {
		t.Fatalf("coordinator prompt missing delegation rule:\n%s", coordinator)
	}
	reader := subAgentModePrompt(*mustSpec(t, "research-analyst"))
	if !strings.Contains(reader, "禁止委派子 Agent") || !strings.Contains(reader, "web_search") || !strings.Contains(reader, "未检索到") {
		t.Fatalf("research prompt missing search evidence rule:\n%s", reader)
	}
	coder := subAgentModePrompt(*mustSpec(t, "code-assistant"))
	if !strings.Contains(coder, "未执行") || !strings.Contains(coder, "禁止委派子 Agent") {
		t.Fatalf("code assistant prompt missing evidence rule:\n%s", coder)
	}
}

func TestEvidenceGateRewritesOnceThenFlagsUngroundedReport(t *testing.T) {
	calls := 0
	parent := &DeepAgent{State: NewAgentState(t.TempDir())}
	runner := NewSubAgentRunner(parent)
	runner.MaxStepsCap = 4
	spec := mustSpec(t, "log-analyst")
	runner.StepFn = func(analyzer.StepOptions) (analyzer.AgentResponse, error) {
		calls++
		return analyzer.AgentResponse{Action: string(ActionFinish), FinalReport: "这台机器已经被入侵"}, nil
	}
	out, err := runner.Run(*spec, "只读 /tmp/auth.log", collector.SystemContext{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || !strings.Contains(out, "证据门禁") || !strings.Contains(out, "不能当作已验证事实") {
		t.Fatalf("calls=%d out=%s", calls, out)
	}
}

func TestEvidenceGateAcceptsSourcedReport(t *testing.T) {
	calls := 0
	parent := &DeepAgent{State: NewAgentState(t.TempDir())}
	runner := NewSubAgentRunner(parent)
	spec := mustSpec(t, "research-analyst")
	runner.StepFn = func(analyzer.StepOptions) (analyzer.AgentResponse, error) {
		calls++
		return analyzer.AgentResponse{Action: string(ActionFinish), FinalReport: "未检索到与该哈希对应的公开资料"}, nil
	}
	out, err := runner.Run(*spec, "检索样本哈希", collector.SystemContext{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || strings.Contains(out, "证据门禁") {
		t.Fatalf("calls=%d out=%s", calls, out)
	}
}

func TestParallelResultMarksUngroundedEvidenceAndOverlap(t *testing.T) {
	parent := &DeepAgent{State: NewAgentState(t.TempDir())}
	mw := &SubAgentMiddleware{Parent: parent}
	origMake := makeSubAgentRunner
	makeSubAgentRunner = func(parent *DeepAgent) *SubAgentRunner {
		child := origMake(parent)
		child.StepFn = func(analyzer.StepOptions) (analyzer.AgentResponse, error) {
			return analyzer.AgentResponse{Action: string(ActionFinish), FinalReport: "只给了结论，没有出处"}, nil
		}
		return child
	}
	defer func() { makeSubAgentRunner = origMake }()
	result, handled, err := mw.HandleAction(&StepContext{State: parent.State, SubAgentMaxSteps: 4}, &AgentAction{
		Type: ActionTask,
		ParallelTasks: []SubAgentTaskAction{
			{TaskName: "log-analyst", TaskPrompt: "只读 /tmp/auth.log"},
			{TaskName: "network-analyst", TaskPrompt: "只读 /tmp/auth.log 里的地址"},
		},
	})
	if err != nil || !handled || result == nil {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
	for _, want := range []string{"证据裁决: 不可采信", "范围重叠", "/tmp/auth.log", "写成未取证"} {
		if !strings.Contains(result.Output, want) {
			t.Fatalf("missing %q\n%s", want, result.Output)
		}
	}
}

func mustSpec(t *testing.T, name string) *subagent.Spec {
	t.Helper()
	spec, ok := subagent.Find(name)
	if !ok {
		t.Fatalf("missing spec %s", name)
	}
	return spec
}

func TestSubAgentMiddlewareUnknownAgentReturnsFriendlyError(t *testing.T) {
	agent := &DeepAgent{State: NewAgentState(t.TempDir())}
	mw := &SubAgentMiddleware{Parent: agent}
	result, handled, err := mw.HandleAction(&StepContext{State: agent.State}, &AgentAction{
		Type:       ActionTask,
		TaskName:   "missing-agent",
		TaskPrompt: "test",
	})
	if err != nil {
		t.Fatalf("unknown sub-agent should not hard fail: %v", err)
	}
	if !handled || result == nil || !strings.Contains(result.Output, "未知子 Agent") {
		t.Fatalf("unexpected unknown-agent result: handled=%v result=%#v", handled, result)
	}
}

func TestSubAgentTargetSelectorNoMatchReturnsFriendlyError(t *testing.T) {
	agent := &DeepAgent{State: NewAgentState(t.TempDir())}
	mw := &SubAgentMiddleware{Parent: agent}
	spec, ok := subagent.Find("log-analyst")
	if !ok {
		t.Fatal("log-analyst should exist")
	}
	result, handled, err := mw.runTargetSubAgents(&StepContext{State: agent.State}, *spec, &AgentAction{
		TaskName:       "log-analyst",
		TaskPrompt:     "test",
		TargetSelector: "definitely-no-such-target",
	})
	if err != nil {
		t.Fatalf("missing target selector should not hard fail: %v", err)
	}
	if !handled || result == nil || !strings.Contains(result.Output, "无匹配目标") {
		t.Fatalf("unexpected target selector result: handled=%v result=%#v", handled, result)
	}
}
