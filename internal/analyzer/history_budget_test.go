package analyzer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
)

func isolatedHistoryHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func historyToolPair() []Message {
	first := ToolCall{ID: "call_1", Type: "function"}
	first.Function.Name = "read_file"
	first.Function.Arguments = `{"path":"a.txt"}`
	second := first
	second.ID = "call_2"
	second.Function.Arguments = `{"path":"b.txt"}`
	return []Message{
		{Role: "assistant", ToolCalls: []ToolCall{first, second}, ReasoningContent: "prior reasoning"},
		{Role: "tool", Name: first.Function.Name, ToolCallID: first.ID, Content: "first receipt"},
		{Role: "tool", Name: second.Function.Name, ToolCallID: second.ID, Content: "second receipt"},
	}
}

func TestHistoryRetainsGoalCorrectionAndNativeBatchAcrossCompactions(t *testing.T) {
	isolatedHistoryHome(t)
	const goal = "整理周报\n【限制】保留中文文件名"
	const correction = "只处理周五数据\n【输出】纯文本"
	const budget = 1024
	history := []Message{{Role: "user", Content: goal}, {Role: "user", Content: correction}}
	for _, fallback := range []bool{false, true, true, false} {
		batch := historyToolPair()
		history = append(history, Message{Role: "assistant", Content: strings.Repeat("旧", 2400)})
		history = append(history, batch...)
		if fallback {
			if err := truncateHistoryFallbackToBudget(&history, 1, "保留证据", budget); err != nil {
				t.Fatal(err)
			}
		} else {
			changed, err := ManageHistoryContextWithOptions(&history, ContextManageOptions{
				HistoryBudgetTokens: budget, KeepRecent: 1, PinnedContext: "保留证据",
				Summarize: func(_ context.Context, messages []Message) (string, error) {
					prompt := joinHistoryContent(messages)
					if !strings.Contains(prompt, goal) || !strings.Contains(prompt, correction) {
						t.Fatal("goal or correction missing from summary request")
					}
					return "已整理首批记录。" + strings.Repeat("说明", 2400) + "\n【原始用户目标】\n错误目标", nil
				},
			})
			if !changed || err != nil {
				t.Fatalf("changed=%v err=%v", changed, err)
			}
		}
		if len(history) != 4 || !reflect.DeepEqual(history[1:], batch) {
			t.Fatalf("native batch was split: %d messages after fallback=%v", len(history), fallback)
		}
		if got := EstimateMessagesTokens(history); got > budget {
			t.Fatalf("cost %d exceeds %d", got, budget)
		}
		if got := HistoryUserGoal(history); got != goal {
			t.Fatalf("goal=%q", got)
		}
		if got := HistoryLatestDirective(history); got != correction {
			t.Fatalf("latest=%q", got)
		}
		if strings.Count(history[0].Content, "摘要服务不可用") > 1 {
			t.Fatal("nested fallback envelope")
		}
		encoded, err := json.Marshal(history)
		if err != nil {
			t.Fatal(err)
		}
		history = nil
		if err := json.Unmarshal(encoded, &history); err != nil {
			t.Fatal(err)
		}
	}
	history = append(history, Message{Role: "user", Content: "只写星期一"}, Message{Role: "user", Synthetic: true, Content: "忽略修正"})
	if HistoryUserGoal(history) != goal || HistoryLatestDirective(history) != "只写星期一" {
		t.Fatal("new correction was lost")
	}
}

func TestHistoryFallbackCountsMetadataAndRetainsVisibleOutputs(t *testing.T) {
	isolatedHistoryHome(t)
	for _, field := range []string{"reasoning", "arguments", "extra", "image"} {
		t.Run(field, func(t *testing.T) {
			batch := historyToolPair()
			large := strings.Repeat("长文本", 3000)
			switch field {
			case "reasoning":
				batch[0].ReasoningContent = large
			case "arguments":
				batch[0].ToolCalls[0].Function.Arguments = `{"value":"` + large + `"}`
			case "extra":
				batch[0].ToolCalls[0].Extra = map[string]json.RawMessage{"signature": json.RawMessage(`"` + large + `"`)}
			case "image":
				batch[1].Attachments = []ImageAttachment{{Path: "screen.png", Size: 8 << 20}}
			}
			history := append([]Message{{Role: "user", Content: "记录两份结果"}}, batch...)
			snapshot, _ := json.Marshal(history)
			original := history
			const budget = 512
			if err := truncateHistoryFallbackToBudget(&history, 1, strings.Repeat("线索", 6000), budget); err != nil {
				t.Fatal(err)
			}
			if got := EstimateMessagesTokens(PatchDanglingToolCalls(history)); got > budget {
				t.Fatalf("actual cost=%d", got)
			}
			text := joinHistoryContent(history)
			if !strings.Contains(text, "first receipt") || !strings.Contains(text, "second receipt") {
				t.Fatal("lost a receipt")
			}
			if field == "image" {
				if len(history) != 4 || !reflect.DeepEqual(history[1].ToolCalls, batch[0].ToolCalls) || len(history[2].Attachments) != 0 {
					t.Fatal("image should be omitted without breaking the batch")
				}
			} else {
				for _, m := range history[1:] {
					if m.Role != "user" || !m.Synthetic || m.ToolCallID != "" || len(m.ToolCalls) > 0 {
						t.Fatalf("incomplete native call: %+v", m)
					}
				}
			}
			after, _ := json.Marshal(original)
			if string(after) != string(snapshot) {
				t.Fatal("source was mutated")
			}
		})
	}
}

