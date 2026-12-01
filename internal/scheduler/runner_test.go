package scheduler

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"ai-edr/internal/config"
)

func TestAcquireRunLockIsExclusiveAndRecoversStaleLock(t *testing.T) {
	store := t.TempDir() + "/tasks.json"
	now := time.Now()
	release, acquired, err := acquireRunLock(store, now)
	if err != nil || !acquired {
		t.Fatalf("first lock: acquired=%v err=%v", acquired, err)
	}
	defer release()

	_, acquired, err = acquireRunLock(store, now)
	if err != nil || acquired {
		t.Fatalf("second process must not acquire live lock: acquired=%v err=%v", acquired, err)
	}
	release()

	lockPath := store + ".run.lock"
	if err := os.WriteFile(lockPath, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-staleRunLockAfter - time.Minute)
	if err := os.Chtimes(lockPath, old, old); err != nil {
		t.Fatal(err)
	}
	releaseStale, acquired, err := acquireRunLock(store, now)
	if err != nil || !acquired {
		t.Fatalf("stale lock should be recovered: acquired=%v err=%v", acquired, err)
	}
	releaseStale()
}

func TestInspectionSkipsNetworkDeviceAndStillWritesReport(t *testing.T) {
	t.Chdir(t.TempDir())
	runner := NewRunner(config.Config{Targets: []config.TargetConfig{
		{Name: "core-sw", Protocol: "ssh", Host: "192.0.2.8", DeviceType: "huawei", Tags: []string{"net"}},
		{Name: "files", Protocol: "ftp", Host: "192.0.2.9", Tags: []string{"net"}},
	}})
	path, _, err := runner.executeInspection(context.Background(), Task{ID: "inspect-net", Name: "设备巡检", Kind: KindInspection, Selector: "net"}, time.Date(2026, 11, 28, 20, 0, 0, 0, time.Local))
	if err == nil || !strings.Contains(err.Error(), "没有可执行主机采集") {
		t.Fatalf("err=%v", err)
	}
	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	text := string(raw)
	for _, want := range []string{"## 未执行", "core-sw", "网络设备", "files", "fleet_file", "不表示主机健康"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q\n%s", want, text)
		}
	}
}
