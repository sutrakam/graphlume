package parse

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestPureGoBackendFactsCarryReferencesAndImports(t *testing.T) {
	src := "package p\n\nimport (\n\t\"fmt\"\n\tstr \"strings\"\n)\n\nfunc helper() {}\n\nfunc Run() {\n\thelper()\n\tfmt.Println(str.ToUpper(\"x\"))\n}\n"
	f, err := PureGoBackend().Facts(context.Background(), "go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	imps := map[string]string{}
	for _, i := range f.Imports {
		imps[i.Path] = i.Alias
	}
	if _, ok := imps["fmt"]; !ok || imps["strings"] != "str" {
		t.Errorf("imports = %v, want fmt and strings as str", f.Imports)
	}
	calls := map[string]int{}
	for _, r := range f.References {
		if isCallTag(r.Kind) {
			calls[r.Name] = r.Range.Start.Line
		}
	}
	if calls["helper"] != 11 || calls["Println"] != 12 {
		t.Errorf("call references = %v, want helper@11 and Println@12", calls)
	}
	if len(f.Symbols) != 2 {
		t.Errorf("symbols = %v, want helper and Run", f.Symbols)
	}
}

func TestFilterFactsDropsWhatGenericParserDrops(t *testing.T) {
	at := func(line int) model.Range { return model.Range{Start: model.Position{Line: line}} }
	in := &Facts{
		Symbols: []TaggedSymbol{
			{Name: "", Kind: model.KindFunction, Range: at(1)},
			{Name: "def", Kind: model.KindFunction, Range: at(2)},
			{Name: "keep", Kind: model.KindFunction, Range: at(3)},
			{Name: "keep", Kind: model.KindFunction, Range: at(3)},
		},
		References: []Reference{{Name: "", Kind: "reference.call"}, {Name: "def", Kind: "reference.call"}, {Name: "go", Kind: "reference.call"}},
		Imports:    []Import{{Path: "b"}, {Path: ""}, {Path: "a"}, {Path: "a", Alias: "x"}},
	}
	out := filterFacts("python", in)
	if len(out.Symbols) != 1 || out.Symbols[0].Name != "keep" {
		t.Errorf("symbols = %v, want one keep", out.Symbols)
	}
	if len(out.References) != 1 || out.References[0].Name != "go" {
		t.Errorf("references = %v, want only go (def is a Python keyword)", out.References)
	}
	if len(out.Imports) != 2 || out.Imports[0].Path != "a" || out.Imports[0].Alias != "x" || out.Imports[1].Path != "b" {
		t.Errorf("imports = %v, want a (alias x), b", out.Imports)
	}
	if filterFacts("go", nil) != nil {
		t.Error("filterFacts(nil) is not nil")
	}
}
