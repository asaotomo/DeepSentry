package builtin

import (
	"ai-edr/internal/config"
	"ai-edr/internal/ui"
	"ai-edr/internal/webui"
	"archive/zip"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed file_serve_ui.html
var fileServePage []byte

func newFileServeHTTP(sess *fileServeSession, ln net.Listener) *http.Server {
	srv := &http.Server{
		Handler:           sess.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute,
		WriteTimeout:      10 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
	sess.shutdown = func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		_ = ln.Close()
	}
	return srv
}

func (s *fileServeSession) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.page)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("GET /api/session", s.authed(s.sessionInfo))
	mux.HandleFunc("POST /api/logout", s.authed(s.logout))
	mux.HandleFunc("POST /api/password", s.authed(s.changePassword))
	mux.HandleFunc("GET /api/list", s.authed(s.listFiles))
	mux.HandleFunc("GET /api/download", s.authed(s.download))
	mux.HandleFunc("HEAD /api/download", s.authed(s.download))
	mux.HandleFunc("GET /api/upload", s.authed(s.uploadStatus))
	mux.HandleFunc("PUT /api/upload", s.authed(s.upload))
	mux.HandleFunc("POST /api/mkdir", s.authed(s.mkdir))
	mux.HandleFunc("POST /api/delete", s.authed(s.deletePath))
	mux.HandleFunc("POST /api/rename", s.authed(s.renamePath))
	mux.HandleFunc("POST /api/move", s.authed(s.movePath))
	mux.HandleFunc("GET /api/zip", s.authed(s.zipDir))
	return mux
}

func (s *fileServeSession) page(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.WriteString(w, webui.Render(string(fileServePage), ui.WebTheme(config.GlobalConfig.TerminalTheme)))
}

func (s *fileServeSession) authed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authorized(r) {
			writeServeJSON(w, http.StatusUnauthorized, map[string]string{"error": "需要登录"})
			return
		}
		next(w, r)
	}
}

func (s *fileServeSession) authorized(r *http.Request) bool {
	if c, err := r.Cookie("ds_file"); err == nil && subtleString(c.Value, s.token) {
		return true
	}
	user, pass, ok := r.BasicAuth()
	return ok && s.authOK(user, pass)
}

func subtleString(got, want string) bool {
	if len(got) != len(want) {
		return false
	}
	return subtleCompare(got, want)
}

func subtleCompare(got, want string) bool {
	var diff byte
	for i := 0; i < len(got); i++ {
		diff |= got[i] ^ want[i]
	}
	return diff == 0
}

func (s *fileServeSession) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求不是 JSON"})
		return
	}
	if !s.authOK(body.Username, body.Password) {
		writeServeJSON(w, http.StatusUnauthorized, map[string]string{"error": "账号或口令不正确"})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "ds_file",
		Value:    s.token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(s.ttl.Seconds()),
	})
	writeServeJSON(w, http.StatusOK, map[string]any{"ok": true, "read_only": s.readOnly, "root": s.root})
}

