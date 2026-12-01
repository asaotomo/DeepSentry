package builtin

import (
	"ai-edr/internal/config"
	"ai-edr/internal/executor"
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func testRemoteFileServeRuntime(t *testing.T) Runtime {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	sc := &ssh.ServerConfig{NoClientAuth: true}
	sc.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var connections sync.Map
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			connections.Store(raw, true)
			wg.Add(1)
			go func(raw net.Conn) {
				defer wg.Done()
				defer raw.Close()
				defer connections.Delete(raw)
				conn, channels, requests, err := ssh.NewServerConn(raw, sc)
				if err != nil {
					return
				}
				defer conn.Close()
				go ssh.DiscardRequests(requests)
				for ch := range channels {
					channel, requests, err := ch.Accept()
					if err != nil {
						return
					}
					wg.Add(1)
					go func() {
						defer wg.Done()
						defer channel.Close()
						for r := range requests {
							if r.Type == "subsystem" {
								_ = r.Reply(true, nil)
								server, err := sftp.NewServer(channel)
								if err == nil {
									_ = server.Serve()
									_ = server.Close()
								}
								return
							}
							_ = r.Reply(false, nil)
						}
					}()
				}
			}(raw)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		connections.Range(func(k, v any) bool { _ = k.(net.Conn).Close(); return true })
		wg.Wait()
	})
	ex, err := executor.NewConfigured(config.Config{TargetProtocol: "sftp", SSHHost: ln.Addr().String(), SSHUser: "audit", SSHPassword: "fixture-password", SSHHostKeyPolicy: "insecure", SSHConnectTimeoutSec: 2, SSHCommandTimeoutSec: 2}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ex.Close)
	return Runtime{Exec: ex, IsRemote: true}
}

func TestRemoteFileServeRejectsSymlinkEscape(t *testing.T) {
	rt := testRemoteFileServeRuntime(t)
	parent := t.TempDir()
	root, outside := filepath.Join(parent, "shared"), filepath.Join(parent, "outside")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(outside, "sensitive.txt")
	if err := os.WriteFile(secret, []byte("OUTSIDE_FIXTURE_CONTENT"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	fs, _, err := openServeFS(rt, root)
	if err != nil {
		t.Fatal(err)
	}
	sess := &fileServeSession{fs: fs, token: "fixture-cookie", done: make(chan struct{})}
	request := func(method, url, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "ds_file", Value: "fixture-cookie"})
		rec := httptest.NewRecorder()
		sess.handler().ServeHTTP(rec, req)
		return rec
	}
	get := request("GET", "/api/download?path=escape/sensitive.txt", "")
	t.Logf("outside read: status=%d body=%q", get.Code, get.Body.String())
	putReq := httptest.NewRequest("PUT", "/api/upload?path=escape/sensitive.txt", strings.NewReader("OVERWRITTEN"))
	putReq.AddCookie(&http.Cookie{Name: "ds_file", Value: "fixture-cookie"})
	putReq.Header.Set("Content-Range", "bytes 0-10/11")
	put := httptest.NewRecorder()
	sess.handler().ServeHTTP(put, putReq)
	content, err := os.ReadFile(secret)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("outside overwrite: status=%d actual=%q", put.Code, content)
	del := request("POST", "/api/delete", `{"path":"escape"}`)
	_, statErr := os.Stat(secret)
	t.Logf("symlink directory delete: status=%d outside_file_exists=%t response=%s", del.Code, statErr == nil, strings.TrimSpace(del.Body.String()))
	if get.Code < 400 || strings.Contains(get.Body.String(), "OUTSIDE_FIXTURE_CONTENT") {
		t.Error("remote file desk read outside shared directory through symlink")
	}
	if put.Code < 400 || string(content) != "OUTSIDE_FIXTURE_CONTENT" {
		t.Error("remote file desk overwrote outside shared directory through symlink")
	}
	if del.Code < 400 || statErr != nil {
		t.Error("deleting symlink deleted outside directory contents")
	}
}

func TestRemoteFileServeNormalOperationsAndClose(t *testing.T) {
	rt := testRemoteFileServeRuntime(t)
	fs, _, err := openServeFS(rt, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	if err := fs.Mkdir("nested"); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.WriteAt("nested/a.txt", []byte("sample"), 0, true); err != nil {
		t.Fatal(err)
	}
	if err := fs.Rename("nested/a.txt", "nested/b.txt"); err != nil {
		t.Fatal(err)
	}
	content := make([]byte, 6)
	if n, err := fs.ReadAt("nested/b.txt", content, 0); err != nil || n != 6 || string(content) != "sample" {
		t.Fatalf("round trip: %q %v", content, err)
	}
	entries, err := fs.List("nested")
	if err != nil || len(entries) != 1 || entries[0].Name != "b.txt" {
		t.Fatalf("list: %v %v", entries, err)
	}
	if err := fs.Remove("nested"); err != nil {
		t.Fatal(err)
	}
	if err := fs.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.WriteAt("after-close", []byte("deny"), 0, true); err == nil {
		t.Fatal("closed remote desk accepted write")
	}
}

func TestRemoteFileServeStopRevokesFTPClient(t *testing.T) {
	rt := testRemoteFileServeRuntime(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("TEST"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := startFileServe(rt, map[string]string{"path": root, "protocol": "ftp"})
	if err != nil {
		t.Fatal(err)
	}
	address, password, id := serveField(out, "FTP: "), serveField(out, "本次口令: "), serveField(out, "id: ")
	t.Cleanup(func() { _, _ = stopFileServe(rt, id) })
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	reader := bufio.NewReader(conn)
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	_, _ = reader.ReadString('\n')
	command := func(text string) string {
		_, _ = fmt.Fprint(conn, text+"\r\n")
		line, _ := reader.ReadString('\n')
		return strings.TrimSpace(line)
	}
	command("USER ops")
	if login := command("PASS " + password); !strings.HasPrefix(login, "230") {
		t.Fatal(login)
	}
	result, err := stopFileServe(rt, id)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("stop result: %s", result)
	size := command("SIZE note.txt")
	mkdir := command("MKD created-after-stop")
	t.Logf("existing client after stop: SIZE=%q MKD=%q", size, mkdir)
	if strings.HasPrefix(size, "213") || strings.HasPrefix(mkdir, "257") {
		t.Error("stopped remote FTP session permitted reads or writes")
	}
}
