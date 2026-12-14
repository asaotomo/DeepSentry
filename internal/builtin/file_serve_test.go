package builtin

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFileServeRejectsSystemRootsAndLAN(t *testing.T) {
	if err := validateServeRootText("/"); err == nil {
		t.Fatal("root must be rejected")
	}
	if err := validateServeRootText("/etc/ssh"); err == nil {
		t.Fatal("/etc must be rejected")
	}
	if err := validateServeListenHost("10.0.0.8", false); err == nil {
		t.Fatal("LAN listen requires allow_lan")
	}
	if err := validateServeListenHost("0.0.0.0", true); err == nil {
		t.Fatal("unspecified address must be rejected")
	}
}

func TestFileServeRangeResumeAndFTP(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	fs, root, err := openServeFS(Runtime{}, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fs.Close() })
	sess := &fileServeSession{
		id: "test", root: root, user: "ops",
		passSum: sha256.Sum256([]byte("password1")), userSum: sha256.Sum256([]byte("ops")),
		token: "tok", ttl: time.Hour, started: time.Now(), fs: fs, done: make(chan struct{}),
	}
	ts := httptest.NewServer(sess.handler())
	t.Cleanup(ts.Close)

	page, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if !strings.Contains(string(body), "文件台") || !strings.Contains(string(body), "分片下载") || strings.Contains(string(body), "下载这个目录，或把文件传进来") {
		t.Fatal("page missing file desk")
	}
	open, err := http.Get(ts.URL + "/api/session")
	if err != nil {
		t.Fatal(err)
	}
	open.Body.Close()
	if open.StatusCode != http.StatusUnauthorized || open.Header.Get("WWW-Authenticate") != "" {
		t.Fatalf("session challenge = %d %q", open.StatusCode, open.Header.Get("WWW-Authenticate"))
	}

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/download?path="+urlQuery("note.txt"), nil)
	req.SetBasicAuth("ops", "password1")
	req.Header.Set("Range", "bytes=2-5")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusPartialContent || string(got) != "2345" || res.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("range download = %d %q", res.StatusCode, got)
	}

	put := func(start, end int, payload string) *http.Response {
		t.Helper()
		r, err := http.NewRequest(http.MethodPut, ts.URL+"/api/upload?path="+urlQuery("resume.bin"), strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		r.SetBasicAuth("ops", "password1")
		r.Header.Set("Content-Range", "bytes "+itoa(start)+"-"+itoa(end)+"/10")
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	early := put(5, 9, "world")
	early.Body.Close()
	if early.StatusCode != http.StatusConflict {
		t.Fatalf("out-of-order chunk = %d", early.StatusCode)
	}
	first := put(0, 4, "hello")
	first.Body.Close()
	if first.StatusCode != http.StatusOK {
		t.Fatalf("first chunk = %d", first.StatusCode)
	}
	second := put(5, 9, "world")
	second.Body.Close()
	if second.StatusCode != http.StatusOK {
		t.Fatalf("second chunk = %d", second.StatusCode)
	}
	data, err := os.ReadFile(filepath.Join(dir, "resume.bin"))
	if err != nil || string(data) != "helloworld" {
		t.Fatalf("resumed file = %q %v", data, err)
	}

	sess.readOnly = true
	denied := put(0, 4, "hello")
	denied.Body.Close()
	if denied.StatusCode != http.StatusForbidden {
		t.Fatalf("read-only upload = %d", denied.StatusCode)
	}
	sess.readOnly = false

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sess.ftpLn = ln
	go sess.serveFTP(ln)
	t.Cleanup(func() { _ = ln.Close() })
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	br := newFTPReader(conn)
	if !strings.HasPrefix(br.readLine(t), "220") {
		t.Fatal("missing greeting")
	}
	br.cmd(t, "USER ops")
	br.cmd(t, "PASS password1")
	if !strings.HasPrefix(br.last, "230") {
		t.Fatal(br.last)
	}
	br.cmd(t, "SIZE note.txt")
	if !strings.Contains(br.last, "213 10") {
		t.Fatal(br.last)
	}
	br.cmd(t, "REST 4")
	pasv := br.pasv(t)
	br.cmd(t, "RETR note.txt")
	dataConn, err := net.Dial("tcp", pasv)
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := io.ReadAll(dataConn)
	dataConn.Close()
	if string(payload) != "456789" {
		t.Fatalf("ftp resume = %q", payload)
	}
	if !strings.HasPrefix(br.readLine(t), "226") {
		t.Fatal(br.last)
	}
	br.cmd(t, "DELE note.txt")
	if !strings.HasPrefix(br.last, "502") {
		t.Fatal("delete should be refused")
	}
}

func TestFileServeRandomPasswordChangeAndUploadCopy(t *testing.T) {
	dir := t.TempDir()
	out, err := startFileServe(Runtime{}, map[string]string{
		"path": dir, "username": "demo-user", "password": "ignore-me-please",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = stopFileServe(Runtime{}, serveField(out, "id: ")) })
	page, _ := http.Get(serveField(out, "网页: "))
	pageBody, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if !strings.Contains(string(pageBody), "上传到当前目录") || !strings.Contains(string(pageBody), "修改口令") {
		t.Fatal("page does not offer upload and password change")
	}
	if !strings.Contains(out, "方向: 双向") || strings.Contains(out, "ignore-me-please") || strings.Contains(out, "不回显") {
		t.Fatal(out)
	}
	pass := serveField(out, "本次口令: ")
	if serveField(out, "登录账号: ") != "demo-user" || len(pass) != 12 {
		t.Fatalf("missing issued credential: %s", out)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	base := serveField(out, "网页: ")
	login, _ := json.Marshal(map[string]string{"username": "demo-user", "password": pass})
	res, err := client.Post(base+"api/login", "application/json", strings.NewReader(string(login)))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", res.StatusCode)
	}
	bad, _ := json.Marshal(map[string]string{"current": "wrong-pass", "next": "new-secret-1"})
	res, err = client.Post(base+"api/password", "application/json", strings.NewReader(string(bad)))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong current password = %d", res.StatusCode)
	}
	next := "new-secret-1"
	okBody, _ := json.Marshal(map[string]string{"current": pass, "next": next})
	res, err = client.Post(base+"api/password", "application/json", strings.NewReader(string(okBody)))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("change password = %d", res.StatusCode)
	}
	oldReq, _ := http.NewRequest(http.MethodGet, base+"api/session", nil)
	oldReq.SetBasicAuth("demo-user", pass)
	oldRes, err := http.DefaultClient.Do(oldReq)
	if err != nil {
		t.Fatal(err)
	}
	oldRes.Body.Close()
	if oldRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old password still works: %d", oldRes.StatusCode)
	}
	newReq, _ := http.NewRequest(http.MethodPut, base+"api/upload?path=from-laptop.txt", strings.NewReader("uploaded"))
	newReq.SetBasicAuth("demo-user", next)
	newReq.Header.Set("Content-Range", "bytes 0-7/8")
	newRes, err := http.DefaultClient.Do(newReq)
	if err != nil {
		t.Fatal(err)
	}
	newRes.Body.Close()
	if newRes.StatusCode != http.StatusOK {
		t.Fatalf("upload after password change = %d", newRes.StatusCode)
	}
	got, err := os.ReadFile(filepath.Join(dir, "from-laptop.txt"))
	if err != nil || string(got) != "uploaded" {
		t.Fatalf("uploaded file = %q %v", got, err)
	}
}

