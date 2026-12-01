package operatorcli

import (
	"ai-edr/internal/modelservice"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ai-edr/internal/analyzer"
	"ai-edr/internal/config"
)

func TestMediaPlanUsesVerbatimCompleteLocalPath(t *testing.T) {
	const utterance = "请识别 ./samples/ports.pdf 里的文字"
	if plan, err := decodeMediaDecision(`{"action":"ocr","input":"./samples/ports.pdf"}`, utterance, false); err != nil || plan.Action != "ocr" {
		t.Fatalf("explicit file was not accepted: %v", err)
	}
	if plan, err := decodeMediaDecision(`{"action":"ocr_summary","input":"./截图 01.png"}`, "整理「./截图 01.png」里的文字", false); err != nil || plan.Input != "./截图 01.png" {
		t.Fatalf("path quoted with CJK punctuation was not accepted: %v", err)
	}
	for _, reply := range []string{
		`{"action":"ocr","input":"/samples/ports.pdf"}`,
		`{"action":"ocr","input":"./samples"}`,
		`{"action":"ocr","input":"secrets.pdf"}`,
		`{"action":"ocr","input":"./samples/ports.pdf","next_action":"search"}`,
		`{"action":"ocr","input":"./samples/ports.pdf","reasoning":"high"}`,
		`{"action":"ocr","input":"./samples/ports.pdf"}{"action":"catalog"}`,
	} {
		if _, err := decodeMediaDecision(reply, utterance, false); err == nil {
			t.Errorf("unexpected media decision accepted: %s", reply)
		}
	}
}

func TestMediaTranscriptSummaryRequiresAnExplicitRecording(t *testing.T) {
	const request = "根据 ./meeting.wav 整理会议结论和下一步。"
	plan, err := decodeMediaDecision(`{"action":"transcribe_summary","input":"./meeting.wav","reasoning":"low"}`, request, false)
	if err != nil || plan.Input != "./meeting.wav" || plan.Reasoning != "low" {
		t.Fatalf("explicit recording was rejected: %+v, %v", plan, err)
	}
	if _, err := decodeMediaDecision(`{"action":"transcribe_summary","input":"./other.wav"}`, request, false); err == nil {
		t.Fatal("the model was allowed to choose a different recording")
	}
}

func TestMediaSpeechUsesOnlyAnExplicitSourceAndSupportedAudioOptions(t *testing.T) {
	const request = "请用暗潮把 ./handover.md 朗读为 PCM 文件。"
	plan, err := decodeMediaDecision(`{"action":"speak_file","input":"./handover.md","voice":"tide","format":"pcm"}`, request, false)
	if err != nil || plan.Input != "./handover.md" || plan.Voice != "tide" || plan.Format != "pcm" {
		t.Fatalf("explicit speech request was rejected: %+v, %v", plan, err)
	}
	for _, reply := range []string{
		`{"action":"speak_file","input":"./private.md","voice":"tide"}`,
		`{"action":"speak_file","input":"./handover.md","voice":"custom"}`,
		`{"action":"speak_file","input":"./handover.md","format":"mp3"}`,
		`{"action":"current_model","voice":"tide"}`,
		`{"action":"podcast","rate":1.5}`,
	} {
		if _, err := decodeMediaDecision(reply, request, false); err == nil {
			t.Errorf("unexpected speech decision accepted: %s", reply)
		}
	}
}

