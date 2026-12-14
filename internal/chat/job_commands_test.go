package chat

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mobileCommand(t *testing.T, s *Service, id, command string) string {
	t.Helper()
	out, err := s.command(testChannel(), testMessage(id, command))
	if err != nil {
		t.Fatalf("command %q: %v", command, err)
	}
	return out
}

func TestMobileJobStatusAndTargetedStop(t *testing.T) {
	s := testService(t, func(ctx context.Context, prompt, session string) (string, error) {
		ctx.Value(progressKey{}).(func(string))("正在处理第 3 步。")
		<-ctx.Done()
		return "", ctx.Err()
	})
	for _, text := range []string{"one", "two", "three"} {
		mobileCommand(t, s, text, text)
	}
	first := waitJob(t, s, "one", "running")
	second := waitJob(t, s, "two", "queued")
	third := waitJob(t, s, "three", "queued")
	out := mobileCommand(t, s, "list", "/jobs")
	if !strings.Contains(out, first.ID) || strings.Index(out, first.ID) >= strings.Index(out, second.ID) || strings.Index(out, second.ID) >= strings.Index(out, third.ID) {
		t.Fatalf("not dispatch order: %s", out)
	}
	out = mobileCommand(t, s, "status", "/status")
	if !strings.Contains(out, first.ID) || !strings.Contains(out, "已运行") || !strings.Contains(out, "/cancel "+first.ID) {
		t.Fatalf("queued message hid active turn: %s", out)
	}
	out = mobileCommand(t, s, "result", "/result")
	if !strings.Contains(out, third.ID) || !strings.Contains(out, "第 2 位") || strings.Contains(out, "无更多内容") {
		t.Fatalf("live result: %s", out)
	}
	out = mobileCommand(t, s, "bad-id", "/stop invalid")
	if !strings.Contains(out, "未找到") {
		t.Fatal(out)
	}
	out = mobileCommand(t, s, "cancel-one", "/stop "+second.ID)
	if !strings.Contains(out, "已取消") {
		t.Fatal(out)
	}
	waitJob(t, s, "one", "running")
	waitJob(t, s, "two", "cancelled")
	waitJob(t, s, "three", "queued")
	out = mobileCommand(t, s, "next", "/ds 状态 "+third.ID)
	if !strings.Contains(out, "第 1 位") {
		t.Fatal(out)
	}
	out = mobileCommand(t, s, "cancel-active", "/cancel "+first.ID)
	if !strings.Contains(out, "正在取消") {
		t.Fatalf("claimed cancellation before process exited: %s", out)
	}
	waitJob(t, s, "one", "cancelled")
	waitJob(t, s, "three", "running")
}

func TestMobileJobListSessionIsolationAndPagination(t *testing.T) {
	s := testService(t, nil)
	own := owner(testChannel(), testMessage("", ""))
	s.sessions[own] = 1
	current := sessionIDFor(own, 1)
	for n := 0; n <= jobsPerPage; n++ {
		id := fmt.Sprintf("item-%02d", n)
		s.jobs[id] = &Job{ID: id, Owner: own, SessionID: current, Status: "completed", Prompt: "secret-input", Result: "secret-output", Created: time.Unix(int64(n), 0)}
	}
	s.jobs["earlier"] = &Job{ID: "earlier", Owner: own, SessionID: sessionIDFor(own, 0), Status: "completed", Result: "prior answer", Created: time.Now()}
	s.jobs["another"] = &Job{ID: "another", Owner: "other", SessionID: current, Status: "completed", Created: time.Now()}
	out := mobileCommand(t, s, "first", "/ds 任务列表")
	if !strings.Contains(out, "1/2") || !strings.Contains(out, "/jobs 2") || !strings.Contains(out, "item-06") {
		t.Fatal(out)
	}
	for _, forbidden := range []string{"earlier", "another", "secret", "item-00"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("unexpected %q: %s", forbidden, out)
		}
	}
	out = mobileCommand(t, s, "next", "/jobs 2")
	if !strings.Contains(out, "item-00") || strings.Contains(out, "item-01") {
		t.Fatal(out)
	}
	if out := mobileCommand(t, s, "huge", "/jobs 2147483647"); !strings.Contains(out, "超出范围") {
		t.Fatal(out)
	}
	if out := mobileCommand(t, s, "malformed", "/jobs 2 extra"); !strings.Contains(out, "用法") {
		t.Fatal(out)
	}
	if out := mobileCommand(t, s, "latest", "/result"); out != "secret-output" {
		t.Fatalf("used another session's result: %s", out)
	}
	mobileCommand(t, s, "new", "/new")
	for _, cmd := range []string{"/jobs", "/status", "/result"} {
		if out := mobileCommand(t, s, cmd, cmd); !strings.Contains(out, "当前会话") || strings.Contains(out, "secret") {
			t.Fatalf("stale session: %s", out)
		}
	}
	if out := mobileCommand(t, s, "earlier", "/result earlier"); out != "prior answer" {
		t.Fatalf("lost owner's explicit result lookup: %s", out)
	}
}

