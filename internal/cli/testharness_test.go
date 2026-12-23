package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// runAlone executes one command, `graphlume <name> args...`, in-process
// against an isolated project root, under a root of its own that declares the
// persistent flags NewRoot does (--json, --verbose, --quiet, --project) and
// resolves them in PersistentPreRunE.
//
// A test uses it rather than run() to exercise newCmd itself, without
// depending on where in the root tree the command happens to be registered.
func runAlone(t *testing.T, projectRoot, name string, newCmd func(*Global) *cobra.Command, args ...string) (string, error) {
	t.Helper()
	g := &Global{}
	root := &cobra.Command{
		Use:               "graphlume",
		SilenceUsage:      true,
		SilenceErrors:     true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error { return g.setup(cmd) },
	}
	pf := root.PersistentFlags()
	pf.BoolVar(&g.JSON, "json", false, "emit machine-readable JSON on stdout")
	pf.BoolVarP(&g.Verbose, "verbose", "v", false, "verbose logging")
	pf.BoolVarP(&g.Quiet, "quiet", "q", false, "suppress all logging")
	pf.StringVar(&g.Project, "project", "", "project root")
	root.AddCommand(newCmd(g))

	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append([]string{"--project", projectRoot, "--quiet", name}, args...))
	err := root.ExecuteContext(context.Background())
	return out.String(), err
}

// copyFixture copies fixtures/<name> into an isolated temporary project and
// returns its root. Any index directory in the fixture is left behind.
//
// A copy, not the fixture in place: indexing writes .graphlume/, and a test
// that mutates the repository it is run from is a test people learn to skip.
func copyFixture(t *testing.T, name string) string {
	t.Helper()
	src, err := filepath.Abs(filepath.Join("..", "..", "fixtures", name))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("%s fixture missing at %s: %v", name, src, err)
	}
	dst := isolate(t)
	if err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == IndexDir {
			return filepath.SkipDir
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		b, err := os.ReadFile(p) //nolint:gosec // a fixture inside this repository
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	}); err != nil {
		t.Fatal(err)
	}
	return dst
}

func TestRunAloneResolvesTheRootFlags(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	var json, quiet bool
	var project string
	newProbe := func(g *Global) *cobra.Command {
		return &cobra.Command{Use: "probe", RunE: func(cmd *cobra.Command, args []string) error {
			json, quiet, project = g.JSON, g.Quiet, g.Project
			_, err := cmd.OutOrStdout().Write([]byte("probe " + strings.Join(args, ",")))
			return err
		}}
	}
	out, err := runAlone(t, root, "probe", newProbe, "--json", "a", "b")
	if err != nil {
		t.Fatal(err)
	}
	if out != "probe a,b" {
		t.Errorf("out = %q, want the command's own output", out)
	}
	if !json || !quiet {
		t.Errorf("flags not resolved: json=%v quiet=%v", json, quiet)
	}
	if project == "" {
		t.Errorf("project not resolved, want %q", root)
	}
}

func TestCopyFixtureCopiesTheTreeAndNotItsIndex(t *testing.T) {
	parallelTest(t)
	dst := copyFixture(t, "pycalls")
	src := filepath.Join("..", "..", "fixtures", "pycalls")
	var want []string
	if err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == IndexDir {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(src, p)
			want = append(want, rel)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(want) == 0 {
		t.Fatal("fixture is empty")
	}
	for _, rel := range want {
		a, err := os.ReadFile(filepath.Join(src, rel)) //nolint:gosec // a fixture inside this repository
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dst, rel)) //nolint:gosec // the copy just made
		if err != nil || !bytes.Equal(a, b) {
			t.Errorf("%s: copy differs or is missing (%v)", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dst, IndexDir)); err == nil {
		t.Error("the copy has an index directory before anything indexed it")
	}
}
