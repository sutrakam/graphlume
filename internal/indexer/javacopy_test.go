package indexer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeJavaTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCopyJavaTreeKeepsSourcesAndLeavesBuildOutput(t *testing.T) {
	src := t.TempDir()
	writeJavaTree(t, src, map[string]string{
		"pom.xml":                     "<project/>",
		"src/main/java/A.java":        "class A {}",
		"target/classes/A.class":      "x",
		"lib/pom.xml":                 "<project/>",
		"lib/target/lib.jar":          "x",
		"gradle-mod/build.gradle":     "",
		"gradle-mod/build/out.txt":    "x",
		"gradle-mod/.gradle/cache":    "x",
		"docs/build/index.html":       "kept: no gradle file beside it",
		".git/HEAD":                   "ref",
		".graphlume/index.db":         "db",
		"web/node_modules/x/index.js": "x",
	})
	if err := os.Symlink("src", filepath.Join(src, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	dst := filepath.Join(t.TempDir(), "copy")
	if err := copyJavaTree(src, dst); err != nil {
		t.Fatal(err)
	}
	for _, keep := range []string{"pom.xml", "src/main/java/A.java", "lib/pom.xml", "gradle-mod/build.gradle", "docs/build/index.html"} {
		if _, err := os.Stat(filepath.Join(dst, filepath.FromSlash(keep))); err != nil {
			t.Errorf("%s was not copied: %v", keep, err)
		}
	}
	for _, skip := range []string{"target", "lib/target", "gradle-mod/build", "gradle-mod/.gradle", ".git", ".graphlume", "web/node_modules"} {
		if _, err := os.Lstat(filepath.Join(dst, filepath.FromSlash(skip))); !os.IsNotExist(err) {
			t.Errorf("%s was copied: %v", skip, err)
		}
	}
	if l, err := os.Readlink(filepath.Join(dst, "link")); err != nil || l != "src" {
		t.Errorf("symlink = %q, %v; want it copied as a link to src", l, err)
	}
}

// A copy into a directory inside the source must not copy itself.
func TestCopyJavaTreeSkipsItsOwnDestination(t *testing.T) {
	src := t.TempDir()
	writeJavaTree(t, src, map[string]string{"pom.xml": "<project/>"})
	dst := filepath.Join(src, "out", "copy")
	if err := copyJavaTree(src, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "out")); !os.IsNotExist(err) {
		t.Fatalf("the copy contains itself: %v", err)
	}
}

// The Maven build runs in the copy, and the user's target/ is untouched.
func TestMavenRunsInADisposableCopy(t *testing.T) {
	repo := t.TempDir()
	writeJavaTree(t, repo, map[string]string{
		"pom.xml":                "<project/>",
		"src/main/java/A.java":   "class A {}",
		"target/classes/A.class": "the user's build",
	})
	out := t.TempDir()
	r := newFakeRunner("scip-java")
	r.handle("scip-java", func(c Command) (Result, error) {
		// What `mvn clean` would do, in whatever directory it was given.
		_ = os.RemoveAll(filepath.Join(c.Dir, "target"))
		return Result{ExitCode: 0}, nil
	})
	e := &Executor{Runner: r, AllowRepoBuild: true}
	inst := Installed{Indexer: SCIPJava, Path: "/opt/scip-java"}
	p := Project{Language: LangJava, Markers: []string{"pom.xml"}}
	_, _ = e.Run(context.Background(), inst, p, repo, out) // no .scip is produced by the fake; only the command matters

	r.mu.Lock()
	cmds := append([]Command(nil), r.recorded...)
	r.mu.Unlock()
	if len(cmds) == 0 {
		t.Fatal("scip-java was not run")
	}
	if !strings.HasPrefix(cmds[0].Dir, out) {
		t.Fatalf("Maven ran in %s; want a copy under %s", cmds[0].Dir, out)
	}
	if b, err := os.ReadFile(filepath.Join(repo, "target", "classes", "A.class")); err != nil || string(b) != "the user's build" {
		t.Fatalf("the user's target/ was touched: %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(out, slugFor(p)+"-src")); !os.IsNotExist(err) {
		t.Errorf("the copy was left behind: %v", err)
	}
}
