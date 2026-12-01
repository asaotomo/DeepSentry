package operatorcli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
)

func TestWebSummarySourcesAreBoundedAndTraceable(t *testing.T) {
	input, err := json.Marshal(map[string]any{"results": []map[string]string{
		{"url": "http://127.0.0.1/local", "summary": "skip this address"},
		{"url": "https://example.org/a", "summary": strings.Repeat("汉", 1500)},
		{"url": "https://example.org/a", "snippet": "skip this duplicate"},
		{"url": "https://example.org/b", "snippet": "use the snippet when no summary is present"},
		{"url": "https://example.org/c", "summary": "third usable result"},
		{"url": "https://example.org/d", "summary": "outside the result limit"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	sources, err := readWebMediaSources(input, "")
	if err != nil || len(sources) != 3 {
		t.Fatalf("expected three usable results: %v, %d", err, len(sources))
	}
	if sources[0].URL != "https://example.org/a" || sources[1].Text != "use the snippet when no summary is present" || sources[2].ID != 3 || sources[2].URL != "https://example.org/c" {
		t.Fatalf("incorrect source numbering or selection: %+v", sources)
	}
	if len(sources[0].Text) > 3600 || !utf8.ValidString(sources[0].Text) {
		t.Fatal("large excerpts must be limited at a UTF-8 boundary")
	}
}

func TestWebSummaryProtectsUserValuesAcrossEvidenceAndRestoration(t *testing.T) {
	const fixedSource, fixedAlias = "PRIVATE-FIXTURE-ASSET", "共享术语"
	const callerSecret = "caller-only-secret"
	aliases := []modelservice.AliasRule{{Source: fixedSource, Alias: fixedAlias}}
	mask := func(text string, prior *modelservice.Redactor) (string, *modelservice.Redactor, error) {
		r, err := modelservice.NewRedactor(nil, aliases...)
		if err != nil {
			return "", nil, err
		}
		masked, err := r.MaskWithPriorSecrets(text, prior, "fixture-primary-key")
		return masked, r, err
	}
	question, intent, err := mask("统计公开资料里的术语 "+fixedSource+`。备注 password="`+callerSecret+`"`, nil)
	if err != nil {
		t.Fatal(err)
	}
	placeholder := regexp.MustCompile(`\[\[DS_[0-9a-f]+_[0-9]+\]\]`)
	userAlias := placeholder.FindString(question)
	if userAlias == "" {
		t.Fatal("fixture should contain a generated placeholder")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct{ Role, Content string }
			Tools    []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Messages) != 2 || len(body.Tools) != 0 || r.Header.Get("Authorization") != "Bearer fixture-primary-key" {
			t.Error("summarization must be a tool-free request to the primary model")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		content := body.Messages[1].Content
		for _, protected := range []string{callerSecret, fixedSource, "fixture-primary-key", "https://example.org/reference"} {
			if strings.Contains(content, protected) {
				t.Error("sent a protected value or citation URL to the primary model")
			}
		}
		aliasesObserved := placeholder.FindAllString(content, -1)
		if len(aliasesObserved) != 3 || aliasesObserved[0] != userAlias || aliasesObserved[1] == userAlias || aliasesObserved[2] == userAlias {
			t.Error("expected distinct private markers for the caller and the webpage excerpts")
		}
		fmtText := "公开术语 " + fixedAlias + " [1]。用户标记 " + userAlias
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": fmtText}}}})
	}))
	t.Cleanup(server.Close)
	primary := config.Config{Provider: "custom", APIProtocol: "openai_chat", ApiURL: server.URL, ApiKey: "fixture-primary-key", ModelName: "primary-editor"}
	data := json.RawMessage(`{"results":[{"url":"https://example.org/reference","title":"公开资料","summary":"共享术语在网页出现。还出现 caller-only-secret 和 fixture-primary-key。"}]}`)
	input := operatorInput{sent: question, mask: mask, redactor: intent, private: true}
	summary, err := summarizeWebMedia(t.Context(), primary, input, "", data, true)
	if err != nil || !strings.Contains(summary.display, "公开术语 共享术语 [1]") || !strings.Contains(summary.display, "用户标记 "+callerSecret) || !strings.Contains(summary.display, "[1] https://example.org/reference") || strings.Contains(summary.display, fixedSource) {
		t.Fatalf("summary did not keep citations and local restoration separate: %q, %v", summary.display, err)
	}
	if !strings.Contains(summary.narration, userAlias) || strings.Contains(summary.narration, callerSecret) || strings.Contains(summary.narration, "[1]") || strings.Contains(summary.narration, "https://") {
		t.Fatalf("narration contains restored values or citations: %q", summary.narration)
	}
}
