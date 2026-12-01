package modelservice

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func privacyDetectorFixture(t *testing.T, cfg PrivacyRuntimeConfig) {
	t.Helper()
	previous := PrivacyRuntimeConfigProvider
	PrivacyRuntimeConfigProvider = func() PrivacyRuntimeConfig { return cfg }
	t.Cleanup(func() { PrivacyRuntimeConfigProvider = previous })
	localPrivacyCache.Lock()
	clear(localPrivacyCache.values)
	localPrivacyCache.bytes = 0
	localPrivacyCache.Unlock()
}

func detectorReply(w http.ResponseWriter, entities any, ollama bool) {
	data, _ := json.Marshal(map[string]any{"entities": entities})
	message := map[string]string{"content": string(data)}
	if ollama {
		_ = json.NewEncoder(w).Encode(map[string]any{"message": message})
	} else {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": message}}})
	}
}

func TestLocalPrivacyRoundTripBatchesAndCaches(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		if req.URL.Path != "/v1/chat/completions" || req.Header.Get("Authorization") != "Bearer detector-only-key" {
			t.Error("wrong endpoint or independent auth")
		}
		var body struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if len(body.Messages) != 2 {
			t.Error("invalid message count")
			return
		}
		text := body.Messages[1].Content
		for _, secret := range []string{"123.123.123.123", "root", "123123", "detector-only-key"} {
			if strings.Contains(text, secret) {
				t.Error("regex-known credential reached semantic detector")
			}
		}
		detectorReply(w, []localPrivacyEntity{{Text: "张云帆"}, {Text: "北京市建国路18号"}, {Text: "模型编造的名字"}}, false)
	}))
	defer server.Close()
	privacyDetectorFixture(t, PrivacyRuntimeConfig{Engine: "local_ai", LocalAI: LocalPrivacyConfig{Provider: "custom", APIURL: server.URL, ModelName: "detector-fixture", APIKey: "detector-only-key"}})
	input := []string{"帮我配置SSH（123.123.123.123:22），账号密码（root/123123），联系人张云帆。", `{"note":"张云帆在北京市建国路18号","key_copy":"detector-only-key"}`}
	for attempt := 0; attempt < 2; attempt++ {
		r, _ := NewRedactor(nil)
		masked, err := r.WithContext(t.Context()).MaskAgentText(input, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"123.123.123.123", "root", "123123", "张云帆", "北京市建国路18号", "detector-only-key"} {
			if strings.Contains(strings.Join(masked, "\n"), secret) {
				t.Errorf("outbound contains private value %q", secret)
			}
		}
		if !json.Valid([]byte(masked[1])) {
			t.Fatal("JSON damaged")
		}
		for i := range masked {
			restored, err := r.Restore(masked[i])
			if err != nil || restored != input[i] {
				t.Fatal("byte-exact round trip failed", err)
			}
		}
		if _, exists := r.valueKind["模型编造的名字"]; exists {
			t.Fatal("invented entity accepted")
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("small JSON fields not batched/cached: calls=%d", calls.Load())
	}
}

func TestLocalPrivacyFailureAndCancellation(t *testing.T) {
	for _, policy := range []string{"rules", "pause"} {
		t.Run(policy, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
			defer server.Close()
			privacyDetectorFixture(t, PrivacyRuntimeConfig{Engine: "local_ai", LocalAI: LocalPrivacyConfig{APIURL: server.URL, ModelName: "fixture", OnFailure: policy}})
			r, _ := NewRedactor(nil)
			masked, err := r.WithContext(t.Context()).Mask("联系人张云帆，主机 192.0.2.7")
			if policy == "pause" {
				if err == nil {
					t.Fatal("pause policy sent request")
				}
				return
			}
			if err != nil || strings.Contains(masked, "192.0.2.7") || !strings.Contains(r.Summary(), "回退正则") {
				t.Fatal("rule fallback missing", err)
			}
		})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer server.Close()
	privacyDetectorFixture(t, PrivacyRuntimeConfig{Engine: "local_ai", LocalAI: LocalPrivacyConfig{APIURL: server.URL, ModelName: "fixture"}})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r, _ := NewRedactor(nil)
	start := time.Now()
	_, err := r.WithContext(ctx).Mask("联系人张云帆")
	if !errors.Is(err, context.Canceled) || time.Since(start) > time.Second {
		t.Fatal("cancellation ignored", err)
	}
}

func TestLocalPrivacyProviderEndpointsAndNoRedirect(t *testing.T) {
	for _, provider := range []string{"lmstudio", "ollama", "vllm", "custom"} {
		t.Run(provider, func(t *testing.T) {
			path := "/prefix/v1/chat/completions"
			if provider == "ollama" {
				path = "/prefix/api/chat"
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != path {
					t.Errorf("wrong path %s", r.URL.Path)
				}
				detectorReply(w, []localPrivacyEntity{}, provider == "ollama")
			}))
			defer server.Close()
			cfg := LocalPrivacyDefaults(LocalPrivacyConfig{Provider: provider, APIURL: server.URL + path, ModelName: "fixture"})
			if _, err := detectLocalPrivacy(t.Context(), cfg, "普通资料"); err != nil {
				t.Fatal(err)
			}
		})
	}
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1) }))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	_, err := detectLocalPrivacy(t.Context(), LocalPrivacyDefaults(LocalPrivacyConfig{APIURL: source.URL, ModelName: "fixture"}), "仅应留在配置接口的资料")
	if err == nil || redirected.Load() != 0 {
		t.Fatal("privacy detector followed a redirect")
	}
}

func TestLocalPrivacyRejectsInvalidConfigAndModelResponses(t *testing.T) {
	for _, local := range []LocalPrivacyConfig{{Provider: "remote"}, {Provider: "custom"}, {APIURL: "http://user:pass@localhost"}, {TimeoutSec: -1}, {MaxInputBytes: -1}, {OnFailure: "cloud"}, {ModelName: ""}} {
		if err := ValidatePrivacyRuntimeConfig(PrivacyRuntimeConfig{Engine: "local_ai", LocalAI: local}); err == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
}

func TestLocalPrivacyCatalogUsesNativeOllamaAndCompatibleModels(t *testing.T) {
	for _, provider := range []string{"ollama", "lmstudio"} {
		t.Run(provider, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if provider == "ollama" {
					if r.URL.Path != "/api/tags" {
						t.Error("wrong native catalog path")
					}
					_, _ = w.Write([]byte(`{"models":[{"name":"local-fixture:4b"}]}`))
				} else {
					if r.URL.Path != "/v1/models" {
						t.Error("wrong compatible catalog path")
					}
					_, _ = w.Write([]byte(`{"data":[{"id":"local-fixture-4b"}]}`))
				}
			}))
			defer server.Close()
			ids, err := LocalPrivacyModels(t.Context(), LocalPrivacyConfig{Provider: provider, APIURL: server.URL})
			if err != nil || len(ids) != 1 || !strings.HasPrefix(ids[0], "local-fixture") {
				t.Fatal("detector catalog not read", err)
			}
		})
	}
}
