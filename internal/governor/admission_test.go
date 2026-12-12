package governor

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// writeFixture writes body at root/rel, making its directories.
func writeFixture(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

const gib = 1 << 30

// TestEffectiveRAMCgroupV2: inside a cgroup v2 with a memory limit, the
// effective RAM is the smallest limit on the way up from the process's group,
// never more than the machine has; "max" is no limit.
func TestEffectiveRAMCgroupV2(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "proc/self/cgroup", "0::/app/worker\n")
	writeFixture(t, root, "sys/fs/cgroup/cgroup.controllers", "cpu memory io\n")
	writeFixture(t, root, "sys/fs/cgroup/app/memory.max", strconv.Itoa(3*gib)+"\n")
	writeFixture(t, root, "sys/fs/cgroup/app/worker/memory.max", "max\n")
	if got := effectiveRAM(root, 16*gib); got != 3*gib {
		t.Fatalf("limit on the parent group: got %d, want %d", got, 3*gib)
	}
	if got := effectiveRAM(root, 2*gib); got != 2*gib {
		t.Fatalf("machine smaller than the limit: got %d, want %d", got, 2*gib)
	}

	unlimited := t.TempDir()
	writeFixture(t, unlimited, "proc/self/cgroup", "0::/\n")
	writeFixture(t, unlimited, "sys/fs/cgroup/cgroup.controllers", "memory\n")
	writeFixture(t, unlimited, "sys/fs/cgroup/memory.max", "max\n")
	if got := effectiveRAM(unlimited, 16*gib); got != 16*gib {
		t.Fatalf("no limit: got %d, want %d", got, 16*gib)
	}
}

// TestEffectiveRAMCgroupV1: a v1 memory controller limit counts; its
// "unlimited" sentinel does not.
func TestEffectiveRAMCgroupV1(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "proc/self/cgroup", "4:memory:/docker/abc\n2:cpu:/docker/abc\n")
	writeFixture(t, root, "sys/fs/cgroup/memory/docker/abc/memory.limit_in_bytes", strconv.Itoa(gib)+"\n")
	if got := effectiveRAM(root, 8*gib); got != gib {
		t.Fatalf("v1 limit: got %d, want %d", got, gib)
	}
	writeFixture(t, root, "sys/fs/cgroup/memory/docker/abc/memory.limit_in_bytes", "9223372036854771712\n")
	if got := effectiveRAM(root, 8*gib); got != 8*gib {
		t.Fatalf("v1 unlimited: got %d, want %d", got, 8*gib)
	}
}

func TestEffectiveRAMIsKnown(t *testing.T) {
	if EffectiveRAM() == 0 {
		t.Fatal("EffectiveRAM is 0 on this machine")
	}
}

// TestAdmissionRefusesOverBudget: reservations add up against the budget, one
// that would pass it is refused, and a release gives its bytes back.
func TestAdmissionRefusesOverBudget(t *testing.T) {
	b := Budget{Dir: t.TempDir(), Bytes: 1000}
	r1, err := b.Admit("parse", 600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Admit("gotypes", 500); !errors.Is(err, ErrOverBudget) {
		t.Fatalf("600+500 of 1000: %v, want ErrOverBudget", err)
	}
	r2, err := b.Admit("gotypes", 400)
	if err != nil {
		t.Fatalf("600+400 of 1000: %v", err)
	}
	if _, err := b.Admit("parse", 1); !errors.Is(err, ErrOverBudget) {
		t.Fatalf("full budget: %v, want ErrOverBudget", err)
	}
	r1()
	r1() // a second release is harmless
	r3, err := b.Admit("semantic", 600)
	if err != nil {
		t.Fatalf("after a release: %v", err)
	}
	if _, err := b.Admit("parse", 1001); !errors.Is(err, ErrOverBudget) {
		t.Fatalf("larger than the whole budget: %v, want ErrOverBudget", err)
	}
	r2()
	r3()
	if used, err := b.Used(); err != nil || used != 0 {
		t.Fatalf("after every release: used %d, %v", used, err)
	}
}

const budgetHolderEnv = "GRAPHLUME_GOVERNOR_TEST_BUDGET_HOLDER"

// holdBudget is the helper subprocess: it reserves 700 of a 1000-byte budget
// in dir, says so, and waits to be killed.
func holdBudget(dir string) {
	b := Budget{Dir: dir, Bytes: 1000}
	release, err := b.Admit("parse", 700)
	if err != nil {
		os.Exit(3)
	}
	os.Stdout.WriteString("held\n")
	time.Sleep(time.Hour)
	release() // keeps the reservation reachable, so a finalizer cannot free it
	os.Exit(0)
}

// TestTwoProcessesShareBudget: a reservation held by another process counts
// against this one's budget, and when that process dies its bytes come back.
func TestTwoProcessesShareBudget(t *testing.T) {
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=XXX_none")
	cmd.Env = append(os.Environ(), budgetHolderEnv+"="+dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "held\n" {
		t.Fatalf("holder said %q, %v", line, err)
	}
	b := Budget{Dir: dir, Bytes: 1000}
	if _, err := b.Admit("gotypes", 400); !errors.Is(err, ErrOverBudget) {
		t.Fatalf("other process holds 700 of 1000, asked 400: %v, want ErrOverBudget", err)
	}
	r, err := b.Admit("gotypes", 300)
	if err != nil {
		t.Fatalf("700+300 of 1000: %v", err)
	}
	r()
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	r, err = b.Admit("gotypes", 1000)
	if err != nil {
		t.Fatalf("after the holder died: %v", err)
	}
	r()
}

// TestSetDefaultBudgetDir: a test binary points the machine-wide budget at a
// directory of its own, even after the default was first read, so its
// reservations never land in the developer's home or share a budget with a
// running GraphLume.
func TestSetDefaultBudgetDir(t *testing.T) {
	prev, _ := DefaultBudget()
	t.Cleanup(func() { SetDefaultBudgetDir(prev.Dir) })
	dir := t.TempDir()
	SetDefaultBudgetDir(dir)
	b, err := DefaultBudget()
	if err != nil {
		t.Fatal(err)
	}
	if b.Dir != dir {
		t.Fatalf("default budget dir %q, want %q", b.Dir, dir)
	}
	if b.Bytes != EffectiveRAM()/100*budgetShare {
		t.Fatalf("default budget size %d changed with its directory", b.Bytes)
	}
}
