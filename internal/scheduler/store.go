package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Store struct {
	Path string
}

// Serialize local store operations without making a runner wait through
// another process's file-lock timeout when its context has been cancelled.
var storeFileGate = make(chan struct{}, 1)

const interruptedRunMessage = "上次运行中断，结果未知，已暂停。请核验执行结果后再恢复周期任务或重置一次性任务。"

func NewStore(path string) *Store {
	path = strings.TrimSpace(path)
	if path == "" {
		path = DefaultStorePath
	}
	return &Store{Path: path}
}

func (s *Store) Load() ([]Task, error) {
	release, lockErr := s.lockStore()
	if lockErr != nil {
		err := lockErr
		return nil, err
	}
	defer release()
	return s.loadUnlocked()
}

func (s *Store) Save(tasks []Task) error {
	release, lockErr := s.lockStore()
	if lockErr != nil {
		err := lockErr
		return err
	}
	defer release()
	return s.saveUnlocked(tasks)
}

func (s *Store) Add(task Task) error {
	_, created, err := s.AddUnique(task)
	if err != nil {
		return err
	}
	if !created {
		return fmt.Errorf("等价定时任务已存在")
	}
	return nil
}

// AddUnique makes schedule creation idempotent. Re-submitting the same prompt
// and schedule returns the existing task instead of writing another job.
func (s *Store) AddUnique(task Task) (existing Task, created bool, err error) {
	release, lockErr := s.lockStore()
	if lockErr != nil {
		err := lockErr
		return Task{}, false, err
	}
	defer release()
	tasks, err := s.loadUnlocked()
	if err != nil {
		return Task{}, false, err
	}
	for _, existing := range tasks {
		if existing.ID == task.ID {
			if existing.ReplySession != task.ReplySession || existing.ReplyText != task.ReplyText {
				return Task{}, false, fmt.Errorf("任务 ID 已被不同收件会话或内容使用")
			}
			return existing, false, nil
		}
	}
	for _, existing := range tasks {
		if equivalentTask(existing, task) {
			return existing, false, nil
		}
	}
	tasks = append(tasks, task)
	if err := s.saveUnlocked(tasks); err != nil {
		return Task{}, false, err
	}
	return task, true, nil
}

func equivalentTask(a, b Task) bool {
	normalize := func(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }
	return normalize(a.Prompt) == normalize(b.Prompt) &&
		a.Kind == b.Kind && a.RunAt.Equal(b.RunAt) && a.Timezone == b.Timezone &&
		a.Repeat == b.Repeat && a.Weekday == b.Weekday && a.IntervalSec == b.IntervalSec &&
		normalize(a.Selector) == normalize(b.Selector) && normalize(a.Notify) == normalize(b.Notify) &&
		a.AllowBatch == b.AllowBatch && a.TimeoutSec == b.TimeoutSec &&
		a.ReplySession == b.ReplySession && a.ReplyText == b.ReplyText
}

func (s *Store) Remove(id string) (Task, bool, error) {
	release, lockErr := s.lockStore()
	if lockErr != nil {
		err := lockErr
		return Task{}, false, err
	}
	defer release()
	tasks, err := s.loadUnlocked()
	if err != nil {
		return Task{}, false, err
	}
	var removed Task
	kept := tasks[:0]
	found := false
	for _, task := range tasks {
		if task.ID == id {
			removed = task
			found = true
			continue
		}
		kept = append(kept, task)
	}
	if !found {
		return Task{}, false, nil
	}
	return removed, true, s.saveUnlocked(kept)
}

func (s *Store) Update(task Task) error {
	release, lockErr := s.lockStore()
	if lockErr != nil {
		err := lockErr
		return err
	}
	defer release()
	tasks, err := s.loadUnlocked()
	if err != nil {
		return err
	}
	for i := range tasks {
		if tasks[i].ID == task.ID {
			tasks[i] = task
			return s.saveUnlocked(tasks)
		}
	}
	return fmt.Errorf("未找到任务: %s", task.ID)
}

func (s *Store) Due(now time.Time) ([]Task, error) {
	return s.due(context.Background(), now)
}

func (s *Store) due(ctx context.Context, now time.Time) ([]Task, error) {
	release, err := s.lockStoreContext(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	tasks, err := s.loadUnlocked()
	if err != nil {
		return nil, err
	}
	var due []Task
	recovered := false
	for i, task := range tasks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if task.Status == StatusRunning {
			// An active runner owns this lock from before Claim through
			// CompleteRun. A nonblocking probe under the store lock lets us
			// distinguish a crash from a long job, regardless of its age.
			unlock, acquired, err := acquireTaskRunLock(s.Path, task.ID)
			if err != nil {
				return nil, err
			}
			if acquired {
				unlock()
				tasks[i].Status = StatusDisabled
				tasks[i].UpdatedAt = now
				tasks[i].LastResult = interruptedRunMessage
				recovered = true
			}
		}
		if task.Status == StatusEnabled && !task.RunAt.After(now) {
			due = append(due, task)
		}
	}
	if recovered {
		if err := s.saveUnlocked(tasks); err != nil {
			return nil, err
		}
	}
	return due, nil
}

