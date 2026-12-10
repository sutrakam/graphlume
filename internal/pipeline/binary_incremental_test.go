package pipeline

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// The full walk records a binary file as skipped, with no hash and its size;
// the incremental path read and hashed it and called it "no grammar" (found by
// replaying a real Rust repository that added screenshots).
func TestIncrementalRecordsABinaryFileAsTheFullWalkDoes(t *testing.T) {
	jpeg := "\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01"
	base := map[string]string{"a.go": "package p\n"}
	added := map[string]string{"a.go": base["a.go"], "x.jpg": jpeg}
	// A text file that becomes binary, and a Go file whose name promises a grammar.
	toBinary := map[string]string{"a.go": "package p\n\x00\x00", "x.jpg": jpeg}

	inc := oracleFull(t, base, false)
	inc.refreshTo(base, added, false, nil)
	if !compareOracle(t, "binary/added", inc, oracleFull(t, added, false), registry.OracleOptions{}) {
		t.Fatal("an added binary file differs from the full index")
	}
	inc.refreshTo(added, toBinary, false, nil)
	if !compareOracle(t, "binary/modified", inc, oracleFull(t, toBinary, false), registry.OracleOptions{}) {
		t.Fatal("a file edited into a binary differs from the full index")
	}
}

// A file over the size limit is recorded without being read, and with how its
// language was found (the full walk says "extension"; the incremental path
// left it empty). Found replaying a real repository that added a 6 MB seed.
func TestIncrementalRecordsAnOversizedFileAsTheFullWalkDoes(t *testing.T) {
	base := map[string]string{"a.go": "package p\n"}
	big := map[string]string{"a.go": base["a.go"], "seed.sql": "-- " + strings.Repeat("x", 3<<20) + "\n"}
	inc := oracleFull(t, base, false)
	inc.refreshTo(base, big, false, nil)
	if !compareOracle(t, "oversized/added", inc, oracleFull(t, big, false), registry.OracleOptions{}) {
		t.Fatal("an added oversized file differs from the full index")
	}
}

// An oversized file whose head is binary is binary to the full walk (raising
// the limit would never index it), and so to the incremental path.
func TestIncrementalRecordsAnOversizedBinaryFileAsTheFullWalkDoes(t *testing.T) {
	base := map[string]string{"a.go": "package p\n"}
	big := map[string]string{"a.go": base["a.go"], "blob.txt": "\x00" + strings.Repeat("x", 3<<20)}
	inc := oracleFull(t, base, false)
	inc.refreshTo(base, big, false, nil)
	if !compareOracle(t, "oversized-binary/added", inc, oracleFull(t, big, false), registry.OracleOptions{}) {
		t.Fatal("an added oversized binary file differs from the full index")
	}
}

// A SQL file under the limit that is only rows is a data dump to the full
// walk; the incremental path must not parse it.
func TestIncrementalRecordsASQLExportAsTheFullWalkDoes(t *testing.T) {
	base := map[string]string{"a.go": "package p\n"}
	rows := strings.Repeat("INSERT INTO t VALUES (1, 'a');\n", 40)
	added := map[string]string{"a.go": base["a.go"], "seed.sql": rows}
	inc := oracleFull(t, base, false)
	inc.refreshTo(base, added, false, nil)
	if !compareOracle(t, "sql-export/added", inc, oracleFull(t, added, false), registry.OracleOptions{}) {
		t.Fatal("an added SQL export differs from the full index")
	}
}

// A text file over the size limit is read, scanned and searchable on the full
// walk; the incremental path records it the same way.
func TestIncrementalRecordsAnOversizedTextFileAsTheFullWalkDoes(t *testing.T) {
	base := map[string]string{"a.go": "package p\n"}
	big := map[string]string{"a.go": base["a.go"], "big.go": "package p\n" + strings.Repeat("// pad\n", 400000) + "func Tail() {}\n"}
	inc := oracleFull(t, base, false)
	inc.refreshTo(base, big, false, nil)
	if !compareOracle(t, "oversized-text/added", inc, oracleFull(t, big, false), registry.OracleOptions{}) {
		t.Fatal("an added oversized text file differs from the full index")
	}
}
