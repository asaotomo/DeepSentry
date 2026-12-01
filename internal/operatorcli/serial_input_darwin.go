package operatorcli

import "golang.org/x/sys/unix"

func discardConsoleInput(fd int) error {
	const readQueue = 1 // Darwin FREAD, the TIOCFLUSH mask for terminal input.
	return unix.IoctlSetPointerInt(fd, unix.TIOCFLUSH, readQueue)
}
