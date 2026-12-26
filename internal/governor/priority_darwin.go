//go:build darwin

package governor

import "golang.org/x/sys/unix"

// LowerPriority makes this process yield the processor to the user's own
// work: nice 10. It stays out of macOS's background band, which also holds
// back every disk read while anything else uses the disk: on a busy machine a
// page of the index then takes milliseconds instead of microseconds, and an
// update that reads thousands of them falls minutes behind the edits. It
// cannot be undone; call it only in a process that does background work and
// nothing else (never in `serve`, which answers an agent's edit check).
// Failures are ignored: the work still runs, at the priority it had.
func LowerPriority() {
	_ = unix.Setpriority(unix.PRIO_PROCESS, 0, backgroundNice)
}
