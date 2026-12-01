package operatorcli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ai-edr/internal/config"
	"ai-edr/internal/executor"
	"golang.org/x/crypto/ssh"
)

func TestLiveLocalPrivacySSHSettingsAndAuthentication(t *testing.T) {
	model := os.Getenv("DEEPSENTRY_LIVE_PRIVACY_MODEL")
	if model == "" {
		t.Skip("local model opt-in required")
	}
	cfg := liveSettingsProfile(t)
	detectorURL := os.Getenv("DEEPSENTRY_LIVE_PRIVACY_URL")
	if detectorURL == "" {
		detectorURL = "http://127.0.0.1:1234/v1"
	}
	// Inspect the real cloud-bound request in memory, then forward it unchanged.
	// The test hostname is dialled only to this local gate; no DNS/hosts changes.
	originalTransport := http.DefaultTransport.(*http.Transport)
	cloudClient := &http.Client{Transport: originalTransport.Clone(), Timeout: 90 * time.Second}
	var cloudCalls atomic.Int32
	gate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		// Credential values are opaque; public field names such as media_root
		// are valid and must not be mistaken for the test username.
		for _, secret := range []string{"123.123.123.123", "123123"} {
			if bytes.Contains(body, []byte(secret)) {
				t.Error("unmasked synthetic value in cloud request")
				w.WriteHeader(400)
				return
			}
		}
		if bytes.Contains(body, []byte("root /")) || bytes.Contains(body, []byte("root/")) || bytes.Contains(body, []byte(`\\\"root\\\"`)) {
			t.Error("unmasked SSH username in cloud request")
			w.WriteHeader(400)
			return
		}

		cloudCalls.Add(1)
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "https://api.deepseek.com/chat/completions", bytes.NewReader(body))
		if err != nil {
			t.Error(err)
			return
		}
		req.Header = r.Header.Clone()
		req.Header.Del("Accept-Encoding")
		resp, err := cloudClient.Do(req)
		if err != nil {
			t.Error("cloud transport failed")
			w.WriteHeader(502)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("real cloud returned HTTP %d", resp.StatusCode)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	defer gate.Close()
	gateAddress := strings.TrimPrefix(gate.URL, "http://")
	transport := originalTransport.Clone()
	transport.Proxy = func(r *http.Request) (*url.URL, error) {
		if r.URL.Hostname() == "deepsentry-model.test" {
			return nil, nil
		}
		if originalTransport.Proxy != nil {
			return originalTransport.Proxy(r)
		}
		return nil, nil
	}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if strings.HasPrefix(address, "deepsentry-model.test:") {
			address = gateAddress
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	http.DefaultTransport = transport
	t.Cleanup(func() {
		http.DefaultTransport = originalTransport
		transport.CloseIdleConnections()
		cloudClient.CloseIdleConnections()
	})
	cfg.ApiURL = "http://deepsentry-model.test"
	config.GlobalConfig = cfg
	if _, err := config.ApplyOperatorConfigPatch(map[string]any{"api_url": cfg.ApiURL, "privacy.enabled": true, "privacy.engine": "local_ai", "privacy.local_ai.provider": "lmstudio", "privacy.local_ai.api_url": detectorURL, "privacy.local_ai.model_name": model, "privacy.local_ai.on_failure": "pause", "privacy.local_ai.timeout_sec": 30}); err != nil {
		t.Fatal(err)
	}
	requests := []string{
		"帮我配置单设备 SSH 服务器（123.123.123.123:22），账号密码（root/123123）。只保存这组配置，不要连接，不新增 targets。",
		"把单设备 SSH 改成 123.123.123.123:22，登录用 root / 123123（前者账号，后者密码）。只保存这组配置，不要连接，不新增 targets。",
	}
	for i, request := range requests {
		started := time.Now()
		out, err := ExecuteSettings(t.Context(), cfg, request, "")
		if err != nil {
			t.Fatal("real model settings execution failed", err)
		}
		saved, err := config.SavedConnectionConfig()
		if err != nil {
			t.Fatal(err)
		}
		if saved.SSHHost != "123.123.123.123:22" || saved.SSHUser != "root" || saved.SSHPassword != "123123" || saved.TargetProtocol != "ssh" {
			t.Fatal("original SSH parameters were not persisted exactly")
		}
		if strings.Contains(out, "123123") || strings.Contains(out, "[[DS_") {
			t.Fatal("result exposed password or unresolved alias")
		}
		if config.CurrentConfig().TargetProtocol == "ssh" {
			t.Fatal("save-only request changed active connection")
		}
		t.Logf("real local+cloud settings variant=%d elapsed=%s exact_original_config=true", i+1, time.Since(started))
	}
	if cloudCalls.Load() < 2 {
		t.Fatal("settings bypassed real cloud model")
	}
	// Authenticate and run a harmless command against an ephemeral local SSH
	// server using precisely the restored username/password from the saved file.
	address, stop, authenticated := privacySSHServer(t)
	defer stop()
	saved, err := config.SavedConnectionConfig()
	if err != nil {
		t.Fatal(err)
	}
	saved.SSHHost = address // Only redirect the test connection; original address stays saved.
	saved.SSHHostKeyPolicy = "insecure"
	saved.SSHDeviceType = "huawei"
	saved.SSHPrompt = "<PrivacyLab>"
	saved.SSHConnectTimeoutSec = 3
	saved.SSHCommandTimeoutSec = 3
	ex, err := executor.NewConfigured(saved, nil)
	if err != nil {
		t.Fatal("restored credential SSH login failed", err)
	}
	defer ex.Close()
	out, err := ex.Run("display version")
	if err != nil || !strings.Contains(out, "Huawei privacy fixture") {
		t.Fatal("authenticated SSH command failed", err)
	}
	if !authenticated.Load() {
		t.Fatal("original username/password did not authenticate")
	}
	t.Log("PASS real local detector -> masked real DeepSeek planning -> exact local config -> SSH password authentication and command")
}

func privacySSHServer(t *testing.T) (string, func(), *atomic.Bool) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	authenticated := new(atomic.Bool)
	cfg := &ssh.ServerConfig{PasswordCallback: func(meta ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if meta.User() == "root" && string(p) == "123123" {
			authenticated.Store(true)
			return nil, nil
		}
		return nil, fmt.Errorf("fixture authentication rejected")
	}}
	cfg.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		raw, err := listener.Accept()
		if err != nil {
			return
		}
		defer raw.Close()
		conn, channels, reqs, err := ssh.NewServerConn(raw, cfg)
		if err != nil {
			return
		}
		defer conn.Close()
		go ssh.DiscardRequests(reqs)
		go func() { <-ctx.Done(); _ = conn.Close() }()
		for ch := range channels {
			if ch.ChannelType() != "session" {
				_ = ch.Reject(ssh.UnknownChannelType, "unsupported")
				continue
			}
			channel, requests, err := ch.Accept()
			if err != nil {
				continue
			}
			go func() {
				defer channel.Close()
				for req := range requests {
					switch req.Type {
					case "pty-req":
						_ = req.Reply(true, nil)
					case "shell":
						_ = req.Reply(true, nil)
						_, _ = io.WriteString(channel, "Huawei privacy fixture\r\n<PrivacyLab>")
						reader := bufio.NewReader(channel)
						for {
							line, err := reader.ReadString('\n')
							if err != nil {
								return
							}
							_, _ = io.WriteString(channel, strings.TrimSpace(line)+"\r\nHuawei privacy fixture\r\n<PrivacyLab>")
						}
					default:
						_ = req.Reply(false, nil)
					}
				}
			}()
		}
	}()
	return listener.Addr().String(), func() { cancel(); _ = listener.Close() }, authenticated
}
