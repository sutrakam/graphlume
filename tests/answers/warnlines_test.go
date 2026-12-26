package answers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/cli"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

// leads are the words an answer the index cannot stand behind opens with.
var leads = []string{"UNKNOWN", "UNRELIABLE", "UNVERIFIED", "INCOMPLETE", "AMBIGUOUS"}

func hasLead(line string) bool {
	for _, l := range leads {
		if strings.HasPrefix(line, l) {
			return true
		}
	}
	return false
}

// graphlume runs the CLI in-process against root.
func graphlume(t *testing.T, root string, args ...string) (string, error) {
	t.Helper()
	cmd := cli.NewRoot()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append([]string{"--project", root, "--quiet"}, args...))
	err := cmd.ExecuteContext(context.Background())
	return out.String(), err
}

func must(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, err := graphlume(t, root, args...)
	if err != nil {
		t.Fatalf("graphlume %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, root string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	c.Dir = root
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// repo is a committed Go module where Lonely has no caller and Foo has one,
// so the language's calls are read and the index is otherwise sure of itself.
func repo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write(t, root, "go.mod", "module ex\n\ngo 1.22\n")
	write(t, root, "pkg/a.go", "package pkg\n\nfunc Foo() int { return 1 }\n\nfunc Bar() int { return Foo() }\n\nfunc Lonely() int { return 2 }\n")
	git(t, root, "init", "-q")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-qm", "init")
	return root
}

func indexed(t *testing.T, root string) {
	t.Helper()
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	must(t, root, "init")
	must(t, root, "index")
	must(t, root, "resolve", "--accuracy", "fast")
}

// withRegistry opens the project's index for a test to put it in a state an
// interrupted or running pass leaves.
func withRegistry(t *testing.T, root string, fn func(ctx context.Context, reg *registry.Registry, runID int64)) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, ".graphlume", "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if err != nil || run == nil {
		t.Fatalf("current run: %v", err)
	}
	fn(ctx, reg, run.ID)
}

// cliFirstLine is the first line `graphlume callers` prints: the agent tool's
// own first line, above the table.
func cliFirstLine(out string) string {
	return strings.SplitN(strings.TrimLeft(out, "\n"), "\n", 2)[0]
}

// toolFirstLine is the line under the SYSTEM METADATA banner.
func toolFirstLine(out string) string {
	lines := strings.Split(out, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "=== SYSTEM METADATA") && i+1 < len(lines) {
			return lines[i+1]
		}
	}
	return strings.SplitN(out, "\n", 2)[0]
}

// askBoth asks callers and references of name through the CLI and through the
// agent tool, and fails for every answer whose first line has no lead word.
func askBoth(t *testing.T, root, name string) {
	t.Helper()
	for _, q := range []string{"callers", "references"} {
		out := must(t, root, q, name)
		if first := cliFirstLine(out); !hasLead(first) {
			t.Errorf("CLI %s %s: first line has no lead word: %q\n%s", q, name, first, out)
		}
		out = must(t, root, "tool", "call", q, "name="+name)
		if first := toolFirstLine(out); !hasLead(first) {
			t.Errorf("tool %s %s: first line has no lead word: %q\n%s", q, name, first, out)
		}
	}
}

