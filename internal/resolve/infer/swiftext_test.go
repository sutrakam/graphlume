package infer

import (
	"context"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// A Swift call written as a type's name, bound to an `extension T` record,
// constructs T: the extension constructs nothing. It reaches T's own
// declaration when the repository has one, and nothing when T is the
// platform's (`extension Data` in a test helper). An extension that declares
// an initialiser is a target: `HTTPURLResponse(statusCode:)` calls its init,
// but not at high for a core type such as String, which has its own.
func TestSwiftCallToExtensionConstructsTheExtendedType(t *testing.T) {
	const caller = "Tests/UploadTests.swift"
	const helper = "Tests/TestHelpers.swift"
	ent := func(id int64, file, name string, ext bool) registry.SymbolIndexEntry {
		return registry.SymbolIndexEntry{ID: id, Name: name, FQN: file + ":" + name, Kind: "class",
			FileID: fileIDOf(file), FilePath: file, Exported: true, Language: "swift", SwiftExtension: ext}
	}
	idx := index(
		ent(1, helper, "Data", true),
		ent(2, "Source/Core/Protected.swift", "Protected", false),
		ent(3, caller, "Protected", true),
		withInit(ent(4, caller, "HTTPURLResponse", true)),
		withInit(ent(5, caller, "String", true)),
	)
	fr := registry.FileRefs{
		FileID: fileIDOf(caller), Path: caller, Language: "swift",
		Symbols: scopeAt(caller, "upload"),
		Refs: []registry.Reference{
			{ID: 1, Name: "Data", Kind: "reference.call", Line: 11, ReceiverKind: model.ReceiverBare},
			{ID: 2, Name: "Protected", Kind: "reference.call", Line: 12, ReceiverKind: model.ReceiverBare},
			{ID: 3, Name: "HTTPURLResponse", Kind: "reference.call", Line: 13, ReceiverKind: model.ReceiverBare},
			{ID: 4, Name: "String", Kind: "reference.call", Line: 14, ReceiverKind: model.ReceiverBare},
		},
	}
	var st Stats
	edges, _, err := New(idx, Options{}).ResolveFile(context.Background(), fr, &st)
	if err != nil {
		t.Fatal(err)
	}
	seen13 := false
	for _, e := range edges {
		switch e.Evidence.Range.Start.Line {
		case 11:
			t.Errorf("Data(...) bound to the extension: %+v", e)
		case 12:
			if e.DstID != 2 || e.Confidence == model.ConfidenceHigh {
				t.Errorf("Protected(...): got dst %d at %s, want the declaration below high", e.DstID, e.Confidence)
			}
		case 13:
			seen13 = e.DstID == 4 && e.Confidence == model.ConfidenceHigh
		case 14:
			if e.Confidence == model.ConfidenceHigh {
				t.Errorf("String(describing:) bound at high to an extension's init: %+v", e)
			}
		}
	}
	if !seen13 {
		t.Errorf("HTTPURLResponse(statusCode:) through the extension's own init: no edge to it: %+v", edges)
	}
}

func withInit(e registry.SymbolIndexEntry) registry.SymbolIndexEntry {
	e.SwiftExtensionInit = true
	return e
}

// A Swift method calling a name its own extension declares, when another
// extension of the type declares the name too, is an overload the argument
// labels pick: not `high` for the nearest.
func TestSwiftImplicitSelfOverloadedAcrossExtensions(t *testing.T) {
	const caller = "Tests/ValidationTests.swift"
	const lib = "Source/Features/Validation.swift"
	m := func(id int64, file, qual, kind string) registry.SymbolIndexEntry {
		e := pyDef(id, file, qual, kind)
		e.Language = "swift"
		return e
	}
	ext := m(3, caller, "DataRequest", "class")
	ext.SwiftExtension = true
	idx := index(
		m(1, caller, "DataRequest.validate", "method"),
		m(2, lib, "DataRequest.validate", "method"),
		ext,
		m(4, "Source/Core/DataRequest.swift", "DataRequest", "class"),
	)
	fr := registry.FileRefs{
		FileID: fileIDOf(caller), Path: caller, Language: "swift",
		Symbols: scopeAt(caller, "DataRequest.validateDataExists"),
		Refs:    []registry.Reference{{ID: 1, Name: "validate", Kind: "reference.call", Line: 11, ArgCount: 1, ReceiverKind: model.ReceiverBare}},
	}
	var st Stats
	edges, _, err := New(idx, Options{}).ResolveFile(context.Background(), fr, &st)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range edges {
		if e.Confidence == model.ConfidenceHigh {
			t.Errorf("bound at high: %+v", e)
		}
	}
	if len(edges) == 0 {
		t.Fatal("no edge")
	}
}
