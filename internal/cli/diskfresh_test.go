package cli

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/config"
	devmcp "github.com/sutrakam/graphlume/internal/mcp"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

// diskSession indexes a small Go project, committed to git, with a file of
// no language GraphLume reads and an excluded directory, and opens the tool
// server over it.
//
// The tests that use it run one at a time, with the walk budgets raised: on a
// loaded machine a 1.5 s budget is sometimes spent before a six-file walk is
// scheduled, and the answer then rightly says "not compared".
func diskSession(t *testing.T, checkEdits bool) (root string, inv *devmcp.Invoker) {
	t.Helper()
	oldDisk, oldStatus := diskCompareBudget, statusWalkBudget
	t.Cleanup(func() { diskCompareBudget, statusWalkBudget = oldDisk, oldStatus })
	diskCompareBudget, statusWalkBudget = time.Minute, time.Minute
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root = isolate(t)
	writeFiles(t, root, map[string]string{
		"go.mod":         "module example.com/fresh\n\ngo 1.22\n",
		"a.go":           "package fresh\n\nfunc Helper(s string) string { return s }\n\nfunc Use() string { return Helper(\"x\") }\n",
		"b.go":           "package fresh\n\nfunc Other() string { return Helper(\"y\") }\n",
		"notes.zzq":      "no language reads this\n",
		"gen/gen.go":     "package gen\n\nfunc Generated() {}\n",
		"pkg/p.go":       "package pkg\n\nfunc P() {}\n",
		".graphlume.yml": "index:\n  exclude:\n    - gen/**\n",
	})
	// A directory holding no file at all: git does not keep it, the walk
	// still enters it.
	if err := os.MkdirAll(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "init", "-q")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-q", "-m", "one")
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	g := &Global{Project: root, Quiet: true}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", root, "--quiet", "version"})
	cmd.SetOut(io.Discard)
	if err := g.setup(cmd); err != nil {
		t.Fatalf("configure: %v", err)
	}
	ctx := context.Background()
	srv, closeServer, err := openAgentServer(ctx, g, agentServerOptions{Profile: config.MCPFull, CheckEdits: checkEdits})
	if err != nil {
		t.Fatalf("open agent server: %v", err)
	}
	t.Cleanup(closeServer)
	inv, err = srv.NewInvoker(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = inv.Close() })
	return root, inv
}

type freshnessOf struct {
	Provenance struct {
		Freshness      string   `json:"freshness"`
		ChangedOnDisk  int      `json:"changed_on_disk"`
		ChangedFiles   []string `json:"changed_files"`
		RefreshedFiles []string `json:"refreshed_files"`
		Caveat         string   `json:"caveat"`
	} `json:"provenance"`
}

func askFresh(t *testing.T, inv *devmcp.Invoker) (string, freshnessOf) {
	t.Helper()
	res, err := inv.Call(context.Background(), "callers", json.RawMessage(`{"name":"Helper"}`))
	if err != nil {
		t.Fatalf("callers: %v", err)
	}
	var f freshnessOf
	if err := json.Unmarshal(res.Structured, &f); err != nil {
		t.Fatalf("structured: %v", err)
	}
	return res.Text, f
}

// firstAnswerLine is the answer's first line after the metadata header.
func firstAnswerLine(text string) string {
	for _, l := range strings.Split(text, "\n") {
		if l != "" && !strings.HasPrefix(l, "===") {
			return l
		}
	}
	return ""
}

func wantCurrent(t *testing.T, when, text string, f freshnessOf) {
	t.Helper()
	if f.Provenance.Freshness != "current" || f.Provenance.ChangedOnDisk != 0 {
		t.Fatalf("%s: freshness %q, changed_on_disk %d, want current and 0\n%s",
			when, f.Provenance.Freshness, f.Provenance.ChangedOnDisk, text)
	}
	if !strings.Contains(text, "freshness: current") || !strings.Contains(f.Provenance.Caveat, "match the index") &&
		!strings.Contains(f.Provenance.Caveat, "Working-tree edits saved") {
		t.Errorf("%s: the answer does not say the files on disk match the index:\n%s", when, text)
	}
}

