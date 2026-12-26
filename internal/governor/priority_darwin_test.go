//go:build darwin

package governor

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// TestLowerPriorityKeepsDiskReadsFast: in macOS's background band every read
// of the index is held back while anything else uses the disk, which put
// `watch` minutes behind the edits on a busy machine.
func TestLowerPriorityKeepsDiskReadsFast(t *testing.T) {
	if os.Getenv(lowerChildEnv) != "" {
		LowerPriority()
		if band, err := unix.Getpriority(unix.PRIO_DARWIN_PROCESS, 0); err != nil || band != 0 {
			_, _ = os.Stdout.WriteString("background band\n")
		}
		return
	}
	if band, err := unix.Getpriority(unix.PRIO_DARWIN_PROCESS, 0); err != nil || band != 0 {
		t.Skip("the test already runs in the background band")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestLowerPriorityKeepsDiskReadsFast$")
	cmd.Env = append(os.Environ(), lowerChildEnv+"=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}
	if strings.Contains(string(out), "background band") {
		t.Error("LowerPriority put the process in the background band, where macOS throttles its disk reads")
	}
}
