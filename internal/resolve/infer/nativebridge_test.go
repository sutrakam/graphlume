package infer

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestBridgeMixedFixtureNativeMethodsHaveCallers: a JS file calls two native
// methods, one in Objective-C and one in Kotlin; each gains a medium CALLS
// edge from the JS function that made the call, and a call whose method no
// native file exports gains none.
func TestBridgeMixedFixtureNativeMethodsHaveCallers(t *testing.T) {
	objc := entry(10, "addEvent", "ios/Calendar.m")
	objc.Kind, objc.Language = "method", "objc"
	kt := entry(11, "openDoor", "android/DoorModule.kt")
	kt.Kind, kt.Language = "method", "kotlin"
	r := New(map[string][]registry.SymbolIndexEntry{"addEvent": {objc}, "openDoor": {kt}}, Options{
		NativeBridge: func(fr registry.FileRefs) []NativeLink {
			return []NativeLink{
				{Line: 5, Path: "ios/Calendar.m", Method: "addEvent"},
				{Line: 6, Path: "android/DoorModule.kt", Method: "openDoor"},
				{Line: 7, Path: "ios/Calendar.m", Method: "gone"},
			}
		},
	})
	fr := registry.FileRefs{
		FileID: 1, Path: "app/main.ts", Language: "typescript",
		Symbols: []registry.EnclosingSymbol{{ID: 99, Name: "run", StartLine: 3, EndLine: 9}},
	}
	edges, _, err := r.ResolveFile(context.Background(), fr, &Stats{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[int64]model.Edge{}
	for _, e := range edges {
		got[e.DstID] = e
	}
	if len(got) != 2 {
		t.Fatalf("want edges to the two exported methods, got %d: %+v", len(got), edges)
	}
	for _, id := range []int64{10, 11} {
		e, ok := got[id]
		if !ok || e.SrcID != 99 || e.Kind != model.EdgeCalls || e.Confidence != model.ConfidenceMedium {
			t.Errorf("method %d: edge %+v, want medium CALLS from 99", id, e)
		}
	}
}

// TestBridgeRespectsMinConfidence: bridge edges are medium, so a resolver set
// to keep only high bindings emits none.
func TestBridgeRespectsMinConfidence(t *testing.T) {
	objc := entry(10, "addEvent", "ios/Calendar.m")
	objc.Kind, objc.Language = "method", "objc"
	r := New(map[string][]registry.SymbolIndexEntry{"addEvent": {objc}}, Options{
		MinConfidence: model.ConfidenceHigh,
		NativeBridge: func(fr registry.FileRefs) []NativeLink {
			return []NativeLink{{Line: 5, Path: "ios/Calendar.m", Method: "addEvent"}}
		},
	})
	fr := registry.FileRefs{
		FileID: 1, Path: "app/main.ts", Language: "typescript",
		Symbols: []registry.EnclosingSymbol{{ID: 99, Name: "run", StartLine: 3, EndLine: 9}},
	}
	edges, _, err := r.ResolveFile(context.Background(), fr, &Stats{})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range edges {
		if e.DstID == 10 {
			t.Fatalf("want no bridge edge under MinConfidence=high, got %+v", e)
		}
	}
}

// TestBridgeRepeatedCallOnOneLineMakesOneEdge: two links for the same method on
// the same line give a single edge.
func TestBridgeRepeatedCallOnOneLineMakesOneEdge(t *testing.T) {
	objc := entry(10, "addEvent", "ios/Calendar.m")
	objc.Kind, objc.Language = "method", "objc"
	r := New(map[string][]registry.SymbolIndexEntry{"addEvent": {objc}}, Options{
		NativeBridge: func(fr registry.FileRefs) []NativeLink {
			l := NativeLink{Line: 5, Path: "ios/Calendar.m", Method: "addEvent"}
			return []NativeLink{l, l}
		},
	})
	fr := registry.FileRefs{
		FileID: 1, Path: "app/main.ts", Language: "typescript",
		Symbols: []registry.EnclosingSymbol{{ID: 99, Name: "run", StartLine: 3, EndLine: 9}},
	}
	edges, _, err := r.ResolveFile(context.Background(), fr, &Stats{})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range edges {
		if e.DstID == 10 {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want 1 bridge edge, got %d: %+v", n, edges)
	}
}
