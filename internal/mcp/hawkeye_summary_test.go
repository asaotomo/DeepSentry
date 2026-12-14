package mcp

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestHawkEyeSummaryPreservesFirstTextOfImmutablePage(t *testing.T) {
	// HawkEye 1.0.15 renderResultPage returns the actual page in the first
	// text item and a JSON copy of snapshot metadata in the second.
	page := "- button \"项目\" [ref=f1:e4]\n" + strings.Repeat("列表条目", 2950) + "最后一行"
	metadata := map[string]any{
		"ok": true, "interactive_only": true, "element_count": 1,
		"elements": []any{map[string]any{"ref": "f1:e4", "value": "HIDDEN_FORM_VALUE",
			"box": map[string]any{"x": 17, "y": 23, "width": 150, "height": 28}}},
		"frames": []any{map[string]any{"frameId": 1, "readable": true, "snapshot": "DUPLICATE_FRAME"}},
		"context": map[string]any{"snapshot_id": "page1", "immutable": true, "budget_chars": 12000,
			"complete": false, "next_page_token": "0123456789abcdef0123456789abcdef"},
	}
	encoded, err := json.Marshal(metadata)
	if err != nil {
		t.Fatal(err)
	}
	content := []sdkmcp.Content{&sdkmcp.TextContent{Text: page}, &sdkmcp.TextContent{Text: string(encoded)}}
	got := formatHawkEyeMCPContent("browser_snapshot", content, metadata, nil)
	for _, want := range []string{page, "interactive_only=true", "element_count=1", "next_page_token=0123456789abcdef0123456789abcdef"} {
		if strings.Count(got, want) != 1 {
			t.Errorf("missing or repeated part of the immutable page %.60q", want)
		}
	}
	if strings.Contains(got, "HIDDEN_FORM_VALUE") || strings.Contains(got, `"elements"`) || strings.Contains(got, "DUPLICATE_FRAME") {
		t.Error("duplicated the structured element tree into the observation")
	}
	if !strings.Contains(got, `"width":150`) || !strings.Contains(got, `"frameId":1`) {
		t.Error("lost element geometry or frame boundary")
	}
	original, err := json.Marshal(metadata)
	if err != nil || string(original) != string(encoded) || content[1].(*sdkmcp.TextContent).Text != string(encoded) {
		t.Error("mutated original server data needed by the observation tracker")
	}
	content[1] = &sdkmcp.TextContent{Text: "An independent diagnostic detail"}
	got = formatHawkEyeMCPContent("browser_snapshot", content, metadata, nil)
	if !strings.Contains(got, "An independent diagnostic detail") {
		t.Error("dropped second text item without proving it duplicated the structured result")
	}
	mismatch := strings.Replace(string(encoded), "HIDDEN_FORM_VALUE", "UNIQUE_EVIDENCE", 1)
	content[1] = &sdkmcp.TextContent{Text: mismatch}
	got = formatHawkEyeMCPContent("browser_snapshot", content, metadata, nil)
	if !strings.Contains(got, "UNIQUE_EVIDENCE") {
		t.Error("compacted JSON that did not match the structured result")
	}
}

func TestHawkEyeSummaryDistinguishesPagingPreviewAndMatchCoverage(t *testing.T) {
	preview := hawkEyeStructuredSummary("browser_navigate", map[string]any{
		"ok": true, "preview_complete": false, "page_preview": strings.Repeat("内容", 2000),
		"url": "https://user:private@example.org/search?q=private#private",
		"tab": map[string]any{"title": "测试页面"},
	})
	for _, want := range []string{"preview_complete=false", "仅为导航预览", "browser_find", "https://example.org/search", "测试页面"} {
		if !strings.Contains(preview, want) {
			t.Errorf("missing %q in %q", want, preview)
		}
	}
	for _, bad := range []string{"private", "内容", "complete=true"} {
		if strings.Contains(preview, bad) {
			t.Errorf("unexpected %q in %q", bad, preview)
		}
	}
	found := hawkEyeStructuredSummary("browser_find", map[string]any{
		"match_count": 73, "returned_count": float64(4), "truncated": true,
		"context": map[string]any{"complete": true, "next_page_token": "ignored"},
	})
	for _, want := range []string{"match_count=73", "returned_count=4", "truncated=true", "page_complete=true", "maxResults"} {
		if !strings.Contains(found, want) {
			t.Errorf("missing %q in %q", want, found)
		}
	}
	if strings.Contains(found, "ignored") {
		t.Fatal("offered a continuation after the final response page")
	}
}