func (s *Store) loadUnlocked() ([]Task, error) {
	data, err := os.ReadFile(s.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	var tasks []Task
	if err := json.Unmarshal(data, &tasks); err != nil {
		return nil, fmt.Errorf("读取定时任务失败: %w", err)
	}
	sortTasks(tasks)
	return tasks, nil
}

func (s *Store) saveUnlocked(tasks []Task) error {
	sortTasks(tasks)
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	if err := os.Chmod(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(tasks, "", "  ")
	if err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(filepath.Dir(s.Path), "tasks-*.tmp")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	defer os.Remove(tmp)
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if _, err := tmpFile.Write(append(data, '\n')); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	// Never delete the last good store when replacement fails (e.g. when
	// another application holds the file open on Windows).
	return os.Rename(tmp, s.Path)
}

func sortTasks(tasks []Task) {
	sort.Slice(tasks, func(i, j int) bool {
		if tasks[i].RunAt.Equal(tasks[j].RunAt) {
			return tasks[i].ID < tasks[j].ID
		}
		return tasks[i].RunAt.Before(tasks[j].RunAt)
	})
}

// CompleteRun preserves a pause/removal requested while the job was running.
func (s *Store) CompleteRun(task Task) error {
	return s.completeRun(&task)
}

func (s *Store) completeRun(task *Task) error {
	release, err := s.lockStore()
	if err != nil {
		return err
	}
	defer release()
	tasks, err := s.loadUnlocked()
	if err != nil {
		return err
	}
	for i := range tasks {
		if tasks[i].ID == task.ID {
			if tasks[i].RunCount != task.RunCount || tasks[i].LastRunAt == nil || task.LastRunAt == nil || !tasks[i].LastRunAt.Equal(*task.LastRunAt) {
				// Removed and recreated with the same ID during execution.
				task.Status = StatusDisabled
				return nil
			}
			if tasks[i].Status != StatusRunning {
				task.Status = tasks[i].Status
			}
			tasks[i] = *task
			return s.saveUnlocked(tasks)
		}
	}
	task.Status = StatusDisabled
	return nil // A removed task must not be resurrected.
}
func (s *Store) SetStatus(id, status string) error {
	if status == StatusEnabled {
		release, ok, err := acquireTaskRunLock(s.Path, id)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("任务仍在运行，不能 resume 或重放")
		}
		defer release()
	}
	release, err := s.lockStore()
	if err != nil {
		return err
	}
	defer release()
	tasks, err := s.loadUnlocked()
	if err != nil {
		return err
	}
	for i := range tasks {
		if tasks[i].ID == id {
			if status == StatusEnabled {
				if err := checkOneShotReplay(tasks[i]); err != nil {
					return err
				}
			}
			tasks[i].Status = status
			tasks[i].UpdatedAt = time.Now()
			if status == StatusEnabled {
				tasks[i].FailureCount = 0
			}
			return s.saveUnlocked(tasks)
		}
	}
	return fmt.Errorf("未找到任务: %s", id)
}
func (s *Store) lockStore() (func(), error) {
	return s.lockStoreContext(context.Background())
}

func (s *Store) lockStoreContext(ctx context.Context) (func(), error) {
	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case storeFileGate <- struct{}{}:
		}
		release, ok, err := acquireRunLock(s.Path+".store", time.Now())
		if ok {
			return func() {
				release()
				<-storeFileGate
			}, nil
		}
		<-storeFileGate
		if err != nil {
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("任务存储被其他进程占用")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (s *Store) Claim(id string, now time.Time, manual bool) (Task, bool, error) {
	claim, ok, err := s.claim(context.Background(), id, now, manual)
	return claim.Task, ok, err
}

type runClaim struct {
	Task
	wasPaused bool
}

func checkOneShotReplay(task Task) error {
	if task.Repeat == RepeatOnce && (task.RunCount > 0 || task.LastRunAt != nil || task.Status == StatusCompleted || task.Status == StatusFailed) {
		return fmt.Errorf("一次性任务已经开始过，请核对实际结果后使用 reset 明确重新安排")
	}
	return nil
}

func (s *Store) claim(ctx context.Context, id string, now time.Time, manual bool) (runClaim, bool, error) {
	release, err := s.lockStoreContext(ctx)
	if err != nil {
		return runClaim{}, false, err
	}
	defer release()
	tasks, err := s.loadUnlocked()
	if err != nil {
		return runClaim{}, false, err
	}
	// A stop can arrive while waiting for the store lock. Don't consume an
	// untouched one-shot if no attempt has begun.
	if err := ctx.Err(); err != nil {
		return runClaim{}, false, err
	}
	for i := range tasks {
		if tasks[i].ID == id {
			task := runClaim{Task: tasks[i], wasPaused: tasks[i].Status == StatusDisabled}
			if task.Status == StatusRunning {
				return task, false, fmt.Errorf("上次运行尚未记录完成；核验副作用后 pause/resume，不盲目重放")
			}
			if !manual && (task.Status != StatusEnabled || task.RunAt.After(now)) {
				return task, false, nil
			}
			if err := checkOneShotReplay(task.Task); err != nil {
				return task, false, err
			}
			task.Status = StatusRunning
			task.UpdatedAt = now
			// Persist the attempt before executing any side effects. A crash must
			// not make an interrupted one-shot look like it has never started.
			task.LastRunAt = &now
			task.RunCount++
			tasks[i] = task.Task
			if err = s.saveUnlocked(tasks); err != nil {
				return runClaim{}, false, err
			}
			return task, true, nil
		}
	}
	return runClaim{}, false, fmt.Errorf("未找到任务: %s", id)
}
