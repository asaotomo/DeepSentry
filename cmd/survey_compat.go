package main

import (
	"strings"

	"ai-edr/internal/ui"

	"github.com/AlecAivazis/survey/v2"
	"github.com/AlecAivazis/survey/v2/core"
)

func configureSurveyCompatibility() {
	// The wizard already explains navigation. Avoid repeating the library's
	// long English hint on every menu, especially in narrow terminals.
	survey.SelectQuestionTemplate = strings.ReplaceAll(survey.SelectQuestionTemplate,
		`  {{- "  "}}{{- color "cyan"}}[Use arrows to move, type to filter{{- if and .Help (not .ShowHelp)}}, {{ .Config.HelpInput }} for more help{{end}}]{{color "reset"}}`,
		`  {{- if and .Help (not .ShowHelp)}}{{- "  "}}{{color "cyan"}}[{{ .Config.HelpInput }} 查看说明]{{color "reset"}}{{end}}`)
	for _, template := range []*string{&survey.InputQuestionTemplate, &survey.PasswordQuestionTemplate, &survey.ConfirmQuestionTemplate} {
		*template = strings.NewReplacer(
			"Use arrows to move, enter to select, type to continue", "上下键选择，回车确认，输入继续编辑",
			"for help", "查看说明",
			"for suggestions", "查看候选",
		).Replace(*template)
	}
	if !ui.ColorEnabled() {
		core.DisableColor = true
	}
}

func surveyOpts(extra ...survey.AskOpt) []survey.AskOpt {
	opts := make([]survey.AskOpt, 0, len(extra)+1)
	if ui.PlainTextMode() {
		opts = append(opts, survey.WithIcons(func(icons *survey.IconSet) {
			icons.Error.Text = "x"
			icons.Error.Format = "default"
			icons.Help.Text = "i"
			icons.Help.Format = "default"
			icons.Question.Text = "?"
			icons.Question.Format = "default"
			icons.MarkedOption.Text = "[x]"
			icons.MarkedOption.Format = "default"
			icons.UnmarkedOption.Text = "[ ]"
			icons.UnmarkedOption.Format = "default"
			icons.SelectFocus.Text = ">"
			icons.SelectFocus.Format = "default"
		}))
	}
	opts = append(opts, extra...)
	return opts
}

func askOne(prompt survey.Prompt, response interface{}, extra ...survey.AskOpt) error {
	restore := useSurveyConsoleInput()
	defer restore()
	if activeWizard != nil {
		return activeWizard.ask([]*survey.Question{{Prompt: prompt}}, response, extra...)
	}
	return survey.AskOne(prompt, response, surveyOpts(extra...)...)
}

func ask(questions []*survey.Question, response interface{}, extra ...survey.AskOpt) error {
	restore := useSurveyConsoleInput()
	defer restore()
	if activeWizard != nil {
		return activeWizard.ask(questions, response, extra...)
	}
	return survey.Ask(questions, response, surveyOpts(extra...)...)
}
