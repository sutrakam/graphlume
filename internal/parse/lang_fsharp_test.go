package parse

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/grammarset"
)

const fsharpStall = "module M\n\nlet f task =\n    let a = (^T: (member GetAwaiter: unit -> ^A) (task))\n    a\n\nlet g x = x\n"

func fsharpParser(t *testing.T) *genericParser {
	t.Helper()
	entry := grammarset.DetectLanguageByName("fsharp")
	if entry == nil {
		t.Skip("no F# grammar")
	}
	p := newGenericParser(*entry, defaultParserConfig)
	if p.lang == nil {
		t.Skip("F# grammar did not load")
	}
	return p
}

// TestFSharpMemberConstraintCallIsReadByTheParser pins a measurement. Up to
// gotreesitter v0.58 a statically-resolved member call, `(^T: (member M: unit
// -> ^A) (x))`, put the F# parser into a loop that consumed no token; the
// library ended it with its no-progress guard (an iteration-limit stop after
// 156 of 10,000 iterations on this five-line file) and everything after the
// call was lost. From v0.59 the parser reads it as an srtp_call_expression and
// the plain parse reaches the end.
//
// mask_fsharp.go still holds the mask over such a call: it is applied only to
// a file whose plain parse already failed, for another construct, and the guard
// keeps the masked reading only when it is better, so it costs nothing here.
func TestFSharpMemberConstraintCallIsReadByTheParser(t *testing.T) {
	p := fsharpParser(t)
	pp, tree, stop, err := p.parseTree(t.Context(), []byte(fsharpStall))
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Release()
	if stop.early {
		t.Fatalf("the parser stopped (%s after %d of %d iterations): the member constraint call stalls it again", stop.reason, stop.iterations, stop.iterLimit)
	}
	if !strings.Contains(tree.RootNode().SExpr(pp.lang), "srtp_call_expression") || tree.RootNode().HasError() {
		t.Fatalf("the call is not read as one: %s", tree.RootNode().SExpr(pp.lang))
	}
}

// The file is read to the end with no mask: the definitions after the call are
// found, the file is ok, and nothing says it was masked.
func TestFSharpMemberConstraintCallNeedsNoMask(t *testing.T) {
	res, err := fsharpParser(t).Parse(t.Context(), "m.fsx", []byte(fsharpStall))
	if err != nil {
		t.Fatal(err)
	}
	if res.ConstructsMasked != 0 {
		t.Fatalf("ConstructsMasked = %d, want 0", res.ConstructsMasked)
	}
	if res.Status != StatusOK || res.Err != nil {
		t.Fatalf("status %s (%v), want ok with no note", res.Status, res.Err)
	}
	names := kindsByName(res)
	for _, want := range []string{"M", "f", "g"} {
		if _, ok := names[want]; !ok {
			t.Errorf("missing %s; got %v", want, names)
		}
	}
}
