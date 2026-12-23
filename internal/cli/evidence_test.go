package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// evidenceFile is the shape of graphlume.evidence/v1 that the tests read.
type evidenceFile struct {
	Schema          string `json:"schema"`
	Command         string `json:"command"`
	ConfidenceFloor string `json:"confidence_floor"`
	Index           struct {
		Commit string `json:"commit"`
	} `json:"index"`
	Changed []struct {
		Symbol string `json:"symbol"`
		File   string `json:"file"`
		Line   int    `json:"line"`
	} `json:"changed"`
	Edges []struct {
		Kind       string `json:"kind"`
		Confidence string `json:"confidence"`
		From       struct {
			Symbol string `json:"symbol"`
			File   string `json:"file"`
			Line   int    `json:"line"`
		} `json:"from"`
		To struct {
			Symbol string `json:"symbol"`
			File   string `json:"file"`
			Line   int    `json:"line"`
		} `json:"to"`
		Site struct {
			File string `json:"file"`
			Line int    `json:"line"`
		} `json:"site"`
		Provenance struct {
			Source string `json:"source"`
		} `json:"provenance"`
	} `json:"edges"`
}

func readEvidence(t *testing.T, path string) (evidenceFile, []byte) {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // test temp file
	if err != nil {
		t.Fatalf("read evidence: %v", err)
	}
	var ev evidenceFile
	if err := json.Unmarshal(raw, &ev); err != nil {
		t.Fatalf("evidence is not JSON: %v\n%s", err, raw)
	}
	return ev, raw
}

// hasEdge reports whether ev lists from -> to with both ends and the call
// site located, at the given tier.
func (ev evidenceFile) hasEdge(from, fromLoc, to, toLoc, site, tier string) bool {
	for _, e := range ev.Edges {
		if e.From.Symbol == from && e.To.Symbol == to && e.Kind == "CALLS" && e.Confidence == tier &&
			locOf(e.From.File, e.From.Line) == fromLoc && locOf(e.To.File, e.To.Line) == toLoc &&
			locOf(e.Site.File, e.Site.Line) == site {
			return true
		}
	}
	return false
}

func locOf(file string, line int) string { return fmt.Sprintf("%s:%d", file, line) }

// TestVerifyEvidenceListsTheEdgesItReliedOn: verify --evidence writes the
// call edges its caller question read, each with its tier, both ends and the
// call site as file:line, the commit the index was built from and the proof
// behind it; a second run writes the same bytes.
func TestVerifyEvidenceListsTheEdgesItReliedOn(t *testing.T) {
	parallelTest(t)
	root := verifyGitRepo(t)
	writeFiles(t, root, map[string]string{
		"store.go": "package m\n\nfunc Save(id string) error { return nil /* changed */ }\n\nfunc Load(id string) string { return id }\n",
	})
	head := gitRun(t, root, "rev-parse", "HEAD")

	dir := t.TempDir()
	first, second := filepath.Join(dir, "a.json"), filepath.Join(dir, "b.json")
	if out, err := run(t, root, "verify", "--evidence", first); exitCodeOf(err) > 1 {
		t.Fatalf("verify: %v\n%s", err, out)
	}
	if out, err := run(t, root, "verify", "--evidence", second); exitCodeOf(err) > 1 {
		t.Fatalf("verify: %v\n%s", err, out)
	}

	ev, a := readEvidence(t, first)
	_, b := readEvidence(t, second)
	if !bytes.Equal(a, b) {
		t.Fatalf("two runs wrote different evidence:\n%s\n---\n%s", a, b)
	}
	if ev.Schema != "graphlume.evidence/v1" || ev.Command != "verify" {
		t.Fatalf("schema %q command %q", ev.Schema, ev.Command)
	}
	if ev.Index.Commit != head {
		t.Fatalf("index commit %q, want %q", ev.Index.Commit, head)
	}
	if !ev.hasEdge("Place", "service.go:3", "Save", "store.go:3", "service.go:3", "exact") {
		t.Fatalf("Place -> Save is not in the evidence:\n%s", a)
	}
	for _, e := range ev.Edges {
		if e.Confidence == "exact" && e.Provenance.Source != "compiler" {
			t.Errorf("exact edge with provenance %q", e.Provenance.Source)
		}
	}
	if strings.Contains(string(a), root) {
		t.Fatalf("evidence holds an absolute path:\n%s", a)
	}
}

