//go:build unix

package security

import (
	"syscall"
	"testing"
	"time"
)

// cpuTime is the processor time this process has used. Other programs on the
// machine do not change it.
func cpuTime(t *testing.T) time.Duration {
	t.Helper()
	var u syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &u); err != nil {
		t.Skip(err)
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}
