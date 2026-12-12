package cli

import (
	"crypto/sha256"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const docsCheckGo = `package shop

func PlaceOrder(id string) string { return id }
`

func docsCheckProject(t *testing.T, doc string) string {
	t.Helper()
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"go.mod":         "module example.com/shop\n\ngo 1.22\n",
		"shop/shop.go":   docsCheckGo,
		"docs/guide.md":  doc,
		"docs/exists.md": "# here\n",
	})
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return root
}

type docsCheckJSON struct {
	Findings []struct {
		Kind       string `json:"kind"`
		Text       string `json:"text"`
		File       string `json:"file"`
		Line       int    `json:"line"`
		ClosestTo  string `json:"closest"`
		Suggestion string `json:"suggestion"`
	} `json:"findings"`
}

func docsCheckRun(t *testing.T, root string, args ...string) docsCheckJSON {
	t.Helper()
	out, err := run(t, root, append([]string{"--json", "docs-check"}, args...)...)
	if err != nil {
		t.Fatalf("docs-check: %v\n%s", err, out)
	}
	var rep docsCheckJSON
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	return rep
}

func TestDocsCheckFlagsRemovedSymbol(t *testing.T) {
	parallelTest(t)
	root := docsCheckProject(t, "# Guide\n\nCall `PlaceOrder` first, then `PlaceOrdr` and `RemovedThing`.\n")
	rep := docsCheckRun(t, root)
	got := map[string]string{}
	for _, f := range rep.Findings {
		got[f.Text] = f.ClosestTo
		if f.Text == "RemovedThing" && (f.File != "docs/guide.md" || f.Line != 3) {
			t.Fatalf("wrong place: %+v", f)
		}
	}
	if _, ok := got["PlaceOrder"]; ok {
		t.Fatalf("a name that exists was flagged: %v", got)
	}
	if got["PlaceOrdr"] != "PlaceOrder" {
		t.Fatalf("no closest current name for PlaceOrdr: %v", got)
	}
	if _, ok := got["RemovedThing"]; !ok {
		t.Fatalf("removed symbol not flagged: %v", got)
	}
	_, err := run(t, root, "docs-check", "--fail-on", "any")
	if err == nil {
		t.Fatal("--fail-on any did not fail with findings")
	}
}

func TestDocsCheckFlagsMissingPath(t *testing.T) {
	parallelTest(t)
	root := docsCheckProject(t, "# Guide\n\nSee `docs/exists.md`, `shop/` and `shop/gone.go`.\n")
	rep := docsCheckRun(t, root)
	if len(rep.Findings) != 1 || rep.Findings[0].Text != "shop/gone.go" || rep.Findings[0].Kind != "path" {
		t.Fatalf("want only shop/gone.go flagged: %+v", rep.Findings)
	}
}

func TestDocsCheckIgnoresProse(t *testing.T) {
	parallelTest(t)
	root := docsCheckProject(t, "# Guide\n\nUse `config` and `index`, run `go test ./...`, see `https://example.com/a/b.md`,\n"+
		"`src/*.go`, `<dir>/x.md` and `MAX_SIZE`.\n\n```\nGhostFunc(1)\n```\n")
	if rep := docsCheckRun(t, root); len(rep.Findings) != 0 {
		t.Fatalf("prose was flagged: %+v", rep.Findings)
	}
	if out, err := run(t, root, "docs-check", "--fail-on", "any"); err != nil {
		t.Fatalf("clean docs must pass --fail-on: %v\n%s", err, out)
	}
}

func TestDocsCheckNeverWrites(t *testing.T) {
	parallelTest(t)
	root := docsCheckProject(t, "# Guide\n\n`RemovedThing` and `shop/gone.go`.\n")
	snap := func() map[string][32]byte {
		m := map[string][32]byte{}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil //nolint:nilerr // an unreadable entry is not part of the snapshot
			}
			rel, _ := filepath.Rel(root, p)
			if strings.HasPrefix(rel, ".graphlume") {
				return nil
			}
			b, _ := os.ReadFile(p)
			m[rel] = sha256.Sum256(b)
			return nil
		})
		return m
	}
	before := snap()
	_, _ = run(t, root, "docs-check")
	_, _ = run(t, root, "docs-check", "--fail-on", "any")
	after := snap()
	if len(before) != len(after) {
		t.Fatalf("files appeared or vanished: %d -> %d", len(before), len(after))
	}
	for k, v := range before {
		if after[k] != v {
			t.Fatalf("%s changed", k)
		}
	}
}

// docs check reads documents the index listed; one swapped since for a link
// leading out of the repository was opened by a name checked a moment before
// (docs_check_unix_test.go has the FIFO).
func TestReadDocHeadStaysInside(t *testing.T) {
	parallelTest(t)
	root, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("hello world"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readDocHead(root, "a.md", 5)
	if err != nil || string(got) != "hello" {
		t.Fatalf("readDocHead = %q, %v; want the first five bytes", got, err)
	}
	secret := filepath.Join(outside, "secret.md")
	if err := os.WriteFile(secret, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "link.md")); err == nil {
		if got, err := readDocHead(root, "link.md", 100); err == nil {
			t.Errorf("a link leading out of the repository was read: %q", got)
		}
	}
}