func wantStale(t *testing.T, when, text string, f freshnessOf, files ...string) {
	t.Helper()
	if f.Provenance.Freshness != "stale" || f.Provenance.ChangedOnDisk != len(files) ||
		strings.Join(f.Provenance.ChangedFiles, ",") != strings.Join(files, ",") {
		t.Fatalf("%s: freshness %q, changed %d %v, want stale with %v\n%s",
			when, f.Provenance.Freshness, f.Provenance.ChangedOnDisk, f.Provenance.ChangedFiles, files, text)
	}
	if !strings.Contains(text, "freshness: stale") || !strings.Contains(text, "changed since index: ") ||
		!strings.Contains(text, files[0]) {
		t.Errorf("%s: the text does not say stale and name the files:\n%s", when, text)
	}
}

// D16: with the edit check off, a saved edit not yet indexed made the next
// answer say "freshness: current". It now says stale and names the file;
// once indexed, current again.
func TestFreshnessNamesAnUncommittedEditUntilIndexed(t *testing.T) {
	root, inv := diskSession(t, false)
	text, f := askFresh(t, inv)
	wantCurrent(t, "before the edit", text, f)

	writeFiles(t, root, map[string]string{
		"a.go": "package fresh\n\nfunc Helper(s string) string { return s }\n\nfunc Use() string { return Helper(\"x\") }\n\nfunc NewCaller() string { return Helper(\"n\") }\n",
	})
	text, f = askFresh(t, inv)
	wantStale(t, "right after the edit", text, f, "a.go")
	if lead := firstAnswerLine(text); !strings.HasPrefix(lead, "UNRELIABLE") || !strings.Contains(lead, "a.go") {
		t.Errorf("an answer resting on the edited file must open UNRELIABLE and name it:\n%s", text)
	}

	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	text, f = askFresh(t, inv)
	wantCurrent(t, "after index", text, f)
}

// D7: with the edit check on, an edit made inside its interval was not
// checked and the answer said current. A stat of the files the last check saw
// now finds it, so the check runs at once and the answer includes the edit.
func TestFreshnessCatchesAnEditInsideTheCheckInterval(t *testing.T) {
	root, inv := diskSession(t, true)
	text, f := askFresh(t, inv)
	wantCurrent(t, "first answer", text, f)

	writeFiles(t, root, map[string]string{
		"b.go": "package fresh\n\nfunc Other() string { return Helper(\"y\") }\n\nfunc Third() string { return Helper(\"z\") }\n",
	})
	// No wait: the check's interval (checkFloor) has not passed.
	text, f = askFresh(t, inv)
	wantCurrent(t, "right after the edit", text, f)
	if strings.Join(f.Provenance.RefreshedFiles, ",") != "b.go" {
		t.Errorf("refreshed_files = %v, want [b.go]\n%s", f.Provenance.RefreshedFiles, text)
	}
	if !strings.Contains(text, "Third") {
		t.Errorf("the new caller is not in the answer:\n%s", text)
	}
}

// Files GraphLume does not index (excluded, or of no language it reads)
// never make the index stale, edited or added.
func TestFreshnessIgnoresFilesGraphLumeDoesNotIndex(t *testing.T) {
	root, inv := diskSession(t, false)
	text, f := askFresh(t, inv)
	wantCurrent(t, "before", text, f)

	writeFiles(t, root, map[string]string{
		"notes.zzq":     "edited, still no language\nand longer\n",
		"more.zzq":      "a new file of no language\n",
		"gen/gen.go":    "package gen\n\nfunc Generated() {}\n\nfunc More() {}\n",
		"gen/new.go":    "package gen\n\nfunc New() {}\n",
		"image.bin.png": "\x89PNG\r\n\x1a\n\x00\x00\x00\x00binary",
	})
	text, f = askFresh(t, inv)
	wantCurrent(t, "after editing ignored files", text, f)
}

