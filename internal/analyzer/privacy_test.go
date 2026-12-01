package analyzer

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
)

func TestAgentPrivacyMasksToolHistoryAndReasoningWithoutMutatingHistory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	if _, err := modelservice.SaveAliasRule(modelservice.AliasRule{Source: "192.0.2.77", Alias: "198.51.100.40"}, false); err != nil {
		t.Fatal(err)
	}
	call := ToolCall{ID: "call-001", Type: "function"}
	call.Function.Name = "fixture"
	call.Extra = map[string]json.RawMessage{"provider_data": json.RawMessage(`{"credential":"known-credential-71","state":"opaque-provider-state"}`)}
	call.Function.Arguments = `{
  "address":"192.0.2.77",
  "password": {
    "value":"nested-secret"
  }
}`
	history := []Message{
		{Role: "user", Content: "Address 192.0.2.77 uses known-credential-71 and proxy-credential-71$."},
		{Role: "assistant", Content: "Check the stated details", ReasoningContent: "192.0.2.77 with known-credential-71", ToolCalls: []ToolCall{call}},
		{Role: "tool", Name: "fixture", ToolCallID: "call-001", Content: "address: 192.0.2.77\npassword: |\n  multiline secret\n  second line"},
	}
	protected, aliases, err := protectAgentMessages(config.Config{
		SSHPassword: "known-credential-71", ControllerProxy: "http://fixture:proxy-credential-71%24@127.0.0.1:8080",
	}, history)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := json.Marshal(protected)
	if err != nil {
		t.Fatal(err)
	}
	for _, sensitive := range []string{"192.0.2.77", "known-credential-71", "proxy-credential-71$", "multiline secret", "second line", "nested-secret"} {
		if strings.Contains(string(blob), sensitive) {
			t.Errorf("protected history exposed %q", sensitive)
		}
	}
	if got := strings.Count(string(blob), "198.51.100.40"); got != 5 || !aliases.ContainsAlias("198.51.100.40") {
		t.Fatalf("expected one configured alias across the fields and prompt, got %d uses", got)
	}
	if protected[2].ToolCalls[0].ID != "call-001" || !json.Valid([]byte(protected[2].ToolCalls[0].Function.Arguments)) || !reflect.DeepEqual(history[1].ToolCalls[0], call) {
		t.Fatal("masking changed protocol linkage or mutated local history")
	}
	if !strings.Contains(string(protected[2].ToolCalls[0].Extra["provider_data"]), "opaque-provider-state") {
		t.Fatal("masking lost unrelated provider metadata")
	}
}

