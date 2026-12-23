package git

import (
	"reflect"
	"testing"
)

func TestParseChangedLinesReadsBothSides(t *testing.T) {
	patch := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -3 +3 @@\n-x\n+y\n@@ -9,2 +8,0 @@\n-p\n-q\n" +
		"diff --git a/old.go b/new.go\nsimilarity index 90%\nrename from old.go\nrename to new.go\n--- a/old.go\n+++ b/new.go\n@@ -4,0 +5,2 @@\n+r\n+s\n" +
		"diff --git a/gone.go b/gone.go\n--- a/gone.go\n+++ /dev/null\n@@ -1,2 +0,0 @@\n-a\n-b\n" +
		"diff --git a/bin b/bin\nBinary files a/bin and b/bin differ\n"
	out := LineChanges{Old: map[string][]LineSpan{}, New: map[string][]LineSpan{}}
	parseChangedLines([]byte(patch), out)
	wantOld := map[string][]LineSpan{
		"a.go":    {{3, 3}, {9, 10}},
		"old.go":  {{4, 5}},
		"gone.go": {{1, 2}},
	}
	wantNew := map[string][]LineSpan{
		"a.go":   {{3, 3}, {8, 9}},
		"new.go": {{5, 6}},
	}
	if !reflect.DeepEqual(out.Old, wantOld) {
		t.Errorf("old = %v, want %v", out.Old, wantOld)
	}
	if !reflect.DeepEqual(out.New, wantNew) {
		t.Errorf("new = %v, want %v", out.New, wantNew)
	}
	if !(LineSpan{3, 3}).Overlaps(1, 5) || (LineSpan{3, 3}).Overlaps(4, 9) {
		t.Error("Overlaps is wrong")
	}
}
