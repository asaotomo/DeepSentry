package scheduler

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPlanUsesRequestedCalendar(t *testing.T) {
	// Sunday UTC, already Monday in Shanghai. Never use the host's weekday.
	now := time.Date(2026, 3, 1, 19, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ at, repeat, want string }{
		{"09:00", RepeatWeekly, "2026-03-02 09:00"},
		{"周五9点", RepeatWeekly, "2026-03-06 09:00"},
		{"周五9点半", RepeatOnce, "2026-03-06 09:30"},
		{"下周五下午2点一刻", RepeatOnce, "2026-03-13 14:15"},
		{"这周日9点", RepeatOnce, "2026-03-08 09:00"},
		{"下个星期一9点", RepeatWeekly, "2026-03-09 09:00"},
		{"周一凌晨2点", RepeatOnce, "2026-03-09 02:00"},
		{"明晚8点三刻", RepeatOnce, "2026-03-03 20:45"},
		{"上午9点", "每周五", "2026-03-06 09:00"},
		{"明天9点", RepeatWeekly, "2026-03-03 09:00"},
		{"3月2日09:00", RepeatOnce, "2026-03-02 09:00"},
		{"2026-03-03T19:00:00Z", RepeatWeekly, "2026-03-04 03:00"},
	} {
		p, err := PlanTask(PlanInput{Timezone: "Asia/Shanghai", RunAt: tc.at, Repeat: tc.repeat}, now)
		if err != nil || p.Task.RunAt.Format("2006-01-02 15:04") != tc.want {
			t.Errorf("%s %s: got %v, %v, want %s", tc.at, tc.repeat, p.Task.RunAt, err, tc.want)
		}
		if p.Task.Repeat == RepeatWeekly && p.Task.Weekday != int(p.Task.RunAt.Weekday()) {
			t.Errorf("weekday disagrees with planned date: %+v", p.Task)
		}
	}
	for _, input := range []PlanInput{
		{RunAt: "周天9点", Repeat: "每周五"},
		{RunAt: "明天周五9点", Timezone: "Asia/Shanghai"},
		{RunAt: "本周一凌晨2点", Timezone: "Asia/Shanghai"},
		{RunAt: "下午4点75分", Timezone: "Asia/Shanghai"},
		{RunAt: "bad-time", IntervalSec: "60"},
		{RunAt: "999999999999999999999999天后"},
		{RunAt: "2026-03-08 02:30", Timezone: "America/New_York"},
	} {
		if _, err := PlanTask(input, now); err == nil {
			t.Errorf("accepted invalid time: %+v", input)
		}
	}
}

func TestReloadedRecurrencePreservesWallClock(t *testing.T) {
	const zone = "America/New_York"
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(filepath.Join(t.TempDir(), "tasks.json"))
	for _, tc := range []struct{ repeat, at, want string }{
		{RepeatDaily, "2026-03-07 09:00", "2026-03-08 09:00 -0400"},
		{RepeatDaily, "2026-03-07 02:30", "2026-03-09 02:30 -0400"},
		{RepeatWeekly, "2026-10-25 09:00", "2026-11-01 09:00 -0500"},
	} {
		at, err := time.ParseInLocation("2006-01-02 15:04", tc.at, loc)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Save([]Task{{Timezone: zone, RunAt: at, Repeat: tc.repeat}}); err != nil {
			t.Fatal(err)
		}
		tasks, err := store.Load()
		if err != nil {
			t.Fatal(err)
		}
		if got := nextRun(tasks[0], at.UTC()).Format("2006-01-02 15:04 -0700"); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.at, got, tc.want)
		}
	}
}

func TestIntervalCatchupAcrossCenturies(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 2, 0, 100, time.UTC)
	anchor := time.Date(1600, 1, 1, 10, 0, 0, 200, time.UTC)
	if got := advanceRepeat(anchor, now, RepeatInterval, 60); !got.Equal(now.Add(100 * time.Nanosecond)) {
		t.Fatalf("missed the next tick: %v", got)
	}
}

