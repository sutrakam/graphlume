//go:build darwin

package governor

import "golang.org/x/sys/unix"

// LowerPriority makes this process yield to the user's own work: nice 10,
// and the background band, where the scheduler also throttles its disk and
// network use. It cannot be undone; call it only in a process that does
// background work and nothing else (never in `serve`, which answers an
// agent's edit check). Failures are ignored: the work still runs, at the
// priority it had.
func LowerPriority() {
	_ = unix.Setpriority(unix.PRIO_PROCESS, 0, backgroundNice)
	_ = unix.Setpriority(unix.PRIO_DARWIN_PROCESS, 0, unix.PRIO_DARWIN_BG)
}
