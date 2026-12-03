package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

func TestTableFromEvidence(t *testing.T) {
	dir := t.TempDir()
	ev := filepath.Join(dir, "ev")
	corpus := filepath.Join(dir, "corpus.json")
	if err := os.WriteFile(corpus, []byte(`{"oracle":["go"],"repos":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Six repositories, 60 go edges each, 59 right: a cell that clears the
	// high floor. One ruby repository, which has no oracle.
	for i := 0; i < 6; i++ {
		var e RepoEvidence
		e.Repo = fmt.Sprintf("go%d", i)
		for j := 0; j < 60; j++ {
			e.Edges = append(e.Edges, registry.HeuristicEdge{Language: "go", Reason: "declared on the receiver's stated type (T)", Confidence: "medium"})
			v := Correct
			if j == 0 {
				v = Wrong
			}
			e.Verdicts = append(e.Verdicts, v)
		}
		if err := writeJSON(filepath.Join(ev, e.Repo+".json"), e); err != nil {
			t.Fatal(err)
		}
	}
	rb := RepoEvidence{Repo: "rb", Edges: []registry.HeuristicEdge{{Language: "ruby", Reason: "unique name in repository", Confidence: "high"}}, Verdicts: []Verdict{Unadjudicable}}
	if err := writeJSON(filepath.Join(ev, "rb.json"), rb); err != nil {
		t.Fatal(err)
	}
	out, cl := filepath.Join(dir, "table_gen.go"), filepath.Join(dir, "CHANGELOG.fragment")
	var stdout bytes.Buffer
	if err := run([]string{"table", "-evidence", ev, "-corpus", corpus, "-out", out, "-changelog", cl, "-date", "2026-12-02"}, &stdout); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "2 cells (1 calibrated, 0 held, 1 uncalibrated), 2 tier changes") {
		t.Fatalf("summary: %s", stdout.String())
	}
	src, _ := os.ReadFile(out)
	for _, want := range []string{`Language: "go", Reason: "stated_type", Tier: "high", Status: "calibrated", N: 360, Repos: 6`,
		`Language: "ruby", Reason: "unique_name", Tier: "medium", Status: "uncalibrated"`, `const Generated = "2026-12-02"`} {
		if !strings.Contains(string(src), want) {
			t.Errorf("table lacks %s:\n%s", want, src)
		}
	}
	entry, _ := os.ReadFile(cl)
	if !strings.Contains(string(entry), "`go` `stated_type`: (resolver default) → high") {
		t.Errorf("changelog:\n%s", entry)
	}
}

func TestCorpusHashIsStable(t *testing.T) {
	if h := CorpusHash([]byte("x")); h != "2d711642b726" {
		t.Fatalf("hash = %s", h)
	}
}