func (s *fileServeSession) changePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Current string `json:"current"`
		Next    string `json:"next"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求不是 JSON"})
		return
	}
	if !s.authOK(s.user, body.Current) {
		writeServeJSON(w, http.StatusUnauthorized, map[string]string{"error": "当前口令不正确"})
		return
	}
	if body.Current == body.Next {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": "新口令需要和当前口令不同"})
		return
	}
	if err := validateServeAuth(s.user, body.Next); err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": "新口令长度须为 8..128，且不能含换行"})
		return
	}
	s.setPassword(body.Next)
	writeServeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *fileServeSession) logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: "ds_file", Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	writeServeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *fileServeSession) sessionInfo(w http.ResponseWriter, r *http.Request) {
	left := int((s.ttl - time.Since(s.started)).Seconds())
	if left < 0 {
		left = 0
	}
	writeServeJSON(w, http.StatusOK, map[string]any{
		"root": s.root, "read_only": s.readOnly, "user": s.user, "ttl_sec": left,
	})
}

func (s *fileServeSession) listFiles(w http.ResponseWriter, r *http.Request) {
	rel, err := cleanServeRel(r.URL.Query().Get("path"))
	if err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	info, err := s.fs.Stat(rel)
	if err != nil {
		writeServeJSON(w, http.StatusNotFound, map[string]string{"error": "目录不存在"})
		return
	}
	if !info.IsDir {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": "不是目录"})
		return
	}
	entries, err := s.fs.List(rel)
	if err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	out := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		if entry.Name == "" || entry.Name == "." || entry.Name == ".." || strings.ContainsAny(entry.Name, "/\\") {
			continue
		}
		out = append(out, map[string]any{
			"name": entry.Name, "size": entry.Size, "is_dir": entry.IsDir, "mod": entry.Mod.Format(time.RFC3339),
		})
	}
	writeServeJSON(w, http.StatusOK, map[string]any{"path": rel, "read_only": s.readOnly, "entries": out})
}

func (s *fileServeSession) download(w http.ResponseWriter, r *http.Request) {
	rel, err := cleanServeRel(r.URL.Query().Get("path"))
	if err != nil || rel == "" {
		http.Error(w, "需要文件路径", http.StatusBadRequest)
		return
	}
	info, err := s.fs.Stat(rel)
	if err != nil || info.IsDir {
		http.Error(w, "文件不存在", http.StatusNotFound)
		return
	}
	start, end, partial, ok := oneByteRange(r.Header.Get("Range"), info.Size)
	if !ok {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", info.Size))
		http.Error(w, "区间无效", http.StatusRequestedRangeNotSatisfiable)
		return
	}
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", contentDisposition(path.Base(rel)))
	w.Header().Set("Cache-Control", "no-store")
	if partial {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, info.Size))
		w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size, 10))
		if r.Method == http.MethodHead {
			return
		}
	}
	if r.Method == http.MethodHead || end < start {
		return
	}
	_ = copyServeRange(w, s.fs, rel, start, end)
}

func (s *fileServeSession) uploadStatus(w http.ResponseWriter, r *http.Request) {
	rel, err := cleanServeRel(r.URL.Query().Get("path"))
	if err != nil || rel == "" {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": "需要文件路径"})
		return
	}
	size := int64(0)
	if info, err := s.fs.Stat(rel); err == nil && !info.IsDir {
		size = info.Size
	}
	writeServeJSON(w, http.StatusOK, map[string]any{"path": rel, "size": size, "read_only": s.readOnly})
}

func (s *fileServeSession) upload(w http.ResponseWriter, r *http.Request) {
	if s.readOnly {
		writeServeJSON(w, http.StatusForbidden, map[string]string{"error": "服务是只读的，不能上传"})
		return
	}
	rel, err := cleanServeRel(r.URL.Query().Get("path"))
	if err != nil || rel == "" || strings.HasSuffix(rel, "/") {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": "需要文件路径"})
		return
	}
	start, end, total, err := parseContentRange(r.Header.Get("Content-Range"))
	if err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if total < 0 || (total > 0 && (start < 0 || end < start || end >= total)) {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": "Content-Range 区间无效"})
		return
	}
	s.uploadMu.Lock()
	defer s.uploadMu.Unlock()
	if total == 0 {
		if _, err := s.fs.WriteAt(rel, nil, 0, true); err != nil {
			writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeServeJSON(w, http.StatusOK, map[string]any{"received": 0, "total": 0, "complete": true})
		return
	}
	current := int64(0)
	if info, statErr := s.fs.Stat(rel); statErr == nil && !info.IsDir {
		current = info.Size
	}
	if start > current {
		writeServeJSON(w, http.StatusConflict, map[string]any{"error": "偏移超出已接收长度，请从已有大小继续", "received": current, "total": total})
		return
	}
	want := end - start + 1
	if want > fileServeMaxChunk {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": "单片不能超过 8MB"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, want+1))
	if err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if int64(len(body)) != want {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": "正文长度与 Content-Range 不一致"})
		return
	}
	if _, err := s.fs.WriteAt(rel, body, start, start == 0); err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	received := end + 1
	if info, statErr := s.fs.Stat(rel); statErr == nil {
		received = info.Size
	}
	writeServeJSON(w, http.StatusOK, map[string]any{"received": received, "total": total, "complete": received >= total})
}

func (s *fileServeSession) mkdir(w http.ResponseWriter, r *http.Request) {
	if s.readOnly {
		writeServeJSON(w, http.StatusForbidden, map[string]string{"error": "服务是只读的"})
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求不是 JSON"})
		return
	}
	rel, err := cleanServeRel(body.Path)
	if err != nil || rel == "" {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": "需要目录路径"})
		return
	}
	if err := s.fs.Mkdir(rel); err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeServeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": rel})
}

func (s *fileServeSession) deletePath(w http.ResponseWriter, r *http.Request) {
	rel, ok := s.mutablePath(w, r)
	if !ok {
		return
	}
	if err := s.fs.Remove(rel); err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeServeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": rel})
}

func (s *fileServeSession) renamePath(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if !s.readJSON(w, r, &body) {
		return
	}
	rel, err := requireServeItem(body.Path)
	if err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	name, err := cleanServeName(body.Name)
	if err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	dest := path.Join(path.Dir(rel), name)
	if err := s.relocate(rel, dest); err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeServeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": dest})
}

func (s *fileServeSession) movePath(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
		Dest string `json:"dest"`
	}
	if !s.readJSON(w, r, &body) {
		return
	}
	rel, err := requireServeItem(body.Path)
	if err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	destDir, err := cleanServeRel(body.Dest)
	if err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if destDir != "" {
		info, statErr := s.fs.Stat(destDir)
		if statErr != nil || !info.IsDir {
			writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": "目标必须是已有文件夹"})
			return
		}
	}
	dest := path.Join(destDir, path.Base(rel))
	if err := s.relocate(rel, dest); err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeServeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": dest})
}

func (s *fileServeSession) readJSON(w http.ResponseWriter, r *http.Request, body any) bool {
	if s.readOnly {
		writeServeJSON(w, http.StatusForbidden, map[string]string{"error": "服务是只读的"})
		return false
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(body); err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求不是 JSON"})
		return false
	}
	return true
}

func requireServeItem(raw string) (string, error) {
	rel, err := cleanServeRel(raw)
	if err != nil {
		return "", err
	}
	if rel == "" {
		return "", fmt.Errorf("不能改共享根目录")
	}
	return rel, nil
}

func cleanServeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
		return "", fmt.Errorf("名称不能包含斜杠")
	}
	return name, nil
}

func (s *fileServeSession) relocate(src, dest string) error {
	if src == dest {
		return fmt.Errorf("名称没有变化")
	}
	if strings.HasPrefix(dest, src+"/") {
		return fmt.Errorf("不能移动到自己里面")
	}
	if _, err := s.fs.Stat(dest); err == nil {
		return fmt.Errorf("目标已存在")
	}
	return s.fs.Rename(src, dest)
}

func (s *fileServeSession) mutablePath(w http.ResponseWriter, r *http.Request) (string, bool) {
	if s.readOnly {
		writeServeJSON(w, http.StatusForbidden, map[string]string{"error": "服务是只读的"})
		return "", false
	}
	var body struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&body); err != nil {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求不是 JSON"})
		return "", false
	}
	rel, err := cleanServeRel(body.Path)
	if err != nil || rel == "" {
		writeServeJSON(w, http.StatusBadRequest, map[string]string{"error": "需要文件或文件夹路径"})
		return "", false
	}
	return rel, true
}

func (s *fileServeSession) zipDir(w http.ResponseWriter, r *http.Request) {
	rel, err := cleanServeRel(r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	files, total, err := collectZipFiles(s.fs, rel, 0)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if total > fileServeMaxZip {
		http.Error(w, "目录超过 1GB，请改下载单个文件", http.StatusRequestEntityTooLarge)
		return
	}
	name := "files.zip"
	if rel != "" {
		name = path.Base(rel) + ".zip"
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", contentDisposition(name))
	zw := zip.NewWriter(w)
	defer zw.Close()
	for _, file := range files {
		hdr := &zip.FileHeader{Name: file.name, Method: zip.Deflate, Modified: file.mod.UTC()}
		writer, err := zw.CreateHeader(hdr)
		if err != nil {
			return
		}
		if file.size == 0 {
			continue
		}
		if err := copyServeRange(writer, s.fs, file.rel, 0, file.size-1); err != nil {
			return
		}
	}
}

type zipItem struct {
	rel, name string
	size      int64
	mod       time.Time
}

func collectZipFiles(fs serveFS, rel string, depth int) ([]zipItem, int64, error) {
	if depth > 6 {
		return nil, 0, fmt.Errorf("目录层级超过 6")
	}
	entries, err := fs.List(rel)
	if err != nil {
		return nil, 0, err
	}
	var items []zipItem
	var total int64
	for _, entry := range entries {
		if entry.Name == "" || strings.ContainsAny(entry.Name, "/\\") {
			continue
		}
		child := entry.Name
		if rel != "" {
			child = rel + "/" + entry.Name
		}
		if entry.IsDir {
			nested, n, err := collectZipFiles(fs, child, depth+1)
			if err != nil {
				return nil, 0, err
			}
			items = append(items, nested...)
			total += n
		} else {
			items = append(items, zipItem{rel: child, name: child, size: entry.Size, mod: entry.Mod})
			total += entry.Size
		}
		if len(items) > fileServeMaxZipN {
			return nil, 0, fmt.Errorf("文件数超过 %d", fileServeMaxZipN)
		}
	}
	return items, total, nil
}

func writeServeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(v)
}

func contentDisposition(name string) string {
	name = strings.ReplaceAll(name, `"`, "")
	if name == "" || name == "." || name == ".." {
		name = "download"
	}
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, name, url.PathEscape(name))
}

