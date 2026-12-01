package desktop

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
)

func TestLiveCalculatorPressesOne(t *testing.T) {
	if os.Getenv("DEEPSENTRY_DESKTOP_LIVE") != "1" || runtime.GOOS != "darwin" {
		t.Skip("set DEEPSENTRY_DESKTOP_LIVE=1 to click the real Calculator")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "open", "-a", "Calculator").Run(); err != nil {
		t.Fatal(err)
	}
	defer exec.Command("osascript", "-e", `tell application "Calculator" to quit`).Run()

	deadline := time.Now().Add(8 * time.Second)
	for {
		state, err := Default.backend.Status(ctx)
		front := strings.ToLower(state.Foreground + " " + state.AppID)
		if err == nil && (strings.Contains(front, "calculator") || strings.Contains(state.Foreground, "计算器")) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Calculator did not become frontmost: %#v %v", state, err)
		}
		time.Sleep(200 * time.Millisecond)
	}

	const session = "live-calculator"
	defer Default.Call(context.Background(), session, map[string]string{"action": "release"})
	obs := Default.Call(ctx, session, map[string]string{"action": "observe"})
	if !obs.OK || obs.Observation == nil {
		t.Fatalf("observe: %#v", obs)
	}
	index := -1
	for _, el := range obs.Observation.Elements {
		if el.Name == "1" && strings.Contains(strings.ToLower(el.Role), "button") {
			index = el.Index
			break
		}
	}
	if index < 0 {
		t.Fatalf("Calculator button 1 was not in the accessibility tree: %s", elementSummary(obs.Observation.Elements))
	}
	clicked := Default.Call(ctx, session, map[string]string{
		"action": "click_element", "element_index": strconv.Itoa(index),
		"observation_id": obs.Observation.ID, "action_id": "live-calculator-one",
	})
	if !clicked.OK || !clicked.InputDispatched || clicked.Observation == nil {
		t.Fatalf("click: %#v", clicked)
	}
	if !displayShowsOne(clicked.Observation.Elements) {
		t.Fatalf("display did not show 1 after the click: %s", valueSummary(clicked.Observation.Elements))
	}
}

func visibleText(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if unicode.Is(unicode.Cf, r) || unicode.IsSpace(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func displayShowsOne(elements []Element) bool {
	for _, el := range elements {
		if strings.Contains(strings.ToLower(el.Role), "button") {
			continue
		}
		value := visibleText(el.Value)
		name := visibleText(el.Name)
		if value == "1" || value == "1." || name == "1" || name == "1." {
			return true
		}
	}
	return false
}

func valueSummary(elements []Element) string {
	var b strings.Builder
	for _, el := range elements {
		if strings.Contains(strings.ToLower(el.Role), "button") && el.Value == "" {
			continue
		}
		b.WriteString(el.Role)
		b.WriteString("/")
		b.WriteString(el.Name)
		if el.Value != "" {
			b.WriteString("=")
			b.WriteString(el.Value)
		}
		b.WriteString("; ")
	}
	if b.Len() == 0 {
		return elementSummary(elements)
	}
	return b.String()
}

func elementSummary(elements []Element) string {
	var b strings.Builder
	for i, el := range elements {
		if i == 12 {
			b.WriteString("…")
			break
		}
		b.WriteString(el.Role)
		b.WriteString("/")
		b.WriteString(el.Name)
		if el.Value != "" {
			b.WriteString("=")
			b.WriteString(el.Value)
		}
		b.WriteString("; ")
	}
	return b.String()
}