// TestPRImpactEvidenceListsTheEdgesOfTheBlastRadius: pr-impact --evidence
// lists every edge between the changed symbol and what it puts at risk,
// direct and indirect, against the commit the index names.
func TestPRImpactEvidenceListsTheEdgesOfTheBlastRadius(t *testing.T) {
	parallelTest(t)
	root := verifyGitRepo(t)
	gitCommitAll(t, root, map[string]string{
		"store.go": "package m\n\nfunc Save(id string) error { return nil /* changed */ }\n\nfunc Load(id string) string { return id }\n",
	})
	head := gitRun(t, root, "rev-parse", "HEAD")

	dir := t.TempDir()
	first, second := filepath.Join(dir, "a.json"), filepath.Join(dir, "b.json")
	for _, p := range []string{first, second} {
		if out, err := run(t, root, "pr-impact", "--base", "HEAD~1", "--head", "HEAD", "--evidence", p); exitCodeOf(err) > 1 {
			t.Fatalf("pr-impact: %v\n%s", err, out)
		}
	}
	ev, a := readEvidence(t, first)
	_, b := readEvidence(t, second)
	if !bytes.Equal(a, b) {
		t.Fatalf("two runs wrote different evidence:\n%s\n---\n%s", a, b)
	}
	if ev.Schema != "graphlume.evidence/v1" || ev.Command != "pr-impact" || ev.Index.Commit != head {
		t.Fatalf("schema %q command %q commit %q (want %q)", ev.Schema, ev.Command, ev.Index.Commit, head)
	}
	if ev.ConfidenceFloor != "medium" {
		t.Errorf("confidence floor %q, want medium", ev.ConfidenceFloor)
	}
	if !ev.hasEdge("Place", "service.go:3", "Save", "store.go:3", "service.go:3", "exact") {
		t.Fatalf("direct edge Place -> Save missing:\n%s", a)
	}
	if !ev.hasEdge("TestPlace", "service_test.go:5", "Place", "service.go:3", "service_test.go:5", "exact") {
		t.Fatalf("indirect edge TestPlace -> Place missing:\n%s", a)
	}
	// The changed symbols are listed, so overlap can compare pull requests.
	saved := false
	for _, c := range ev.Changed {
		saved = saved || (c.Symbol == "Save" && locOf(c.File, c.Line) == "store.go:3")
	}
	if !saved {
		t.Fatalf("changed = %+v, want Save at store.go:3 among them", ev.Changed)
	}
}

// TestEvidenceFlagLeavesDefaultOutputUnchanged: without --evidence nothing
// is written and stdout is what it was; with it, stdout is the same.
func TestEvidenceFlagLeavesDefaultOutputUnchanged(t *testing.T) {
	parallelTest(t)
	root := verifyGitRepo(t)
	gitCommitAll(t, root, map[string]string{
		"store.go": "package m\n\nfunc Save(id string) error { return nil /* changed */ }\n\nfunc Load(id string) string { return id }\n",
	})
	path := filepath.Join(t.TempDir(), "ev.json")
	for _, args := range [][]string{
		{"pr-impact", "--base", "HEAD~1", "--head", "HEAD"},
		{"--json", "pr-impact", "--base", "HEAD~1", "--head", "HEAD"},
		{"verify", "--base", "HEAD~1"},
	} {
		plain, _, _ := runSplit(t, root, args...)
		with, _, _ := runSplit(t, root, append(args, "--evidence", path)...)
		if plain != with {
			t.Errorf("%v: --evidence changed stdout:\n%s\n---\n%s", args, plain, with)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), "evidence") {
			t.Errorf("a default run wrote %s", e.Name())
		}
	}
}
