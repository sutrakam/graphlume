package regression

import (
	"fmt"
	"testing"
	"time"
)

// growthBase is the file count of the 1x tree; the grown tree has four times
// as many.
const (
	growthBase   = 100
	growthFactor = 4
	// growthLimit is the most the indexing time may grow when the tree grows
	// growthFactor times. Linear would be 4; the margin absorbs timer noise and
	// fixed startup cost, and still fails a quadratic step (16).
	growthLimit = 8.0
)

// syntheticTree writes n Go files across packages of 20, each calling the
// previous one in its package and a shared util hub.
func syntheticTree(t *testing.T, root string, n int) {
	t.Helper()
	writeFile(t, root, "go.mod", "module example.com/growth\n\ngo 1.22\n")
	writeFile(t, root, "util/log.go", "package util\n\n// Log is the hub every file calls.\nfunc Log(msg string) {}\n")
	for i := 0; i < n; i++ {
		pkg := fmt.Sprintf("svc%03d", i/20)
		prev := ""
		if i%20 != 0 {
			prev = fmt.Sprintf("\tRun%d(id)\n", i-1)
		}
		writeFile(t, root, fmt.Sprintf("%s/unit%d.go", pkg, i), fmt.Sprintf(`package %s

import "example.com/growth/util"

// Run%d is generated unit %d.
func Run%d(id string) {
	util.Log(id)
%s	helper%d(id)
}

func helper%d(id string) { util.Log(id) }
`, pkg, i, i, i, prev, i, i))
	}
}

// timeIndex indexes a fresh n-file tree and returns how long it took.
func timeIndex(t *testing.T, n int) time.Duration {
	t.Helper()
	root := t.TempDir()
	syntheticTree(t, root, n)
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	start := time.Now()
	graphlume(t, root, "init")
	graphlume(t, root, "index")
	graphlume(t, root, "resolve")
	return time.Since(start)
}

// checkGrowth reports whether big is within limit times small.
func checkGrowth(small, big time.Duration, limit float64) (ratio float64, ok bool) {
	if small <= 0 {
		small = time.Millisecond
	}
	ratio = float64(big) / float64(small)
	return ratio, ratio <= limit
}

// TestGrowthLinear indexes a 1x and a 4x tree and fails when the larger takes
// more than 8x the time of the smaller.
func TestGrowthLinear(t *testing.T) {
	// The better of two runs each, so one slow scheduling slice does not
	// decide the verdict.
	best := func(n int) time.Duration {
		a, b := timeIndex(t, n), timeIndex(t, n)
		return min(a, b)
	}
	small := best(growthBase)
	big := best(growthBase * growthFactor)
	ratio, ok := checkGrowth(small, big, growthLimit)
	t.Logf("%d files: %s; %d files: %s; ratio %.2f (limit %.0f)",
		growthBase, small.Round(time.Millisecond), growthBase*growthFactor, big.Round(time.Millisecond), ratio, growthLimit)
	if !ok {
		t.Fatalf("indexing %dx the files took %.1fx the time (limit %.0fx)", growthFactor, ratio, growthLimit)
	}
}

// TestGrowthCheckFailsSuperlinear proves the gate can fail: a quadratic step
// (4x files, 16x time) is rejected and a linear one passes.
func TestGrowthCheckFailsSuperlinear(t *testing.T) {
	if _, ok := checkGrowth(time.Second, 16*time.Second, growthLimit); ok {
		t.Error("16x time for 4x files passed the growth gate")
	}
	if _, ok := checkGrowth(time.Second, 4*time.Second, growthLimit); !ok {
		t.Error("4x time for 4x files failed the growth gate")
	}
}