// TestEmptyAnswersCarryALeadWhenTheIndexCouldNotSeeEverything is check 8 of the
// pre-release audit: each state below leaves a callers or references answer for
// a symbol nothing calls empty, and the emptiness may be the state's doing.
func TestEmptyAnswersCarryALeadWhenTheIndexCouldNotSeeEverything(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, root string)
	}{
		{"enrich running", func(t *testing.T, root string) {
			st := map[string]any{
				"version": 1, "pid": os.Getpid(), "executable": "graphlume", "binary_version": "test",
				"started_unix": time.Now().Unix(), "heartbeat_unix": time.Now().Unix(), "base_run": 1,
				"phase": "running", "steps": []map[string]any{{"project": ".", "indexer": "scip-go", "status": "running"}},
			}
			b, _ := json.Marshal(st)
			write(t, root, ".graphlume/enrich/state.json", string(b))
		}},
		{"incremental update part way", func(t *testing.T, root string) {
			withRegistry(t, root, func(ctx context.Context, reg *registry.Registry, runID int64) {
				if err := reg.SetPendingChanges(ctx, runID, []registry.PendingChange{{Path: "pkg/b.go", Kind: "added"}}); err != nil {
					t.Fatal(err)
				}
			})
		}},
		{"sliced resolve part way", func(t *testing.T, root string) {
			withRegistry(t, root, func(ctx context.Context, reg *registry.Registry, runID int64) {
				if err := reg.ReplaceResolveQueue(ctx, runID, []string{"pkg/a.go"}, registry.ResolveOwed{GoTypes: true}); err != nil {
					t.Fatal(err)
				}
			})
		}},
		{"stale index", func(t *testing.T, root string) {
			write(t, root, "pkg/b.go", "package pkg\n\nfunc Uses() int { return Lonely() }\n")
			git(t, root, "add", "-A")
			git(t, root, "commit", "-qm", "a caller the index has not seen")
		}},
		{"uncommitted edit to an indexed file", func(t *testing.T, root string) {
			// Not committed and not re-indexed: HEAD has not moved, the file has.
			write(t, root, "pkg/a.go", "package pkg\n\nfunc Foo() int { return 1 }\n\nfunc Bar() int { return Foo() + Lonely() }\n\nfunc Lonely() int { return 2 }\n")
		}},
		{"file skipped for size", func(t *testing.T, root string) {
			// Over the hard limit for a line scan: not parsed and not
			// searchable, so nothing about what it calls is in the index.
			body := "package pkg\n\nfunc Big() int { return Lonely() }\n" +
				strings.Repeat("// "+strings.Repeat("x", 90)+"\n", 190000)
			write(t, root, "pkg/big.go", body)
			must(t, root, "index")
			must(t, root, "resolve", "--accuracy", "fast")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := repo(t)
			indexed(t, root)
			c.setup(t, root)
			askBoth(t, root, "Lonely")
		})
	}
}

// TestASettledIndexAnswersEmptyWithoutALead guards the other side: with
// nothing part built, stale or skipped, an empty answer about a language whose
// calls the index reads is a plain zero.
func TestASettledIndexAnswersEmptyWithoutALead(t *testing.T) {
	root := repo(t)
	indexed(t, root)
	out := must(t, root, "tool", "call", "callers", "name=Lonely")
	if first := toolFirstLine(out); hasLead(first) || !strings.HasPrefix(first, "0 caller(s) of Lonely") {
		t.Errorf("settled index: first line = %q\n%s", first, out)
	}
}

// TestANameOnlyATextOnlyFileHoldsSaysUnknown: a definition in a language the
// index stores as text only is not a symbol, so asking for its callers must
// not read as "no such symbol, nothing to see".
func TestANameOnlyATextOnlyFileHoldsSaysUnknown(t *testing.T) {
	root := repo(t)
	write(t, root, "tools.nu", "def greet [] { echo hi }\n\ngreet\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-qm", "nu")
	indexed(t, root)
	for _, q := range []string{"callers", "references"} {
		out := must(t, root, "tool", "call", q, "name=greet")
		first := toolFirstLine(out)
		if !strings.HasPrefix(first, "UNKNOWN") || !strings.Contains(out, "tools.nu") {
			t.Errorf("tool %s greet: want an UNKNOWN first line naming tools.nu, got %q\n%s", q, first, out)
		}
		// The CLI refuses a name it cannot select, with a non-zero exit.
		if cliOut, err := graphlume(t, root, q, "greet"); err == nil {
			t.Errorf("CLI %s greet succeeded:\n%s", q, cliOut)
		}
	}
	// A lookup by name says it too, on both paths, as do the CLI commands that
	// need a definition to start from.
	out := must(t, root, "tool", "call", "symbol", "name=greet")
	if first := toolFirstLine(out); !strings.HasPrefix(first, "UNKNOWN") || !strings.Contains(first, "tools.nu") {
		t.Errorf("tool symbol greet: want an UNKNOWN first line naming tools.nu, got %q\n%s", first, out)
	}
	out = must(t, root, "tool", "call", "symbol", "name=greet", "kind=function")
	if first := toolFirstLine(out); strings.HasPrefix(first, "UNKNOWN") || !strings.Contains(out, "tools.nu") {
		t.Errorf("tool symbol greet kind=function: want tools.nu in a note, got %q\n%s", first, out)
	}
	for _, q := range []string{"symbol", "references", "callers", "callees", "explore"} {
		cliOut, err := graphlume(t, root, q, "greet")
		if err == nil {
			t.Errorf("CLI %s greet succeeded:\n%s", q, cliOut)
			continue
		}
		if said := cliOut + err.Error(); !strings.Contains(said, "tools.nu") {
			t.Errorf("CLI %s greet does not name tools.nu:\n%s", q, said)
		}
	}
	cliOut, _ := graphlume(t, root, "symbol", "greet", "--json")
	if !strings.Contains(cliOut, `"text_only_files"`) || !strings.Contains(cliOut, "tools.nu") {
		t.Errorf("CLI symbol greet --json does not list tools.nu:\n%s", cliOut)
	}
	// A name nothing holds is a plain miss.
	cliOut, _ = graphlume(t, root, "symbol", "nowhere_at_all")
	if strings.Contains(cliOut, "text only") {
		t.Errorf("CLI symbol of a name no file holds:\n%s", cliOut)
	}
}

