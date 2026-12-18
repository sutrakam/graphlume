package indexer

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestJavaOfflineNeedsAWarmedHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uid")
	}
	e, repo, out := dockerJavaFixture(t, false)
	e.JavaNetwork, e.JavaOffline = true, true
	p := Project{Language: LangJava, Dir: ".", Markers: []string{"pom.xml"}}
	build := func() []string {
		cmd, err := e.dockerJavaCommand(Installed{Indexer: SCIPJava, Image: "img@sha256:x"}, p, "", repo, out, filepath.Join(out, "java.scip"))
		if err != nil {
			t.Fatal(err)
		}
		if cmd.cleanup != nil {
			cmd.cleanup()
		}
		return cmd.Args
	}
	if args := build(); slices.Contains(args, "--network=none") {
		t.Fatal("offline before the cache was warmed")
	}
	if err := os.MkdirAll(JVMHomeDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := MarkJVMHomeWarmed(); err != nil {
		t.Fatal(err)
	}
	args := build()
	if !slices.Contains(args, "--network=none") || !slices.Contains(args, "MAVEN_ARGS=-o") {
		t.Fatalf("args = %v", args)
	}
}

func TestJavaOfflineGradleGetsOfflineFlag(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uid")
	}
	e, _, out := dockerJavaFixture(t, false)
	e.JavaOffline = true
	repo := writeFiles(t, t.TempDir(), map[string]string{"build.gradle": "", "settings.gradle": ""})
	_ = os.MkdirAll(JVMHomeDir(), 0o750)
	_ = MarkJVMHomeWarmed()
	p := Project{Language: LangJava, Dir: ".", Markers: []string{"build.gradle", "settings.gradle"}}
	cmd, err := e.dockerJavaCommand(Installed{Indexer: SCIPJava, Image: "img@sha256:x"}, p, "", repo, out, filepath.Join(out, "java.scip"))
	if err != nil {
		t.Fatal(err)
	}
	defer cmd.cleanup()
	if cmd.Args[len(cmd.Args)-1] != "--offline" || !strings.Contains(strings.Join(cmd.Args, " "), "--network=none") {
		t.Fatalf("args = %v", cmd.Args)
	}
}
