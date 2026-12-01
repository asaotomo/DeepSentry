package operatorcli

import (
	"ai-edr/internal/modelservice"
	"bufio"
	"bytes"
	"flag"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFirstInteractiveAskOffersPrivacyWithDefaultOff(t *testing.T) {
	useTemporaryPrivacyHome(t)
	flags := flag.NewFlagSet("ask", flag.ContinueOnError)
	choice := flags.Bool("redact", false, "")
	input := bufio.NewReader(strings.NewReader("\nquestion supplied after the choice\n"))
	var output bytes.Buffer
	got, err := privacyForAsk(flags, *choice, true, input, &output)
	if err != nil || got || !strings.Contains(output.String(), PrivacySetupQuestion+" [y/N]") {
		t.Fatalf("default = %v, output = %q, error = %v", got, output.String(), err)
	}
	remaining, err := io.ReadAll(input)
	if err != nil || string(remaining) != "question supplied after the choice\n" {
		t.Fatalf("prompt consumed model input: %q, error = %v", remaining, err)
	}
	pref, err := modelservice.LoadPrivacyPreference()
	if err != nil || !pref.Configured || pref.Enabled {
		t.Fatalf("saved preference = %+v, error = %v", pref, err)
	}
	output.Reset()
	if got, err := privacyForAsk(flags, false, true, input, &output); err != nil || got || output.Len() != 0 {
		t.Fatalf("saved preference prompted again: enabled = %v, error = %v", got, err)
	}
}

func TestPrivacyChoicePersistsAndFlagOverridesOneRequest(t *testing.T) {
	useTemporaryPrivacyHome(t)
	flags := flag.NewFlagSet("ask", flag.ContinueOnError)
	choice := flags.Bool("redact", false, "")
	input := bufio.NewReader(strings.NewReader("是\n"))
	if got, err := privacyForAsk(flags, *choice, true, input, io.Discard); err != nil || !got {
		t.Fatalf("interactive opt-in = %v, error = %v", got, err)
	}
	if path, err := modelservice.BuiltinPrivacyFilePath(); err != nil {
		t.Fatal(err)
	} else if _, err := os.Stat(path); err != nil {
		t.Fatal("first opt-in did not create the built-in rule file")
	}
	if got, err := privacyForAsk(flags, *choice, false, input, io.Discard); err != nil || !got {
		t.Fatalf("saved opt-in = %v, error = %v", got, err)
	}
	if err := flags.Parse([]string{"--redact=false"}); err != nil {
		t.Fatal(err)
	}
	if got, err := privacyForAsk(flags, *choice, true, input, io.Discard); err != nil || got {
		t.Fatalf("one-request override = %v, error = %v", got, err)
	}
	pref, err := modelservice.LoadPrivacyPreference()
	if err != nil || !pref.Configured || !pref.Enabled {
		t.Fatalf("override changed persisted preference: %+v, error = %v", pref, err)
	}
	if err := modelservice.SavePrivacyPreference(false); err != nil {
		t.Fatal(err)
	}
	pref, err = modelservice.LoadPrivacyPreference()
	if err != nil || !pref.Configured || pref.Enabled {
		t.Fatalf("saved opt-out = %+v, error = %v", pref, err)
	}
}

func TestUnconfiguredPrivacyInScriptsRemainsOff(t *testing.T) {
	useTemporaryPrivacyHome(t)
	flags := flag.NewFlagSet("ask", flag.ContinueOnError)
	input := bufio.NewReader(strings.NewReader("text from a script"))
	var output bytes.Buffer
	if got, err := privacyForAsk(flags, false, false, input, &output); err != nil || got || output.Len() != 0 {
		t.Fatalf("script default = %v, output = %q, error = %v", got, output.String(), err)
	}
	pref, err := modelservice.LoadPrivacyPreference()
	if err != nil || pref.Configured {
		t.Fatalf("script unexpectedly created settings: %+v, error = %v", pref, err)
	}
	remaining, err := io.ReadAll(input)
	if err != nil || string(remaining) != "text from a script" {
		t.Fatalf("script input was consumed: %q, error = %v", remaining, err)
	}
}

func TestCorruptPreferenceStopsAnImplicitAsk(t *testing.T) {
	home := useTemporaryPrivacyHome(t)
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".deepsentry", "operator-privacy.json")
	if err := os.WriteFile(path, []byte(`{"redact":null}`), 0600); err != nil {
		t.Fatal(err)
	}
	flags := flag.NewFlagSet("ask", flag.ContinueOnError)
	if got, err := privacyForAsk(flags, false, false, nil, io.Discard); got || err == nil {
		t.Fatalf("corrupt configuration was accepted: enabled = %v, error = %v", got, err)
	}
}

func useTemporaryPrivacyHome(t *testing.T) string {
	t.Helper()
	key := "HOME"
	if runtime.GOOS == "windows" {
		key = "USERPROFILE"
	}
	home := t.TempDir()
	t.Setenv(key, home)
	return home
}
