package pipeline

import (
	"runtime"
	"testing"
)

// TestIncrementalPassesAFileWhoseNameIsRefused: the reader refuses a name
// that opens something else on Windows (security.ErrAmbiguousPath). A full
// index records that one file as failed and indexes the rest; the incremental
// pass stopped at it, so no later edit anywhere was ever indexed.
func TestIncrementalPassesAFileWhoseNameIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the names cannot be created here")
	}
	const a, body = "a.go", "package a\n\nfunc A() {}\n"
	for _, odd := range []string{"notes: draft.md", "NOTES~1.md"} {
		t.Run(odd, func(t *testing.T) {
			h := newHarness(t, map[string]string{a: body, odd: "# hi\n"})
			full := parseRow(t, h, odd)

			h.write(a, body+"\nfunc B() {}\n")
			h.sync()
			if got := h.symbolNames(); got["B"] != a {
				t.Fatalf("the edit beside %q was not indexed: %v", odd, got)
			}
			if row := parseRow(t, h, odd); row != full {
				t.Errorf("incremental recorded %q as %+v; a full index records %+v", odd, row, full)
			}

			// Added after the first index, not only present at it.
			h2 := newHarness(t, map[string]string{a: body})
			h2.write(odd, "# hi\n")
			h2.sync()
			if stats := h2.sync(); stats.Modified != 0 {
				t.Errorf("the next pass, over an unchanged tree, re-read %d file(s)", stats.Modified)
			}
			if row := parseRow(t, h2, odd); row != full {
				t.Errorf("incremental recorded a new %q as %+v; a full index records %+v", odd, row, full)
			}
		})
	}
}

type fileParseRow struct{ status, reason, hash string }

func parseRow(t *testing.T, h *harness, path string) fileParseRow {
	t.Helper()
	var r fileParseRow
	if err := h.db.QueryRow(`SELECT parse_status, COALESCE(parse_error, ''), content_hash FROM files WHERE index_run_id = ? AND path = ?`,
		h.runID, path).Scan(&r.status, &r.reason, &r.hash); err != nil {
		t.Fatalf("read the row of %q: %v", path, err)
	}
	return r
}