// Some files have no language and are read by the indexer all the same: a
// gettext catalogue, .env, a Gradle script, a Dockerfile variant. An edited,
// added or deleted one is a change like any other; a file of no language the
// indexer does not read, beside them, still is not.
func TestFreshnessCountsFilesReadWithoutALanguage(t *testing.T) {
	root, inv := diskSession(t, false)
	index := func(when string) {
		t.Helper()
		if out, err := run(t, root, "index"); err != nil {
			t.Fatalf("index %s: %v\n%s", when, err, out)
		}
		text, f := askFresh(t, inv)
		wantCurrent(t, when, text, f)
	}
	added := map[string]string{
		".env":           "API_URL=http://localhost\n",
		"Dockerfile.dev": "FROM alpine:3.20\nEXPOSE 8080\n",
		"build.gradle":   "dependencies {\n    implementation 'com.google.guava:guava:33.0.0-jre'\n}\n",
		"po/app.pot":     "msgid \"Save\"\nmsgstr \"\"\n",
		"po/fr.po":       "msgid \"Save\"\nmsgstr \"Enregistrer\"\n",
	}
	edited := map[string]string{
		".env":           added[".env"] + "API_KEY_NAME=x\n",
		"Dockerfile.dev": added["Dockerfile.dev"] + "EXPOSE 9090\n",
		"build.gradle":   added["build.gradle"] + "// more\n",
		"po/app.pot":     added["po/app.pot"] + "\nmsgid \"Open\"\nmsgstr \"\"\n",
		"po/fr.po":       added["po/fr.po"] + "\nmsgid \"Open\"\nmsgstr \"Ouvrir\"\n",
	}
	want := slices.Sorted(maps.Keys(added))

	writeFiles(t, root, added)
	writeFiles(t, root, map[string]string{"more.zzq": "a new file nothing reads\n"})
	text, f := askFresh(t, inv)
	wantStale(t, "after adding", text, f, want...)
	index("once the new files are indexed")

	// The premise: none of them has a language.
	db, err := store.Open(context.Background(), store.Options{Path: filepath.Join(root, IndexDir, IndexFile)})
	if err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db)
	cur, err := reg.CurrentRun(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	files, err := reg.Files(context.Background(), cur.ID)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	for _, file := range files {
		if _, ok := added[file.Path]; ok && file.Language != "" {
			t.Errorf("%s has language %q; the test needs files of none", file.Path, file.Language)
		}
	}

	writeFiles(t, root, edited)
	writeFiles(t, root, map[string]string{"more.zzq": "edited, still unread\n"})
	text, f = askFresh(t, inv)
	wantStale(t, "after editing", text, f, want...)
	index("once the edits are indexed")

	for _, p := range append([]string{"more.zzq"}, want...) {
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(p))); err != nil {
			t.Fatal(err)
		}
	}
	text, f = askFresh(t, inv)
	wantStale(t, "after deleting", text, f, want...)
	index("once the deletions are indexed")
}

// A commit the index was not updated for leaves the files on disk different
// from the index: stale, with the file named, not current because a commit
// comparison was the only one made.
func TestFreshnessNamesACommittedButUnindexedChange(t *testing.T) {
	root, inv := diskSession(t, false)
	text, f := askFresh(t, inv)
	wantCurrent(t, "before", text, f)

	writeFiles(t, root, map[string]string{
		"c.go": "package fresh\n\nfunc Fourth() string { return Helper(\"w\") }\n",
	})
	gitIn(t, root, "add", "c.go")
	gitIn(t, root, "commit", "-q", "-m", "two")
	text, f = askFresh(t, inv)
	wantStale(t, "after the commit", text, f, "c.go")
}

// status says the same as the answers: stale, with the files named, and
// --fail-if-stale fails on an uncommitted edit.
func TestStatusNamesFilesChangedSinceTheIndex(t *testing.T) {
	root, _ := diskSession(t, false)
	out, err := run(t, root, "status", "--json")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, out)
	}
	var st statusReport
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatal(err)
	}
	if st.Freshness != "current" || st.ChangedSinceIndex != 0 {
		t.Fatalf("before: freshness %q, changed %d, want current and 0", st.Freshness, st.ChangedSinceIndex)
	}
	if _, err := run(t, root, "status", "--fail-if-stale"); err != nil {
		t.Fatalf("--fail-if-stale on a matching index: %v", err)
	}

	time.Sleep(10 * time.Millisecond)
	writeFiles(t, root, map[string]string{
		"b.go":      "package fresh\n\nfunc Other() string { return Helper(\"changed\") }\n",
		"notes.zzq": "ignored edit\n",
	})
	out, err = run(t, root, "status", "--json")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, out)
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatal(err)
	}
	if st.Freshness != "stale" || st.ChangedSinceIndex != 1 || strings.Join(st.ChangedFiles, ",") != "b.go" {
		t.Fatalf("after the edit: freshness %q, changed %d %v, want stale, 1, [b.go]", st.Freshness, st.ChangedSinceIndex, st.ChangedFiles)
	}
	text, err := run(t, root, "status")
	if err != nil || !strings.Contains(text, "Freshness:") || !strings.Contains(text, "stale") || !strings.Contains(text, "(b.go)") {
		t.Errorf("status text must say stale and name b.go (err %v):\n%s", err, text)
	}
	out, err = run(t, root, "status", "--fail-if-stale")
	if err == nil || !strings.Contains(err.Error()+out, "b.go") {
		t.Errorf("--fail-if-stale must fail naming b.go: err %v\n%s", err, out)
	}
}

