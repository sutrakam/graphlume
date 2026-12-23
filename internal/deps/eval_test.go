package deps

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// evalQuestion is one line of a scripts/bench/deps-eval question set.
type evalQuestion struct {
	ecosystem, pkg, symbol, want string
}

func readQuestions(t *testing.T, name string) []evalQuestion {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "scripts", "bench", "deps-eval", name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []evalQuestion
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 4 {
			t.Fatalf("%s: %q has %d fields, want 4", name, line, len(f))
		}
		out = append(out, evalQuestion{f[0], f[1], f[2], f[3]})
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestDepsEvalFixtures answers the fixture question sets, graded as
// scripts/bench/deps-eval.sh grades them: a signature is right when it
// contains the expected text, ABSENT is right only when the package is
// stored and declares no such name. Every answer must be right.
func TestDepsEvalFixtures(t *testing.T) {
	for _, set := range []struct {
		file  string
		store func(*testing.T) *Store
	}{
		{"fixture-go.tsv", goldenGoStore},
		{"fixture-npm.tsv", goldenNPMStore},
		{"fixture-python.tsv", goldenPythonStore},
	} {
		t.Run(set.file, func(t *testing.T) {
			s := set.store(t)
			qs := readQuestions(t, set.file)
			if len(qs) < 10 {
				t.Fatalf("%s has %d questions, want at least 10", set.file, len(qs))
			}
			for _, q := range qs {
				r := lookup(t, s, Query{Ecosystem: q.ecosystem, ImportPath: PackageOf(q.ecosystem, q.pkg), Symbol: q.symbol})
				switch {
				case r.Status != StatusFound:
					t.Errorf("%s %s: package %s", q.pkg, q.symbol, r.Status)
				case q.want == "ABSENT" && len(r.Symbols) != 0:
					t.Errorf("%s %s: claimed %q, which the pinned source does not declare", q.pkg, q.symbol, r.Symbols[0].Signature)
				case q.want != "ABSENT" && !anySignature(r, q.want):
					t.Errorf("%s %s: got %v, want a signature containing %q", q.pkg, q.symbol, signatures(r), q.want)
				}
			}
		})
	}
}

func anySignature(r Result, want string) bool {
	for _, s := range r.Symbols {
		if strings.Contains(s.Signature, want) {
			return true
		}
	}
	return false
}

func signatures(r Result) []string {
	var out []string
	for _, s := range r.Symbols {
		out = append(out, s.Signature)
	}
	return out
}
