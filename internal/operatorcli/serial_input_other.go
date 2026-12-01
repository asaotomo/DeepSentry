//go:build !darwin && !linux && !windows

package operatorcli

import "errors"

func discardConsoleInput(int) error {
	return errors.New("当前系统不支持 Console 终端输入切换")
}