func TestMobilePendingReplyNeverOverwritesDecision(t *testing.T) {
	s := testService(t, nil)
	c := testChannel()
	m := testMessage("original", "")
	own := owner(c, m)
	dir := filepath.Join(filepath.Dir(s.cfg.Store), "confirm", "job")
	s.jobs["job"] = &Job{ID: "job", Owner: own, SessionID: s.sessionIDLocked(own), Status: "running", Progress: "正在处理第 2 步。"}
	s.confirms["job"] = dir
	s.channels[c.Name] = c
	if err := WriteConfirmRequest(dir, ConfirmRequest{Seq: 1, ScopeKey: "scope", Command: "private command"}); err != nil {
		t.Fatal(err)
	}
	out := mobileCommand(t, s, "status", "/status")
	if !strings.Contains(out, "等待你确认") || strings.Contains(out, "private command") {
		t.Fatal(out)
	}
	mobileCommand(t, s, "first", "拒绝")
	out = mobileCommand(t, s, "second", "本会话同类")
	if !strings.Contains(out, "未生效") || s.hasApprovalLocked(own, "scope") {
		t.Fatalf("decision overwritten: %s", out)
	}
	if reply, ok := readConfirmReply(dir); !ok || reply.Decision != "deny" {
		t.Fatalf("%+v %v", reply, ok)
	}
	if _, ok := s.deliveryChannel(&OutboxItem{Channel: c, Message: m, Ephemeral: true, JobID: "job", ConfirmSeq: 1}); ok {
		t.Fatal("already answered request was still deliverable")
	}
	if err := WriteConfirmRequest(dir, ConfirmRequest{Seq: 2}); err != nil {
		t.Fatal(err)
	}
	if err := writePendingReply(dir, ConfirmReply{Seq: 1, Decision: "allow_once"}); err == nil {
		t.Fatal("late response accepted for the next operation")
	}
	if _, ok := readConfirmReply(dir); ok {
		t.Fatal("late response reached the next operation")
	}
}

func TestMobileInputFailureCannotBecomeTask(t *testing.T) {
	s := testService(t, nil)
	own := owner(testChannel(), testMessage("", ""))
	dir := t.TempDir()
	s.jobs["job"] = &Job{ID: "job", Owner: own, Status: "running"}
	s.confirms["job"] = dir
	if err := WriteConfirmRequest(dir, ConfirmRequest{Seq: 1, Kind: "input", Summary: "private question"}); err != nil {
		t.Fatal(err)
	}
	if out := mobileCommand(t, s, "progress", "/result job"); !strings.Contains(out, "等待你补充") || strings.Contains(out, "private question") {
		t.Fatal(out)
	}
	if err := os.Mkdir(filepath.Join(dir, "reply.json"), 0700); err != nil {
		t.Fatal(err)
	}
	if out := mobileCommand(t, s, "response", "private answer"); !strings.Contains(out, "未写入") || strings.Contains(out, "private answer") {
		t.Fatal(out)
	}
	if len(s.jobs) != 1 || len(s.pending) != 0 {
		t.Fatal("failed reply leaked into task queue")
	}
}