func TestHawkEyeSummaryKeepsActionEvidenceAndPrivateFieldsOut(t *testing.T) {
	payload := map[string]any{
		"ok": false, "inputDispatched": true, "outcomeVerified": false,
		"category": "input_verification_failed", "ref": "f2:e9", "frameId": 2,
		"routeChanged": false, "stateChanged": true, "inputMode": "native_os_key",
		"eventEvidence": map[string]any{"isTrusted": true, "text": "PRIVATE"},
		"error":         "PRIVATE", "hint": "PRIVATE", "value": "PRIVATE", "title": "PRIVATE",
		"url": "https://example.org/PRIVATE", "fields": []any{map[string]any{"value": "PRIVATE"}},
		"context": map[string]any{"complete": false, "next_page_token": "opaque_read_token_2"},
	}
	out := formatHawkEyeMCPContent("browser_type", []sdkmcp.Content{
		&sdkmcp.TextContent{Text: strings.Repeat("结果", 16000)},
	}, payload, nil)
	for _, want := range []string{"ref=f2:e9", "frameId=2", "routeChanged=false", "stateChanged=true",
		"inputMode=native_os_key", "eventEvidence.isTrusted=true", "inputDispatched=true", "outcomeVerified=false",
		"结果待核验", "不要直接重复", "next_page_token=opaque_read_token_2"} {
		if !strings.Contains(out, want) {
			t.Errorf("lost action evidence %q", want)
		}
	}
	if strings.Contains(out, "PRIVATE") || !utf8.ValidString(out) {
		t.Fatal("revealed private structured fields or truncated Unicode")
	}
	payload["outcomeVerified"] = true
	payload["ok"] = true
	delete(payload, "category")
	if strings.Contains(hawkEyeStructuredSummary("browser_type", payload), "结果待核验") {
		t.Fatal("misclassified a verified receipt")
	}
}

func TestHawkEyeSummaryBoundsRecoveryCandidates(t *testing.T) {
	candidates := []any{
		map[string]any{"ref": "f1:e4", "value": "PRIVATE", "name": "PRIVATE"},
		map[string]any{"stableId": "data-testid:submit"},
		map[string]any{"ref": strings.Repeat("x", 2000)},
		map[string]any{"ref": "f1:e7"},
	}
	got := hawkEyeStructuredSummary("browser_type", map[string]any{
		"ok": false, "category": "actionability_timeout", "visibleCandidates": candidates,
		"ref": "untrusted\nPRIVATE", "stableId": map[string]any{"value": "PRIVATE"},
	})
	for _, want := range []string{"visibleCandidates=4", "ref=f1:e4", "stableId=data-testid:submit", "重新定位"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if len(got) > 512 || strings.Contains(got, "PRIVATE") || strings.Contains(got, "xxx") || strings.Contains(got, "f1:e7") {
		t.Fatal("unsafe or excessive candidate details")
	}
}

func TestHawkEyeSummaryGivesSpecificRecoveryAdvice(t *testing.T) {
	for _, tc := range []struct {
		name string
		data map[string]any
		want string
	}{
		{"browser_wait_for", map[string]any{"ok": false, "category": "timeout"}, "等待条件未获证实"},
		{"browser_click", map[string]any{"category": "timeout"}, "先只读核验"},
		{"browser_snapshot", map[string]any{"category": "extension_update_required"}, "核对扩展版本"},
		{"browser_screenshot", map[string]any{"fullPageDegraded": true}, "只截取了视口"},
	} {
		if got := hawkEyeStructuredSummary(tc.name, tc.data); !strings.Contains(got, tc.want) {
			t.Errorf("%s missing %q in %q", tc.name, tc.want, got)
		}
	}
}

func TestHawkEyeBrowserGuidanceMatchesLatestContract(t *testing.T) {
	for name, wants := range map[string][]string{
		"browser_click":    {"ref", "stableId", "target", "clickCount=2", "position", "0..1"},
		"browser_hover":    {"hoverMode=trusted", "browser_wait_for"},
		"browser_snapshot": {"interactive_only=true", "diff=true", "focus"},
		"browser_find":     {"maxResults", "text", "regex", "truncated"},
		"browser_type":     {"clear=false", "submit=false", "visibleCandidates"},
		"browser_wait_for": {"textGone", "任一满足", "timeoutMs", "urlContains"},
	} {
		overlay := HawkEyeToolDescriptionOverlay(name)
		for _, want := range wants {
			if !strings.Contains(overlay, want) {
				t.Errorf("%s missing guidance on %s", name, want)
			}
		}
		if hint := hawkEyeInteractionHint(name); hint == "" || strings.Contains(hint, "playbackRate") {
			t.Errorf("%s lacks targeted interaction guidance", name)
		}
	}
}
