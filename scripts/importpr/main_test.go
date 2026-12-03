package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const privGo = `package cli

import (
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/a"
	"github.com/spf13/cobra"
)

// Version names github.com/satyendrakumarsingh/graphlume in a comment.
func Run() { fmt.Println(a.X, cobra.Command{}) }
`

// The public file, as publish.sh writes it: path renamed, imports re-sorted
// by gofmt, then a contributor adds an import and changes the body.
const pubNewGo = `package cli

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/sutrakam/graphlume/internal/a"
	"github.com/sutrakam/graphlume/internal/b"
)

// Version names github.com/sutrakam/graphlume in a comment.
func Run() { fmt.Println(a.X, b.Y, cobra.Command{}) }
`

func TestPortFileGoKeepsPrivatePathsAndTakesTheChange(t *testing.T) {
	out, err := portFile([]byte(privGo), []byte(pubNewGo), true)
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{
		`"github.com/satyendrakumarsingh/graphlume/internal/a"`,
		`"github.com/satyendrakumarsingh/graphlume/internal/b"`,
		"a.X, b.Y, cobra.Command{}",
		"// Version names github.com/satyendrakumarsingh/graphlume in a comment.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("ported file lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, `"github.com/sutrakam/graphlume/`) {
		t.Errorf("a public import path survived:\n%s", got)
	}
	// Publishing the result gives back exactly the public file.
	if fwd := forwardFile(got); fwd != pubNewGo {
		t.Errorf("forward(port) != public new:\n%s", fwd)
	}
}

func TestPortFileTextKeepsUntouchedLinesAndPublicReferences(t *testing.T) {
	priv := "Clone https://github.com/satyendrakumarsingh/graphlume\nREPO=sutrakam/graphlume\nold line\n"
	pubNew := "Clone https://github.com/sutrakam/graphlume\nREPO=sutrakam/graphlume\nnew line\n" +
		"go install github.com/sutrakam/graphlume/cmd/graphlume@latest\n" +
		"pkg=github.com/sutrakam/graphlume/internal/cli\n"
	out, err := portFile([]byte(priv), []byte(pubNew), false)
	if err != nil {
		t.Fatal(err)
	}
	want := "Clone https://github.com/satyendrakumarsingh/graphlume\nREPO=sutrakam/graphlume\nnew line\n" +
		"go install github.com/sutrakam/graphlume/cmd/graphlume@latest\n" +
		"pkg=github.com/satyendrakumarsingh/graphlume/internal/cli\n"
	if string(out) != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
	if forwardFile(string(out)) != pubNew {
		t.Error("forward(port) != public new")
	}
}

func TestExcludedPathsAreRefused(t *testing.T) {
	dir := t.TempDir()
	ex := filepath.Join(dir, "exclude.txt")
	if err := os.WriteFile(ex, []byte("# c\ninternal/studio/\ndocs/plans/\nscripts/publish.sh\ndocs/assets/hero-*\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pats, err := readExcludes(ex)
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{
		"internal/studio/x.go": true, "docs/plans/a.md": true, "scripts/publish.sh": true,
		"docs/assets/hero-dark.svg": true, "internal/cli/root.go": false, "scripts/publish.shx": false,
	} {
		if got := excluded(pats, p); got != want {
			t.Errorf("excluded(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestAlignIsAnLCS(t *testing.T) {
	a := []string{"1", "2", "3", "4", "5"}
	b := []string{"1", "x", "3", "5", "y"}
	from, err := align(a, b)
	if err != nil {
		t.Fatal(err)
	}
	want := []int{0, -1, 2, 4, -1}
	for i := range want {
		if from[i] != want[i] {
			t.Fatalf("align = %v, want %v", from, want)
		}
	}
}

func TestRunRefusesSymlinksAndEscapes(t *testing.T) {
	dir := t.TempDir()
	exp, priv := filepath.Join(dir, "export"), filepath.Join(dir, "private")
	for _, d := range []string{exp, priv} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	secret := filepath.Join(dir, "secret")
	if err := os.WriteFile(secret, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(exp, "leak.txt")); err != nil {
		t.Skip("no symlinks here")
	}
	if err := os.Symlink(dir, filepath.Join(exp, "linkdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"A\tleak.txt\n", "A\tlinkdir/f.txt\n", "A\t../secret\n", "A\t/etc/passwd\n", "A\tmissing.txt\n"} {
		ch := filepath.Join(dir, "changes")
		if err := os.WriteFile(ch, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := run(priv, exp, ch, ""); err == nil {
			t.Errorf("run accepted %q", c)
		}
	}
	if _, err := os.Stat(filepath.Join(priv, "leak.txt")); err == nil {
		t.Error("the symlink target was copied into the private tree")
	}
}
