package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ai-edr/internal/analyzer"
	"ai-edr/internal/builtin"
	"ai-edr/internal/executor"
	"ai-edr/internal/tools"
)

type privacyReleaseSink struct{ events []UIEvent }

func (s *privacyReleaseSink) Emit(event UIEvent) { s.events = append(s.events, event) }

func TestCommandStreamRedactsCredentialsBeforeUIReceivesThem(t *testing.T) {
	const password = "fixture-quote\"line\\尾段63-Z!"
	encoded, _ := json.Marshal(map[string]string{"password": password, "result": "observed"})
	path := filepath.Join(t.TempDir(), "evidence.txt")
	if err := os.WriteFile(path, append(encoded, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	sink := &privacyReleaseSink{}
	agent := &DeepAgent{State: NewAgentState(t.TempDir())}
	result, err := agent.handleExecute(&StepContext{Executor: &executor.LocalExecutor{}, UI: sink}, &AgentAction{Type: ActionExecute, Command: "cat '" + path + "'"})
	if err != nil || !strings.Contains(result.Output, "observed") {
		t.Fatal("command failed or lost its non-sensitive evidence")
	}
	if original, err := os.ReadFile(path); err != nil || !strings.Contains(string(original), "尾段63-Z!") {
		t.Fatal("redacting output modified the local evidence file")
	}
	streamed := false
	for _, event := range sink.events {
		if event.Kind == EventCommandOutput {
			streamed = true
			if strings.Contains(event.Message, "fixture-quote") || strings.Contains(event.Message, "尾段63-Z!") {
				t.Fatal("unprotected command output reached the UI")
			}
		}
	}
	if !streamed {
		t.Fatal("fixture did not exercise the real streaming path")
	}
}

func TestSettingsRetryReceivesOriginalUserCredentialSyntax(t *testing.T) {
	previous := builtin.SettingsExecutor
	t.Cleanup(func() { builtin.SettingsExecutor = previous })
	const original = `只保存 SSH，密码（以下 JSON 字符串解码后的值）："fixture-quote\"line\\尾段63-Z!"。不要连接。`
	const paraphrase = `只保存 SSH，密码为 fixture-quote\"line\\尾段63-Z!。`
	var actual string
	builtin.SettingsExecutor = func(_ context.Context, request, decision string) (string, error) {
		actual = request
		return "saved", nil
	}
	tools.ConfigureEnabled(nil, nil)
	history := []analyzer.Message{{Role: "user", Content: original}, {Role: "assistant", Content: paraphrase}}
	action := &AgentAction{Type: ActionTool, ToolName: "settings_apply", ToolArgs: map[string]string{"request": paraphrase}}
	_, handled, err := NewToolsMiddleware().HandleAction(&StepContext{History: &history}, action)
	if err != nil || !handled || actual != original {
		t.Fatal("settings execution received the model's paraphrase instead of the original credential syntax")
	}
	if action.ToolArgs["request"] != paraphrase {
		t.Fatal("canonical input mutated the recorded model action")
	}
}
