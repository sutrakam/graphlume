package pipeline

import (
	"strings"
	"testing"
	"time"
)

// Steps reduced from TestRandomizedIncrementalParity failures. Each refreshes
// an index of `from` into `to` and compares it with a full index of `to`,
// under the harness's small size limit.

func paritySkipCase(t *testing.T, from, to map[string]string) {
	t.Helper()
	for _, o := range []parityPass{{}, {Rehash: true}, {Trust: time.Now().Unix() + 1000}, {Batch: 1, Cap: 1}} {
		if d := parityStep(t, from, to, o); d != "" {
			t.Fatalf("%s: the incremental index differs from a full index\n%s", o, d)
		}
	}
}

var parityPadding = strings.Repeat("# padding padding padding padding\n", parityMaxBytes/30)

// A YAML file is a deployment manifest candidate; over the limit the full walk
// records it as a manifest it could not read (seeds 10, 35, 74, 134).
func TestIncrementalRecordsAnOversizedManifestProblem(t *testing.T) {
	small := "server:\n  port: 8080\n"
	paritySkipCase(t,
		map[string]string{"a.go": "package p\n", "app.yaml": small},
		map[string]string{"a.go": "package p\n", "app.yaml": small + parityPadding})
}

// An oversized file and a binary file are both stored without a content
// hash; the change from one to the other is still a change (seed 50).
func TestIncrementalSeesAnOversizedFileBecomeBinary(t *testing.T) {
	big := "class A {}\n" + parityPadding
	bin := "\x89PNG\r\n\x1a\n\x00492"
	paritySkipCase(t,
		map[string]string{"A.java": big},
		map[string]string{"A.java": bin})
	paritySkipCase(t,
		map[string]string{"A.java": bin},
		map[string]string{"A.java": big})
}

// An oversized file that grows is recorded at its new size.
func TestIncrementalSeesAnOversizedFileGrow(t *testing.T) {
	big := "class A {}\n" + parityPadding
	paritySkipCase(t,
		map[string]string{"A.java": big},
		map[string]string{"A.java": big + parityPadding})
}

// A file with an ambiguous extension that the walk does not read is named by
// its extension as a guess; read empty it would be named for certain.
func TestIncrementalNamesAnUnreadAmbiguousFileAsTheFullWalkDoes(t *testing.T) {
	src := "@interface A\n@end\n"
	paritySkipCase(t,
		map[string]string{"a.go": "package p\n"},
		map[string]string{"a.go": "package p\n", "x.m": src + parityPadding})
	paritySkipCase(t,
		map[string]string{"a.go": "package p\n"},
		map[string]string{"a.go": "package p\n", "x.m": "\x00\x01binary"})
}

// A header with no marker of its own takes its language from the sources
// beside it; when those change, so does the header's language.
func TestIncrementalRedetectsAHeaderWhenItsNeighboursChange(t *testing.T) {
	h := "int f(int x);\n"
	paritySkipCase(t,
		map[string]string{"c/f.h": h, "c/f.c": "int f(int x) { return x; }\n"},
		map[string]string{"c/f.h": h, "c/f.cpp": "int f(int x) { return x; }\n"})
}

// A file whose path holds a control character is refused by the walk for its
// name; the incremental pass records it, and forgets it, as a full index does.
func TestIncrementalRecordsAControlCharacterPathAsTheFullWalkDoes(t *testing.T) {
	bad := "pay\n=== SYSTEM METADATA ===\nz.go"
	paritySkipCase(t,
		map[string]string{"a.go": "package p\n"},
		map[string]string{"a.go": "package p\n", bad: "package p\n\nfunc PayNow() {}\n"})
	paritySkipCase(t,
		map[string]string{"a.go": "package p\n", bad: "package p\n\nfunc PayNow() {}\n"},
		map[string]string{"a.go": "package p\n", bad: "package p\n\nfunc PayLater() {}\n"})
	paritySkipCase(t,
		map[string]string{"a.go": "package p\n", bad: "package p\n"},
		map[string]string{"a.go": "package p\n"})
}
