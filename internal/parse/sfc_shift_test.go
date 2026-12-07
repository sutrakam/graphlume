package parse

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestSFCShiftsEveryPositionIntoTheFile pins two coordinate bugs FuzzParse
// found in the SFC parser. A script block is parsed on its own and its
// positions moved into the component's coordinates; Reference.Value was left
// in the block's lines, so it named no call of the component (the resolver
// matches it against a Range.Start), and a position on the block's first line
// kept the block's column though that line starts after `<script ...>`.
func TestSFCShiftsEveryPositionIntoTheFile(t *testing.T) {
	line2 := `<script lang="ts">function f() { let next = items.slice(); next.splice(0, 1) }`
	src := "<p>x</p>\n" + line2 + "\nexport function foo() {}\n</script>\n"
	res := parse(t, "Shift.svelte", src)

	var slice, splice *Reference
	for i := range res.References {
		switch res.References[i].Name {
		case "slice":
			slice = &res.References[i]
		case "splice":
			splice = &res.References[i]
		}
	}
	if slice == nil || splice == nil {
		t.Fatalf("slice and splice calls not read: %+v", res.References)
	}
	if want := (model.Position{Line: 2, Col: strings.Index(line2, "items.slice")}); slice.Range.Start != want {
		t.Errorf("slice starts at %+v, want %+v", slice.Range.Start, want)
	}
	if splice.Value != slice.Range.Start {
		t.Errorf("splice's value %+v is not the start of the slice call %+v", splice.Value, slice.Range.Start)
	}
	for _, s := range res.Symbols {
		if s.Name == "f" && s.Range.Start != (model.Position{Line: 2, Col: strings.Index(line2, "function")}) {
			t.Errorf("f starts at %+v", s.Range.Start)
		}
		if s.Name == "foo" && s.Range.Start.Line != 3 {
			t.Errorf("foo starts at %+v, want line 3", s.Range.Start)
		}
	}
}

// TestSFCParsedBytesIsAnOffsetInTheFile: ParsedBytes says how far into the
// source a stopped parse got. For a component that is the file, so the block's
// own offset is moved by where the block starts.
func TestSFCParsedBytesIsAnOffsetInTheFile(t *testing.T) {
	res := &Result{Status: StatusOK}
	sub := &Result{Status: StatusPartial, Reason: model.ParseReasonBudgetExceeded, ParsedBytes: 5}
	adoptBlockStatus(res, sub, blockShift{lines: 1, col: 8, bytes: 20})
	if res.ParsedBytes != 25 {
		t.Errorf("ParsedBytes = %d, want 25", res.ParsedBytes)
	}
}