// The names are capped: ten, and how many more.
func TestFreshnessCapsTheNamedFiles(t *testing.T) {
	root, inv := diskSession(t, false)
	files := map[string]string{}
	for _, n := range []string{"n01", "n02", "n03", "n04", "n05", "n06", "n07", "n08", "n09", "n10", "n11", "n12"} {
		files[n+".go"] = "package fresh\n\nfunc F" + n + "() string { return Helper(\"" + n + "\") }\n"
	}
	writeFiles(t, root, files)
	text, f := askFresh(t, inv)
	if f.Provenance.Freshness != "stale" || f.Provenance.ChangedOnDisk != 12 || len(f.Provenance.ChangedFiles) != 10 {
		t.Fatalf("freshness %q, changed %d, named %d; want stale, 12, 10\n%s",
			f.Provenance.Freshness, f.Provenance.ChangedOnDisk, len(f.Provenance.ChangedFiles), text)
	}
	if !strings.Contains(text, "and 2 more") {
		t.Errorf("the text must count the files it does not name:\n%s", text)
	}
}

// A file added to a directory that held no file the walk saw changes no
// entry the stat looked at except that directory's own time: the directories
// the walk entered are stat'ed too, so the answer says stale. Same for a file
// in a brand-new folder inside such a directory, and for a deleted directory.
func TestFreshnessNoticesAFileInADirectoryWithNoSeenFile(t *testing.T) {
	root, inv := diskSession(t, false)
	text, f := askFresh(t, inv)
	wantCurrent(t, "before", text, f)

	writeFiles(t, root, map[string]string{"empty/x.go": "package empty\n\nfunc X() {}\n"})
	text, f = askFresh(t, inv)
	wantStale(t, "a new file in an empty directory", text, f, "empty/x.go")

	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if err := os.MkdirAll(filepath.Join(root, "empty", "hollow"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	text, f = askFresh(t, inv)
	wantCurrent(t, "after index", text, f)

	writeFiles(t, root, map[string]string{"empty/hollow/sub/y.go": "package sub\n\nfunc Y() {}\n"})
	text, f = askFresh(t, inv)
	wantStale(t, "a new file in a brand-new subdirectory", text, f, "empty/hollow/sub/y.go")

	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	text, f = askFresh(t, inv)
	wantCurrent(t, "after the second index", text, f)

	if err := os.RemoveAll(filepath.Join(root, "pkg")); err != nil {
		t.Fatal(err)
	}
	text, f = askFresh(t, inv)
	wantStale(t, "a deleted directory", text, f, "pkg/p.go")
}

// With the edit check on, the same new file is seen by the check's own stat
// inside its interval and indexed before the answer.
func TestEditCheckNoticesAFileInADirectoryWithNoSeenFile(t *testing.T) {
	root, inv := diskSession(t, true)
	text, f := askFresh(t, inv)
	wantCurrent(t, "first answer", text, f)

	writeFiles(t, root, map[string]string{"empty/z.go": "package empty\n\nfunc Z() {}\n"})
	text, f = askFresh(t, inv)
	wantCurrent(t, "right after the new file", text, f)
	if strings.Join(f.Provenance.RefreshedFiles, ",") != "empty/z.go" {
		t.Errorf("refreshed_files = %v, want [empty/z.go]\n%s", f.Provenance.RefreshedFiles, text)
	}
}
