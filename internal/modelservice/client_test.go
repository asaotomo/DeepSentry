package modelservice

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDeepSeekStreamingWAVBecomesPlayable(t *testing.T) {
	header, err := hex.DecodeString("52494646ffffffff57415645666d74201000000001000100c05d000080bb00000200100064617461ffffffff")
	if err != nil {
		t.Fatal(err)
	}
	input := append(header, 0, 0, 126, 0)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		checkRequest(t, req, "/v1/tools/tts")
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(input)
	}))
	t.Cleanup(server.Close)
	data, err := fakeDeepSeek(t, server.URL).Speak(t.Context(), "fixture", "stella", "wav")
	if err != nil || len(data) != 48 || binary.LittleEndian.Uint32(data[4:8]) != 40 || binary.LittleEndian.Uint32(data[40:44]) != 4 {
		t.Fatalf("downloaded WAV has invalid sizes: %x, %v", data, err)
	}
	if finishWAV(append(input, 1)) {
		t.Fatal("incomplete PCM sample was accepted")
	}
	for _, offset := range []int{16, 40} {
		malformed := slices.Clone(input)
		binary.LittleEndian.PutUint32(malformed[offset:offset+4], ^uint32(0)-1)
		if finishWAV(malformed) {
			t.Fatalf("oversized WAV chunk at offset %d was accepted", offset)
		}
	}
}

func TestRedactorConcealsAndRestoresExactValues(t *testing.T) {
	r, err := NewRedactor([]string{`设备编号=(OPS-[0-9]+)`})
	if err != nil {
		t.Fatal(err)
	}
	input := `IP:192.168.1.200, IPv6:2001:db8::fe, [::ffff:192.0.2.1], 密码="two words!", echo two words!, 设备编号=OPS-42, 重复 192.168.1.200`
	masked, err := r.Mask(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"192.168.1.200", "2001:db8::fe", "192.0.2.1", "two words!", "OPS-42"} {
		if strings.Contains(masked, raw) || !strings.HasPrefix(r.aliases[replacement{raw: raw}], r.prefix) && raw != "192.0.2.1" {
			t.Fatalf("%q was not masked in %q", raw, masked)
		}
	}
	if got := strings.Count(masked, r.aliases[replacement{raw: "two words!"}]); got != 2 {
		t.Fatalf("credential alias count = %d", got)
	}
	unknown := r.prefix + "99999]]"
	if got, err := r.Restore(masked + unknown); err != nil || got != input+unknown {
		t.Fatalf("restore = %q, err = %v", got, err)
	}
	if _, err := NewRedactor([]string{`(invalid)(groups)`}); err == nil {
		t.Fatal("ambiguous custom rule accepted")
	}
}

func TestAskSendsOnlyAliasesAndRestoresLocally(t *testing.T) {
	secret := "one two!"
	address := "192.168.1.200"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		checkRequest(t, req, "/chat/completions")
		var body struct {
			Model    string
			Messages []struct{ Role, Content string }
			Thinking map[string]string
			Effort   string `json:"reasoning_effort"`
			Tools    []any
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || len(body.Messages) != 2 {
			t.Errorf("request is invalid: %v", err)
			http.Error(w, "invalid", 400)
			return
		}
		if body.Model != DefaultDeepSeekModel || body.Thinking["type"] != "enabled" || body.Effort != "high" || body.Tools != nil {
			t.Errorf("unexpected request: %+v", body)
		}
		prompt := body.Messages[1].Content
		if strings.Contains(prompt, secret) || strings.Contains(prompt, address) || !strings.Contains(prompt, "[[DS_") {
			t.Errorf("unsafe prompt of length %d", len(prompt))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]string{"content": "摘要 " + prompt}}}})
	}))
	t.Cleanup(server.Close)
	r, err := NewRedactor(nil)
	if err != nil {
		t.Fatal(err)
	}
	prompt := fmt.Sprintf(`设备 %s password="%s"`, address, secret)
	got, err := AskProvider(t.Context(), "deepseek", server.URL, "fixture", AskOptions{Thinking: "high", Prompt: prompt, Redactor: r})
	if err != nil || got != "摘要 "+prompt {
		t.Fatalf("ask response = %q, err = %v", got, err)
	}
	if _, err := AskProvider(t.Context(), "deepseek", server.URL, "fixture", AskOptions{Prompt: prompt, Image: "test.png", Redactor: r}); err == nil {
		t.Fatal("accepted an image in text privacy mode")
	}
}

