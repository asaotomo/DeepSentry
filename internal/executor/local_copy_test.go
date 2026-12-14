package executor

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type stopOnRead struct {
	stop    chan struct{}
	lastErr error
}

func (r stopOnRead) Read(p []byte) (int, error) {
	select {
	case <-r.stop:
		return 0, io.EOF
	default:
		close(r.stop)
		return copy(p, "partial"), r.lastErr
	}
}

func TestLocalCopyInterruptedKeepsDestination(t *testing.T) {
	for _, lastErr := range []error{nil, io.EOF} {
		dir := t.TempDir()
		dst := filepath.Join(dir, "已有文件 & backup.txt")
		if err := os.WriteFile(dst, []byte("previous"), 0o600); err != nil {
			t.Fatal(err)
		}
		stop := make(chan struct{})
		n, err := stageLocalCopy(stopOnRead{stop: stop, lastErr: lastErr}, dst, stop)
		if n != 7 || !errors.Is(err, context.Canceled) {
			t.Fatalf("copied %d err=%v", n, err)
		}
		assertOnlyPriorFile(t, dir, dst)
	}
}

func TestLocalCopyRejectsSelfAndFailedRenameKeepsDestination(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "中文文件.txt")
	if err := os.WriteFile(dst, []byte("previous"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := copyLocalFile(dst, dst); err == nil {
		t.Fatal("self copy accepted")
	}
	assertOnlyPriorFile(t, dir, dst)
	if err := replaceDownloadedFile(filepath.Join(dir, "missing"), dst); err == nil {
		t.Fatal("missing source accepted")
	}
	assertOnlyPriorFile(t, dir, dst)
	if _, err := stageLocalCopy(strings.NewReader("updated"), dst, nil); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(dst); err != nil || string(data) != "updated" {
		t.Fatalf("data=%q err=%v", data, err)
	}
}

func TestLocalCopyPreservesDestinationSymlink(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source")
	dst := filepath.Join(dir, "link")
	if err := os.WriteFile(src, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(src, dst); err != nil {
		t.Skipf("cannot create a symlink on this platform: %v", err)
	}
	if _, err := copyLocalFile(src, dst); err == nil {
		t.Fatal("copy replaced a symlink")
	}
	if _, err := os.Readlink(dst); err != nil {
		t.Fatalf("symlink lost: %v", err)
	}
}

func assertOnlyPriorFile(t *testing.T, dir, dst string) {
	t.Helper()
	if data, err := os.ReadFile(dst); err != nil || string(data) != "previous" {
		t.Fatalf("lost destination: data=%q err=%v", data, err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatalf("staging files left: files=%v err=%v", files, err)
	}
}
