package indexer

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeJVMHome points the JVM tool search at a temporary home and environment.
func fakeJVMHome(t *testing.T, env map[string]string) string {
	t.Helper()
	home := t.TempDir()
	prevEnv, prevHome := jvmEnvLookup, jvmHome
	jvmEnvLookup = func(k string) string { return env[k] }
	jvmHome = func() string { return home }
	t.Cleanup(func() { jvmEnvLookup, jvmHome = prevEnv, prevHome })
	return home
}

func writeExe(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil { //nolint:gosec // a test stand-in
		t.Fatal(err)
	}
}

// TestAJDKOffPathIsFound: Java and Maven installed through JAVA_HOME and
// SDKMAN, neither on PATH, were reported missing and offered for download.
func TestAJDKOffPathIsFound(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are shell scripts")
	}
	jdk := filepath.Join(t.TempDir(), "jdk-21")
	home := fakeJVMHome(t, map[string]string{"JAVA_HOME": jdk})
	java := filepath.Join(jdk, "bin", "java")
	writeExe(t, java, "#!/bin/sh\necho 'openjdk version \"21.0.2\"' >&2\n")
	mvn := filepath.Join(home, ".sdkman", "candidates", "maven", "current", "bin", "mvn")
	writeExe(t, mvn, "#!/bin/sh\necho 'Apache Maven 3.9.6'\n")

	if got := findOffPath(ToolJava); got != java {
		t.Errorf("java found at %q, want %q", got, java)
	}
	if got := findOffPath(ToolMaven); got != mvn {
		t.Errorf("mvn found at %q, want %q", got, mvn)
	}
	if got := findOffPath(ToolGo); got != "" {
		t.Errorf("Go is not a JVM tool, found %q", got)
	}

	t.Setenv("PATH", t.TempDir()) // nothing on PATH
	st := probeOne(context.Background(), ExecRunner{}, nil, ToolJava)
	if !st.Present || !st.OffPath || st.Path != java {
		t.Fatalf("probe = %+v, want java found off PATH", st)
	}

	tc := Toolchain{Tools: map[Tool]ToolStatus{ToolJava: st, ToolMaven: {Tool: ToolMaven, Present: true, OffPath: true, Path: mvn}}}
	env := jvmEnv([]string{"PATH=/usr/bin"}, tc)
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "PATH="+filepath.Dir(java)) || !strings.Contains(joined, filepath.Dir(mvn)) {
		t.Errorf("the run's PATH does not lead with the found tools:\n%s", joined)
	}
	// JAVA_HOME was set by the user: it is theirs, not replaced.
	if strings.Contains(joined, "JAVA_HOME=") {
		t.Errorf("JAVA_HOME was set although the user had set it:\n%s", joined)
	}
}

// TestAJDKOnlyAnIDEInstalledIsFound: IntelliJ downloads JDKs into the home
// directory and puts none of them on PATH; the newest is used.
func TestAJDKOnlyAnIDEInstalledIsFound(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are shell scripts")
	}
	home := fakeJVMHome(t, map[string]string{})
	for _, v := range []string{"openjdk-17", "openjdk-21"} {
		writeExe(t, filepath.Join(home, ".jdks", v, "bin", "java"), "#!/bin/sh\n")
	}
	want := filepath.Join(home, ".jdks", "openjdk-21", "bin", "java")
	// The home directory is searched before system locations, so the answer
	// does not depend on what the machine running the test has installed.
	if got := findOffPath(ToolJava); got != want {
		t.Errorf("found %q, want %q", got, want)
	}
	env := jvmEnv(nil, Toolchain{Tools: map[Tool]ToolStatus{ToolJava: {Present: true, OffPath: true, Path: want}}})
	if !strings.Contains(strings.Join(env, "\n"), "JAVA_HOME="+filepath.Join(home, ".jdks", "openjdk-21")) {
		t.Errorf("JAVA_HOME not set for the found JDK: %v", env)
	}
}

// TestAFakeRunnerNeverSearchesOffPath: tests decide what exists; a JDK on the
// machine that runs them must not change the answer.
func TestAFakeRunnerNeverSearchesOffPath(t *testing.T) {
	r := newFakeRunner()
	if searchesOffPath(r) {
		t.Fatal("a fake runner searched off PATH")
	}
	if st := probeOne(context.Background(), r, nil, ToolJava); st.Present {
		t.Errorf("java present through a fake runner with none: %+v", st)
	}
}

// TestAnImagePullOutlastsAnIndexerRun: a 2.7 GB image pull was killed by the
// 10-minute indexer run timeout.
func TestAnImagePullOutlastsAnIndexerRun(t *testing.T) {
	if got := pullTimeout(10 * time.Minute); got < time.Hour {
		t.Errorf("pull timeout %s with a 10m run timeout, want at least an hour", got)
	}
	if got := pullTimeout(2 * time.Hour); got != 2*time.Hour {
		t.Errorf("a longer run timeout was shortened to %s", got)
	}
	r := newFakeRunner("docker")
	var pull Command
	r.handle("docker", func(c Command) (Result, error) {
		if len(c.Args) > 0 && c.Args[0] == "pull" {
			pull = c
		}
		return Result{}, nil
	})
	p := &Provisioner{Runner: r, Timeout: 10 * time.Minute}
	pin, _ := PinFor(LangJava)
	_, _ = p.dockerPull(context.Background(), pin)
	if pull.Timeout < time.Hour {
		t.Errorf("docker pull ran with timeout %s", pull.Timeout)
	}
}
