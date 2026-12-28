package pipeline

import (
	"reflect"
	"testing"

	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

func summaryBase() (string, []model.Symbol, []registry.Import, []parse.Reference) {
	syms := []model.Symbol{
		{Kind: model.KindClass, Name: "A", FQN: "a.py:A", Exported: true,
			Range: model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 9}}},
		{Kind: model.KindMethod, Name: "run", FQN: "a.py:A.run", ParamCount: 1, ReturnType: "int",
			Range: model.Range{Start: model.Position{Line: 2}, End: model.Position{Line: 4}}},
	}
	imps := []registry.Import{{Path: "os", Alias: "o", Line: 1}}
	refs := []parse.Reference{{Name: "Base", Kind: "reference.class.inherit", Receiver: "m",
		Range: model.Range{Start: model.Position{Line: 1}}}}
	return "python", syms, imps, refs
}

// TestSummaryHashCoversEverySelectionInput: changing any field the selection
// rules read changes the hash; moving every line does not. Mechanical: a new
// field on SymbolSignature or registry.Import fails this test until the hash
// covers it or the field is listed in ignoredImportFields with a reason.
func TestSummaryHashCoversEverySelectionInput(t *testing.T) {
	lang, syms, imps, refs := summaryBase()
	base := SummaryHash(lang, syms, imps, refs)

	sigType := reflect.TypeOf(registry.SymbolSignature{})
	for i := 0; i < sigType.NumField(); i++ {
		name := sigType.Field(i).Name
		_, s2, _, _ := summaryBase()
		mutateSymbolFor(t, &s2[1], name)
		if SummaryHash(lang, s2, imps, refs) == base {
			t.Errorf("changing SymbolSignature.%s does not change the summary hash", name)
		}
	}
	ignoredImportFields := map[string]string{
		"FileID": "storage only",
		"Line":   "positions are not identity; sameImports ignores them too",
	}
	impType := reflect.TypeOf(registry.Import{})
	for i := 0; i < impType.NumField(); i++ {
		f := impType.Field(i)
		if _, ok := ignoredImportFields[f.Name]; ok {
			continue
		}
		_, _, i2, _ := summaryBase()
		v := reflect.ValueOf(&i2[0]).Elem().Field(i)
		switch {
		case f.Name == "Scopes":
			v.Set(reflect.ValueOf([]model.Range{{Start: model.Position{Line: 1}, End: model.Position{Line: 3}}}))
		case v.Kind() == reflect.String:
			v.SetString(v.String() + "x")
		default:
			t.Fatalf("registry.Import.%s is %s; extend this test", f.Name, v.Kind())
		}
		if SummaryHash(lang, syms, i2, refs) == base {
			t.Errorf("changing Import.%s does not change the summary hash", f.Name)
		}
	}
	for _, mut := range []func(*parse.Reference){
		func(r *parse.Reference) { r.Name += "x" },
		func(r *parse.Reference) { r.Receiver += "x" },
		func(r *parse.Reference) { r.Kind = "reference.implementation" },
		func(r *parse.Reference) { r.Range.Start.Line = 3 }, // now inside run: another owner
	} {
		_, _, _, r2 := summaryBase()
		mut(&r2[0])
		if SummaryHash(lang, syms, imps, r2) == base {
			t.Errorf("changing a supertype reference (%+v) does not change the summary hash", r2[0])
		}
	}
	if SummaryHash("go", syms, imps, refs) == base {
		t.Error("changing the language does not change the summary hash")
	}

	// Moving everything down ten lines changes nothing.
	_, s3, i3, r3 := summaryBase()
	for i := range s3 {
		s3[i].Range.Start.Line += 10
		s3[i].Range.End.Line += 10
	}
	i3[0].Line += 10
	r3[0].Range.Start.Line += 10
	if SummaryHash(lang, s3, i3, r3) != base {
		t.Error("moving every line changes the summary hash")
	}
	// A call reference is not part of the summary.
	_, _, _, r4 := summaryBase()
	r4 = append(r4, parse.Reference{Name: "helper", Kind: "reference.call"})
	if SummaryHash(lang, syms, imps, r4) != base {
		t.Error("adding a call changes the summary hash")
	}
}

// mutateSymbolFor changes the model.Symbol field that SignatureOf copies into
// the named SymbolSignature field.
func mutateSymbolFor(t *testing.T, s *model.Symbol, sigField string) {
	t.Helper()
	switch sigField {
	case "Name":
		s.Name += "x"
	case "Kind":
		s.Kind = model.KindFunction
	case "FQN":
		s.FQN += "x"
	case "Exported":
		s.Exported = !s.Exported
	case "ParamCount":
		s.ParamCount++
	case "ReturnType":
		s.ReturnType += "x"
	case "Private":
		s.Private = !s.Private
	case "Alias":
		s.Alias = !s.Alias
	case "Trait":
		s.Trait = !s.Trait
	case "Singleton":
		s.Singleton = !s.Singleton
	case "Conditional":
		s.Conditional = !s.Conditional
	case "RefImpl":
		s.RefImpl = !s.RefImpl
	case "Fixture":
		s.Fixture = !s.Fixture
	case "Callable":
		s.Callable = !s.Callable
	case "OptIn":
		s.OptIn = !s.OptIn
	case "AddsMethod":
		s.AddsMethod = !s.AddsMethod
	case "SigHash":
		s.SigHash++
	default:
		t.Fatalf("SymbolSignature.%s is new: add it to mutateSymbolFor", sigField)
	}
}

func TestFamilyHashes(t *testing.T) {
	facts := FileFacts{File: model.File{Path: "db.sql", Language: "sql"}}
	syms := []model.Symbol{{Kind: model.KindTable, Name: "users", FQN: "db.sql:users"}}
	a := FamilyHashes(facts, syms)
	syms[0].Range.Start.Line = 40
	if b := FamilyHashes(facts, syms); b != a {
		t.Error("moving a table declaration changed the tables hash")
	}
	syms[0].FQN = "db.sql:accounts"
	if b := FamilyHashes(facts, syms); b.Tables == a.Tables {
		t.Error("renaming a table did not change the tables hash")
	}
	if a.Config != "none" || a.ClientCalls != "none" {
		t.Errorf("empty families hash %q %q, want none", a.Config, a.ClientCalls)
	}
}