func TestWebNarrationRequiresAnExplicitSummaryWithValidAudioOptions(t *testing.T) {
	const utterance = "阅读 https://example.com/ 后把摘要用女声朗读并输出 WAV。"
	plan, err := decodeMediaDecision(`{"action":"fetch_summary","input":"https://example.com/","narrate":true,"voice":"stella","format":"wav"}`, utterance, false)
	if err != nil || !plan.Narrate || plan.Voice != "stella" || plan.Format != "wav" {
		t.Fatalf("web narration request was rejected: %+v, %v", plan, err)
	}
	for _, reply := range []string{
		`{"action":"fetch","input":"https://example.com/","narrate":true}`,
		`{"action":"fetch_summary","input":"https://example.com/","voice":"stella"}`,
		`{"action":"fetch_summary","input":"https://example.net/","narrate":true}`,
		`{"action":"fetch_summary","input":"https://example.com/","narrate":true,"format":"mp3"}`,
	} {
		if _, err := decodeMediaDecision(reply, utterance, false); err == nil {
			t.Errorf("unexpected narration decision accepted: %s", reply)
		}
	}
}

func TestMediaNarrationAcceptsAnAttachedSummaryAndRejectsRawRecognition(t *testing.T) {
	plan, err := decodeMediaDecision(`{"action":"ocr_summary","narrate":true,"voice":"tide"}`, "把附图里的待办整理成语音。", true)
	if err != nil || !plan.Narrate || plan.Input != "" || plan.Voice != "tide" {
		t.Fatalf("attached summary narration rejected: %+v, %v", plan, err)
	}
	if _, err := decodeMediaDecision(`{"action":"transcribe","input":"./meeting.wav","narrate":true}`, "请转写 ./meeting.wav", false); err == nil {
		t.Fatal("the raw transcription must not start narration")
	}
}

func TestMediaPlanCanOnlyUseTheSuppliedAttachment(t *testing.T) {
	const prompt = "请逐字转录附件里的内容。"
	const reply = `{"action":"ocr"}`
	if plan, err := decodeMediaDecision(reply, prompt, true); err != nil || plan.Action != "ocr" {
		t.Fatalf("selected attachment was rejected: %v", err)
	}
	if _, err := decodeMediaDecision(reply, prompt, false); err == nil {
		t.Fatal("accepted an empty image source without an attachment")
	}
	if _, err := decodeMediaDecision(`{"action":"ocr","input":"./other.png"}`, prompt+" 可以参照 ./other.png", true); err == nil {
		t.Fatal("the model was allowed to replace the chosen attachment")
	}
}

func TestMediaPlanRequiresExplicitCatalogID(t *testing.T) {
	const utterance = "请问org/model-v4.1支持哪些输入？"
	if _, err := decodeMediaDecision(`{"action":"primary_catalog","input":"org/model-v4.1"}`, utterance, false); err != nil {
		t.Fatalf("explicit model ID was rejected: %v", err)
	}
	for _, reply := range []string{
		`{"action":"primary_catalog","input":"org/model-v4"}`,
		`{"action":"primary_catalog","input":"model-v4.1"}`,
		`{"action":"primary_catalog","input":"org/model-v4.2"}`,
		`{"action":"current_model","input":"org/model-v4.1"}`,
	} {
		if _, err := decodeMediaDecision(reply, utterance, false); err == nil {
			t.Errorf("unexpected catalog decision accepted: %s", reply)
		}
	}
}

