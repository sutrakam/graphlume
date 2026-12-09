//go:build linux

package governor

import (
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// ioprio_set(2) arguments, from linux/ioprio.h.
const (
	ioprioWhoProcess = 1
	ioprioClassIdle  = 3
	ioprioClassShift = 13
)

// LowerPriority makes this process yield to the user's own work: nice 10,
// and the idle I/O class, whose disk requests are served only when no one
// else's wait. It cannot be undone; call it only in a process that does
// background work and nothing else (never in `serve`, which answers an
// agent's edit check). Failures are ignored: the work still runs, at the
// priority it had.
//
// On Linux both settings belong to a thread, not the process, so each thread
// that already exists is lowered; threads made later inherit it from the one
// that makes them.
func LowerPriority() {
	tids := []int{0}
	if entries, err := os.ReadDir("/proc/self/task"); err == nil {
		tids = tids[:0]
		for _, e := range entries {
			if tid, err := strconv.Atoi(e.Name()); err == nil {
				tids = append(tids, tid)
			}
		}
	}
	for _, tid := range tids {
		_ = unix.Setpriority(unix.PRIO_PROCESS, tid, backgroundNice)
		_, _, _ = unix.Syscall(unix.SYS_IOPRIO_SET, ioprioWhoProcess, uintptr(tid), ioprioClassIdle<<ioprioClassShift)
	}
}
