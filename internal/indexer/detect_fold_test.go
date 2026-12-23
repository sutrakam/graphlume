package indexer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func foldWrite(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func foldDirs(t *testing.T, root string, max int) []string {
	t.Helper()
	ps, _, err := detectFolding(context.Background(), root, nil, max)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range ps {
		out = append(out, string(p.Language)+":"+p.Dir)
	}
	return out
}

func TestMavenReactorFolded(t *testing.T) {
	root := t.TempDir()
	foldWrite(t, root, "pom.xml", "<project><modules><module>a</module><module>libs/b</module></modules></project>")
	foldWrite(t, root, "a/pom.xml", "<project/>")
	foldWrite(t, root, "libs/b/pom.xml", "<project/>")
	foldWrite(t, root, "other/pom.xml", "<project/>")
	got := strings.Join(foldDirs(t, root, 200), ",")
	if got != string(LangJava)+":.,"+string(LangJava)+":other" {
		t.Fatalf("got %s", got)
	}
}

func TestGradleMultiProjectFolded(t *testing.T) {
	root := t.TempDir()
	foldWrite(t, root, "settings.gradle", "rootProject.name='x'\ninclude 'app', ':libs:core'\n")
	foldWrite(t, root, "build.gradle", "")
	foldWrite(t, root, "app/build.gradle", "")
	foldWrite(t, root, "libs/core/build.gradle.kts", "")
	foldWrite(t, root, "tools/build.gradle", "")
	got := strings.Join(foldDirs(t, root, 200), ",")
	if got != string(LangJava)+":.,"+string(LangJava)+":tools" {
		t.Fatalf("got %s", got)
	}
}

func TestSlnFolded(t *testing.T) {
	root := t.TempDir()
	foldWrite(t, root, "all.sln", "Project(\"{FAE04EC0}\") = \"A\", \"src\\A\\A.csproj\", \"{1}\"\nEndProject\n")
	foldWrite(t, root, "src/A/A.csproj", "")
	foldWrite(t, root, "src/A/x.cs", "")
	foldWrite(t, root, "loose/L.csproj", "")
	foldWrite(t, root, "x.slnx", "<Solution><Project Path=\"loose/L.csproj\" /></Solution>")
	got := strings.Join(foldDirs(t, root, 200), ",")
	if got != string(LangCSharp)+":." {
		t.Fatalf("got %s", got)
	}
}

func TestFoldCapRespected(t *testing.T) {
	root := t.TempDir()
	var mods strings.Builder
	for i := 0; i < 5; i++ {
		fmt.Fprintf(&mods, "<module>m%d</module>", i)
		foldWrite(t, root, fmt.Sprintf("m%d/pom.xml", i), "<project/>")
	}
	foldWrite(t, root, "pom.xml", "<project><modules>"+mods.String()+"</modules></project>")
	got := foldDirs(t, root, 2)
	if len(got) != 1+3 {
		t.Fatalf("root plus 3 unfolded expected, got %v", got)
	}
}

// A settings.gradle that is a link to a file outside the repository is not
// read: the build file is repository content, and its module list must come
// from inside the checkout.
func TestFoldIgnoresBuildFileLinkedOutside(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "settings.gradle")
	if err := os.WriteFile(outside, []byte("include 'app'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	foldWrite(t, root, "build.gradle", "")
	foldWrite(t, root, "app/build.gradle", "")
	if err := os.Symlink(outside, filepath.Join(root, "settings.gradle")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	got := strings.Join(foldDirs(t, root, 200), ",")
	if got != string(LangJava)+":.,"+string(LangJava)+":app" {
		t.Fatalf("a build file linked outside the repository folded modules: got %s", got)
	}
}