func runnerWithDueJobs(t *testing.T, now time.Time, count int) *Runner {
	t.Helper()
	store := NewStore(filepath.Join(t.TempDir(), "tasks.json"))
	jobs := make([]Task, count)
	for i := range jobs {
		id := fmt.Sprintf("task-%02d", i)
		jobs[i] = Task{ID: id, Prompt: id, Kind: KindAgent, Repeat: RepeatOnce, RunAt: now, Status: StatusEnabled}
	}
	if err := store.Save(jobs); err != nil {
		t.Fatal(err)
	}
	return &Runner{Store: store}
}

func TestSingleTickDrainsAllJobsWithBoundedConcurrency(t *testing.T) {
	now := time.Now()
	r := runnerWithDueJobs(t, now, 9)
	var active atomic.Int32
	entered := make(chan struct{}, 9)
	release := make(chan struct{})
	r.execute = func(ctx context.Context, task Task, _ time.Time) (string, string, error) {
		if n := active.Add(1); n > 3 {
			t.Errorf("ran %d jobs at once", n)
		}
		defer active.Add(-1)
		entered <- struct{}{}
		select {
		case <-release:
			return "", task.ID, nil
		case <-ctx.Done():
			return "", "", ctx.Err()
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := r.RunDueContext(ctx, now); done <- err }()
	for range 3 {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	// A concurrent tick must not mark active tasks as interrupted. A queued
	// task paused during the first wave must be rechecked at claim time.
	if _, err := r.RunDueContext(ctx, now); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RunNowContext(ctx, "task-07", now); err == nil || !strings.Contains(err.Error(), "执行槽") {
		t.Fatalf("manual trigger bypassed the concurrency limit: %v", err)
	}
	if err := r.Store.SetStatus("task-07", StatusDisabled); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	tasks, err := r.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks {
		if task.ID == "task-07" {
			if task.RunCount != 0 || task.Status != StatusDisabled {
				t.Errorf("queued pause ignored: %+v", task)
			}
		} else if task.RunCount != 1 || task.Status != StatusCompleted {
			t.Errorf("missed or replayed task: %+v", task)
		}
	}
}

func TestStoreContentionHonorsCancellationBeforeClaim(t *testing.T) {
	for _, local := range []bool{true, false} {
		t.Run(fmt.Sprintf("local=%t", local), func(t *testing.T) {
			now := time.Now()
			r := runnerWithDueJobs(t, now, 1)
			r.execute = func(context.Context, Task, time.Time) (string, string, error) {
				t.Error("executed despite store contention")
				return "", "", nil
			}
			var unlock func()
			if local {
				release, err := r.Store.lockStore()
				if err != nil {
					t.Fatal(err)
				}
				unlock = release
			} else {
				release, ok, err := acquireRunLock(r.Store.Path+".store", now)
				if err != nil || !ok {
					t.Fatalf("failed to lock fixture: %v", err)
				}
				unlock = release
			}
			func() {
				defer unlock()
				for _, manual := range []bool{false, true} {
					ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
					var err error
					if manual {
						_, err = r.RunNowContext(ctx, "task-00", now)
					} else {
						_, err = r.RunDueContext(ctx, now)
					}
					cancel()
					if !errors.Is(err, context.DeadlineExceeded) {
						t.Fatalf("manual=%t: lost deadline: %v", manual, err)
					}
				}
			}()
			task, err := r.Store.Find("task-00")
			if err != nil || task.Status != StatusEnabled || task.RunCount != 0 {
				t.Fatalf("cancelled run claimed work: %+v, %v", task, err)
			}
		})
	}
}

func TestCancelLeavesQueuedJobsUnclaimed(t *testing.T) {
	now := time.Now()
	r := runnerWithDueJobs(t, now, 8)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r.execute = func(ctx context.Context, task Task, _ time.Time) (string, string, error) {
		cancel()
		return "", "", ctx.Err()
	}
	if _, err := r.RunDueContext(ctx, now); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
	tasks, err := r.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks[3:] {
		if task.RunCount != 0 || task.Status != StatusEnabled {
			t.Errorf("claimed after cancellation: %+v", task)
		}
	}
}

func TestCrashedJobRequiresExplicitRecovery(t *testing.T) {
	now := time.Now()
	r := runnerWithDueJobs(t, now, 2)
	// Emulate a crash after claiming but before recording completion.
	for _, id := range []string{"task-00", "task-01"} {
		if _, claimed, err := r.Store.Claim(id, now, false); err != nil || !claimed {
			t.Fatalf("claim %q: %v", id, err)
		}
	}
	if _, err := r.Store.Edit("task-00", TaskEdit{Name: strPtr("rename")}, now); err != nil {
		t.Fatal(err)
	}
	store := NewStore(r.Store.Path)
	due, err := store.Due(now)
	if err != nil || len(due) != 0 {
		t.Fatalf("replayed during recovery: %+v %v", due, err)
	}
	tasks, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks {
		if task.Status != StatusDisabled || task.RunCount != 1 || !strings.Contains(task.LastResult, "中断") {
			t.Errorf("missing recovery state: %+v", task)
		}
		if err := store.SetStatus(task.ID, StatusEnabled); err == nil {
			t.Fatal("resume allowed a one-shot replay")
		}
		if _, claimed, err := store.Claim(task.ID, now, true); claimed || err == nil {
			t.Fatal("manual run allowed a one-shot replay after recovery")
		}
	}
}

func TestManualOneShotRequiresResetForReplay(t *testing.T) {
	now := time.Now()
	r := runnerWithDueJobs(t, now, 1)
	attempts := 0
	r.execute = func(context.Context, Task, time.Time) (string, string, error) {
		attempts++
		return "", "done", nil
	}
	if _, err := r.RunNow("task-00", now); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RunNow("task-00", now); err == nil || !strings.Contains(err.Error(), "reset") || attempts != 1 {
		t.Fatalf("duplicate trigger: attempts=%d, err=%v", attempts, err)
	}
	if _, err := r.Store.Reset("task-00", now); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RunNow("task-00", now); err != nil || attempts != 2 {
		t.Fatalf("explicit reset: attempts=%d, err=%v", attempts, err)
	}
}

func TestPausedRunningTaskOmitsNextNotice(t *testing.T) {
	now := time.Now()
	r := runnerWithDueJobs(t, now, 1)
	task, err := r.Store.Find("task-00")
	if err != nil {
		t.Fatal(err)
	}
	task.Repeat = RepeatDaily
	if err := r.Store.Update(task); err != nil {
		t.Fatal(err)
	}
	r.execute = func(context.Context, Task, time.Time) (string, string, error) {
		return "", "done", r.Store.SetStatus(task.ID, StatusDisabled)
	}
	if _, err := r.RunNow(task.ID, now); err != nil {
		t.Fatal(err)
	}
	lines, _, _ := ReadChatInbox(r.Store.Path, 0, "", true)
	if len(lines) != 2 || strings.Contains(lines[1].Text, "下次") {
		t.Fatalf("wrong notice: %+v", lines)
	}
}

func TestEditReminderChangesActualDelivery(t *testing.T) {
	now := time.Now()
	r := runnerWithDueJobs(t, now, 1)
	task, err := r.Store.Find("task-00")
	if err != nil {
		t.Fatal(err)
	}
	task.ReplyText = "原提醒"
	task.ReplySession = "session_one"
	if err := r.Store.Update(task); err != nil {
		t.Fatal(err)
	}
	if _, err := Command(r.Store, "edit task-00 prompt=新的提醒", now); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RunNow(task.ID, now); err != nil {
		t.Fatal(err)
	}
	lines, _, _ := ReadChatInbox(r.Store.Path, 0, task.ReplySession, true)
	if len(lines) != 2 || lines[0].Text != "新的提醒" || lines[0].Session != task.ReplySession {
		t.Fatalf("wrong reminder: %+v", lines)
	}
}

func TestManualRunKeepsRecurringTaskPaused(t *testing.T) {
	now := time.Now()
	r := runnerWithDueJobs(t, now, 1)
	task, err := r.Store.Find("task-00")
	if err != nil {
		t.Fatal(err)
	}
	task.Status, task.Repeat, task.ReplyText = StatusDisabled, RepeatDaily, "hello"
	if err := r.Store.Update(task); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RunNow(task.ID, now); err != nil {
		t.Fatal(err)
	}
	got, err := r.Store.Find(task.ID)
	if err != nil || got.RunCount != 1 || got.Status != StatusDisabled {
		t.Fatalf("manual run changed future triggers: %+v %v", got, err)
	}
}
