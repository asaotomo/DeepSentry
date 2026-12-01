package tools

import "testing"

func TestEveryBuiltinDeclaresEffectsIndependentlyOfRisk(t *testing.T) {
	for name, tool := range Registry {
		if tool.Effect != EffectRead && tool.Effect != EffectWrite && tool.Effect != EffectMixed {
			t.Errorf("%s has no effect policy", name)
		}
	}
	for _, name := range []string{"chat_send_file", "media_process", "settings_apply"} {
		tool, _ := Get(name)
		if tool.RiskLevel != RiskLow || PolicyForCall(name, nil).ReadOnly {
			t.Fatalf("low risk %s incorrectly treated as a read", name)
		}
	}
}

func TestCallEffectsRespectActionAndSharedResource(t *testing.T) {
	for _, tc := range []struct {
		name, action, key string
		read              bool
	}{
		{"task_context", "read", "task-context", true}, {"task_context", "update", "task-context", false},
		{"computer_use", "query", "desktop", true}, {"computer_use", "click", "desktop", false},
		{"browser_browse", "snapshot", "browser:", true}, {"browser_browse", "navigate", "browser:", false},
		{"schedule_task", "list", "", true}, {"schedule_task", "add", "", false},
		{"file_serve", "list", "", true}, {"file_serve", "start", "", false},
		{"fleet_file", "read", "", true}, {"fleet_file", "upload", "", false},
	} {
		policy := PolicyForCall(tc.name, map[string]string{"action": tc.action})
		if policy.ReadOnly != tc.read || policy.Idempotent != tc.read || policy.Resource != tc.key {
			t.Errorf("%s %s: %+v", tc.name, tc.action, policy)
		}
	}
	if PolicyForCall("http_fetch", map[string]string{"method": "POST"}).ReadOnly {
		t.Fatal("POST marked as a read")
	}
	if !PolicyForCall("http_fetch", map[string]string{"method": "HEAD"}).ReadOnly {
		t.Fatal("HEAD not recognized as read")
	}
	if PolicyForCall("unknown", nil).ReadOnly {
		t.Fatal("unknown effects are not conservative")
	}
}
