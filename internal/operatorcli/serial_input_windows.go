package operatorcli

import "golang.org/x/sys/windows"

func discardConsoleInput(fd int) error {
	return windows.FlushConsoleInputBuffer(windows.Handle(fd))
}