func oneByteRange(header string, size int64) (start, end int64, partial, ok bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		if size == 0 {
			return 0, -1, false, true
		}
		return 0, size - 1, false, true
	}
	if !strings.HasPrefix(strings.ToLower(header), "bytes=") || strings.Contains(header, ",") {
		return 0, 0, false, false
	}
	spec := strings.TrimSpace(header[6:])
	if strings.HasPrefix(spec, "-") {
		n, err := strconv.ParseInt(spec[1:], 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, false, false
		}
		if n > size {
			n = size
		}
		if size == 0 {
			return 0, -1, true, true
		}
		return size - n, size - 1, true, true
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, 0, false, false
	}
	var err error
	start, err = strconv.ParseInt(parts[0], 10, 64)
	if err != nil || start < 0 || (size > 0 && start >= size) || (size == 0 && start > 0) {
		return 0, 0, false, false
	}
	end = size - 1
	if parts[1] != "" {
		end, err = strconv.ParseInt(parts[1], 10, 64)
		if err != nil || end < start {
			return 0, 0, false, false
		}
	}
	if size == 0 {
		return 0, -1, true, true
	}
	if end >= size {
		end = size - 1
	}
	return start, end, true, true
}

func parseContentRange(header string) (start, end, total int64, err error) {
	header = strings.TrimSpace(header)
	if !strings.HasPrefix(strings.ToLower(header), "bytes ") {
		return 0, 0, 0, fmt.Errorf("上传需要 Content-Range: bytes start-end/total")
	}
	rest := strings.TrimSpace(header[6:])
	parts := strings.Split(rest, "/")
	if len(parts) != 2 {
		return 0, 0, 0, fmt.Errorf("Content-Range 格式无效")
	}
	total, err = strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	if err != nil || total < 0 {
		return 0, 0, 0, fmt.Errorf("总长度无效")
	}
	if total == 0 {
		return 0, -1, 0, nil
	}
	span := strings.Split(parts[0], "-")
	if len(span) != 2 {
		return 0, 0, 0, fmt.Errorf("Content-Range 区间无效")
	}
	start, err = strconv.ParseInt(strings.TrimSpace(span[0]), 10, 64)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("起始偏移无效")
	}
	end, err = strconv.ParseInt(strings.TrimSpace(span[1]), 10, 64)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("结束偏移无效")
	}
	return start, end, total, nil
}
