package builtin

import (
	"ai-edr/internal/executor"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	fileServeMaxChunk   = 8 << 20
	fileServeDefaultTTL = 3600
	fileServeMaxTTL     = 14400
	fileServeMinTTL     = 60
	fileServeMaxZip     = 1 << 30
	fileServeMaxZipN    = 2000
)

type serveEntry struct {
	Name  string
	Size  int64
	IsDir bool
	Mod   time.Time
}

type serveFS interface {
	List(rel string) ([]serveEntry, error)
	Stat(rel string) (serveEntry, error)
	ReadAt(rel string, p []byte, off int64) (int, error)
	WriteAt(rel string, p []byte, off int64, truncate bool) (int, error)
	Mkdir(rel string) error
	Remove(rel string) error
	Rename(oldRel, newRel string) error
	Close() error
}

type fileServeSession struct {
	id           string
	root         string
	user         string
	passSum      [32]byte
	userSum      [32]byte
	readOnly     bool
	authMu       sync.RWMutex
	token        string
	ttl          time.Duration
	started      time.Time
	httpLn       net.Listener
	ftpLn        net.Listener
	shutdown     func()
	fs           serveFS
	uploadMu     sync.Mutex
	stopOnce     sync.Once
	done         chan struct{}
	ftpResources sync.Map
}

var fileServeManager = struct {
	sync.Mutex
	items map[string]*fileServeSession
}{items: map[string]*fileServeSession{}}

// FileServe starts a short-lived HTTP file desk and/or FTP server for one directory.
func FileServe(rt Runtime, args map[string]string) (string, error) {
	action := strings.ToLower(arg(args, "action"))
	if action == "" {
		action = "list"
	}
	switch action {
	case "list":
		return listFileServes(rt), nil
	case "stop":
		return stopFileServe(rt, arg(args, "listen_port", "port", "ftp_port"))
	case "start":
		return startFileServe(rt, args)
	default:
		return "", fmt.Errorf("action 仅支持 start|list|stop")
	}
}

func startFileServe(rt Runtime, args map[string]string) (string, error) {
	protocol := strings.ToLower(arg(args, "protocol", "mode"))
	if protocol == "" {
		protocol = "http"
	}
	if protocol != "http" && protocol != "ftp" && protocol != "both" {
		return "", fmt.Errorf("protocol 仅支持 http|ftp|both")
	}
	root := arg(args, "path", "root", "dir")
	if err := validateServeRootText(root); err != nil {
		return "", err
	}
	user := arg(args, "username", "user")
	if strings.TrimSpace(user) == "" {
		user = "ops"
	}
	pass, err := randomServePassword()
	if err != nil {
		return "", err
	}
	if err := validateServeAuth(user, pass); err != nil {
		return "", err
	}
	host := arg(args, "listen_host", "host")
	if host == "" {
		host = "127.0.0.1"
	}
	if err := validateServeListenHost(host, argBool(args, "allow_lan")); err != nil {
		return "", err
	}
	ttl := argInt(args, "ttl_sec", fileServeDefaultTTL, fileServeMaxTTL)
	if ttl < fileServeMinTTL {
		ttl = fileServeMinTTL
	}
	readOnly := false
	if _, ok := args["read_only"]; ok {
		readOnly = argBool(args, "read_only")
	}
	fs, displayRoot, err := openServeFS(rt, root)
	if err != nil {
		return "", err
	}
	sess := &fileServeSession{
		id:       "fs-" + randomHex(6),
		root:     displayRoot,
		user:     user,
		passSum:  sha256.Sum256([]byte(pass)),
		userSum:  sha256.Sum256([]byte(user)),
		readOnly: readOnly,
		token:    randomHex(24),
		ttl:      time.Duration(ttl) * time.Second,
		started:  time.Now(),
		fs:       fs,
		done:     make(chan struct{}),
	}
	var httpPort, ftpPort int
	if protocol == "http" || protocol == "both" {
		httpPort, err = listenFileServe(sess, host, arg(args, "listen_port", "port"), true)
		if err != nil {
			_ = fs.Close()
			return "", err
		}
	}
	if protocol == "ftp" || protocol == "both" {
		ftpPort, err = listenFileServe(sess, host, arg(args, "ftp_port"), false)
		if err != nil {
			sess.stop()
			return "", err
		}
	}
	fileServeManager.Lock()
	if len(fileServeManager.items) >= 4 {
		fileServeManager.Unlock()
		sess.stop()
		return "", fmt.Errorf("同时最多 4 个文件服务，请先 stop")
	}
	fileServeManager.items[sess.id] = sess
	fileServeManager.Unlock()
	go func() {
		timer := time.NewTimer(sess.ttl)
		defer timer.Stop()
		select {
		case <-sess.done:
		case <-timer.C:
			sess.stop()
		}
	}()
	return formatFileServeStart(rt, sess, host, httpPort, ftpPort, pass), nil
}

