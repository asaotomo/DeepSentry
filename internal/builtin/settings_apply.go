package builtin

import (
	"context"
	"errors"
)

// SettingsExecutor is installed by the program entrypoint. The tool package
// cannot import the settings interpreter directly.
var SettingsExecutor func(ctx context.Context, request, decision string) (string, error)

// SettingsApply carries out a settings change. request is the user's sentence.
// decision is the JSON the model produced for what changes and what it becomes.
func SettingsApply(ctx context.Context, request, decision string) (string, error) {
	if SettingsExecutor == nil {
		return "", errors.New("设置执行器未就绪")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return SettingsExecutor(ctx, request, decision)
}
