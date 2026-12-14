//go:build !darwin || !cgo || !deepsentry_macos

package desktop

import (
	"context"
	"errors"
)

// Portable Go builds still support non-desktop tasks. Never silently load an
// old standalone helper from the environment or next to the executable.
func runDarwinDesktop(context.Context, []byte) ([]byte, error) {
	return nil, errors.New("此构建未链接 macOS 桌面驱动，请使用 macOS 单文件发行版，或在 macOS 上运行 bash scripts/build-macos.sh")
}
