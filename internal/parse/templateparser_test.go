package parse

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// A method that only the component's template calls has no caller in the
// class's own file. The template's reference, typed to the component the file
// name proves, is the use that keeps it from being reported unused.
func TestTemplateUseNotDead(t *testing.T) {
	reg := NewRegistry()
	ctx := context.Background()

	ts, err := reg.ForLanguage("typescript").Parse(ctx, "src/user-card.component.ts", []byte(
		"export class UserCardComponent {\n  save(): void {}\n  orphan(): void {}\n}\n"))
	if err != nil {
		t.Fatal(err)
	}
	defined := map[string]bool{}
	for _, s := range ts.Symbols {
		defined[s.Name] = true
	}
	if !defined["UserCardComponent"] || !defined["save"] || !defined["orphan"] {
		t.Fatalf("component symbols = %v", defined)
	}
	for _, r := range ts.References {
		if r.Name == "save" {
			t.Fatalf("the class file must not call save itself: %+v", r)
		}
	}

	html, err := reg.ForLanguage("html").Parse(ctx, "src/user-card.component.html", []byte(
		`<button (click)="save()">Save</button>`))
	if err != nil {
		t.Fatal(err)
	}
	var got *Reference
	for i, r := range html.References {
		if r.Name == "save" {
			got = &html.References[i]
		}
		if r.Name == "orphan" {
			t.Errorf("orphan is not used by the template: %+v", r)
		}
	}
	if got == nil {
		t.Fatalf("template reference to save missing: %+v", html.References)
	}
	if got.Receiver != "UserCardComponent" || got.ReceiverKind != model.ReceiverType || got.Range.Start.Line != 1 || got.Range.Start.Col != 17 {
		t.Errorf("reference = %+v, want save on UserCardComponent at 1:17", *got)
	}
}

func TestTemplateParserLeavesOrdinaryFilesAlone(t *testing.T) {
	reg := NewRegistry()
	res, err := reg.ForLanguage("html").Parse(context.Background(), "public/index.html", []byte(`<p>{{ nope() }}</p>`))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res.References {
		if r.Name == "nope" {
			t.Errorf("a plain html page is not an Angular template: %+v", r)
		}
	}
	if _, ok := reg.ForFile("a.html").(*genericParser); !ok {
		t.Error("ForFile must return the bare parser for callers that read its tree")
	}
}
