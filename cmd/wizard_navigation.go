package main

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"ai-edr/internal/config"
	"ai-edr/internal/tui"
	"ai-edr/internal/ui"
	"github.com/AlecAivazis/survey/v2"
	"github.com/AlecAivazis/survey/v2/core"
	"github.com/AlecAivazis/survey/v2/terminal"
	"github.com/spf13/viper"
)

var (
	errWizardBack = errors.New("返回上一级")
	errWizardExit = errors.New("已退出设置，未保存本次修改")
	activeWizard  *wizardNavigation
)

const wizardBackOption = "返回上一级（Ctrl+B）"

type wizardAnswer struct {
	id    string
	value interface{}
}
type wizardNavigation struct {
	answers            []wizardAnswer
	position, replayTo int
	original           map[string]interface{}
}

// Navigation replays accepted answers to reconstruct local variables after a
// back action. All staged config changes are rolled back first. Nothing is
// persisted until the existing save stage, and passwords stay in memory.
func runWizardNavigation(flow func() error) error {
	if activeWizard != nil {
		return flow()
	}
	n := &wizardNavigation{original: make(map[string]interface{})}
	activeWizard = n
	previousSelectTemplate := survey.SelectQuestionTemplate
	if ui.ColorEnabled() {
		survey.SelectQuestionTemplate = strings.Replace(previousSelectTemplate,
			"{{- .CurrentOpt.Value}}", "{{- if eq .CurrentOpt.Index 0 }}{{color \"yellow+b\"}}{{end}}{{- .CurrentOpt.Value}}", 1)
	}
	defer func() { survey.SelectQuestionTemplate = previousSelectTemplate }()
	originalConfig := config.GlobalConfig
	theme := viper.GetString("terminal_theme")
	defer func() { activeWizard = nil }()
	for {
		n.position = 0
		err := flow()
		if err == nil {
			return nil
		}
		n.rollback()
		config.GlobalConfig = originalConfig
		tui.ConfigureTerminalPreferences(theme)
		if errors.Is(err, errWizardBack) && n.position > 0 {
			n.replayTo = n.position - 1
			fmt.Println("\n返回上一项（已填写内容暂存，尚未保存）")
			continue
		}
		if errors.Is(err, errWizardBack) || errors.Is(err, terminal.InterruptErr) {
			return errWizardExit
		}
		return err
	}
}

func wizardSet(key string, value interface{}) {
	if activeWizard != nil {
		if _, ok := activeWizard.original[key]; !ok {
			activeWizard.original[key] = viper.Get(key)
		}
	}
	viper.Set(key, value)
}
func (n *wizardNavigation) rollback() {
	for key, value := range n.original {
		viper.Set(key, value)
	}
}
func (n *wizardNavigation) replaying() bool { return n.position < n.replayTo }
func (n *wizardNavigation) record(id string, value interface{}) {
	i := n.position
	if i < len(n.answers) && (n.answers[i].id != id || !reflect.DeepEqual(n.answers[i].value, value)) {
		n.answers = n.answers[:i]
	}
	if i == len(n.answers) {
		n.answers = append(n.answers, wizardAnswer{id, value})
	}
	n.position++
}

func (n *wizardNavigation) ask(questions []*survey.Question, response interface{}, extra ...survey.AskOpt) error {
	for _, question := range questions {
		q := *question
		id := wizardPromptID(q)
		var previous interface{}
		if n.position < len(n.answers) && n.answers[n.position].id == id {
			previous = n.answers[n.position].value
		} else if n.position < len(n.answers) {
			n.answers = n.answers[:n.position]
		}
		p := newWizardPrompt(n, q.Prompt, previous)
		p.id = id
		q.Prompt = p
		if n.replaying() && previous != nil {
			p.replay = true
			p.answer = previous
		}
		if err := survey.Ask([]*survey.Question{&q}, response, surveyOpts(extra...)...); err != nil {
			return err
		}
	}
	return nil
}

func wizardPromptID(q survey.Question) string {
	id := q.Name + "|"
	switch p := q.Prompt.(type) {
	case *survey.Select:
		return id + "select|" + p.Message + "|" + strings.Join(p.Options, "\x00")
	case *survey.Input:
		return id + "input|" + p.Message
	case *survey.Password:
		return id + "password|" + p.Message
	case *survey.Confirm:
		return id + "confirm|" + p.Message
	default:
		return fmt.Sprintf("%s%T", id, q.Prompt)
	}
}

type wizardPrompt struct {
	nav                                     *wizardNavigation
	delegate                                survey.Prompt
	id                                      string
	answer, previous                        interface{}
	replay, selectPrompt, confirm, password bool
	reader                                  *wizardBackReader
}

