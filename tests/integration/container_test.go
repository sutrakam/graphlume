//go:build container

// Container tests build the image and the release binary locally and run
// them in Docker. They need a running Docker daemon, so they sit behind the
// "container" build tag:
//
//	go test -tags container ./tests/integration -run 'Container|Alpine|Arm64' -count=1
package integration

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const initializeRequest = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"container-test","version":"0"}}}` + "\n"

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func requireDocker(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker is not installed")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("docker daemon is not reachable")
	}
}

// docker runs one docker command and returns stdout and stderr together.
func docker(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

// buildBinary cross-compiles the CLI as a static linux binary.
func buildBinary(t *testing.T, goarch string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "graphlume")
	cmd := exec.Command("go", "build", "-trimpath", "-o", bin, "./cmd/graphlume")
	cmd.Dir = repoRoot(t)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+goarch)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build linux/%s: %v\n%s", goarch, err, out)
	}
	return bin
}

// TestContainerArbitraryUID runs the image as a uid with no passwd entry, the
// way `--user "$(id -u):$(id -g)"` does, and checks that version, init
// --index and the stdio handshake all work against a mounted workspace.
func TestContainerArbitraryUID(t *testing.T) {
	requireDocker(t)
	const image = "graphlume-container-test:local"
	if out, err := docker(t, "", "build", "-t", image, repoRoot(t)); err != nil {
		t.Fatalf("docker build: %v\n%s", err, out)
	}
	t.Cleanup(func() { _, _ = docker(t, "", "rmi", "-f", image) })

	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The host user owns ws; the container's uid is a different one, so the
	// directory must be writable by anyone for the test to be about the image.
	if err := os.Chmod(ws, 0o777); err != nil {
		t.Fatal(err)
	}
	user := "12345:12345"
	run := func(stdin string, args ...string) (string, error) {
		base := []string{"run", "--rm", "-i", "--user", user, "-v", ws + ":/workspace"}
		return docker(t, stdin, append(base, append([]string{image}, args...)...)...)
	}

	if out, err := run("", "version"); err != nil || !strings.Contains(strings.ToLower(out), "graphlume") {
		t.Fatalf("version as %s: %v\n%s", user, err, out)
	}
	if out, err := run("", "init", "--index"); err != nil {
		t.Fatalf("init --index as %s: %v\n%s", user, err, out)
	}
	if _, err := os.Stat(filepath.Join(ws, ".graphlume", "index.db")); err != nil {
		t.Fatalf("init --index left no index in the workspace: %v", err)
	}
	out, _ := run(initializeRequest, "serve")
	if !strings.Contains(out, `"result"`) || !strings.Contains(out, `"serverInfo"`) {
		t.Fatalf("serve --stdio as %s gave no initialize result:\n%s", user, out)
	}
}

// dockerArch maps the daemon's architecture to a GOARCH.
func dockerArch(t *testing.T) string {
	t.Helper()
	out, err := docker(t, "", "info", "--format", "{{.Architecture}}")
	if err != nil {
		t.Fatalf("docker info: %v\n%s", err, out)
	}
	switch strings.TrimSpace(out) {
	case "aarch64", "arm64":
		return "arm64"
	default:
		return "amd64"
	}
}

func runBinaryIn(t *testing.T, platform, image, bin string) string {
	t.Helper()
	args := []string{"run", "--rm"}
	if platform != "" {
		args = append(args, "--platform", platform)
	}
	args = append(args, "-v", bin+":/graphlume:ro", image, "/graphlume", "version")
	out, err := docker(t, "", args...)
	if err != nil {
		t.Fatalf("run version in %s: %v\n%s", image, err, out)
	}
	return out
}

// TestAlpineBinary runs the static linux binary on Alpine, which uses musl
// rather than glibc.
func TestAlpineBinary(t *testing.T) {
	requireDocker(t)
	bin := buildBinary(t, dockerArch(t))
	if out := runBinaryIn(t, "", "alpine:latest", bin); !strings.Contains(strings.ToLower(out), "graphlume") {
		t.Fatalf("unexpected version output on alpine:\n%s", out)
	}
}

// TestArm64Binary runs the linux/arm64 binary under emulation where binfmt
// provides it, and natively on an arm64 daemon.
func TestArm64Binary(t *testing.T) {
	requireDocker(t)
	out, err := docker(t, "", "run", "--rm", "--platform", "linux/arm64", "alpine:latest", "uname", "-m")
	if err != nil || !strings.Contains(out, "aarch64") {
		t.Skipf("linux/arm64 containers are not available here (no binfmt): %v %s", err, strings.TrimSpace(out))
	}
	bin := buildBinary(t, "arm64")
	if got := runBinaryIn(t, "linux/arm64", "alpine:latest", bin); !strings.Contains(strings.ToLower(got), "graphlume") {
		t.Fatalf("unexpected version output on arm64:\n%s", got)
	}
	_ = runtime.GOOS
}