// TestAnEmptySearchSaysWhichFilesItCannotSee: a file of a type nothing
// recognises is not searched, and a search that finds nothing must say so.
func TestAnEmptySearchSaysWhichFilesItCannotSee(t *testing.T) {
	root := repo(t)
	indexed(t, root)
	if out := must(t, root, "search", "zqnowhere"); !strings.Contains(out, "does not recognise") {
		t.Errorf("CLI search:\n%s", out)
	}
	if out := must(t, root, "tool", "call", "search", "query=zqnowhere"); !strings.Contains(out, "does not recognise") {
		t.Errorf("tool search:\n%s", out)
	}
}

// TestNoIndexIsRefusedAndCreatesNothing: asking a project with no index fails
// loudly on both paths and leaves no database file behind.
func TestNoIndexIsRefusedAndCreatesNothing(t *testing.T) {
	root := repo(t)
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	for _, args := range [][]string{{"callers", "Foo"}, {"references", "Foo"}, {"tool", "call", "callers", "name=Foo"}, {"tool", "call", "references", "name=Foo"}} {
		out, err := graphlume(t, root, args...)
		if err == nil {
			t.Errorf("%v with no index succeeded:\n%s", args, out)
		}
		if !strings.Contains(out+fmt.Sprint(err), "no index") {
			t.Errorf("%v: the refusal does not say there is no index:\n%s", args, out)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".graphlume")); !os.IsNotExist(err) {
		t.Errorf("a query against a project with no index created .graphlume (stat: %v)", err)
	}
}

// TestUnknownProjectIsRefused is the CLI's form of an unknown root.
func TestUnknownProjectIsRefused(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "not-there")
	for _, args := range [][]string{{"callers", "Foo"}, {"tool", "call", "callers", "name=Foo"}} {
		if out, err := graphlume(t, missing, args...); err == nil {
			t.Errorf("%v against %s succeeded:\n%s", args, missing, out)
		}
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Errorf("asking an unknown project created it (stat: %v)", err)
	}
}

// TestAnOversizeFileWarnsOnlyWhereItCouldHoldTheAnswer: a minified JavaScript
// bundle too large to parse could hold a call of a JavaScript function, never
// of a Go one. An empty Go answer stays a plain zero; an empty JavaScript
// answer says the bundle was not read.
func TestAnOversizeFileWarnsOnlyWhereItCouldHoldTheAnswer(t *testing.T) {
	root := repo(t)
	write(t, root, "web/app.js", "function lonelyJs() { return 1 }\n\nfunction used() { return 2 }\n\nfunction main() { return used() }\n")
	write(t, root, "web/bundle.js", "function bundled(){return lonelyJs()}"+strings.Repeat(";var x=1", 2200000)+"\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-qm", "web")
	indexed(t, root)

	out := must(t, root, "tool", "call", "callers", "name=Lonely")
	if first := toolFirstLine(out); hasLead(first) {
		t.Errorf("Go callers warned about a JavaScript bundle: %q\n%s", first, out)
	}
	out = must(t, root, "tool", "call", "callers", "name=lonelyJs")
	if first := toolFirstLine(out); !strings.HasPrefix(first, "INCOMPLETE") || !strings.Contains(first, "bundle.js") {
		t.Errorf("JavaScript callers did not name the unread bundle: %q\n%s", first, out)
	}
	out = must(t, root, "callers", "lonelyJs")
	if first := cliFirstLine(out); !strings.HasPrefix(first, "INCOMPLETE") {
		t.Errorf("CLI JavaScript callers has no INCOMPLETE lead: %q\n%s", first, out)
	}
}

// TestAnUncommittedEditTheIndexTookInIsNotReported: a file that differs from
// HEAD but was indexed as it now stands is not an edit the index missed.
func TestAnUncommittedEditTheIndexTookInIsNotReported(t *testing.T) {
	root := repo(t)
	write(t, root, "pkg/a.go", "package pkg\n\nfunc Foo() int { return 1 }\n\nfunc Bar() int { return Foo() }\n\nfunc Lonely() int { return 3 }\n")
	indexed(t, root)
	out := must(t, root, "tool", "call", "callers", "name=Lonely")
	if first := toolFirstLine(out); hasLead(first) {
		t.Errorf("an edit the index holds was reported: %q\n%s", first, out)
	}
}
