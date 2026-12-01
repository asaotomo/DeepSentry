package operatorcli

import "golang.org/x/sys/unix"

func discardConsoleInput(fd int) error {
	return unix.IoctlSetInt(fd, unix.TCFLSH, unix.TCIFLUSH)
}
