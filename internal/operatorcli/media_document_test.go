package operatorcli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
)

func TestMediaOCRSummaryKeepsPageReferencesAndAcknowledgesPartialText(t *testing.T) {
	useTemporaryPrivacyHome(t)
	var writes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writes.Add(1)
		var payload struct {
			Model    string
			Messages []struct{ Content string }
			Tools    json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.Messages) != 2 {
			t.Error("expected a summary request with plain text evidence")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		content := payload.Messages[1].Content
		if payload.Model != "primary-test" || r.Header.Get("Authorization") != "Bearer primary-fixture-key" || len(payload.Tools) != 0 {
			t.Error("OCR synthesis did not use the configured tool-free primary")
		}
		for _, want := range []string{`"page":1`, `"page":3`, `"partial":true`, "Maintenance", "Jordan", "提取待办"} {
			if !strings.Contains(content, want) {
				t.Errorf("expected %q in OCR evidence", want)
			}
		}
		for _, unwanted := range []string{"layout-fixture-id", "<｜box｜>", "[[90,12,75,44]]", "<｜ref｜>"} {
			if strings.Contains(content, unwanted) {
				t.Errorf("OCR evidence exposed metadata %q", unwanted)
			}
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"Jordan 周五验证恢复。见第 3 页。"}}]}`))
	}))
	t.Cleanup(server.Close)
	primary := config.Config{Provider: "custom", APIProtocol: "openai_chat", ApiURL: server.URL, ApiKey: "primary-fixture-key", ModelName: "primary-test"}
	document := json.RawMessage(`{"id":"layout-fixture-id","pages":[{"index":0,"text":"<｜ref｜>Maintenance<｜/ref｜><｜box｜>[[90,12,75,44]]<｜/box｜>","finish_reason":"stop"},{"index":1,"text":""},{"index":2,"text":"Jordan verifies the backup on Friday.","finish_reason":"length"}]}`)
	input := operatorInput{sent: "提取待办"}
	result, err := summarizeMediaOCR(t.Context(), primary, input, document, true)
	if err != nil || !strings.Contains(result.display, "OCR 整理 · 主模型 primary-test") || !strings.Contains(result.narration, "第 3 页") || !strings.Contains(result.narration, "2/3 页") {
		t.Fatalf("unexpected partial OCR summary %+v, %v", result, err)
	}
	if _, err := summarizeMediaOCR(t.Context(), primary, input, json.RawMessage(`{"pages":[{"text":"  "}]}`), false); err == nil {
		t.Fatal("empty OCR evidence was accepted")
	}
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	if _, err := summarizeMediaOCR(t.Context(), primary, input, document, false); err == nil || writes.Load() != 1 {
		t.Fatal("OCR text was forwarded after privacy mode changed")
	}
}

func TestMediaOCRSummaryRequiresTheSelectedDocument(t *testing.T) {
	const request = "用 ./inspection.pdf 整理待办。"
	plan, err := decodeMediaDecision(`{"action":"ocr_summary","input":"./inspection.pdf","reasoning":"low"}`, request, false)
	if err != nil || plan.Input != "./inspection.pdf" {
		t.Fatalf("explicit file was rejected: %v", err)
	}
	if _, err := decodeMediaDecision(`{"action":"ocr_summary","input":"./other.pdf"}`, request, false); err == nil {
		t.Fatal("the model was allowed to choose another document")
	}
	if _, err := decodeMediaDecision(`{"action":"ocr_summary","input":"./inspection.pdf"}`, request, true); err == nil {
		t.Fatal("a path was used in place of the user's attachment")
	}
}