func TestFileServeRenameMoveDelete(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "box"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("alpha"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "box", "inner.txt"), []byte("in"), 0o600); err != nil {
		t.Fatal(err)
	}
	fs, root, err := openServeFS(Runtime{}, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fs.Close() })
	sess := &fileServeSession{
		id: "edit", root: root, user: "ops",
		passSum: sha256.Sum256([]byte("password1")), userSum: sha256.Sum256([]byte("ops")),
		token: "tok", ttl: time.Hour, started: time.Now(), fs: fs, done: make(chan struct{}),
	}
	ts := httptest.NewServer(sess.handler())
	t.Cleanup(ts.Close)
	page, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if !strings.Contains(string(body), "双击进入") || !strings.Contains(string(body), "重命名") {
		t.Fatal("page missing folder and rename actions")
	}
	post := func(api string, payload map[string]string) *http.Response {
		t.Helper()
		raw, _ := json.Marshal(payload)
		req, err := http.NewRequest(http.MethodPost, ts.URL+api, strings.NewReader(string(raw)))
		if err != nil {
			t.Fatal(err)
		}
		req.SetBasicAuth("ops", "password1")
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := post("/api/rename", map[string]string{"path": "box", "name": "notes"})
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("rename folder = %d", res.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dir, "notes", "inner.txt")); err != nil {
		t.Fatal(err)
	}
	res = post("/api/move", map[string]string{"path": "a.txt", "dest": "notes"})
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("move file = %d", res.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dir, "notes", "a.txt")); err != nil {
		t.Fatal(err)
	}
	res = post("/api/move", map[string]string{"path": "notes", "dest": "notes"})
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("move into self = %d", res.StatusCode)
	}
	res = post("/api/delete", map[string]string{"path": ""})
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("delete root = %d", res.StatusCode)
	}
	res = post("/api/delete", map[string]string{"path": "notes"})
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("delete folder = %d", res.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dir, "notes")); !os.IsNotExist(err) {
		t.Fatalf("folder still present: %v", err)
	}
	sess.readOnly = true
	res = post("/api/rename", map[string]string{"path": "a.txt", "name": "b.txt"})
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("read-only rename = %d", res.StatusCode)
	}
}

