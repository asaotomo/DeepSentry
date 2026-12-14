package operatorcli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ai-edr/internal/analyzer"
	"ai-edr/internal/config"
	"ai-edr/internal/harness"
	"ai-edr/internal/modelservice"
	"ai-edr/internal/testutil"
	"ai-edr/internal/tools"
	"github.com/spf13/viper"
)

func liveSettingsProfile(t *testing.T) config.Config {
	t.Helper()
	cfg := testutil.DeepSeekLiveConfig(t)
	useTemporaryPrivacyHome(t)
	viper.Reset()
	previous := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = previous; viper.Reset() })
	// Credentials stay in the supplied in-memory snapshot, never this file.
	profile := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(profile, []byte("provider: deepseek\napi_url: https://api.deepseek.com\napi_key: none\napi_protocol: openai_chat\nmodel_name: "+cfg.ModelName+"\nllm_timeout_sec: 90\nterminal_theme: dark\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := config.InitConfig(profile); err != nil {
		t.Fatal(err)
	}
	config.GlobalConfig = cfg
	return cfg
}

func TestDeepSeekLiveSettingsSemantics(t *testing.T) {
	cfg := liveSettingsProfile(t)
	for _, tc := range []struct{ text, action string }{
		{"以后等模型三分钟再超时", "set_llm_timeout"},
		{"今后 EDGE- 加四位数字这种设备标签也遮住，标成 边缘设备", "remember_pattern"},
		{"设备标签的替代标签改成 设备记录", "set_pattern_label"},
		{"有人说“开启智能脱敏”，这句话是什么意思？请解释，不要修改设置", "unsupported"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			d, err := InterpretSettings(t.Context(), cfg, tc.text)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("model action=%s", d.Action)
			if d.Action != tc.action {
				t.Fatalf("unexpected semantic decision: %s", d.Action)
			}
			if d.Action != "unsupported" {
				raw, _ := json.Marshal(d)
				if _, err := ExecuteSettings(t.Context(), cfg, tc.text, string(raw)); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	rules, err := modelservice.LoadPatternRules()
	if err != nil || len(rules) != 1 || rules[0].Label != "设备记录" {
		t.Fatalf("model changes not persisted correctly: %v", err)
	}
	if got := config.OperatorRuntimeSnapshot(cfg).LLMTimeoutSec; got != 180 {
		t.Fatalf("timeout snapshot=%d", got)
	}
}

func TestDeepSeekLiveGeneratedFormatHasScopeAndValidation(t *testing.T) {
	cfg := liveSettingsProfile(t)
	cfg.ThinkingMode, cfg.ReasoningEffort, cfg.ReservedOutputTokens = "enabled", "low", 8192
	d, err := InterpretSettings(t.Context(), cfg, "增加一个车牌号的脱敏规则")
	if err != nil {
		t.Fatal(err)
	}
	if d.Action != "remember_pattern" || d.PatternRule == nil {
		t.Fatalf("expected model-generated format, action=%s question=%s", d.Action, d.Question)
	}
	if err := validateGeneratedPatternTests(*d.PatternRule); err != nil {
		t.Fatal(err)
	}
	text, _, err := ApplyPrivacySetting(d)
	if err != nil || !strings.Contains(text, "生成来源：当前主模型") || !strings.Contains(text, "适用范围") {
		t.Fatal("model generation/validation result missing")
	}
	t.Logf("model-generated scope=%s positive_cases=%d negative_cases=%d", d.PatternRule.Scope, len(d.PatternRule.Samples), len(d.PatternRule.NonMatches))
	clarify, err := InterpretSettings(t.Context(), cfg, "增加一种我们公司自创的火星内部编号脱敏规则，但我还没告诉你格式")
	if err != nil || clarify.Action != "clarify" || strings.TrimSpace(clarify.Question) == "" {
		t.Fatalf("unknown custom format was invented instead of clarified: action=%s err=%v", clarify.Action, err)
	}
}

func TestDeepSeekLiveSettingsAddsSSHConfiguration(t *testing.T) {
	cfg := liveSettingsProfile(t)
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	const request = "帮我增加对服务器的 SSH 配置管理：192.0.2.77:2222 root/fixture-ssh-password。只保存配置，不发起连接。"
	d, err := InterpretSettings(t.Context(), cfg, request)
	if err != nil || d.Action != "config_patch" {
		t.Fatalf("SSH configuration was not sent through the full settings contract: action=%s err=%v", d.Action, err)
	}
	text, err := ApplyOperatorSetting(cfg, d)
	if err != nil || strings.Contains(text, "fixture-ssh-password") || !strings.Contains(text, "已保存") {
		t.Fatal("SSH save failed or exposed credential")
	}
	data, err := os.ReadFile(viper.ConfigFileUsed())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "192.0.2.77:2222") || !strings.Contains(string(data), "fixture-ssh-password") {
		t.Fatal("saved SSH fields did not match the natural-language request")
	}
	if config.GlobalConfig.SSHHost != "" {
		t.Fatal("saving SSH configuration switched the current local target")
	}
	t.Log("real primary model produced and saved SSH fields; password absent from result; active session unchanged")
}

func TestDeepSeekLiveSettingsLeavesFleetForLocalMode(t *testing.T) {
	for _, request := range []string{"移除fleet 改为本地模式", "改为local模式", "不要再集中管理服务器了，后续只在当前电脑执行"} {
		t.Run(request, func(t *testing.T) {
			cfg := liveSettingsProfile(t)
			cfg.TargetProtocol = "local"
			cfg.Targets = []config.TargetConfig{{Name: "fixture-server", Protocol: "ssh", Host: "192.0.2.77:22"}}
			config.GlobalConfig = cfg
			path := viper.ConfigFileUsed()
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			data = append(data, []byte("target_protocol: local\ntargets:\n  - name: fixture-server\n    protocol: ssh\n    host: 192.0.2.77:22\n")...)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if err := modelservice.SavePrivacyPreference(true); err != nil {
				t.Fatal(err)
			}
			d, err := InterpretSettings(t.Context(), cfg, request)
			if err != nil || d.Action != "config_patch" {
				t.Fatalf("clear mode-switch request was not understood: action=%s err=%v", d.Action, err)
			}
			result, err := ApplyOperatorSetting(cfg, d)
			if err != nil || !strings.Contains(result, "待热切换：本地模式") {
				t.Fatalf("mode switch not saved or activation unclear: %s %v", result, err)
			}
			if err := viper.ReadInConfig(); err != nil {
				t.Fatal(err)
			}
			if viper.GetString("target_protocol") != "local" || len(viper.Get("targets").([]interface{})) != 0 || len(config.GlobalConfig.Targets) != 1 {
				t.Fatal("saved Fleet state remained active or live session was silently replaced")
			}
		})
	}
}

func TestDeepSeekLivePrimaryAgentChangesSettings(t *testing.T) {
	cfg := liveSettingsProfile(t)
	const request = "把界面调亮一点，以后都用浅色主题"
	history := []analyzer.Message{{Role: "user", Content: request}}
	agent := &harness.DeepAgent{UseNativeTools: true}
	applied := false
	for step := 0; step < 4; step++ {
		prompt := agent.BuildSystemPromptForTask("", &history)
		response, err := analyzer.RunAgentStepWithOptions(analyzer.StepOptions{Context: t.Context(), History: &history, ExtraPrompt: prompt, UseNativeTools: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("step=%d action=%s tool=%s", step+1, response.Action, response.ToolName)
		if response.Action == "finish" || response.IsFinished {
			if !applied {
				t.Fatal("agent claimed completion without applying the setting")
			}
			break
		}
		if response.Action != "tool" {
			t.Fatalf("unexpected agent action: %s", response.Action)
		}
		var output string
		switch response.ToolName {
		case "tool_catalog":
			output = tools.FormatToolHelp("settings_apply")
		case "settings_apply":
			output, err = ExecuteSettings(t.Context(), cfg, response.ToolArgs["request"], response.ToolArgs["decision"])
			applied = err == nil
		default:
			t.Fatalf("unexpected tool for local setting: %s", response.ToolName)
		}
		if err != nil {
			t.Fatal(err)
		}
		call := analyzer.ToolCall{ID: response.ToolCallID, Type: "function"}
		call.Function.Name = response.ToolName
		call.Function.Arguments = response.ToolCallArguments
		history = append(history, analyzer.Message{Role: "assistant", ToolCalls: []analyzer.ToolCall{call}}, analyzer.Message{Role: "tool", Name: response.ToolName, ToolCallID: call.ID, Content: output})
	}
	if !applied || config.OperatorRuntimeSnapshot(cfg).TerminalTheme != "light" {
		t.Fatal("natural-language setting was not applied")
	}
}

func TestDeepSeekLivePrivateQuestionAndMediaIntent(t *testing.T) {
	cfg := liveSettingsProfile(t)
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	answer, err := RunPrimaryQuestion(t.Context(), cfg, "请只原样回显这个地址：192.0.2.77")
	if err != nil || !strings.Contains(answer, "192.0.2.77") || strings.Contains(answer, "[[DS_") {
		t.Fatalf("private question roundtrip failed: %v", err)
	}
	text, err := RunMediaRequest(t.Context(), cfg, "查看当前主模型的上下文和图像能力", time.Now())
	if err != nil || strings.TrimSpace(text) == "" {
		t.Fatalf("media intent failed: %v", err)
	}
	t.Log("private question restored locally; media intent completed")
}

func TestDeepSeekLiveMediaSpeechAndSearch(t *testing.T) {
	cfg := liveSettingsProfile(t)
	t.Chdir(t.TempDir())
	cfg.DeepSeekTools = config.DeepSeekToolsConfig{Enabled: true, APIKey: cfg.ApiKey}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	text, err := RunMediaRequest(ctx, cfg, "请用海星音色把“深海哨兵，测试完成。”朗读为 WAV 文件", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob("reports/*.wav")
	if err != nil || len(files) != 1 {
		t.Fatalf("speech artifact missing: %v", err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil || len(data) < 44 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		t.Fatal("unplayable WAV artifact")
	}
	if !strings.Contains(text, filepath.Base(files[0])) {
		t.Fatal("media result did not link its actual file")
	}
	t.Logf("speech artifact verified: %d bytes", len(data))
	d, err := modelservice.NewDeepSeek(cfg.ApiKey)
	if err != nil {
		t.Fatal(err)
	}
	results, err := d.Search(ctx, "DeepSeek 官方 API 文档", 1, false)
	if err != nil || !json.Valid(results) {
		t.Fatalf("real extension search failed: %v", err)
	}
	t.Log("extension search returned valid JSON")
}

func TestDeepSeekLiveSettingsWorkflow(t *testing.T) {
	cfg := liveSettingsProfile(t)
	for _, tc := range []struct {
		text, action string
		want         map[string]string
	}{
		{"定时器在哪个时区、隔几秒检查一次？查一下配置文件，别改。", "config_get", map[string]string{"scheduler_timezone": "", "scheduler_interval_sec": ""}},
		{"帮我预览一下把手机发来的任务超时调成半小时，进度每隔一分钟报一次，先别落盘", "config_preview", map[string]string{"chat.task_timeout_sec": "1800", "chat.progress_interval_sec": "60"}},
		{"超时调长点", "clarify", nil},
		{"超时调长点\n用户补充（以本次修正为准）：说的是模型回复，改成四分钟。顺便把主任务的初始步数改成45，工作历史预算留24K。", "config_patch", map[string]string{"llm_timeout_sec": "240", "max_steps": "45", "history_budget_tokens": "24576"}},
	} {
		t.Run(tc.action, func(t *testing.T) {
			d, err := InterpretSettings(t.Context(), cfg, tc.text)
			if err != nil || d.Action != tc.action {
				t.Fatalf("action=%s err=%v", d.Action, err)
			}
			if d.Action == "clarify" && strings.TrimSpace(d.Question) == "" {
				t.Fatal("missing question")
			}
			got := map[string]string{}
			for _, p := range d.Paths {
				got[p] = ""
			}
			for k, v := range d.Changes {
				data, _ := json.Marshal(v)
				got[k] = string(data)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("unexpected field count %d, want %d", len(got), len(tc.want))
			}
			for field, v := range tc.want {
				if value, ok := got[field]; !ok || value != v {
					t.Fatalf("wrong setting %s", field)
				}
			}
			if _, err := executeSettingsDecision(t.Context(), cfg, d); err != nil {
				t.Fatal(err)
			}
		})
	}
}