func TestMediaCurrentModelUsesPrimaryCatalogWithoutExtensionKey(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var catalogCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer primary-test-key" {
			t.Error("expected the configured primary model credential")
		}
		switch r.URL.Path {
		case "/tenant/chat/completions":
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"action":"current_model"}`}}}})
		case "/tenant/models":
			catalogCalls.Add(1)
			_, _ = w.Write([]byte(`{"data":[{"id":"account-private-model","context_window":65536,"input_modalities":["text","image"],"effort":{"supported_levels":["low","high"],"default_level":"high"}}]}`))
		default:
			t.Errorf("unexpected provider request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	cfg := config.Config{Provider: "custom", APIProtocol: "openai_chat", ModelName: "account-private-model", ApiURL: server.URL + "/tenant", ApiKey: "primary-test-key"}
	result, err := RunMediaRequest(t.Context(), cfg, "在这段对话背后工作的模型有多大窗口？", time.Now())
	if err != nil || catalogCalls.Load() != 1 {
		t.Fatalf("primary catalog was not read once: %v, %d", err, catalogCalls.Load())
	}
	for _, want := range []string{"模型实时能力 · custom / account-private-model", "65536 tokens", "支持图像输入", "思考档位 low, high", "默认思考 high"} {
		if !strings.Contains(result, want) {
			t.Errorf("result %q did not contain %q", result, want)
		}
	}
}

func TestMediaReasoningRespectsPrimaryPreference(t *testing.T) {
	base := config.Config{Provider: "deepseek", ThinkingMode: "auto", ReasoningEffort: "auto"}
	if got := mediaReasoning(base, "high"); got.ThinkingMode != "enabled" || got.ReasoningEffort != "high" {
		t.Fatalf("automatic mode did not use the estimated depth: %q, %q", got.ThinkingMode, got.ReasoningEffort)
	}
	base.ThinkingMode = "enabled"
	plan, err := decodeMediaDecision(`{"action":"describe_image","reasoning":"max"}`, "请使用最高思考强度解释附件", true)
	if err != nil || mediaReasoning(base, plan.Reasoning).EffectiveReasoningEffort() != "max" {
		t.Fatalf("explicitly enabled thinking with automatic effort did not use max: %+v, %v", plan, err)
	}
	base.ReasoningEffort = "low"
	if got := mediaReasoning(base, "max"); got.EffectiveReasoningEffort() != "low" {
		t.Fatal("media request overrode the pinned effort")
	}
	base.ReasoningEffort = "auto"
	base.ThinkingMode = "disabled"
	if got := mediaReasoning(base, "high"); got.ThinkingMode != "disabled" || got.ReasoningEffort != "auto" {
		t.Fatal("media request overrode explicitly disabled thinking")
	}
}

func TestMediaImageIgnoresAdvisoryReasoningProse(t *testing.T) {
	const input = `{"action":"describe_image","input":"./test.png","reasoning":"需要解释画面内容，建议使用 high"}`
	plan, err := decodeMediaDecision(input, "请查看 ./test.png 并描述它。", false)
	if err != nil || plan.Action != "describe_image" || plan.Input != "./test.png" || plan.Reasoning != "" {
		t.Fatalf("a valid request should use default reasoning: %+v, %v", plan, err)
	}
}

func TestMediaImagePrefersPrimaryWithoutExtensionKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	path := filepath.Join(home, "fixture.png")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	description, err := json.Marshal(mediaDecision{Action: "describe_image", Input: path})
	if err != nil {
		t.Fatal(err)
	}
	var catalogCalls atomic.Int32
	var chatCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer primary-test-key" {
			t.Error("catalog and chat must use the configured primary credential")
		}
		if r.Method == http.MethodGet {
			catalogCalls.Add(1)
			if r.URL.Path != "/workspace/v1/models" {
				t.Error("catalog did not preserve the configured path")
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"account-private-model","input_modalities":["text","image"]}]}`))
			return
		}
		var body map[string]json.RawMessage
		chatCalls.Add(1)
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("invalid model JSON: %v", err)
			return
		}
		if string(body["model"]) != `"account-private-model"` || len(body["tools"]) != 0 {
			t.Error("expected only the configured primary model and credentials")
		}
		messages := string(body["messages"])
		text := string(description)
		switch {
		case strings.Contains(messages, "本次请求附带一张"):
			text = `{"action":"ocr"}`
		case strings.Contains(messages, "逐字转录所附图片"):
			if !strings.Contains(messages, "data:image/png;base64,") || strings.Contains(messages, path) {
				t.Error("expected the image bytes without the local path")
			}
			text = "已识别附件中的测试文字。"
		case strings.Contains(messages, "data:image/png;base64,"):
			text = "主模型看到了测试图。"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": text}}}})
	}))
	t.Cleanup(server.Close)
	cfg := config.Config{
		Provider: "custom", APIProtocol: "openai_chat", ModelName: "account-private-model", ApiURL: server.URL + "/workspace/v1",
		ApiKey: "primary-test-key", VisionMode: "auto",
		DeepSeekTools: config.DeepSeekToolsConfig{Enabled: false, APIKey: "unused-external-test-key"},
	}
	result, err := RunMediaRequest(t.Context(), cfg, "请分析 \""+path+"\" 中的内容。", time.Now())
	if err != nil || !strings.Contains(result, "图片分析 · 主模型 account-private-model\n主模型看到了测试图。") {
		t.Fatalf("primary image analysis was not used: %q, %v", result, err)
	}
	if catalogCalls.Load() != 1 || cfg.VisionMode != "auto" {
		t.Fatal("image capability was not checked once without changing the saved mode")
	}
	attachment, err := analyzer.PrepareImageAttachment(path)
	if err != nil {
		t.Fatal(err)
	}
	const prompt = "请逐字转录这张截图。"
	result, err = RunMediaRequest(t.Context(), cfg, prompt, time.Now(), attachment)
	if err != nil || !strings.Contains(result, "图片文字识别 · 主模型 account-private-model\n已识别附件中的测试文字。") {
		t.Fatalf("attached OCR did not use the vision-capable primary: %q, %v", result, err)
	}
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	beforeChat, beforeCatalog := chatCalls.Load(), catalogCalls.Load()
	_, err = RunMediaRequest(t.Context(), cfg, "", time.Now(), attachment)
	if err == nil || !strings.Contains(err.Error(), "智能脱敏已开启") || beforeChat != chatCalls.Load() || beforeCatalog != catalogCalls.Load() {
		t.Fatalf("private image request did not stop before contacting the provider: %v", err)
	}
}