func serveField(out, label string) string {
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, label) {
			return strings.TrimSpace(line[len(label):])
		}
	}
	return ""
}

type ftpReader struct {
	c    net.Conn
	buf  []byte
	last string
}

func newFTPReader(c net.Conn) *ftpReader { return &ftpReader{c: c} }

func (f *ftpReader) readLine(t *testing.T) string {
	t.Helper()
	_ = f.c.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		if i := strings.Index(string(f.buf), "\n"); i >= 0 {
			line := strings.TrimRight(string(f.buf[:i]), "\r")
			f.buf = f.buf[i+1:]
			f.last = line
			return line
		}
		tmp := make([]byte, 512)
		n, err := f.c.Read(tmp)
		if n > 0 {
			f.buf = append(f.buf, tmp[:n]...)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func (f *ftpReader) cmd(t *testing.T, line string) {
	t.Helper()
	if _, err := io.WriteString(f.c, line+"\r\n"); err != nil {
		t.Fatal(err)
	}
	f.readLine(t)
}

func (f *ftpReader) pasv(t *testing.T) string {
	t.Helper()
	f.cmd(t, "PASV")
	if !strings.HasPrefix(f.last, "227") {
		t.Fatal(f.last)
	}
	start := strings.LastIndex(f.last, "(")
	end := strings.LastIndex(f.last, ")")
	nums := strings.Split(f.last[start+1:end], ",")
	if len(nums) != 6 {
		t.Fatal(f.last)
	}
	p1 := atoi(t, nums[4])
	p2 := atoi(t, nums[5])
	return nums[0] + "." + nums[1] + "." + nums[2] + "." + nums[3] + ":" + itoa(p1<<8|p2)
}

func urlQuery(s string) string { return s }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [16]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func atoi(t *testing.T, s string) int {
	t.Helper()
	n := 0
	for _, c := range strings.TrimSpace(s) {
		if c < '0' || c > '9' {
			t.Fatal(s)
		}
		n = n*10 + int(c-'0')
	}
	return n
}
