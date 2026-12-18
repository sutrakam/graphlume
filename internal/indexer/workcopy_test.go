package indexer

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestMakeWorkCopyExcludesBuildOutputAndVCS(t *testing.T) {
	src := writeFiles(t, t.TempDir(), map[string]string{
		"pom.xml": "<project/>", "src/main/java/A.java": "class A {}",
		".git/HEAD": "ref", "target/classes/A.class": "x", "node_modules/x/index.js": "x", ".graphlume/index.db": "x",
	})
	dir, cleanup, err := makeWorkCopy(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"pom.xml", "src/main/java/A.java"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s not copied", f)
		}
	}
	for _, f := range []string{".git", "target", "node_modules", ".graphlume"} {
		if _, err := os.Stat(filepath.Join(dir, f)); !os.IsNotExist(err) {
			t.Errorf("%s copied", f)
		}
	}
	cleanup()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("work copy not removed")
	}
}

func TestMakeWorkCopySkipsLinksLeavingTheRepository(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	src := writeFiles(t, t.TempDir(), map[string]string{"pom.xml": "<project/>", "inner.txt": "x"})
	_ = os.Symlink("/etc/passwd", filepath.Join(src, "out"))
	_ = os.Symlink("inner.txt", filepath.Join(src, "in"))
	dir, cleanup, err := makeWorkCopy(src)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if _, err := os.Lstat(filepath.Join(dir, "out")); !os.IsNotExist(err) {
		t.Error("a link out of the repository was copied")
	}
	if l, err := os.Readlink(filepath.Join(dir, "in")); err != nil || l != "inner.txt" {
		t.Errorf("an inner link was not kept: %q %v", l, err)
	}
}

func dockerJavaFixture(t *testing.T, podman bool) (*Executor, string, string) {
	t.Helper()
	repo := writeFiles(t, t.TempDir(), map[string]string{"pom.xml": "<project/>", "src/A.java": "class A {}"})
	out := t.TempDir()
	t.Setenv(ToolchainDirEnv, filepath.Join(t.TempDir(), "toolchains"))
	r := newFakeRunner("docker")
	banner := "Docker version 27.0.0"
	if podman {
		banner = "podman version 5.2.0"
	}
	r.handlers["docker"] = func(Command) (Result, error) { return Result{Stdout: []byte(banner)}, nil }
	return &Executor{Runner: r, RunnerKind: RunnerDocker, ContainerWorkcopy: true}, repo, out
}

func TestDockerJavaWorkCopyHardensAndMountsACopy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uid")
	}
	e, repo, out := dockerJavaFixture(t, false)
	p := Project{Language: LangJava, Dir: ".", Markers: []string{"pom.xml"}}
	cmd, err := e.dockerJavaCommand(Installed{Indexer: SCIPJava, Image: "img@sha256:x"}, p, "", repo, out, filepath.Join(out, "java.scip"))
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(cmd.Args, " ")
	for _, want := range []string{"--cap-drop=ALL", "--security-opt=no-new-privileges", "--pids-limit=4096", "--read-only",
		"--tmpfs /tmp:rw,exec,nosuid,size=2g", "HOME=/jvm-home", "-Duser.home=/jvm-home", "--targetroot /out/" + slugFor(p) + "-targetroot"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %s", want, joined)
		}
	}
	if slices.Contains(cmd.Args, repo+":/work") {
		t.Fatal("the checkout itself was mounted")
	}
	if cmd.cleanup == nil {
		t.Fatal("no cleanup for the work copy")
	}
	cmd.cleanup()
}

func TestDockerJavaUnderPodmanUsesAnOverlay(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uid")
	}
	e, repo, out := dockerJavaFixture(t, true)
	p := Project{Language: LangJava, Dir: ".", Markers: []string{"pom.xml"}}
	cmd, err := e.dockerJavaCommand(Installed{Indexer: SCIPJava, Image: "img@sha256:x"}, p, "", repo, out, filepath.Join(out, "java.scip"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cmd.Args, repo+":/work:O") || !slices.Contains(cmd.Args, "--userns=keep-id") {
		t.Fatalf("args = %v", cmd.Args)
	}
}

// Without container_workcopy the container keeps its writable root and its
// throwaway home, but the checkout is still not what is mounted.
func TestDockerJavaWithoutWorkcopyKeepsTheCheckoutOut(t *testing.T) {
	e, repo, out := dockerJavaFixture(t, false)
	e.ContainerWorkcopy = false
	p := Project{Language: LangJava, Dir: ".", Markers: []string{"pom.xml"}}
	cmd, err := e.dockerJavaCommand(Installed{Indexer: SCIPJava, Image: "img@sha256:x"}, p, "", repo, out, filepath.Join(out, "java.scip"))
	if err != nil {
		t.Fatal(err)
	}
	if cmd.cleanup != nil {
		defer cmd.cleanup()
	}
	if slices.Contains(cmd.Args, repo+":/work") || slices.Contains(cmd.Args, "--read-only") || slices.Contains(cmd.Args, "HOME=/jvm-home") {
		t.Fatalf("args = %v", cmd.Args)
	}
}
