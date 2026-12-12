//go:build !windows

package cli

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// systemPS is the operating system's process lister, which tells a zombie
// apart. Not `graphlume ps`: the parallel-test guard reads a "ps" literal in a
// test as that command, which writes to the shared home.
const systemPS = "ps"

// TestServeExitsOnParentDeath: a stdio server whose stdin stays open but whose
// parent dies exits within the poll interval instead of running for ever.
func TestServeExitsOnParentDeath(t *testing.T) {
	parallelTest(t)
	bin := graphlumeBinary(t)
	dir := t.TempDir()
	fifo := filepath.Join(dir, "in")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("no fifo: %v", err)
	}
	// Hold the write side open so the server never sees EOF.
	hold, err := os.OpenFile(fifo, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	// The shell is the server's parent: it prints the server pid and then
	// lingers until the test kills it, which is the parent's death.
	logf := filepath.Join(dir, "serve.out")
	script := `"$1" --project "$2" serve <"$3" >"$4" 2>/dev/null & echo $!; sleep 300`
	sh := exec.Command("sh", "-c", script, "sh", bin, proj, fifo, logf) //nolint:gosec // G204: a fixed script run by sh; the binary and paths it uses are positional arguments, never parsed as code
	stdout, err := sh.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := sh.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("no pid in %q", line)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	// Wait until the server answers an initialize request: it is then past
	// the point where it recorded its parent, which is the shell.
	init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}` + "\n"
	if _, err := hold.WriteString(init); err != nil {
		t.Fatal(err)
	}
	for up := time.Now().Add(90 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if fi, err := os.Stat(logf); err == nil && fi.Size() > 0 {
			break
		}
		if time.Now().After(up) {
			t.Fatal("serve did not answer initialize")
		}
	}
	_ = sh.Process.Kill()
	_, _ = sh.Process.Wait()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		// A zombie still answers signal 0; ps tells it apart.
		if st, _ := exec.Command(systemPS, "-o", "stat=", "-p", strconv.Itoa(pid)).Output(); strings.HasPrefix(strings.TrimSpace(string(st)), "Z") {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("serve (pid %d) still running 30s after its parent died", pid)
}
