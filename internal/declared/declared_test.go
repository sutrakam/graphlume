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
