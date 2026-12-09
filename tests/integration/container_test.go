//go:build container

// Container tests build the image and the release binary locally and run them
// under docker. They skip when docker is not reachable. Run with:
//
//	go test -tags container ./tests/integration -run 'Container|Alpine|Arm64' -count=1
package integration

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const ldflagPkg = "github.com/satyendrakumarsingh/graphlume/internal/cli"

func requireDocker(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not installed")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("docker daemon not reachable")
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

// run executes a command with a timeout and returns combined output.
func run(t *testing.T, stdin string, name string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

// buildImage builds the repository's Dockerfile once per test and removes the
// image afterwards.
func buildImage(t *testing.T) string {
	t.Helper()
	tag := fmt.Sprintf("graphlume-container-test:%d", os.Getpid())
	if out, err := run(t, "", "docker", "build", "-t", tag, repoRoot(t)); err != nil {
		t.Fatalf("docker build: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rmi", "-f", tag).Run() })
	return tag
}

// workspace returns a directory any uid can write, holding one Go file.
func workspace(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	src := "package main\n\nfunc Hello() string { return \"hi\" }\n\nfunc main() { _ = Hello() }\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

const initializeRequest = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"container-test","version":"0"}}}` + "\n"

// TestContainerArbitraryUID runs the image as a uid that exists nowhere in it
// and checks that version, init --index and the stdio handshake all work: the
// process can write .graphlume and HOME.
func TestContainerArbitraryUID(t *testing.T) {
	requireDocker(t)
	tag := buildImage(t)
	ws := workspace(t)
	base := []string{"run", "--rm", "--user", "12345:12345", "-v", ws + ":/workspace"}

	out, err := run(t, "", "docker", append(append([]string{}, base...), tag, "version")...)
	if err != nil {
		t.Fatalf("version: %v\n%s", err, out)
	}

	out, err = run(t, "", "docker", append(append([]string{}, base...), tag, "init", "--index")...)
	if err != nil {
		t.Fatalf("init --index as uid 12345: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(ws, ".graphlume")); err != nil {
		t.Fatalf(".graphlume was not written to the mounted workspace: %v\n%s", err, out)
	}

	// HOME must be writable for user-level configuration.
	out, err = run(t, "", "docker", append(append([]string{}, base...), tag, "doctor")...)
	if strings.Contains(out, "permission denied") {
		t.Fatalf("permission denied as uid 12345 (err %v):\n%s", err, out)
	}

	args := append(append([]string{"run", "-i"}, base[1:]...), tag, "serve")
	out, err = run(t, initializeRequest, "docker", args...)
	if !strings.Contains(out, `"result"`) || !strings.Contains(out, "protocolVersion") {
		t.Fatalf("serve gave no initialize result (err %v):\n%s", err, out)
	}
}

// buildStatic cross-compiles the CLI with cgo off for linux/goarch.
func buildStatic(t *testing.T, goarch string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "graphlume")
	cmd := exec.Command("go", "build", "-trimpath",
		"-ldflags", "-s -w -X "+ldflagPkg+".Version=container-test",
		"-o", bin, "./cmd/graphlume")
	cmd.Dir = repoRoot(t)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+goarch)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build linux/%s: %v\n%s", goarch, err, out)
	}
	return bin
}

func runInAlpine(t *testing.T, platform, bin string) {
	t.Helper()
	ws := workspace(t)
	args := []string{"run", "--rm", "--platform", platform, "-v", bin + ":/usr/local/bin/graphlume:ro", "-v", ws + ":/workspace", "-w", "/workspace", "alpine:3", "graphlume"}
	if out, err := run(t, "", "docker", append(append([]string{}, args...), "version")...); err != nil {
		t.Fatalf("version on %s: %v\n%s", platform, err, out)
	}
	if out, err := run(t, "", "docker", append(append([]string{}, args...), "init", "--index")...); err != nil {
		t.Fatalf("init --index on %s: %v\n%s", platform, err, out)
	}
}

// TestAlpineBinary runs the static linux binary on musl (Alpine).
func TestAlpineBinary(t *testing.T) {
	requireDocker(t)
	arch := runtime.GOARCH
	if arch != "amd64" && arch != "arm64" {
		t.Skipf("no alpine platform for %s", arch)
	}
	runInAlpine(t, "linux/"+arch, buildStatic(t, arch))
}

// TestArm64Binary runs the linux/arm64 binary through binfmt emulation, and
// skips where the host cannot run arm64 containers.
func TestArm64Binary(t *testing.T) {
	requireDocker(t)
	if runtime.GOARCH != "arm64" {
		probe, err := run(t, "", "docker", "run", "--rm", "--platform", "linux/arm64", "alpine:3", "uname", "-m")
		if err != nil || !strings.Contains(probe, "aarch64") {
			t.Skipf("arm64 emulation (binfmt) not available: %v %s", err, strings.TrimSpace(probe))
		}
	}
	runInAlpine(t, "linux/arm64", buildStatic(t, "arm64"))
}