func listenFileServe(sess *fileServeSession, host, portText string, http bool) (int, error) {
	if strings.TrimSpace(portText) == "" {
		portText = "0"
	}
	port, err := parseListenPort(portText)
	if err != nil {
		return 0, err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, fmt.Sprintf("%d", port)))
	if err != nil {
		return 0, err
	}
	tcp, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return 0, fmt.Errorf("无法确定监听端口")
	}
	if http {
		sess.httpLn = ln
		srv := newFileServeHTTP(sess, ln)
		go func() { _ = srv.Serve(ln) }()
		return tcp.Port, nil
	}
	sess.ftpLn = ln
	go sess.serveFTP(ln)
	return tcp.Port, nil
}

func formatFileServeStart(rt Runtime, sess *fileServeSession, host string, httpPort, ftpPort int, pass string) string {
	var b strings.Builder
	b.WriteString(rt.tag() + " 文件服务已启动\n")
	b.WriteString("id: " + sess.id + "\n")
	b.WriteString("目录: " + sess.root + "\n")
	b.WriteString("方向: 双向。可以把这个目录里的文件下载到自己的电脑，也可以把电脑上的文件上传进这个目录。\n")
	if httpPort > 0 {
		b.WriteString(fmt.Sprintf("网页: http://%s/\n", net.JoinHostPort(host, fmt.Sprintf("%d", httpPort))))
		b.WriteString("网页支持浏览、双击进入文件夹、下载、Range 断点续传、分片上传，以及重命名、移动和删除。不能删除共享根目录。\n")
	}
	if ftpPort > 0 {
		b.WriteString(fmt.Sprintf("FTP: %s\n", net.JoinHostPort(host, fmt.Sprintf("%d", ftpPort))))
		b.WriteString("FTP 支持 LIST/RETR 下载和 STOR/APPE/REST 上传，可断点续传。不提供删除和改名。\n")
	}
	b.WriteString("登录账号: " + sess.user + "\n")
	b.WriteString("本次口令: " + pass + "\n")
	b.WriteString("回复要求: 给用户的总结必须原样写出登录账号和本次口令。调用参数里的口令无效。不要把口令写入 remember 或长期记忆。登录网页后可以自己修改口令，修改后本次服务都用新口令。\n")
	b.WriteString(fmt.Sprintf("只读: %t\n", sess.readOnly))
	if sess.readOnly {
		b.WriteString("当前为只读，只能下载。需要上传时重新启动且不要设置 read_only。\n")
	}
	b.WriteString(fmt.Sprintf("到期: %d 秒后自动关闭，也可用 action=stop listen_port=端口\n", int(sess.ttl.Seconds())))
	b.WriteString("说明: 监听在 DeepSentry 本机。目录是当前目标的目录；SSH/SFTP 按区间读写，不把整个文件读进内存。服务只访问这个目录，不执行命令。\n")
	return b.String()
}