func TestAgentPrivacyRestoresLocalFinalAndActionWithoutExposingOriginalToModel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	if _, err := modelservice.SaveAliasRule(modelservice.AliasRule{Source: "192.0.2.77", Alias: "198.51.100.40"}, false); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var payload struct {
			UserID   string `json:"user_id"`
			Messages []struct{ Content string }
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil || len(payload.Messages) < 2 {
			t.Error("expected a model request with protected messages")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		user := payload.Messages[len(payload.Messages)-1].Content
		if strings.Contains(user, "192.0.2.77") || !strings.Contains(user, "198.51.100.40") || payload.UserID != "" {
			t.Error("the request contained unprotected data or lost its configured alias")
		}
		var answer = `{"action":"finish","is_finished":true,"final_report":"Checked 198.51.100.40"}`
		if strings.Contains(user, "fixture action") {
			answer = `{"action":"write_file","path":"198.51.100.40","content":"sample"}`
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": answer}}}})
	}))
	t.Cleanup(server.Close)
	old := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = old })
	config.GlobalConfig = config.Config{Provider: "deepseek", ApiURL: server.URL, ModelName: "deepseek-v4-flash", UserID: "private-user-id"}
	history := []Message{{Role: "user", Content: "Produce a report about 192.0.2.77"}}
	local, err := RunAgentStepWithOptions(StepOptions{Context: t.Context(), History: &history, LocalFinalOutput: true})
	if err != nil || local.FinalReport != "Checked 198.51.100.40" || local.LocalFinalReport != "Checked 192.0.2.77" {
		t.Fatalf("unexpected private local output: %+v, %v", local, err)
	}
	if len(local.LocalPrivacyDetails) != 1 || local.LocalPrivacyDetails[0].Original != "192.0.2.77" || local.LocalPrivacyDetails[0].Replacement != "198.51.100.40" {
		t.Fatal("local mapping did not reflect the actual provider request")
	}
	encoded, err := json.Marshal(local)
	if err != nil || strings.Contains(string(encoded), "192.0.2.77") {
		t.Fatal("local mapping entered the serialized model response")
	}
	remote, err := RunAgentStepWithOptions(StepOptions{Context: t.Context(), History: &history})
	if err != nil || remote.FinalReport != local.FinalReport || remote.LocalFinalReport != "" || len(remote.LocalPrivacyDetails) != 0 {
		t.Fatalf("a regular result carried restored values: %+v, %v", remote, err)
	}
	history[0].Content = "fixture action 192.0.2.77"
	restored, err := RunAgentStepWithOptions(StepOptions{Context: t.Context(), History: &history, LocalFinalOutput: true})
	if err != nil || restored.Action != "write_file" || restored.Path != "192.0.2.77" {
		t.Fatal("known local value was blocked instead of restored for normal action validation")
	}
}

func TestPrivacyMasksSensitiveHistoryIdentifiersAndKeepsToolPairs(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	const password = "fixture-opaque-history-secret"
	const id = "call_" + password
	call := ToolCall{ID: id, Type: "function"}
	call.Function.Name = "fixture"
	call.Function.Arguments = `{}`
	history := []Message{
		{Role: "assistant", ID: "message_" + password, ToolCalls: []ToolCall{call}},
		{Role: "tool", Name: "fixture", ToolCallID: id, Content: "device is ready"},
	}
	masked, _, err := maskAgentMessages(config.Config{SSHPassword: password}, history)
	if err != nil {
		t.Fatal(err)
	}
	link := masked[0].ToolCalls[0].ID
	if masked[0].ID != "" || !strings.HasPrefix(link, "call_private_") || link != masked[1].ToolCallID || history[0].ToolCalls[0].ID != id {
		t.Fatal("the sensitive identifiers were not removed or the assistant/tool pairing changed")
	}
}

func TestPrivacyKeepsTheSameMaskedBodyAcrossModelFailover(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	const primaryKey, fallbackKey = "fixture-primary-credential", "fixture-fallback-credential"
	const identity, gateway = "fixture-user-identity", "fixture-gateway-credential"
	const prompt = "Device 192.0.2.87 with " + primaryKey + ", " + fallbackKey + ", " + identity + ", " + gateway
	bodies := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			User     string `json:"user"`
			UserID   string `json:"user_id"`
			Messages []struct{ Content string }
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || len(body.Messages) != 2 || body.User != "" || body.UserID != "" {
			t.Error("malformed privacy-protected request or forwarded user identifier")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		content := body.Messages[1].Content
		for _, secret := range []string{"192.0.2.87", primaryKey, fallbackKey, identity, gateway} {
			if strings.Contains(content, secret) {
				t.Error("a private value reached a model message")
			}
		}
		select {
		case bodies <- content:
		default:
			t.Error("unexpected extra model request")
		}
		switch req.URL.Path {
		case "/primary/chat/completions":
			if req.Header.Get("Authorization") != "Bearer "+primaryKey {
				t.Error("wrong primary model credential")
			}
			w.WriteHeader(http.StatusUnauthorized)
		case "/backup/chat/completions":
			if req.Header.Get("Authorization") != "Bearer "+fallbackKey {
				t.Error("wrong fallback model credential")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}}}})
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(server.Close)
	old := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = old })
	config.GlobalConfig = config.Config{
		Provider: "deepseek", APIProtocol: "openai_chat", ModelName: "deepseek-v4-flash", UserID: identity, EmailGatewayToken: gateway,
		ModelRouting: config.ModelRoutingConfig{FailoverOn: []string{"authentication"}},
		Models: []config.ModelConfig{
			{ID: "primary", Role: "primary", APIURL: server.URL + "/primary", APIKey: primaryKey},
			{ID: "backup", Role: "fallback", APIURL: server.URL + "/backup", APIKey: fallbackKey},
		},
	}
	result, err := callLLMWithUsageContext(t.Context(), []Message{{Role: "user", Content: prompt}}, false, nil, nil)
	if err != nil || result.ModelID != "backup" || result.Attempts != 2 || result.privacy == nil {
		t.Fatalf("failed to switch to the second model: %v", err)
	}
	if len(bodies) != 2 {
		t.Fatal("expected one request per model")
	}
	primaryBody, backupBody := <-bodies, <-bodies
	if primaryBody != backupBody {
		t.Fatal("the same mask was not used for both providers")
	}
	restored, err := result.privacy.Restore(result.Content)
	if err != nil || restored != prompt {
		t.Fatal("fallback output could not be reconstructed locally")
	}
}

