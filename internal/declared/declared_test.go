package declared

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseLinksAndDisputes(t *testing.T) {
	f, err := Parse([]byte(`
links:
  - {from: a.go:A, to: b.go:B, kind: calls, reason: plugin table}
disputed:
  - {from: a.go:A, to: c.go:C, reason: never runs}
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Links) != 1 || f.Links[0].Kind != "CALLS" || len(f.Disputed) != 1 {
		t.Fatalf("parsed %+v", f)
	}
}

func TestParseRefusesAnEntryWithoutReasonOrKnownKind(t *testing.T) {
	for _, in := range []string{
		"links:\n  - {from: a, to: b, kind: CALLS}\n",
		"links:\n  - {from: a, to: b, kind: NOPE, reason: r}\n",
		"links:\n  - {to: b, kind: CALLS, reason: r}\n",
	} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%q parsed", in)
		}
	}
}

func TestLoadMissingFileIsEmpty(t *testing.T) {
	f, err := Load(t.TempDir())
	if err != nil || len(f.Links)+len(f.Disputed) != 0 {
		t.Fatalf("%+v %v", f, err)
	}
}

func TestAddDisputeReplacesSamePair(t *testing.T) {
	f := File{}.AddDispute(Dispute{From: "a", To: "b", Reason: "one"}).AddDispute(Dispute{From: "a", To: "b", Reason: "two"})
	if len(f.Disputed) != 1 || f.Disputed[0].Reason != "two" {
		t.Fatalf("%+v", f)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".graphlume"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := f.Marshal()
	if err := os.WriteFile(filepath.Join(dir, Path), b, 0o644); err != nil {
		t.Fatal(err)
	}
	g, err := Load(dir)
	if err != nil || !strings.Contains(g.Disputed[0].Reason, "two") {
		t.Fatalf("%+v %v", g, err)
	}
}

// TestLoadForIndexKeepsGoodEntries: one bad entry in a committed links.yml
// costs that entry, named in Invalid, never the index; and every kind the
// model knows is a declarable kind.
func TestLoadForIndexKeepsGoodEntries(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".graphlume"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `
links:
  - {from: a.go:A, to: b.go:B, kind: calls, reason: plugin table}
  - {from: svc, to: img, kind: DEPLOYS, reason: helm chart}
  - {from: a, to: b, kind: NOPE, reason: r}
  - {from: a, to: b, kind: CALLS}
disputed:
  - {from: a.go:A, reason: half a pair}
  - {from: a.go:A, to: c.go:C, reason: never runs}
`
	if err := os.WriteFile(filepath.Join(dir, Path), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	f := LoadForIndex(dir)
	if len(f.Links) != 2 || f.Links[1].Kind != "DEPLOYS" || len(f.Disputed) != 1 || len(f.Invalid) != 3 {
		t.Fatalf("loaded %+v", f)
	}
	if !strings.Contains(strings.Join(f.Invalid, "\n"), "NOPE") {
		t.Fatalf("invalid entries not named: %v", f.Invalid)
	}

	if err := os.WriteFile(filepath.Join(dir, Path), []byte("links: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if f := LoadForIndex(dir); len(f.Invalid) != 1 || len(f.Links) != 0 {
		t.Fatalf("unreadable file: %+v", f)
	}
}
