package builtin

import (
	"context"
	"errors"
)

// MediaExecutor is installed by the entrypoint to keep provider orchestration
// out of the generic tool dispatcher.
var MediaExecutor func(context.Context, string) (string, error)

func MediaProcess(ctx context.Context, request string) (string, error) {
	if MediaExecutor == nil {
		return "", errors.New("媒体执行器未就绪")
	}
	return MediaExecutor(ctx, request)
}
