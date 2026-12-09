//go:build darwin || linux

package governor

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

const lowerChildEnv = "GRAPHLUME_TEST_LOWER_PRIORITY_CHILD"

// niceNow is this process's nice value. Linux's getpriority(2) returns
// 20 - nice so that it is never negative.
func niceNow() int {
	p, err := unix.Getpriority(unix.PRIO_PROCESS, 0)
	if err != nil {
		return -100
	}
	if runtime.GOOS == "linux" {
		return 20 - p
	}
	return p
}

// TestLowerPriorityLowersTheProcess runs LowerPriority in a child, since it
// cannot be undone, and reads the nice value it left.
func TestLowerPriorityLowersTheProcess(t *testing.T) {
	if os.Getenv(lowerChildEnv) != "" {
		LowerPriority()
		_, _ = os.Stdout.WriteString("nice=" + strconv.Itoa(niceNow()) + "\n")
		return
	}
	if niceNow() >= backgroundNice {
		t.Skip("the test already runs at nice 10 or lower priority")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestLowerPriorityLowersTheProcess$")
	cmd.Env = append(os.Environ(), lowerChildEnv+"=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "nice="+strconv.Itoa(backgroundNice)+"\n") {
		t.Errorf("after LowerPriority the child reported %q, want nice=%d", out, backgroundNice)
	}
}