func listFileServes(rt Runtime) string {
	fileServeManager.Lock()
	defer fileServeManager.Unlock()
	var b strings.Builder
	b.WriteString(rt.tag() + " 文件服务\n")
	if len(fileServeManager.items) == 0 {
		b.WriteString("(没有运行中的文件服务)\n")
		return b.String()
	}
	ids := make([]string, 0, len(fileServeManager.items))
	for id := range fileServeManager.items {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		s := fileServeManager.items[id]
		b.WriteString(fmt.Sprintf("- %s 目录=%s 只读=%t 剩余=%s", id, s.root, s.readOnly, s.ttl-time.Since(s.started).Round(time.Second)))
		if s.httpLn != nil {
			b.WriteString(" 网页=" + s.httpLn.Addr().String())
		}
		if s.ftpLn != nil {
			b.WriteString(" FTP=" + s.ftpLn.Addr().String())
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func stopFileServe(rt Runtime, port string) (string, error) {
	port = strings.TrimSpace(port)
	if port == "" {
		return "", fmt.Errorf("stop 需要 listen_port 或 ftp_port")
	}
	fileServeManager.Lock()
	var found *fileServeSession
	for id, s := range fileServeManager.items {
		if fileServePortMatch(s, port) || id == port {
			found = s
			delete(fileServeManager.items, id)
			break
		}
	}
	fileServeManager.Unlock()
	if found == nil {
		return "", fmt.Errorf("未找到文件服务: %s", port)
	}
	found.stop()
	return fmt.Sprintf("%s 文件服务已停止\nid: %s\n目录: %s", rt.tag(), found.id, found.root), nil
}

func fileServePortMatch(s *fileServeSession, port string) bool {
	for _, ln := range []net.Listener{s.httpLn, s.ftpLn} {
		if ln == nil {
			continue
		}
		_, p, err := net.SplitHostPort(ln.Addr().String())
		if err == nil && p == port {
			return true
		}
	}
	return false
}

func (s *fileServeSession) stop() {
	s.stopOnce.Do(func() {
		close(s.done)
		if s.shutdown != nil {
			s.shutdown()
		}
		if s.httpLn != nil {
			_ = s.httpLn.Close()
		}
		if s.ftpLn != nil {
			_ = s.ftpLn.Close()
		}
		s.ftpResources.Range(func(key, _ any) bool {
			_ = key.(io.Closer).Close()
			return true
		})
		if s.fs != nil {
			_ = s.fs.Close()
		}
		fileServeManager.Lock()
		delete(fileServeManager.items, s.id)
		fileServeManager.Unlock()
	})
}

// Register before checking done so a resource accepted concurrently with stop
// is either closed by stop's sweep or immediately rejected here.
func (s *fileServeSession) trackFTPResource(resource io.Closer) bool {
	s.ftpResources.Store(resource, true)
	select {
	case <-s.done:
		s.ftpResources.Delete(resource)
		_ = resource.Close()
		return false
	default:
		return true
	}
}

func (s *fileServeSession) releaseFTPResource(resource io.Closer) {
	s.ftpResources.Delete(resource)
	_ = resource.Close()
}

func (s *fileServeSession) authOK(user, pass string) bool {
	us := sha256.Sum256([]byte(user))
	ps := sha256.Sum256([]byte(pass))
	s.authMu.RLock()
	defer s.authMu.RUnlock()
	return subtle.ConstantTimeCompare(us[:], s.userSum[:]) == 1 && subtle.ConstantTimeCompare(ps[:], s.passSum[:]) == 1
}

func (s *fileServeSession) setPassword(pass string) {
	sum := sha256.Sum256([]byte(pass))
	s.authMu.Lock()
	s.passSum = sum
	s.authMu.Unlock()
}

func randomServePassword() (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("生成口令失败: %w", err)
	}
	out := make([]byte, len(raw))
	for i, b := range raw {
		out[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(out), nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func validateServeAuth(user, pass string) error {
	if len(user) < 1 || len(user) > 32 {
		return fmt.Errorf("username 长度须为 1..32")
	}
	for _, r := range user {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			continue
		}
		return fmt.Errorf("username 只允许字母、数字、点、下划线和连字符")
	}
	if strings.ContainsAny(pass, "\r\n\x00") || len(pass) < 8 || len(pass) > 128 {
		return fmt.Errorf("password 长度须为 8..128，且不能含换行")
	}
	return nil
}

func validateServeListenHost(host string, allowLAN bool) error {
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	if host == "" {
		return fmt.Errorf("listen_host 为空")
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		return fmt.Errorf("请填写具体地址，不要使用 0.0.0.0 或 ::")
	}
	if !allowLAN && !isLoopbackListenHost(host) {
		return fmt.Errorf("文件服务默认只监听本机。局域网访问请显式设置 allow_lan=true")
	}
	return nil
}

func validateServeRootText(root string) error {
	root = strings.TrimSpace(root)
	if root == "" {
		return fmt.Errorf("path 必填，指向要共享的目录")
	}
	if strings.ContainsAny(root, "\r\n\x00") {
		return fmt.Errorf("path 含有非法字符")
	}
	if !filepath.IsAbs(root) && !strings.HasPrefix(root, "/") {
		return fmt.Errorf("path 必须是绝对路径")
	}
	clean := filepath.Clean(root)
	if strings.HasPrefix(root, "/") {
		clean = path.Clean(root)
	}
	if isBlockedServeRoot(clean) {
		return fmt.Errorf("拒绝共享系统目录或密钥目录: %s", clean)
	}
	if err := validateReadPath(clean); err != nil {
		return err
	}
	return nil
}

func isBlockedServeRoot(clean string) bool {
	slash := strings.ReplaceAll(clean, "\\", "/")
	if slash == "/" || slash == "." {
		return true
	}
	if len(slash) == 2 && slash[1] == ':' {
		return true
	}
	if len(slash) == 3 && slash[1] == ':' && slash[2] == '/' {
		return true
	}
	lower := strings.ToLower(slash)
	blocked := []string{"/etc", "/proc", "/sys", "/dev", "/boot", "/root", "/bin", "/sbin", "/private/etc"}
	for _, item := range blocked {
		if lower == item || strings.HasPrefix(lower, item+"/") {
			return true
		}
	}
	base := strings.ToLower(path.Base(lower))
	if base == ".ssh" || base == ".gnupg" {
		return true
	}
	for _, item := range []string{"/windows", "/program files", "/program files (x86)"} {
		if strings.Contains(lower, item) {
			return true
		}
	}
	return false
}

func cleanServeRel(rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	rel = strings.ReplaceAll(rel, "\\", "/")
	if strings.ContainsAny(rel, "\r\n\x00") {
		return "", fmt.Errorf("路径含有非法字符")
	}
	rel = path.Clean("/" + rel)
	rel = strings.TrimPrefix(rel, "/")
	if rel == "." {
		rel = ""
	}
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("路径越界")
	}
	if err := validateReadPath(rel); err != nil && rel != "" {
		return "", err
	}
	return rel, nil
}

func openServeFS(rt Runtime, root string) (serveFS, string, error) {
	ex := rt.executor()
	if ex == nil || !ex.IsRemote() {
		resolved, err := filepath.EvalSymlinks(root)
		if err != nil {
			return nil, "", fmt.Errorf("目录不存在: %w", err)
		}
		if err := validateServeRootText(resolved); err != nil {
			return nil, "", err
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return nil, "", err
		}
		if !info.IsDir() {
			return nil, "", fmt.Errorf("path 不是目录")
		}
		opened, err := os.OpenRoot(resolved)
		if err != nil {
			return nil, "", err
		}
		return &localServeFS{root: opened, base: resolved}, resolved, nil
	}
	ranger, ok := ex.(executor.RootedFileRanger)
	if !ok {
		return nil, "", fmt.Errorf("当前通道不能按区间读写。file_serve 支持本机目录和 SSH/SFTP 目标；Telnet/FTP 目标请用 file_download 或 file_upload")
	}
	remoteRoot, err := ranger.CanonicalTargetPath(path.Clean(root))
	if err != nil {
		return nil, "", fmt.Errorf("无法确认目标目录的真实路径: %w", err)
	}
	if err := validateServeRootText(remoteRoot); err != nil {
		return nil, "", err
	}
	info, err := ranger.StatTarget(remoteRoot)
	if err != nil {
		return nil, "", fmt.Errorf("目标目录不可用: %w", err)
	}
	if !info.IsDir {
		return nil, "", fmt.Errorf("path 不是目录")
	}
	return &remoteServeFS{ranger: ranger, base: remoteRoot}, remoteRoot, nil
}

type localServeFS struct {
	root *os.Root
	base string
}

func (l *localServeFS) Close() error { return l.root.Close() }

func (l *localServeFS) name(rel string) string {
	if rel == "" {
		return "."
	}
	return rel
}

func (l *localServeFS) List(rel string) ([]serveEntry, error) {
	f, err := l.root.Open(l.name(rel))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	infos, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	out := make([]serveEntry, 0, len(infos))
	for _, info := range infos {
		mod := time.Time{}
		if st, err := info.Info(); err == nil {
			mod = st.ModTime()
		}
		out = append(out, serveEntry{Name: info.Name(), Size: infoSize(info), IsDir: info.IsDir(), Mod: mod})
	}
	return out, nil
}

func infoSize(info os.DirEntry) int64 {
	st, err := info.Info()
	if err != nil {
		return 0
	}
	return st.Size()
}

func (l *localServeFS) Stat(rel string) (serveEntry, error) {
	info, err := l.root.Stat(l.name(rel))
	if err != nil {
		return serveEntry{}, err
	}
	name := info.Name()
	if rel == "" {
		name = ""
	}
	return serveEntry{Name: name, Size: info.Size(), IsDir: info.IsDir(), Mod: info.ModTime()}, nil
}

func (l *localServeFS) ReadAt(rel string, p []byte, off int64) (int, error) {
	f, err := l.root.Open(l.name(rel))
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return f.ReadAt(p, off)
}

func (l *localServeFS) WriteAt(rel string, p []byte, off int64, truncate bool) (int, error) {
	if rel == "" {
		return 0, fmt.Errorf("不能把目录本身当成文件写入")
	}
	f, err := l.root.OpenFile(rel, os.O_CREATE|os.O_WRONLY, 0o640)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if truncate {
		if err := f.Truncate(0); err != nil {
			return 0, err
		}
	}
	if len(p) == 0 {
		return 0, nil
	}
	return f.WriteAt(p, off)
}

func (l *localServeFS) Mkdir(rel string) error {
	if rel == "" {
		return nil
	}
	return l.root.Mkdir(rel, 0o750)
}

func (l *localServeFS) Remove(rel string) error {
	if rel == "" || rel == "." {
		return fmt.Errorf("不能删除共享根目录")
	}
	return l.root.RemoveAll(rel)
}

func (l *localServeFS) Rename(oldRel, newRel string) error {
	if oldRel == "" || newRel == "" {
		return fmt.Errorf("不能改共享根目录的名字")
	}
	return l.root.Rename(oldRel, newRel)
}

type remoteServeFS struct {
	ranger executor.RootedFileRanger
	base   string
	closed atomic.Bool
}

func (r *remoteServeFS) Close() error { r.closed.Store(true); return nil }

func (r *remoteServeFS) full(rel string, allowMissingLeaf bool) (string, error) {
	if r.closed.Load() {
		return "", net.ErrClosed
	}
	return r.ranger.ResolveTargetWithin(r.base, rel, allowMissingLeaf)
}

func (r *remoteServeFS) List(rel string) ([]serveEntry, error) {
	full, err := r.full(rel, false)
	if err != nil {
		return nil, err
	}
	items, err := r.ranger.ListTarget(full)
	if err != nil {
		return nil, err
	}
	out := make([]serveEntry, 0, len(items))
	for _, item := range items {
		out = append(out, serveEntry{Name: item.Name, Size: item.Size, IsDir: item.IsDir, Mod: item.ModTime})
	}
	return out, nil
}

func (r *remoteServeFS) Stat(rel string) (serveEntry, error) {
	full, err := r.full(rel, false)
	if err != nil {
		return serveEntry{}, err
	}
	info, err := r.ranger.StatTarget(full)
	if err != nil {
		return serveEntry{}, err
	}
	name := info.Name
	if rel == "" {
		name = ""
	}
	return serveEntry{Name: name, Size: info.Size, IsDir: info.IsDir, Mod: info.ModTime}, nil
}

func (r *remoteServeFS) ReadAt(rel string, p []byte, off int64) (int, error) {
	full, err := r.full(rel, false)
	if err != nil {
		return 0, err
	}
	return r.ranger.ReadTargetAt(full, off, p)
}

func (r *remoteServeFS) WriteAt(rel string, p []byte, off int64, truncate bool) (int, error) {
	if rel == "" {
		return 0, fmt.Errorf("不能把目录本身当成文件写入")
	}
	full, err := r.full(rel, true)
	if err != nil {
		return 0, err
	}
	return r.ranger.WriteTargetAt(full, off, p, truncate)
}

func (r *remoteServeFS) Mkdir(rel string) error {
	if rel == "" {
		return nil
	}
	full, err := r.full(rel, true)
	if err != nil {
		return err
	}
	return r.ranger.MkdirTarget(full)
}

func (r *remoteServeFS) Remove(rel string) error {
	if rel == "" || rel == "." {
		return fmt.Errorf("不能删除共享根目录")
	}
	full, err := r.full(rel, false)
	if err != nil {
		return err
	}
	return r.ranger.RemoveTarget(full)
}

func (r *remoteServeFS) Rename(oldRel, newRel string) error {
	if oldRel == "" || newRel == "" {
		return fmt.Errorf("不能改共享根目录的名字")
	}
	oldPath, err := r.full(oldRel, false)
	if err != nil {
		return err
	}
	newPath, err := r.full(newRel, true)
	if err != nil {
		return err
	}
	return r.ranger.RenameTarget(oldPath, newPath)
}

func copyServeRange(w io.Writer, fs serveFS, rel string, start, end int64) error {
	buf := make([]byte, 32*1024)
	off := start
	remain := end - start + 1
	for remain > 0 {
		n := int64(len(buf))
		if n > remain {
			n = remain
		}
		nr, err := fs.ReadAt(rel, buf[:n], off)
		if nr > 0 {
			if _, werr := w.Write(buf[:nr]); werr != nil {
				return werr
			}
			off += int64(nr)
			remain -= int64(nr)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if nr == 0 {
			return io.ErrUnexpectedEOF
		}
	}
	return nil
}
