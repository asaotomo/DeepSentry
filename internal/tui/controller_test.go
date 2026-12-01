package tui

import (
	"strings"
	"testing"

	"ai-edr/internal/analyzer"
	"ai-edr/internal/harness"
)

func TestPrepareSessionConfigRejectsNilAgentAndInitializesDefaults(t *testing.T) {
	if err := prepareSessionConfig(&SessionConfig{}); err == nil {
		t.Fatal("nil Agent should return a startup error instead of panicking")
	}
	cfg := SessionConfig{Agent: &harness.DeepAgent{}}
	if err := prepareSessionConfig(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.History == nil || cfg.MaxSteps != 30 {
		t.Fatalf("defaults not initialized: history=%v maxSteps=%d", cfg.History, cfg.MaxSteps)
	}
}

func TestInterruptQueuesHistoryMutationUntilRunStops(t *testing.T) {
	history := []analyzer.Message{{Role: "user", Content: "original"}}
	c := &SessionController{
		cfg:     SessionConfig{History: &history},
		running: true,
		stopCh:  make(chan struct{}),
	}
	if !c.InterruptWithInput("改成只读排查") {
		t.Fatal("interrupt should be accepted while running")
	}
	if len(history) != 1 {
		t.Fatalf("active run history was mutated concurrently: %#v", history)
	}
	if len(c.pendingInterrupts) != 1 || !strings.HasSuffix(c.pendingInterrupts[0].Content, "改成只读排查") {
		t.Fatalf("queued interrupt=%+v", c.pendingInterrupts)
	}
	select {
	case <-c.stopCh:
	default:
		t.Fatal("interrupt should request current run stop")
	}
}

func TestAllowAllSessionGrantClearedOnNewSession(t *testing.T) {
	c := newSessionController(SessionConfig{Agent: &harness.DeepAgent{}})
	c.allowAllSession = true
	c.sessionApprovals["scope"] = "evaluate"
	c.clearSessionApprovals()
	if c.allowAllSession || len(c.sessionApprovals) != 0 {
		t.Fatal("session-wide approval survived reset")
	}
}

func TestControllerPreservesImageAttachmentsForInitialAndInterruptedTurns(t *testing.T) {
	history := []analyzer.Message{}
	attachment := analyzer.ImageAttachment{Path: "/tmp/evidence.png", Name: "evidence.png", MediaType: "image/png", SHA256: "abc"}
	c := &SessionController{cfg: SessionConfig{History: &history}}
	c.SetInitialGoalWithAttachments("分析截图", []analyzer.ImageAttachment{attachment})
	if len(history) != 1 || len(history[0].Attachments) != 1 || history[0].Attachments[0].Path != attachment.Path {
		t.Fatalf("initial image attachment lost: %#v", history)
	}

	c.running = true
	c.stopCh = make(chan struct{})
	if ok, position := c.InterruptWithAttachments("", []analyzer.ImageAttachment{attachment}); !ok || position != 1 {
		t.Fatal("image-only interrupt should be accepted")
	}
	if len(c.pendingInterrupts) != 1 || len(c.pendingInterrupts[0].Attachments) != 1 {
		t.Fatalf("interrupted image attachment not queued: %+v", c.pendingInterrupts)
	}
}

func TestInterruptsCommitInOrderAndExplicitStopCancelsHandoff(t *testing.T) {
	history := []analyzer.Message{{Role: "user", Content: "original"}}
	c := &SessionController{cfg: SessionConfig{History: &history}, running: true, stopCh: make(chan struct{})}
	images := []analyzer.ImageAttachment{{Path: "/tmp/first.png"}}
	ok, first := c.InterruptWithAttachments("先保留日志", images)
	if !ok || first != 1 || !c.InterruptWithInput("然后只检查状态") {
		t.Fatal("consecutive inputs should be accepted")
	}
	images[0].Path = "/tmp/changed.png"
	if len(history) != 1 {
		t.Fatal("running history was modified")
	}
	next, applied := c.completeTurn()
	if next == nil || applied != 2 || !c.running || len(history) != 3 || !strings.HasSuffix(history[1].Content, "先保留日志") || !strings.HasSuffix(history[2].Content, "然后只检查状态") || history[1].Attachments[0].Path != "/tmp/first.png" {
		t.Fatalf("queued turn was not committed in order: %+v", history)
	}
	select {
	case <-next:
		t.Fatal("next turn inherited the cancelled channel")
	default:
	}
	if !c.InterruptWithInput("这条随后取消") {
		t.Fatal("handoff should keep accepting inputs")
	}
	if dropped := c.RequestStop(); dropped != 1 {
		t.Fatalf("explicit stop dropped %d queued supplements", dropped)
	}
	if next, applied := c.completeTurn(); next != nil || applied != 0 || c.running || len(history) != 3 {
		t.Fatal("explicit stop unexpectedly restarted pending work")
	}
}

func TestStatsUsesSafeSnapshotWhileRunning(t *testing.T) {
	history := []analyzer.Message{{Role: "user", Content: "first"}}
	c := &SessionController{cfg: SessionConfig{History: &history}}
	c.mu.Lock()
	c.refreshStatsLocked()
	c.running = true
	c.mu.Unlock()

	// Simulate history being owned by RunLoop. Stats must not inspect it until
	// running becomes false, so the cached message count remains stable.
	history = append(history, analyzer.Message{Role: "assistant", Content: strings.Repeat("x", 200)})
	if got := c.Stats(); got.Messages != 1 || !got.Running {
		t.Fatalf("running stats should use safe snapshot: %#v", got)
	}

	c.mu.Lock()
	c.running = false
	c.mu.Unlock()
	if got := c.Stats(); got.Messages != 2 || got.Running {
		t.Fatalf("idle stats should refresh from history: %#v", got)
	}
}