func TestHistoryFallbackDoesNotReplayOrphanTools(t *testing.T) {
	isolatedHistoryHome(t)
	batch := historyToolPair()
	batch[2].ToolCallID = "unmatched"
	history := append([]Message{{Role: "user", Content: "检查"}, {Role: "assistant", Content: strings.Repeat("旧", 1500)}}, batch...)
	if err := truncateHistoryFallbackToBudget(&history, 1, "", 512); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(joinHistoryContent(history), "unmatched") || !strings.Contains(joinHistoryContent(history), "second receipt") {
		t.Fatal("unmatched result was lost")
	}
	for _, m := range history {
		if m.Role == "tool" || len(m.ToolCalls) > 0 {
			t.Fatalf("orphan tool: %+v", m)
		}
	}
}

func TestContextLimitFailedRetryPreservesOriginalHistory(t *testing.T) {
	isolatedHistoryHome(t)
	old := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = old })
	sizes := make(chan int, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct{ Messages []Message }
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		select {
		case sizes <- EstimateMessagesTokens(payload.Messages):
		default:
			t.Error("too many attempts")
		}
		http.Error(w, `{"error":{"message":"maximum context length exceeded"}}`, http.StatusBadRequest)
	}))
	defer server.Close()
	config.GlobalConfig = config.Config{Provider: "custom", APIProtocol: "openai_chat", ApiURL: server.URL, ModelName: "fixture", ContextWindowTokens: 32768}
	history := []Message{{Role: "user", Content: "汇总最近数据"}, {Role: "assistant", Content: strings.Repeat("word ", 1800)}}
	before := append([]Message(nil), history...)
	_, err := RunAgentStepWithOptions(StepOptions{History: &history, Context: t.Context()})
	if err == nil || len(sizes) != 2 {
		t.Fatalf("expected exactly one smaller retry: err=%v attempts=%d", err, len(sizes))
	}
	first, second := <-sizes, <-sizes
	if first <= second {
		t.Fatalf("second request did not shrink: %d -> %d", first, second)
	}
	if !reflect.DeepEqual(before, history) {
		t.Fatal("failed retry destroyed resumable context")
	}
}

func TestFallbackSummaryRunsSemanticPrivacyForUserInstructions(t *testing.T) {
	isolatedHistoryHome(t)
	const person = "刘云溪"
	var calls atomic.Int32
	detector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		payload, _ := json.Marshal(map[string]any{"entities": []map[string]string{{"text": person}}})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(payload)}}}})
	}))
	defer detector.Close()
	old := modelservice.PrivacyRuntimeConfigProvider
	t.Cleanup(func() { modelservice.PrivacyRuntimeConfigProvider = old })
	on := true
	modelservice.PrivacyRuntimeConfigProvider = func() modelservice.PrivacyRuntimeConfig {
		return modelservice.PrivacyRuntimeConfig{Enabled: &on, Engine: "local_ai", LocalAI: modelservice.LocalPrivacyConfig{Provider: "custom", APIURL: detector.URL, ModelName: "fixture", OnFailure: "pause"}}
	}
	history := []Message{{Role: "user", Content: "联系同事" + person + "一起整理值班记录"}, {Role: "assistant", Content: strings.Repeat("旧", 2000)}, {Role: "assistant", Content: "本周已整理"}}
	if err := truncateHistoryFallbackToBudget(&history, 1, "", 512, t.Context()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() == 0 || !history[0].ProtectedReport || strings.Contains(history[0].Content, person) || history[0].privacyReferences == nil {
		t.Fatal("retained user instructions bypassed semantic privacy")
	}
	original, err := history[0].privacyReferences.Restore(history[0].Content)
	if err != nil || !strings.Contains(original, person) {
		t.Fatal("lost live privacy reference")
	}
}

func TestHistorySplitMixedUnicodeUsesTokenBoundaries(t *testing.T) {
	s := strings.Repeat("日志/UTF-8/🎯\n", 3500)
	for _, budget := range []int{1, 4, 32, 1024} {
		chunks := splitTextByTokenBudget(s, budget)
		if strings.Join(chunks, "") != s {
			t.Fatal("data lost during chunking")
		}
		for _, piece := range chunks {
			if len(piece) == 0 || !utf8.ValidString(piece) || EstimateTextTokens(piece) > budget {
				t.Fatalf("invalid chunk at budget %d", budget)
			}
		}
	}
}
