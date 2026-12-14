package taskwait

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestStabilityWindowBeginsOnlyAfterMarkerIsGone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive")
	for _, name := range []string{path, path + ".aria2"} {
		if err := os.WriteFile(name, []byte("abc"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		o := Options{Mode: "file_ready", Path: path, ExpectedSize: 3, Timeout: time.Minute, Interval: 10 * time.Second, Stable: 2 * time.Second}
		r := Wait(context.Background(), o, func(msg Result) {
			if msg.WaitingFor == "download_marker" {
				if err := os.Remove(path + ".aria2"); err != nil {
					t.Fatal(err)
				}
			}
		})
		if !r.Ready || r.Checks != 3 || r.ElapsedSeconds != 12 || r.StableSeconds != 2 {
			t.Fatalf("wrong stability window: %+v", r)
		}
	})
}

func TestChangedFileOrMarkerDuringChecksumRestartsWait(t *testing.T) {
	for _, change := range []string{"marker", "replace", "cancel"} {
		t.Run(change, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "data")
			payload := []byte("abc")
			if err := os.WriteFile(path, payload, 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			o := Options{Mode: "file_ready", Path: path, SHA256: fmt.Sprintf("%x", sha256.Sum256(payload)), Timeout: time.Second, Interval: time.Second}
			changed := false
			r := Wait(ctx, o, func(msg Result) {
				switch msg.WaitingFor {
				case "checksum":
					switch change {
					case "marker":
						if err := os.WriteFile(path+".partial", nil, 0600); err != nil {
							t.Fatal(err)
						}
					case "replace":
						if err := os.Rename(path, path+".old"); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(path, payload, 0600); err != nil {
							t.Fatal(err)
						}
					case "cancel":
						cancel()
					}
				case "file_changed":
					changed = true
					cancel()
				}
			})
			if r.Ready || r.Reason != "cancelled" || changed != (change != "cancel") {
				t.Fatalf("stale checksum accepted: %+v changed=%v", r, changed)
			}
		})
	}
}

func TestDeadlineTakesPrecedenceOverDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
		defer cancel()
		if r := Wait(ctx, Options{Mode: "delay", Timeout: time.Hour}, nil); r.Ready || r.Reason != "timeout" {
			t.Fatalf("elapsed timer beat parent deadline: %+v", r)
		}
	})
}

func TestDownloadWaitsForVerifiedFinalFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "download.zip")
	os.WriteFile(path+".part", []byte("partial"), 0600)
	payload := []byte("download complete")
	hash := fmt.Sprintf("%x", sha256.Sum256(payload))
	go func() {
		time.Sleep(120 * time.Millisecond)
		os.WriteFile(path+".part", payload, 0600)
		os.Rename(path+".part", path)
	}()
	r := Wait(context.Background(), Options{Mode: "file_ready", Path: path, SHA256: hash, Timeout: time.Second, Interval: 100 * time.Millisecond, Stable: 100 * time.Millisecond}, nil)
	if !r.Ready || r.Reason != "sha256_verified" || r.Checks < 2 {
		t.Fatalf("%+v", r)
	}
}
func TestTimeoutCancellationAndPartialFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data")
	os.WriteFile(path, []byte("abc"), 0600)
	os.WriteFile(path+".crdownload", nil, 0600)
	o := Options{Mode: "file_ready", Path: path, ExpectedSize: 3, Timeout: 220 * time.Millisecond, Interval: 100 * time.Millisecond}
	if r := Wait(context.Background(), o, nil); r.Ready || r.Reason != "timeout" {
		t.Fatalf("partial download accepted or mislabeled: %+v", r)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r := Wait(ctx, Options{Mode: "delay", Timeout: time.Hour}, nil); r.Ready || r.Reason != "cancelled" {
		t.Fatalf("cancel failed: %+v", r)
	}
	o.ExpectedSize = 0
	if Validate(o) == nil {
		t.Fatal("stable file treated as complete without evidence")
	}
}