func TestAskWithImageUsesFlashContentBlocks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diagram.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		checkRequest(t, req, "/chat/completions")
		var body struct {
			Model    string
			Thinking map[string]string
			Messages []struct {
				Content []struct {
					Type, Text string
					Image      struct{ URL string } `json:"image_url"`
				}
			}
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || len(body.Messages) != 1 || len(body.Messages[0].Content) != 2 {
			t.Error("request did not contain image and text blocks")
			http.Error(w, "invalid fixture", http.StatusBadRequest)
			return
		}
		blocks := body.Messages[0].Content
		if body.Model != DefaultDeepSeekModel || body.Thinking["type"] != "disabled" ||
			blocks[0].Text != "Describe the drawing" || blocks[1].Type != "image_url" || !strings.HasPrefix(blocks[1].Image.URL, "data:image/png;base64,") {
			t.Error("request did not use the official Flash vision format")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"A blank image"}}]}`)
	}))
	t.Cleanup(server.Close)
	got, err := AskProvider(t.Context(), "deepseek", server.URL, "fixture", AskOptions{Thinking: "off", Prompt: "Describe the drawing", Image: path})
	if err != nil || got != "A blank image" {
		t.Fatalf("ask = %q, err = %v", got, err)
	}
}

func TestDeepSeekToolContracts(t *testing.T) {
	file := filepath.Join(t.TempDir(), "evidence.bin")
	if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		checkRequest(t, req, "/v1/tools/")
		switch req.URL.Path {
		case "/v1/tools/search", "/v1/tools/fetch", "/v1/tools/tts":
			var body map[string]any
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Error(err)
				return
			}
			switch req.URL.Path {
			case "/v1/tools/search":
				if body["query"] != "公报" || body["count"] != float64(3) || body["need_content"] != true {
					t.Errorf("search body = %v", body)
				}
				fmt.Fprint(w, `{"results":[]}`)
			case "/v1/tools/fetch":
				if body["url"] != "https://example.com/news" {
					t.Errorf("fetch body = %v", body)
				}
				fmt.Fprint(w, `{"title":"公告","content":"正文"}`)
			case "/v1/tools/tts":
				if body["text"] != "你好" || body["voice_id"] != "tide" || body["format"] != "pcm" {
					t.Errorf("TTS body = %v", body)
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write([]byte{9, 1})
			}
		case "/v1/tools/ocr", "/v1/tools/asr":
			if err := req.ParseMultipartForm(4096); err != nil {
				t.Error(err)
				return
			}
			defer req.MultipartForm.RemoveAll()
			f, head, err := req.FormFile("file")
			if err != nil {
				t.Error(err)
				return
			}
			defer f.Close()
			data, err := io.ReadAll(f)
			if err != nil || string(data) != "fixture" || head.Filename != "evidence.bin" {
				t.Errorf("multipart file = %s %q, err = %v", head.Filename, data, err)
			}
			if req.URL.Path == "/v1/tools/ocr" {
				if req.FormValue("purpose") != "rich_layout_recognition" {
					t.Error("OCR purpose missing")
				}
				fmt.Fprint(w, "\r\n\n"+`{"page_count":1,"pages":[{"text":"fixture"}]}`)
			} else {
				if len(req.MultipartForm.Value) != 0 {
					t.Error("ASR must receive only the file")
				}
				fmt.Fprint(w, `{"text":"fixture","duration_ms":20}`)
			}
		default:
			t.Errorf("unexpected request %s", req.URL.Path)
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(server.Close)
	d := fakeDeepSeek(t, server.URL)
	ctx := t.Context()
	assertJSON := func(raw json.RawMessage, err error) {
		t.Helper()
		if err != nil || !json.Valid(raw) {
			t.Fatalf("response %s, err = %v", raw, err)
		}
	}
	assertJSON(d.Search(ctx, "公报", 3, true))
	assertJSON(d.Fetch(ctx, "https://example.com/news"))
	assertJSON(d.OCR(ctx, file, "rich_layout_recognition"))
	assertJSON(d.Transcribe(ctx, file))
	if data, err := d.Speak(ctx, "你好", "tide", "pcm"); err != nil || !slices.Equal(data, []byte{9, 1}) {
		t.Fatalf("speech = %v, err = %v", data, err)
	}
	if _, err := d.Fetch(ctx, "http://127.0.0.1/test"); err == nil {
		t.Fatal("local fetch address was accepted")
	}
	if _, err := jsonResponse([]byte("\n" + `{"error":{"message":"private fixture"}}`)); err == nil || strings.Contains(err.Error(), "private fixture") {
		t.Fatalf("application err = %v", err)
	}
}

func TestModelCatalogProviders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s", r.Method)
		}
		switch r.URL.Path {
		case "/deepseek/models":
			checkAuth(t, r, "Authorization", "Bearer fixture")
			fmt.Fprint(w, `{"data":[{"id":"flash-next","context_window":1024,"max_output_tokens":512,"input_modalities":["text","image"],"effort":{"default_level":"high"}}]}`)
		case "/gemini/models":
			checkAuth(t, r, "X-Goog-Api-Key", "fixture")
			if r.URL.Query().Get("pageToken") == "next" {
				fmt.Fprint(w, `{"models":[{"name":"models/beta-next","inputTokenLimit":1000}]}`)
				return
			}
			fmt.Fprint(w, `{"models":[{"name":"models/beta","inputTokenLimit":1000,"outputTokenLimit":100,"supportedGenerationMethods":["generateContent"]}],"nextPageToken":"next"}`)
		case "/anthropic/models":
			checkAuth(t, r, "X-Api-Key", "fixture")
			checkAuth(t, r, "anthropic-version", "2026-10-21")
			if r.URL.Query().Get("after_id") == "claude-next" {
				fmt.Fprint(w, `{"data":[],"has_more":false}`)
				return
			}
			fmt.Fprint(w, `{"data":[{"id":"claude-next","max_input_tokens":1000,"max_tokens":200,"capabilities":{"image_input":{"supported":true},"pdf_input":{"supported":false}}}],"last_id":"claude-next","has_more":true}`)
		case "/openrouter/models":
			fmt.Fprint(w, `{"data":[{"id":"test/new","context_length":300,"architecture":{"input_modalities":["audio"],"output_modalities":["text"]},"top_provider":{"max_completion_tokens":30}}]}`)
		case "/xai/language-models":
			checkAuth(t, r, "Authorization", "Bearer fixture")
			fmt.Fprint(w, `{"models":[{"id":"grok-fixture","aliases":["grok-fixture-latest"],"input_modalities":["text","image"],"output_modalities":["text"],"long_context_threshold":128000,"capabilities":{"reasoning_effort":["low","high"],"default_reasoning_effort":"high"}},{"id":"grok-length","context_length":98304},{"id":"grok-unknown","long_context_threshold":128000}]}`)
		case "/xai/models":
			checkAuth(t, r, "Authorization", "Bearer fixture")
			fmt.Fprint(w, `{"data":[{"id":"grok-fixture","context_length":500000},{"id":"grok-length","context_length":262144},{"id":"grok-imagine-image","context_length":1024}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	list := func(provider string, want int) []Model {
		t.Helper()
		models, err := ListModels(context.Background(), provider, server.URL+"/"+provider, "fixture")
		if err != nil || len(models) != want {
			t.Fatalf("%s models = %v, err = %v", provider, models, err)
		}
		return models
	}
	if m := list("deepseek", 1)[0]; m.ContextWindow != 1024 || !slices.Contains(m.InputModalities, "image") || m.Effort.Default != "high" {
		t.Fatalf("deepseek model = %+v", m)
	}
	if ms := list("gemini", 2); ms[1].ID != "beta-next" || ms[0].MaxInputTokens != 1000 || len(ms[0].InputModalities) != 0 {
		t.Fatalf("gemini models = %+v", ms)
	}
	if m := list("anthropic", 1)[0]; m.ImageInput == nil || !*m.ImageInput || m.PDFInput == nil || *m.PDFInput || m.MaxOutputTokens != 200 {
		t.Fatalf("anthropic model = %+v", m)
	}
	if m := list("openrouter", 1)[0]; m.ContextWindow != 300 || m.MaxOutputTokens != 30 || !slices.Contains(m.InputModalities, "audio") {
		t.Fatalf("openrouter model = %+v", m)
	}
	xai := list("xai", 3)
	if m := xai[0]; m.ID != "grok-fixture" || !slices.Equal(m.Aliases, []string{"grok-fixture-latest"}) ||
		!slices.Contains(m.InputModalities, "image") || !slices.Equal(m.OutputModalities, []string{"text"}) ||
		m.Effort == nil || m.Effort.Default != "high" || !slices.Equal(m.Effort.Levels, []string{"low", "high"}) || m.ContextWindow != 500_000 {
		t.Fatalf("xAI model = %+v", m)
	}
	if xai[1].ContextWindow != 98_304 || xai[2].ContextWindow != 0 {
		t.Fatalf("xAI primary and missing context lengths = %d and %d", xai[1].ContextWindow, xai[2].ContextWindow)
	}
}

func TestXAIContextInventoryIsOptionalAndFetchedInParallel(t *testing.T) {
	inventoryStarted := make(chan struct{})
	languageStarted := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			close(inventoryStarted)
			select {
			case <-languageStarted:
				w.WriteHeader(http.StatusServiceUnavailable)
			case <-r.Context().Done():
			}
		case "/v1/language-models":
			close(languageStarted)
			select {
			case <-inventoryStarted:
				fmt.Fprint(w, `{"models":[{"id":"grok-vision","input_modalities":["text","image"],"long_context_threshold":128000}]}`)
			case <-r.Context().Done():
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	models, err := ListModels(ctx, "xai", server.URL+"/v1", "fixture")
	if err != nil || len(models) != 1 || models[0].ID != "grok-vision" || models[0].ContextWindow != 0 || CatalogVisionMode(models[0]) != "enabled" {
		t.Fatalf("language models were lost after context inventory failed: %+v (%v)", models, err)
	}
}

func fakeDeepSeek(t *testing.T, base string) *DeepSeek {
	t.Helper()
	c, err := newClient("deepseek", base, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	return &DeepSeek{c}
}

func checkRequest(t *testing.T, req *http.Request, path string) {
	t.Helper()
	if req.Method != http.MethodPost || !strings.HasPrefix(req.URL.Path, path) {
		t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
	}
	checkAuth(t, req, "Authorization", "Bearer fixture")
}

func checkAuth(t *testing.T, req *http.Request, header, want string) {
	t.Helper()
	if req.Header.Get(header) != want {
		t.Errorf("invalid %s header", header)
	}
}
