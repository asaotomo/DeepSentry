// Package modelservice exposes explicitly invoked model APIs for CLI users.
package modelservice

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	deepSeekURL          = "https://api.deepseek.com"
	DefaultDeepSeekModel = "deepseek-flash"
	maxResponseBytes     = 32 << 20
)

type client struct {
	base     *url.URL
	key      string
	provider string
	http     *http.Client
}

type modelHTTPStatus struct {
	path string
	code int
}

func (e *modelHTTPStatus) Error() string {
	return fmt.Sprintf("模型接口 %s 返回 HTTP %d", e.path, e.code)
}

func newClient(provider, endpoint, key string) (*client, error) {
	base, err := url.Parse(endpoint)
	if err != nil || base.User != nil || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" || base.Hostname() == "" || base.Opaque != "" {
		return nil, errors.New("模型接口地址无效")
	}
	ip, _ := netip.ParseAddr(base.Hostname())
	if base.Scheme != "https" && !(base.Scheme == "http" && (base.Hostname() == "localhost" || ip.IsLoopback())) {
		return nil, errors.New("模型接口须使用 HTTPS，本机回环接口可使用 HTTP")
	}
	return &client{base: base, key: strings.TrimSpace(key), provider: provider, http: &http.Client{
		Timeout:       4 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (c *client) request(ctx context.Context, method, path string, query url.Values, contentType string, body io.Reader, size int64) ([]byte, string, error) {
	endpoint := c.base.JoinPath(path)
	endpoint.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), body)
	if err != nil {
		return nil, "", err
	}
	if body != nil {
		req.ContentLength = size
		req.Header.Set("Content-Type", contentType)
	}
	if c.key != "" {
		switch c.provider {
		case "gemini":
			req.Header.Set("x-goog-api-key", c.key)
		case "anthropic":
			req.Header.Set("x-api-key", c.key)
		default:
			req.Header.Set("Authorization", "Bearer "+c.key)
		}
	}
	if c.provider == "anthropic" {
		req.Header.Set("anthropic-version", "2026-10-21")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return nil, "", errors.New("模型接口连接失败或超时")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", &modelHTTPStatus{path: path, code: resp.StatusCode}
	}
	limit := int64(maxResponseBytes)
	if path == "/v1/tools/tts" {
		// The API can return 30 minutes of 24 kHz mono 16-bit audio.
		limit = 88 << 20
	}
	data, err := readLimited(resp.Body, limit)
	return data, resp.Header.Get("Content-Type"), err
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, fmt.Errorf("数据超过 %d 字节", limit)
	}
	return data, err
}

func jsonResponse(data []byte) (json.RawMessage, error) {
	data = bytes.TrimSpace(data)
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil || envelope == nil {
		return nil, errors.New("模型接口返回了无效 JSON 对象")
	}
	if field := envelope["error"]; len(field) > 0 && string(field) != "null" {
		return nil, errors.New("模型接口返回应用错误")
	}
	return data, nil
}

func (c *client) postJSON(ctx context.Context, path string, body any, maxPayload int) ([]byte, string, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, "", err
	}
	if len(encoded) > maxPayload {
		return nil, "", fmt.Errorf("请求超过 %d 字节", maxPayload)
	}
	return c.request(ctx, http.MethodPost, path, nil, "application/json", bytes.NewReader(encoded), int64(len(encoded)))
}

type DeepSeek struct{ *client }

func NewDeepSeek(key string) (*DeepSeek, error) {
	if strings.TrimSpace(key) == "" {
		return nil, errors.New("请设置 DEEPSEEK_API_KEY")
	}
	c, err := newClient("deepseek", deepSeekURL, key)
	if err != nil {
		return nil, err
	}
	return &DeepSeek{c}, nil
}

func (d *DeepSeek) Search(ctx context.Context, query string, count int, includeContent bool) (json.RawMessage, error) {
	if strings.TrimSpace(query) == "" || utf8.RuneCountInString(query) > 128 || count < 1 || count > 50 {
		return nil, errors.New("搜索词须为 1 到 128 字符，结果数须为 1 到 50")
	}
	body := map[string]any{"query": query, "count": count, "need_content": includeContent}
	return d.toolJSON(ctx, "search", body)
}

func (d *DeepSeek) Fetch(ctx context.Context, address string) (json.RawMessage, error) {
	if err := ValidatePublicWebAddress(address); err != nil {
		return nil, err
	}
	return d.toolJSON(ctx, "fetch", map[string]string{"url": address})
}

// ValidatePublicWebAddress checks that an address uses a public web domain.
func ValidatePublicWebAddress(address string) error {
	target, err := url.Parse(address)
	if err != nil || len(address) > 8192 || (target.Scheme != "https" && target.Scheme != "http") || target.User != nil || target.Hostname() == "" {
		return errors.New("请输入公开 HTTP(S) 网页链接")
	}
	host := strings.TrimSuffix(strings.ToLower(target.Hostname()), ".")
	if host == "" || !strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return errors.New("请输入公开网页的域名")
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return errors.New("请输入公开网页的域名")
	}
	return nil
}

func (d *DeepSeek) toolJSON(ctx context.Context, tool string, body any) (json.RawMessage, error) {
	data, _, err := d.postJSON(ctx, "/v1/tools/"+tool, body, 64<<10)
	if err != nil {
		return nil, err
	}
	return jsonResponse(data)
}

