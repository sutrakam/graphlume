package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// ptyInstallSh runs install.sh with a pseudo-terminal as its terminal, typing
// answer at the first prompt. It returns the output and the HOME used.
func ptyInstallSh(t *testing.T, answer string, args ...string) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is needed to give install.sh a terminal")
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	release, _, _, _ := installShRelease(t, "v9.9.9")
	bin := t.TempDir()
	writeStub(t, bin, "curl", strings.TrimPrefix(serveCurl(release, ""), "#!/bin/sh\n"))
	home := t.TempDir()
	dest := filepath.Join(t.TempDir(), "bin")
	const driver = `
import os, pty, sys, select
answer, script, args = sys.argv[1], sys.argv[2], sys.argv[3:]
pid, fd = pty.fork()
if pid == 0:
    os.execvp("sh", ["sh", script] + args)
out = b""
sent = False
while True:
    r, _, _ = select.select([fd], [], [], 30)
    if not r:
        break
    try:
        d = os.read(fd, 4096)
    except OSError:
        break
    if not d:
        break
    out += d
    if not sent and b"[y/N]" in out:
        os.write(fd, (answer + "\n").encode())
        sent = True
os.waitpid(pid, 0)
sys.stdout.write(out.decode(errors="replace"))
`
	cmd := exec.Command("python3", append([]string{"-I", "-c", driver, answer, script, "--dir", dest, "--version", "v9.9.9"}, args...)...) //nolint:gosec // the repository's own installer
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+hostTools(t), "HOME="+home, "SHELL=/bin/zsh", "ZDOTDIR="+home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("install.sh under a terminal failed: %v\n%s", err, out)
	}
	return string(out), home
}

func TestInstallShPathOffer(t *testing.T) {
	skipUnlessSlow(t)
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is the macOS and Linux installer")
	}
	out, home := ptyInstallSh(t, "y")
	rc, err := os.ReadFile(filepath.Join(home, ".zshrc"))
	if err != nil {
		t.Fatalf("the offer was accepted but .zshrc was not written: %v\n%s", err, out)
	}
	if !strings.Contains(string(rc), `export PATH="`) || !strings.Contains(string(rc), "/bin:$PATH") {
		t.Errorf(".zshrc lacks the PATH line:\n%s", rc)
	}

	// Declining leaves the file alone.
	out, home = ptyInstallSh(t, "n")
	if _, err := os.Stat(filepath.Join(home, ".zshrc")); err == nil {
		t.Errorf("declined, yet .zshrc was written:\n%s", out)
	}
}

func TestInstallShNoModifyPath(t *testing.T) {
	skipUnlessSlow(t)
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is the macOS and Linux installer")
	}
	// With a terminal and --no-modify-path: no prompt, no write.
	out, home := ptyInstallSh(t, "y", "--no-modify-path")
	if strings.Contains(out, "[y/N]") {
		t.Errorf("--no-modify-path still asked:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(home, ".zshrc")); err == nil {
		t.Errorf("--no-modify-path wrote .zshrc")
	}

	// Without a terminal: only print, never write.
	release, _, _, _ := installShRelease(t, "v9.9.9")
	bin := t.TempDir()
	writeStub(t, bin, "curl", strings.TrimPrefix(serveCurl(release, ""), "#!/bin/sh\n"))
	home = t.TempDir()
	dest := filepath.Join(t.TempDir(), "bin")
	out, err := runInstallSh(t, bin, []string{"HOME=" + home, "SHELL=/bin/zsh", "ZDOTDIR=" + home}, "--dir", dest, "--version", "v9.9.9")
	if err != nil {
		t.Fatalf("install.sh failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "is not on PATH") || strings.Contains(out, "[y/N]") {
		t.Errorf("without a terminal want the note only:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(home, ".zshrc")); err == nil {
		t.Errorf("without a terminal .zshrc was written")
	}
}
