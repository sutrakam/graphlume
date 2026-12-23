//go:build windows

package cli

import "syscall"

// parentGone reports true once the parent process has exited, by waiting with
// a zero timeout on a handle to it. If the handle cannot be opened the parent
// is treated as already gone.
func parentGone(ppid int) func() bool {
	const synchronize = 0x00100000
	h, err := syscall.OpenProcess(synchronize, false, uint32(ppid))
	if err != nil {
		return func() bool { return true }
	}
	return func() bool {
		ev, err := syscall.WaitForSingleObject(h, 0)
		return err != nil || ev == syscall.WAIT_OBJECT_0
	}
}