func TestFinalReportReferencesAreProtectedAcrossFollowUps(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	const address, fixedAlias, ticket = "192.0.2.77", "198.51.100.40", "OPS-4182"
	if _, err := modelservice.SaveAliasRule(modelservice.AliasRule{Source: address, Alias: fixedAlias}, false); err != nil {
		t.Fatal(err)
	}
	pattern := modelservice.StoredPatternRule{Name: "工单", Pattern: `\bOPS-[0-9]{4}\b`, Label: "工单"}
	if _, err := modelservice.SavePatternRule(pattern, false); err != nil {
		t.Fatal(err)
	}
	first, mapping, err := protectAgentMessages(config.Config{}, []Message{{Role: "user", Content: "主机 " + address + "，工单 " + ticket}})
	if err != nil {
		t.Fatal(err)
	}
	masked := first[len(first)-1].Content
	if !strings.Contains(masked, fixedAlias) || strings.Contains(masked, ticket) {
		t.Fatal("expected both saved privacy rules on the initial request")
	}
	response := AgentResponse{privacy: mapping}
	encoded, err := json.Marshal(map[string]string{"final_report": masked})
	if err != nil {
		t.Fatal(err)
	}
	history := response.WithReportReferences(Message{Role: "assistant", Content: string(encoded)})
	saved, err := json.Marshal(history)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), address) || strings.Contains(string(saved), ticket) || !strings.Contains(string(saved), fixedAlias) {
		t.Fatal("the stored report acquired an original value")
	}
	var reopened Message
	if err := json.Unmarshal(saved, &reopened); err != nil || reopened.privacyReferences != nil || !reopened.ProtectedReport {
		t.Fatal("the alias map survived checkpoint serialization")
	}
	if _, err := modelservice.SavePatternRule(pattern, true); err != nil {
		t.Fatal(err)
	}
	// The old substitute is now a real value supplied in a new message. It
	// cannot be reused as the earlier host's placeholder in this request.
	request := []Message{history, {Role: "user", Content: "另外记录实际地址 " + fixedAlias}}
	second, fresh, err := protectAgentMessages(config.Config{}, request)
	if err != nil {
		t.Fatal(err)
	}
	parts := second[len(second)-2:]
	for _, part := range parts {
		for _, value := range []string{address, fixedAlias, ticket} {
			if strings.Contains(part.Content, value) {
				t.Errorf("reused context contained the unmasked value %q", value)
			}
		}
	}
	var prior struct {
		Report string `json:"final_report"`
	}
	if err := json.Unmarshal([]byte(parts[0].Content), &prior); err != nil {
		t.Fatalf("the projected report lost its JSON structure: %v", err)
	}
	oldReport, err := fresh.Restore(prior.Report)
	if err != nil || oldReport != "主机 "+address+"，工单 "+ticket {
		t.Fatal("the follow-up can no longer restore the earlier report")
	}
	newRequest, err := fresh.Restore(parts[1].Content)
	if err != nil || newRequest != "另外记录实际地址 "+fixedAlias {
		t.Fatal("the follow-up confused the prior substitute with newly supplied input")
	}
}

