// Package taskwait waits without consuming model turns. File completion needs
// an expected size or checksum, not merely a file that stopped growing.
package taskwait

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

type Options struct {
	Mode, Path, SHA256        string
	ExpectedSize              int64
	Timeout, Interval, Stable time.Duration
}
type Result struct {
	Ready          bool    `json:"ready"`
	Reason         string  `json:"reason"`
	ElapsedSeconds float64 `json:"elapsed_seconds"`
	Checks         int     `json:"checks"`
	Size           int64   `json:"size,omitempty"`
	WaitingFor     string  `json:"waiting_for,omitempty"`
	StableSeconds  float64 `json:"stable_seconds,omitempty"`
	HashedBytes    int64   `json:"hashed_bytes,omitempty"`
}

func Validate(o Options) error {
	if o.Timeout <= 0 || o.Timeout > 24*time.Hour {
		return fmt.Errorf("timeout must be 1 second..24 hours")
	}
	if o.Mode == "delay" {
		return nil
	}
	if o.Mode != "file_exists" && o.Mode != "file_ready" {
		return fmt.Errorf("mode must be delay/file_exists/file_ready")
	}
	if strings.TrimSpace(o.Path) == "" {
		return fmt.Errorf("path required")
	}
	if o.ExpectedSize < 0 {
		return fmt.Errorf("expected_size cannot be negative")
	}
	if o.Mode == "file_ready" && o.ExpectedSize == 0 && o.SHA256 == "" {
		return fmt.Errorf("file_ready requires expected_size or sha256; size stability alone cannot prove download completion")
	}
	if o.SHA256 != "" {
		b, e := hex.DecodeString(o.SHA256)
		if e != nil || len(b) != 32 {
			return fmt.Errorf("invalid sha256")
		}
	}
	if o.Interval < 100*time.Millisecond || o.Interval > time.Minute || o.Stable < 0 || o.Stable > time.Hour {
		return fmt.Errorf("invalid polling/stability interval")
	}
	return nil
}
func Wait(ctx context.Context, o Options, progress func(Result)) Result {
	start := time.Now()
	r := Result{}
	done := func(reason string, ready bool) Result {
		// The timer, last stat or EOF may coincide with cancellation.
		if err := ctx.Err(); err != nil {
			reason, ready = waitStopReason(err), false
		} else if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
			reason, ready = "timeout", false
		}
		if ready {
			r.WaitingFor = ""
		}
		r.Reason = reason
		r.Ready = ready
		r.ElapsedSeconds = time.Since(start).Seconds()
		return r
	}
	if e := Validate(o); e != nil {
		return done(e.Error(), false)
	}
	if ctx.Err() != nil {
		return done(waitStopReason(ctx.Err()), false)
	}
	if o.Mode == "delay" {
		t := time.NewTimer(o.Timeout)
		defer t.Stop()
		if progress != nil {
			progress(Result{Reason: "waiting", WaitingFor: "delay"})
		}
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return done("cancelled", false)
			case <-t.C:
				return done("delay_elapsed", true)
			case <-ticker.C:
				if progress != nil {
					progress(Result{Reason: "waiting", WaitingFor: "delay", ElapsedSeconds: time.Since(start).Seconds()})
				}
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	var previous os.FileInfo
	var stableSince time.Time
	emit := func() {
		if progress != nil {
			r.ElapsedSeconds = time.Since(start).Seconds()
			r.Reason = "waiting"
			progress(r)
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return done(waitStopReason(err), false)
		}
		r.Checks++
		r.Size, r.StableSeconds, r.HashedBytes = 0, 0, 0
		r.WaitingFor = "file"
		next := o.Interval
		info, err := os.Stat(o.Path)
		if err != nil && !os.IsNotExist(err) {
			return done(err.Error(), false)
		}
		if err == nil && info.Mode().IsRegular() {
			r.Size = info.Size()
			if o.Mode == "file_exists" {
				return done("file_exists_only", true)
			}
			blocked, err := downloadBlocked(o.Path)
			if err != nil {
				return done(err.Error(), false)
			}
			switch {
			case blocked:
				// Time spent with a temporary marker is never stable time.
				r.WaitingFor, previous = "download_marker", nil
			case o.ExpectedSize > 0 && info.Size() != o.ExpectedSize:
				r.WaitingFor, previous = "size", nil
			default:
				if !sameSnapshot(previous, info) {
					stableSince = time.Now()
				}
				previous = info
				stable := time.Since(stableSince)
				r.StableSeconds = stable.Seconds()
				if stable < o.Stable {
					r.WaitingFor = "stability"
					next = min(next, o.Stable-stable)
				} else if o.SHA256 == "" {
					return done("expected_size_and_stability_verified", true)
				} else {
					r.WaitingFor = "checksum"
					emit()
					hash, err := fileHash(ctx, o.Path, info, func(n int64) {
						r.HashedBytes = n
						emit()
					})
					if err != nil && !os.IsNotExist(err) {
						return done(err.Error(), false)
					}
					// Recheck both the name and download markers after hashing.
					// A replacement or ongoing write must restart stability.
					after, statErr := os.Stat(o.Path)
					if statErr != nil && !os.IsNotExist(statErr) {
						return done(statErr.Error(), false)
					}
					blocked, err = downloadBlocked(o.Path)
					if err != nil {
						return done(err.Error(), false)
					}
					if !blocked && hash != "" && sameSnapshot(info, after) {
						r.HashedBytes = info.Size()
						if strings.EqualFold(hash, o.SHA256) {
							return done("sha256_verified", true)
						}
						return done("checksum_mismatch", false)
					}
					r.WaitingFor, previous = "file_changed", nil
					r.StableSeconds, r.HashedBytes = 0, 0
				}
			}
		} else {
			previous = nil
		}
		emit()
		select {
		case <-ctx.Done():
			return done(waitStopReason(ctx.Err()), false)
		case <-time.After(next):
		}
	}
}

func sameSnapshot(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func downloadBlocked(path string) (bool, error) {
	lower := strings.ToLower(path)
	for _, suffix := range []string{".crdownload", ".part", ".partial", ".download", ".tmp", ".aria2"} {
		if strings.HasSuffix(lower, suffix) {
			return true, nil
		}
		if _, err := os.Lstat(path + suffix); err == nil {
			return true, nil
		} else if !os.IsNotExist(err) {
			return false, err
		}
	}
	return false, nil
}

// An empty hash with no error means the file changed while opening or reading.
func fileHash(ctx context.Context, path string, expected os.FileInfo, progress func(int64)) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !sameSnapshot(expected, before) {
		return "", err
	}
	h := sha256.New()
	buf := make([]byte, 64*1024)
	last := time.Now()
	var read int64
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := f.Read(buf)
		if n > 0 {
			read += int64(n)
			if read > expected.Size() {
				return "", nil
			}
			h.Write(buf[:n])
			if time.Since(last) >= 30*time.Second {
				progress(read)
				last = time.Now()
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	after, err := f.Stat()
	if err != nil || !sameSnapshot(expected, after) || read != expected.Size() {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func waitStopReason(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	return "cancelled"
}
