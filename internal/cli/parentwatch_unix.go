//go:build !windows

package cli

import "os"

// parentGone reports true once the parent pid differs from the one at start:
// an orphaned process is re-parented (to pid 1 or a subreaper).
func parentGone(ppid int) func() bool {
	return func() bool { return os.Getppid() != ppid }
}
