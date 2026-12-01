package analyzer

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
)

func TestPrivacyAutomaticallyHandlesLongDenseAndImperfectDeviceEvidence(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, content, notice string }{
		{"legacy bytes", "rule: \xb0\xec\xb9\xab 192.0.2.77\n", "转换设备文本编码"},
		{"over four MiB", "BEGIN\n" + strings.Repeat("rule 办公访问 192.0.2.77\n", 190000) + "\nEND", "自动压缩"},
		{"too many matches", strings.Repeat("192.0.2.77 rule\n", 7000), "自动压缩"},
		{"incomplete log document", "```json\n{\"password\":{\"value\":\"fixture-secret\"", "整体保护"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			history := []Message{{Role: "user", Content: "只读检查设备策略，继续完成排查"}, {Role: "tool", Content: tc.content, ToolCallID: "call_fixture"}}
			protected, redactor, err := protectAgentMessages(config.Config{}, history)
			if err != nil {
				t.Fatalf("ordinary device evidence stopped the task: %v", err)
			}
			encoded, _ := json.Marshal(protected)
			if strings.Contains(string(encoded), "192.0.2.77") || strings.Contains(string(encoded), "fixture-secret") || !utf8.Valid(encoded) {
				t.Fatal("resilience sent unprotected or invalid text to the provider")
			}
			if !strings.Contains(redactor.Summary(), tc.notice) || history[1].Content != tc.content || !strings.Contains(string(encoded), history[0].Content) {
				t.Fatal("automatic preparation lost the user task, local evidence or explanation")
			}
		})
	}
}

func TestLocalActionRestoresNestedEscapedJSONAndKeepsMetadata(t *testing.T) {
	r, err := modelservice.NewRedactor(nil)
	if err != nil {
		t.Fatal(err)
	}
	const secret = "fixture-\"quoted\"-secret\nline"
	masked, err := r.MaskAgentText([]string{"192.0.2.77", secret}, []string{secret}, nil)
	if err != nil {
		t.Fatal(err)
	}
	inner, _ := json.Marshal(map[string]any{"password": masked[1], "host": masked[0]})
	args, _ := json.Marshal(map[string]any{"spec": string(inner)})
	response := AgentResponse{Action: "tool_batch", ReasoningContent: "inspect " + masked[0], NativeToolCalls: []NativeToolCall{{ID: "call_fixture", Name: "fixture", Arguments: string(args)}}}
	if err := restoreLocalAgentAction(&response, r); err != nil {
		t.Fatal(err)
	}
	var outer map[string]string
	var actual map[string]string
	if err := json.Unmarshal([]byte(response.NativeToolCalls[0].Arguments), &outer); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(outer["spec"]), &actual); err != nil || actual["password"] != secret || actual["host"] != "192.0.2.77" || response.NativeToolCalls[0].ID != "call_fixture" || response.ReasoningContent != "inspect 192.0.2.77" {
		t.Fatal("local restoration corrupted nested JSON, thinking references or protocol IDs")
	}
}

func TestPrivacyKeepsImagesLocalWithoutStoppingTextTask(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	history := []Message{{Role: "user", Content: "根据已有设备文字继续排查", Attachments: []ImageAttachment{{Path: "/local/private-screenshot.png"}}}}
	protected, r, err := protectAgentMessages(config.Config{}, history)
	if err != nil || MessagesHaveImages(protected) || !MessagesHaveImages(history) || !strings.Contains(r.Summary(), "图片保留在本机") || !strings.Contains(protected[len(protected)-1].Content, "不得声称已看过图片") {
		t.Fatal("private image blocked text work, leaked to provider or lost its evidence limitation")
	}
}