func TestMobileCancelWithoutIDKeepsApprovalAndAliasSemantics(t *testing.T) {
	s := testService(t, nil)
	own := owner(testChannel(), testMessage("", ""))
	stopRequested := false
	s.jobs["active"] = &Job{ID: "active", Owner: own, Status: "running"}
	s.cancel["active"] = func() { stopRequested = true }
	s.jobs["next"] = &Job{ID: "next", Owner: own, Status: "queued"}
	s.pending["next"] = pendingRun{}
	dir := t.TempDir()
	s.confirms["active"] = dir
	checkUnchanged := func() {
		t.Helper()
		if stopRequested || s.jobs["active"].Status != "running" || s.jobs["next"].Status != "queued" {
			t.Fatal("an ambiguous cancellation stopped another task")
		}
	}
	if out := mobileCommand(t, s, "missing-id", "/ds cancel"); !strings.Contains(out, "/ds cancel 任务ID") || !strings.Contains(out, "/jobs") {
		t.Fatal(out)
	}
	checkUnchanged()
	if err := WriteConfirmRequest(dir, ConfirmRequest{Seq: 1}); err != nil {
		t.Fatal(err)
	}
	if out := mobileCommand(t, s, "deny", "/ds cancel"); !strings.Contains(out, "已拒绝") {
		t.Fatal(out)
	}
	if reply, ok := readConfirmReply(dir); !ok || reply.Decision != "deny" {
		t.Fatalf("did not reject the pending operation: %+v", reply)
	}
	checkUnchanged()
	if err := WriteConfirmRequest(dir, ConfirmRequest{Seq: 2}); err != nil {
		t.Fatal(err)
	}
	if out := mobileCommand(t, s, "all", "/cancel"); !strings.Contains(out, "2 个任务") || !stopRequested || s.jobs["next"].Status != "cancelled" {
		t.Fatal(out)
	}
	if _, ok := readConfirmReply(dir); ok {
		t.Fatal("the /cancel alias answered the pending request")
	}
}

func TestMobileCommandsAcceptPastedSeparators(t *testing.T) {
	s := testService(t, nil)
	own := owner(testChannel(), testMessage("", ""))
	s.jobs["active"] = &Job{ID: "active", Owner: own, Status: "running"}
	stopRequested := false
	s.cancel["active"] = func() { stopRequested = true }
	s.jobs["queued"] = &Job{ID: "queued", Owner: own, Status: "queued"}
	s.pending["queued"] = pendingRun{}
	s.jobs["done"] = &Job{ID: "done", Owner: own, Status: "completed", Result: strings.Repeat("a", 1200) + "第二页"}
	for _, tc := range []struct{ cmd, want string }{
		{"/ds\njobs\t1", "3 个任务"},
		{"/ds result　done\n2", "第二页"},
		{"/ds\tstatus\r\nactive", "执行中"},
		{"/ds stop\nqueued", "已取消"},
		{"/ds stop\nunknown", "未找到"},
		{"/cancel\tunknown", "未找到"},
	} {
		if out := mobileCommand(t, s, tc.cmd, tc.cmd); !strings.Contains(out, tc.want) {
			t.Fatalf("%q: %q", tc.cmd, out)
		}
	}
	if stopRequested || len(s.jobs) != 3 || s.jobs["queued"].Status != "cancelled" {
		t.Fatal("pasted controls launched new work or stopped the wrong task")
	}
	const prompt = "保留换行\n  以及缩进\t信息"
	if out := mobileCommand(t, s, "run", "/ds　run\n"+prompt); out != "" {
		t.Fatal(out)
	}
	if jobByPrompt(t, s, prompt) == nil {
		t.Fatal("multiline prompt changed during command parsing")
	}
}

func TestMobileCancelSupplementRenameErrorKeepsPending(t *testing.T) {
	s := testService(t, nil)
	own := owner(testChannel(), testMessage("", ""))
	s.jobs["active"] = &Job{ID: "active", Owner: own, Status: "running"}
	s.jobs["edit"] = &Job{ID: "edit", Owner: own, Status: "queued"}
	s.pending["edit"] = pendingRun{steerTarget: "active", steerFile: "input-1"}
	base := filepath.Join(filepath.Dir(s.cfg.Store), "confirm", "active", "input-1")
	if err := os.MkdirAll(base+".cancelled", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(base+".json", []byte("pending"), 0600); err != nil {
		t.Fatal(err)
	}
	if out := mobileCommand(t, s, "failed", "/cancel edit"); !strings.Contains(out, "撤回补充失败") || strings.Contains(out, "已取消") {
		t.Fatal(out)
	}
	if _, ok := s.pending["edit"]; !ok || s.jobs["edit"].Status != "queued" {
		t.Fatal("failed cancellation removed live input from the queue")
	}
	if err := os.Remove(base + ".cancelled"); err != nil {
		t.Fatal(err)
	}
	if out := mobileCommand(t, s, "retry", "/cancel edit"); !strings.Contains(out, "已取消") {
		t.Fatal(out)
	}
	if _, err := os.Stat(base + ".json"); !os.IsNotExist(err) {
		t.Fatal("supplement still readable after successful retry")
	}
}
