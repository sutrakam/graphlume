package cli

import (
	"bufio"
	"database/sql"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The namefallback fixture (fixtures/namefallback) holds the shapes in which a
// resolver that falls back to "the only project symbol with this name" binds a
// call to something unrelated (audit check 3):
//
//   - a runtime or library call (a map's get, a list's Add, a builder's
//     WriteString, a string's format) whose method name has exactly one
//     project definition;
//   - a library type whose name matches a project type in a namespace the
//     file never imports;
//   - a method that wraps the runtime function of its own name (log calling
//     console.log, print calling print, trim calling a string's trim), which a
//     name match turns into a call to itself;
//   - a plain call inside a method of the same name, which must reach the
//     package-level function and not the method;
//   - a chained receiver, a comprehension variable and a call on an
//     unresolved import, each with one same-named project candidate.
//
// Markers, one per `;`-separated part of the last comment on a line:
//
//	def <ID>              labels the definition on that line
//	cap <name> -> <ID>    a call written <name> on this line has no CALLS or
//	                      INSTANTIATES edge to <ID> above medium
//	bind <name> -> <ID>   it has an edge to <ID> (any tier)
//
// The assertion is the audit's: an unrelated same-named symbol may appear as a
// medium or low lead, never as high or exact.

var (
	fallbackComment = regexp.MustCompile(`(?:^|\s)(?://|#)\s*((?:def|cap|bind)\s.*?)\s*$`)
	fallbackRel     = regexp.MustCompile(`^(cap|bind)\s+(\S+)\s*->\s*(\S+)$`)
)

type fallbackMarker struct {
	file, verb, name, target string
	line                     int
}

func readFallbackMarkers(t *testing.T, root string) (map[string]receiverDef, []fallbackMarker) {
	t.Helper()
	defs := map[string]receiverDef{}
	var markers []fallbackMarker
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == IndexDir {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		f, err := os.Open(p) //nolint:gosec // a fixture copy under t.TempDir
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		sc := bufio.NewScanner(f)
		for line := 1; sc.Scan(); line++ {
			m := fallbackComment.FindStringSubmatch(sc.Text())
			if m == nil {
				continue
			}
			for _, part := range strings.Split(m[1], ";") {
				part = strings.TrimSpace(part)
				if id, ok := strings.CutPrefix(part, "def "); ok {
					id = strings.TrimSpace(id)
					if prev, dup := defs[id]; dup {
						t.Fatalf("def %q at %s:%d repeats %s:%d", id, rel, line, prev.file, prev.line)
					}
					defs[id] = receiverDef{file: rel, line: line}
					continue
				}
				c := fallbackRel.FindStringSubmatch(part)
				if c == nil {
					t.Fatalf("%s:%d: malformed marker %q", rel, line, part)
				}
				markers = append(markers, fallbackMarker{file: rel, line: line, verb: c[1], name: c[2], target: c[3]})
			}
		}
		return sc.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range markers {
		if _, ok := defs[m.target]; !ok {
			t.Fatalf("%s:%d names %q, which no def marker declares", m.file, m.line, m.target)
		}
	}
	return defs, markers
}

// fallbackEdgesAt is every CALLS or INSTANTIATES edge, from any source, whose
// evidence is the marker's line and whose target is called the marker's name.
func fallbackEdgesAt(t *testing.T, db *sql.DB, m fallbackMarker) []receiverEdge {
	t.Helper()
	rows, err := db.Query(`
		SELECT e.kind, e.confidence, f.path, s.start_line, COALESCE(e.detail, '')
		  FROM edges_v e
		  JOIN symbols s ON s.id = e.dst_id
		  JOIN files f ON f.id = s.file_id
		 WHERE e.kind IN ('CALLS', 'INSTANTIATES')
		   AND e.evidence_file = ? AND e.evidence_line = ? AND s.name = ?
		 ORDER BY e.id`, m.file, m.line, m.name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []receiverEdge
	for rows.Next() {
		var e receiverEdge
		if err := rows.Scan(&e.kind, &e.confidence, &e.file, &e.line, &e.detail); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func checkFallbackMarkers(t *testing.T, root string) {
	t.Helper()
	defs, markers := readFallbackMarkers(t, root)
	if len(markers) < 15 {
		t.Fatalf("only %d markers read; the fixture or the marker grammar is broken", len(markers))
	}
	db := corpusDB(t, root)
	for _, m := range markers {
		var refs int
		if err := db.QueryRow(`
			SELECT COUNT(*) FROM symbol_references sr JOIN files f ON f.id = sr.file_id
			 WHERE f.path = ? AND sr.start_line = ? AND sr.name = ? AND sr.kind LIKE '%call%'`,
			m.file, m.line, m.name).Scan(&refs); err != nil {
			t.Fatal(err)
		}
		if refs == 0 {
			// Without the reference the marker proves nothing.
			t.Errorf("%s:%d: no call reference named %q was recorded", m.file, m.line, m.name)
			continue
		}
		want := defs[m.target]
		found := false
		for _, e := range fallbackEdgesAt(t, db, m) {
			if e.file != want.file || e.line != want.line {
				continue
			}
			found = true
			if m.verb == "cap" && (e.confidence == "high" || e.confidence == "exact") {
				t.Errorf("%s:%d: %s is bound %s at %s to the unrelated %s (%s)",
					m.file, m.line, m.name, e.kind, e.confidence, m.target, e.detail)
			}
		}
		if m.verb == "bind" && !found {
			t.Errorf("%s:%d: %s produced no edge to %s (%s:%d)", m.file, m.line, m.name, m.target, want.file, want.line)
		}
	}
}

// TestNameFallbackNeverBindsAnUnrelatedSymbolAboveMedium runs the fixture
// through the heuristic resolver alone (the code the audit's risk names) and
// through the default resolve, which adds the Go type check.
func TestNameFallbackNeverBindsAnUnrelatedSymbolAboveMedium(t *testing.T) {
	parallelTest(t)
	t.Run("heuristic", func(t *testing.T) {
		parallelTest(t)
		checkFallbackMarkers(t, fixtureCopyHeuristic(t, "namefallback"))
	})
	t.Run("default", func(t *testing.T) {
		parallelTest(t)
		checkFallbackMarkers(t, fixtureCopy(t, "namefallback"))
	})
}