func (d *DeepSeek) OCR(ctx context.Context, path, purpose string) (json.RawMessage, error) {
	if purpose != "text_recognition" && purpose != "rich_layout_recognition" {
		return nil, errors.New("OCR 类型须为 text_recognition 或 rich_layout_recognition")
	}
	return d.upload(ctx, "ocr", path, purpose, 100<<20)
}

// OCRImage submits a validated in-memory attachment with a neutral filename.
func (d *DeepSeek) OCRImage(ctx context.Context, image []byte) (json.RawMessage, error) {
	if len(image) > 100<<20 {
		return nil, errors.New("OCR 图片不能超过 100 MiB")
	}
	var extension string
	switch http.DetectContentType(image) {
	case "image/png":
		extension = ".png"
	case "image/jpeg":
		extension = ".jpg"
	case "image/gif":
		extension = ".gif"
	case "image/webp":
		extension = ".webp"
	default:
		return nil, errors.New("请选择 PNG、JPEG、GIF 或 WebP 图像")
	}
	return d.uploadFileData(ctx, "ocr", "attachment"+extension, "text_recognition", int64(len(image)), bytes.NewReader(image))
}

func (d *DeepSeek) Transcribe(ctx context.Context, path string) (json.RawMessage, error) {
	return d.upload(ctx, "asr", path, "", 8<<20)
}

func (d *DeepSeek) upload(ctx context.Context, tool, path, purpose string, limit int64) (json.RawMessage, error) {
	name := filepath.Base(path)
	if strings.ContainsAny(name, "\x00\r\n") {
		return nil, errors.New("文件名含无效字符")
	}
	file, size, err := openFile(path, limit)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return d.uploadFileData(ctx, tool, name, purpose, size, file)
}

func (d *DeepSeek) uploadFileData(ctx context.Context, tool, name, purpose string, size int64, file io.Reader) (json.RawMessage, error) {
	var header bytes.Buffer
	form := multipart.NewWriter(&header)
	if purpose != "" {
		if err := form.WriteField("purpose", purpose); err != nil {
			return nil, err
		}
	}
	if _, err := form.CreateFormFile("file", name); err != nil {
		return nil, err
	}
	prefix := bytes.Clone(header.Bytes())
	header.Reset()
	if err := form.Close(); err != nil {
		return nil, err
	}
	stream := io.MultiReader(bytes.NewReader(prefix), io.LimitReader(file, size), &header)
	data, _, err := d.request(ctx, http.MethodPost, "/v1/tools/"+tool, nil, form.FormDataContentType(), stream, int64(len(prefix)+header.Len())+size)
	if err != nil {
		return nil, err
	}
	return jsonResponse(data)
}

func openFile(path string, limit int64) (*os.File, int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > limit {
		return nil, 0, fmt.Errorf("请选择不超过 %d 字节的非空普通文件", limit)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || actual.Size() != info.Size() {
		_ = f.Close()
		return nil, 0, errors.New("文件已变化，请重试")
	}
	return f, actual.Size(), nil
}

func (d *DeepSeek) Speak(ctx context.Context, text, voice, format string) ([]byte, error) {
	if strings.TrimSpace(text) == "" || !utf8.ValidString(text) || (voice != "stella" && voice != "tide") || (format != "wav" && format != "pcm") {
		return nil, errors.New("请提供 UTF-8 文本，音色选择 stella 或 tide，格式选择 wav 或 pcm")
	}
	count := 0
	for _, r := range text {
		count++
		if unicode.Is(unicode.Han, r) {
			count++
		}
	}
	if count > 10_000 {
		return nil, errors.New("TTS 请求最多 10000 个计费字符")
	}
	body := map[string]any{"text": text, "voice_id": voice, "format": format}
	data, mime, err := d.postJSON(ctx, "/v1/tools/tts", body, 64<<10)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(mime, "audio/") && !strings.HasPrefix(mime, "application/octet-stream") ||
		len(data) < 2 || (format == "pcm" && len(data)%2 != 0) ||
		(format == "wav" && !finishWAV(data)) {
		return nil, errors.New("模型接口未返回有效音频")
	}
	return data, nil
}

// DeepSeek streams WAV with unknown RIFF and PCM chunk sizes. A downloaded
// file needs the actual lengths so players and editors report its duration.
func finishWAV(data []byte) bool {
	fileSize := int64(len(data)) - 8
	if fileSize < 36 || fileSize > math.MaxUint32 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return false
	}
	const unknownSize = ^uint32(0)
	riffSize := binary.LittleEndian.Uint32(data[4:8])
	if riffSize != unknownSize && uint64(riffSize)+8 != uint64(len(data)) {
		return false
	}
	var blockSize int64
	for start := int64(12); start+8 <= int64(len(data)); {
		chunk := string(data[start : start+4])
		sizeField := data[start+4 : start+8]
		size := int64(binary.LittleEndian.Uint32(sizeField))
		body := start + 8
		streamed := chunk == "data" && size == int64(unknownSize)
		if streamed {
			size = int64(len(data)) - body
		}
		end := body + size + (size & 1)
		if size < 0 || size > math.MaxUint32 || end > int64(len(data)) {
			return false
		}
		if chunk == "fmt " && size >= 16 {
			blockSize = int64(binary.LittleEndian.Uint16(data[body+12 : body+14]))
		}
		if chunk == "data" {
			if blockSize == 0 || size == 0 || size%blockSize != 0 {
				return false
			}
			if streamed {
				binary.LittleEndian.PutUint32(sizeField, uint32(size))
			}
			if riffSize == unknownSize {
				binary.LittleEndian.PutUint32(data[4:8], uint32(fileSize))
			}
			return true
		}
		start = end
	}
	return false
}
