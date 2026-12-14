package scheduler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNotificationCancelledInFlightStopsFurtherChannels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		cancel()
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	path := filepath.Join(t.TempDir(), "report.md")
	if err := os.WriteFile(path, []byte("report"), 0600); err != nil {
		t.Fatal(err)
	}
	r := &Runner{}
	r.Config.DingTalkWebhook = srv.URL + "?test=private"
	r.Config.FeishuWebhook = srv.URL
	out := make(chan string, 1)
	go func() {
		out <- r.notifyTask(ctx, Task{Notify: "dingtalk,feishu"}, path)
	}()
	select {
	case got := <-out:
		if calls.Load() != 1 || !strings.Contains(got, "中止") || strings.Contains(got, "private") {
			t.Fatalf("notification result %q, calls=%d", got, calls.Load())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("request did not stop on cancellation")
	}
}

func TestDingTalkRejectsServiceErrorWithoutPersistingResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"errcode":123,"errmsg":"private"}`))
	}))
	defer srv.Close()
	if err := SendDingTalkMarkdown(srv.URL, "", "", "test"); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("unexpected service error %v", err)
	}
}

func TestSendFeishuMarkdown(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method=%s", r.Method)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer srv.Close()

	if err := SendFeishuMarkdown(srv.URL, "secret", "标题", "正文"); err != nil {
		t.Fatal(err)
	}
	if got["msg_type"] != "text" || got["timestamp"] == "" || got["sign"] == "" {
		t.Fatalf("unexpected feishu body: %#v", got)
	}
	content := got["content"].(map[string]any)
	if !strings.Contains(content["text"].(string), "标题") || !strings.Contains(content["text"].(string), "正文") {
		t.Fatalf("unexpected text: %#v", content)
	}
}

func TestSendEmailGatewayMarkdown(t *testing.T) {
	var auth string
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("X-API-Key")
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	err := SendEmailGatewayMarkdown(srv.URL, "token123", "X-API-Key", "a@example.com,b@example.com", "robot@example.com", "主题", "# 正文")
	if err != nil {
		t.Fatal(err)
	}
	if auth != "token123" {
		t.Fatalf("auth=%q", auth)
	}
	recipients := got["to"].([]any)
	if len(recipients) != 2 || recipients[0] != "a@example.com" {
		t.Fatalf("to=%#v", recipients)
	}
	if got["subject"] != "主题" || !strings.Contains(got["markdown"].(string), "正文") {
		t.Fatalf("body=%#v", got)
	}
}
