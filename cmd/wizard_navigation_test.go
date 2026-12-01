package main

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"ai-edr/internal/config"
	"github.com/AlecAivazis/survey/v2"
	"github.com/AlecAivazis/survey/v2/core"
	"github.com/spf13/viper"
)

func TestWizardBackRollsBackStagedStateAndExitDoesNotSave(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("target_protocol", "ssh")
	viper.Set("api_key", "saved-key")
	original := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = original })
	config.GlobalConfig.TargetProtocol = "ssh"
	attempt := 0
	err := runWizardNavigation(func() error {
		if attempt == 0 {
			attempt++
			activeWizard.record("management", "local")
			activeWizard.record("provider", "custom")
			wizardSet("target_protocol", "local")
			wizardSet("api_key", "draft-key")
			wizardSet("draft_only", true)
			config.GlobalConfig.TargetProtocol = "local"
			return errWizardBack
		}
		if activeWizard.replayTo != 1 || viper.GetString("target_protocol") != "ssh" || viper.GetString("api_key") != "saved-key" || viper.IsSet("draft_only") || config.GlobalConfig.TargetProtocol != "ssh" {
			t.Fatal("back left staged config active")
		}
		wizardSet("target_protocol", "console")
		return errWizardExit
	})
	if !errors.Is(err, errWizardExit) || activeWizard != nil || viper.GetString("target_protocol") != "ssh" || viper.GetString("api_key") != "saved-key" {
		t.Fatal("cancel did not restore original state")
	}
}

func TestChangingEarlierChoiceDropsDependentCredentials(t *testing.T) {
	n := &wizardNavigation{}
	n.record("provider", core.OptionAnswer{Value: "DeepSeek", Index: 0})
	n.record("url", "https://original.invalid")
	n.record("password", "session-private-key")
	n.position = 0
	n.record("provider", core.OptionAnswer{Value: "OpenAI", Index: 1})
	if len(n.answers) != 1 {
		t.Fatal("provider switch retained dependent API credentials")
	}
}

func TestUnchangedChoicePreservesLaterDraftsWithoutPrintingSecret(t *testing.T) {
	n := &wizardNavigation{}
	n.record("url", "https://original.invalid")
	n.record("password", "session-private-key")
	n.position = 0
	n.record("url", "https://original.invalid")
	if len(n.answers) != 2 {
		t.Fatal("back lost accepted secret")
	}
	p := newWizardPrompt(n, &survey.Password{Message: "API Key:"}, n.answers[1].value)
	password := p.delegate.(*survey.Password)
	if strings.Contains(password.Message+password.Help, "session-private-key") || !strings.Contains(password.Message, "回车保留") {
		t.Fatal("password default was exposed or not reusable")
	}
}

func TestNavigationKeepsOriginalSelectIndicesAndProvidesBackOption(t *testing.T) {
	n := &wizardNavigation{position: 1}
	p := newWizardPrompt(n, &survey.Select{Message: "protocol", Options: []string{"ssh", "console"}, Default: 1}, nil)
	selector := p.delegate.(*survey.Select)
	if selector.Options[0] != wizardBackOption || selector.Default != 2 {
		t.Fatal("adding navigation changed selected protocol")
	}
}

type navigationFile struct{ io.Reader }

func (navigationFile) Fd() uintptr { return 0 }
func TestBackShortcutDoesNotRewriteArrowsOrOrdinaryText(t *testing.T) {
	want := []byte("input\x1b[A\x1b[B\x02")
	r := &wizardBackReader{FileReader: navigationFile{bytes.NewReader(want)}}
	got, err := io.ReadAll(r)
	if err != nil || !r.back || !bytes.Equal(got, []byte("input\x1b[A\x1b[B\x03")) {
		t.Fatalf("unexpected navigation key conversion: %q %v", got, err)
	}
}

func TestPrivacyMenuRecommendsOffAndLetsTheUserEnable(t *testing.T) {
	n := &wizardNavigation{position: 1}
	p := newWizardPrompt(n, &survey.Confirm{Message: "智能脱敏（推荐关闭，自行选择）:", Default: false}, nil)
	selector := p.delegate.(*survey.Select)
	if !strings.Contains(selector.Default.(string), "关闭") || !strings.Contains(selector.Options[1], "推荐") || !strings.Contains(selector.Options[2], "开启") {
		t.Fatal("privacy choice does not recommend off or allow on")
	}
	p = newWizardPrompt(n, &survey.Confirm{Message: "智能脱敏（推荐关闭，自行选择）:", Default: false}, true)
	if !strings.Contains(p.delegate.(*survey.Select).Default.(string), "开启") {
		t.Fatal("back overrode an explicit in-session privacy choice")
	}
}