func TestContextCompactionKeepsMaskedSummariesAndLiveReferences(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	const host, substitute, ticket = "192.0.2.77", "198.51.100.40", "OPS-4182"
	if _, err := modelservice.SaveAliasRule(modelservice.AliasRule{Source: host, Alias: substitute}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := modelservice.SavePatternRule(modelservice.StoredPatternRule{Name: "工单", Pattern: `\bOPS-[0-9]{4}\b`, Label: "工单"}, false); err != nil {
		t.Fatal(err)
	}
	var full, reduced atomic.Int32
	aliasPattern := regexp.MustCompile(`\[\[DS_[a-f0-9]{24}_[0-9]+:工单\]\]`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var payload struct {
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil || len(payload.Messages) < 2 {
			t.Error("expected valid messages for summary")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var combined strings.Builder
		for _, message := range payload.Messages {
			combined.WriteString(message.Content)
		}
		all := combined.String()
		aliases := aliasPattern.FindAllString(all, -1)
		if strings.Contains(all, host) || strings.Contains(all, ticket) || len(aliases) == 0 || !strings.Contains(all, substitute) {
			t.Error("a summary request lost protected references or exposed their originals")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for _, alias := range aliases {
			if alias != aliases[0] {
				t.Error("the same ticket had conflicting aliases in a summary request")
			}
		}
		text := fmt.Sprintf("核对主机 %s，工单 %s。", substitute, aliases[0])
		if strings.Contains(payload.Messages[0].Content, "合并以下分段摘要") {
			reduced.Add(1)
		} else {
			full.Add(1)
			text += strings.Repeat(" 保留已核对的维护说明。", 125)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": text}}}})
	}))
	t.Cleanup(server.Close)
	old := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = old })
	config.GlobalConfig = config.Config{Provider: "deepseek", ApiURL: server.URL, ModelName: "deepseek-v4-flash"}
	goal := "检查主机 " + host + "，工单 " + ticket
	history := []Message{{Role: "user", Content: goal}}
	for range 5 {
		history = append(history, Message{Role: "assistant", Content: strings.Repeat("记录正常。", 220)})
	}
	compacted, err := ManageHistoryContextWithOptions(&history, ContextManageOptions{Context: t.Context(), HistoryBudgetTokens: 1024, KeepRecent: 1, SummaryChunkTokens: 480, PinnedContext: goal})
	if err != nil || !compacted || full.Load() < 2 || reduced.Load() != 1 {
		t.Fatalf("expected multiple protected summaries and one reduction: compacted=%v calls=%d reduction=%d error=%v", compacted, full.Load(), reduced.Load(), err)
	}
	check := func(summary Message) {
		t.Helper()
		if !summary.ProtectedReport || strings.Contains(summary.Content, host) || strings.Contains(summary.Content, ticket) || !strings.Contains(summary.Content, substitute) {
			t.Fatal("persisted summary must carry masked references")
		}
		wire, mapping, err := protectAgentMessages(config.GlobalConfig, []Message{summary, {Role: "user", Content: "重复工单"}})
		if err != nil {
			t.Fatal(err)
		}
		output, err := mapping.Restore(wire[0].Content)
		if err != nil || !strings.Contains(output, host) || !strings.Contains(output, ticket) || strings.Contains(wire[0].Content, ticket) {
			t.Fatal("masked summary lost the ability to resolve its live references")
		}
	}
	check(history[0])
	history = append(history, Message{Role: "user", Content: goal}, Message{Role: "assistant", Content: "等待后续确认"})
	truncateHistoryFallbackToBudget(&history, 1, goal, 1024)
	check(history[0])
}