func newWizardPrompt(n *wizardNavigation, prompt survey.Prompt, previous interface{}) *wizardPrompt {
	p := &wizardPrompt{nav: n, previous: previous}
	back := wizardBackOption
	if n.position == 0 {
		back = "返回上一级（退出设置，不保存）"
	}
	switch original := prompt.(type) {
	case *survey.Select:
		clone := *original
		clone.Renderer = survey.Renderer{}
		clone.Options = append([]string{back}, original.Options...)
		if old, ok := previous.(core.OptionAnswer); ok {
			clone.Default = old.Value
		} else {
			switch value := original.Default.(type) {
			case int:
				clone.Default = value + 1
			case nil:
				if len(original.Options) > 0 {
					clone.Default = original.Options[0]
				}
			}
		}
		clone.Message += " [Ctrl+B 返回 / Ctrl+C 退出]"
		if original.Filter != nil {
			clone.Filter = func(filter, value string, index int) bool {
				if index == 0 {
					return true
				}
				return original.Filter(filter, value, index-1)
			}
		}
		if original.Description != nil {
			clone.Description = func(value string, index int) string {
				if index == 0 {
					return ""
				}
				return original.Description(value, index-1)
			}
		}
		p.delegate = &clone
		p.selectPrompt = true
	case *survey.Confirm:
		enabled := original.Default
		if old, ok := previous.(bool); ok {
			enabled = old
		}
		off, on := "关闭（No）", "开启（Yes）"
		if strings.HasPrefix(original.Message, "智能脱敏") {
			off = "关闭（推荐，No）"
			on = "开启（接受功能限制，Yes）"
		}
		choice := off
		if enabled {
			choice = on
		}
		message := original.Message
		if previous != nil {
			state := "已选关闭"
			if enabled {
				state = "已选开启"
			}
			message = strings.ReplaceAll(strings.ReplaceAll(message, "默认开启", state), "默认关闭", state)
		}
		p.delegate = &survey.Select{Message: message + " [Ctrl+B 返回 / Ctrl+C 退出]", Options: []string{back, off, on}, Default: choice, Help: original.Help}
		p.confirm = true
	case *survey.Input:
		clone := *original
		clone.Renderer = survey.Renderer{}
		if old, ok := previous.(string); ok {
			clone.Default = old
		}
		clone.Message += " [返回上一级：Ctrl+B；退出：Ctrl+C]"
		p.delegate = &clone
	case *survey.Password:
		clone := *original
		clone.Renderer = survey.Renderer{}
		clone.Message += " [返回上一级：Ctrl+B；退出：Ctrl+C]"
		if old, ok := previous.(string); ok && old != "" {
			clone.Message += "（已填写，回车保留）"
		}
		p.delegate = &clone
		p.password = true
	default:
		p.delegate = prompt
	}
	return p
}

func (p *wizardPrompt) WithStdio(stdio terminal.Stdio) {
	p.reader = &wizardBackReader{FileReader: stdio.In}
	stdio.In = p.reader
	if target, ok := p.delegate.(interface{ WithStdio(terminal.Stdio) }); ok {
		target.WithStdio(stdio)
	}
}
func (p *wizardPrompt) Prompt(cfg *survey.PromptConfig) (interface{}, error) {
	if p.replay {
		return p.answer, nil
	}
	value, err := p.delegate.Prompt(cfg)
	if p.reader != nil && p.reader.back {
		return nil, errWizardBack
	}
	if err != nil {
		return nil, err
	}
	if p.selectPrompt || p.confirm {
		choice, ok := value.(core.OptionAnswer)
		if !ok {
			return nil, fmt.Errorf("设置菜单返回了无效选项")
		}
		if choice.Index == 0 {
			return nil, errWizardBack
		}
		if p.confirm {
			value = choice.Index == 2
		} else {
			choice.Index--
			value = choice
		}
	}
	if p.password && value == "" && p.previous != nil {
		value = p.previous
	}
	p.answer = value
	return value, nil
}
func (p *wizardPrompt) Cleanup(cfg *survey.PromptConfig, value interface{}) error {
	if !p.replay {
		cleanup := value
		if p.confirm {
			selectPrompt := p.delegate.(*survey.Select)
			index := 1
			if value.(bool) {
				index = 2
			}
			cleanup = core.OptionAnswer{Value: selectPrompt.Options[index], Index: index}
		}
		if err := p.delegate.Cleanup(cfg, cleanup); err != nil {
			return err
		}
	}
	p.nav.record(p.id, p.answer)
	return nil
}
func (p *wizardPrompt) Error(cfg *survey.PromptConfig, err error) error {
	return p.delegate.Error(cfg, err)
}

// Ctrl+B is explicit and works in old consoles. Escape bytes are left alone,
// preserving arrows, suggestions, IME and bracketed terminal sequences.
type wizardBackReader struct {
	terminal.FileReader
	back bool
}

func (r *wizardBackReader) Read(buffer []byte) (int, error) {
	n, err := r.FileReader.Read(buffer)
	for i := 0; i < n; i++ {
		if buffer[i] == 2 {
			buffer[i] = 3
			r.back = true
		}
	}
	return n, err
}