func TestVisionCatalogTakesPriorityOverAliasHint(t *testing.T) {
	const modelID = "text-only-with-vision-in-alias"
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/models" {
			t.Error("expected the active LM Studio catalog")
		}
		_, _ = w.Write([]byte(`{"models":[{"type":"llm","key":"text-only","capabilities":{"vision":false},"loaded_instances":[{"id":"` + modelID + `"}]}]}`))
	}))
	t.Cleanup(server.Close)
	cfg := config.Config{Provider: "lmstudio", APIProtocol: "openai_chat", ApiURL: server.URL + "/v1", ModelName: modelID, VisionMode: "auto"}
	if !cfg.EffectiveModelCapabilities().SupportsVision {
		t.Fatal("fixture alias must have a misleading name")
	}
	if got := confirmPrimaryVision(t.Context(), cfg); got.VisionMode != "disabled" {
		t.Fatalf("catalog capability did not take priority: mode = %q", got.VisionMode)
	}
	cfg.VisionMode = "enabled"
	if got := confirmPrimaryVision(t.Context(), cfg); got.VisionMode != "enabled" || requests.Load() != 1 {
		t.Fatal("catalog query replaced an explicit preference")
	}
}

func TestTodayPodcastUsesFinishedReports(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("reports", 0700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"report_20261126_103000.md":   "# Title\nRaw steps\n## 最终结论\nPort up.",
		"report_20261126_103000_2.md": "# Title\nRaw steps\n## 最终结论\nNo loss.",
		"report_20261126_153000.md":   "# In progress\nNew changes underway.",
		"report_20261125_103000.md":   "# Title\n## 最终结论\nYesterday only.",
	} {
		if err := os.WriteFile(filepath.Join("reports", name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 11, 26, 17, 0, 0, 0, time.UTC)
	text, err := readTodayReports(now)
	if err != nil || !strings.Contains(text, "Port up.") || !strings.Contains(text, "No loss.") {
		t.Fatalf("failed to gather today's conclusions: %v", err)
	}
	for _, unexpected := range []string{"Raw steps", "New changes", "Yesterday"} {
		if strings.Contains(text, unexpected) {
			t.Errorf("unexpected report content %q", unexpected)
		}
	}
}
