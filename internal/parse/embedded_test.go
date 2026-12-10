package parse

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/langdetect"
)

// parseAsIndexed parses a file the way the pipeline does: the language comes
// from the file name, the parser from ForLanguage.
func parseAsIndexed(t *testing.T, path, src string) *Result {
	t.Helper()
	lang := langdetect.FromName(path)
	p := NewRegistry().ForLanguage(lang)
	if p == nil {
		t.Fatalf("%s: no parser for language %q", path, lang)
	}
	res, err := p.Parse(context.Background(), path, []byte(src))
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return res
}

func TestMDXSplit(t *testing.T) {
	src := "# Title\n\nimport { Chart } from './chart'\nexport const meta = { a: 1 }\n\nProse with `import x from 'nope'` inline.\n\n```js\nimport z from 'fenced'\n```\n"
	res := parseAsIndexed(t, "docs/page.mdx", src)
	if !hasImport(res, "./chart") {
		t.Errorf("the ESM import of an MDX file is missing: %+v", res.Imports)
	}
	if hasImport(res, "nope") || hasImport(res, "fenced") {
		t.Errorf("prose and fenced code are not ESM: %+v", res.Imports)
	}
	wantDefs(t, res, "1 heading Title", "4 constant meta")
}

func TestRazorSplit(t *testing.T) {
	src := "@page \"/counter\"\n<h1>Count @count</h1>\n\n@code {\n    private int count;\n    private void Increment() { count++; }\n}\n"
	res := parseAsIndexed(t, "Pages/Counter.razor", src)
	var inc bool
	for _, s := range res.Symbols {
		if s.Name == "Increment" && s.Range.Start.Line == 6 && s.Range.Start.Col == 4 {
			inc = true
		}
	}
	if !inc {
		t.Errorf("Increment from the @code block missing or mislocated: %v", defs(res))
	}
	classes := 0
	for _, s := range res.Symbols {
		if s.Name == "Counter" {
			classes++
		}
	}
	if classes != 1 {
		t.Errorf("want one Counter class, got %d: %v", classes, defs(res))
	}
}

// A member on the line of the opening brace keeps its column in the file.
func TestRazorSplitSameLine(t *testing.T) {
	res := parseAsIndexed(t, "Small.razor", "<p/>\n@code { int Twice(int x) { return x * 2; } }\n")
	for _, s := range res.Symbols {
		if s.Name == "Twice" {
			if s.Range.Start.Line != 2 || s.Range.Start.Col != 8 {
				t.Errorf("Twice at %+v, want 2:8", s.Range.Start)
			}
			return
		}
	}
	t.Errorf("Twice missing: %v", defs(res))
}

func TestAstroSplit(t *testing.T) {
	src := "---\nimport Card from './Card.astro'\nconst title = \"x\"\nexport function helper() {}\n---\n<Card />\n<h1>{title}</h1>\n"
	res := parseAsIndexed(t, "src/pages/Index.astro", src)
	if !hasImport(res, "./Card.astro") {
		t.Errorf("front matter import missing: %+v", res.Imports)
	}
	found := false
	for _, s := range res.Symbols {
		if s.Name == "helper" && s.Range.Start.Line == 4 {
			found = true
		}
	}
	if !found {
		t.Errorf("helper from the front matter missing: %v", defs(res))
	}
	var ref bool
	for _, r := range res.References {
		if r.Name == "Card" && r.Range.Start.Line == 6 {
			ref = true
		}
	}
	if !ref {
		t.Errorf("<Card /> is not a use of the imported component: %+v", res.References)
	}
}

func TestGoTemplateRefs(t *testing.T) {
	src := "<h1>{{ .Title }}</h1>\n{{ range .Items }}{{ .Name }}{{ end }}\n{{/* .Hidden */}}{{ \"x.Str\" }}\n"
	res := parseAsIndexed(t, "views/page.gotmpl", src)
	got := map[string][2]int{}
	for _, r := range res.References {
		got[r.Name] = [2]int{r.Range.Start.Line, r.Range.Start.Col}
	}
	for name, at := range map[string][2]int{"Title": {1, 8}, "Items": {2, 10}, "Name": {2, 22}} {
		if got[name] != at {
			t.Errorf("reference %s at %v, want %v (all: %v)", name, got[name], at, got)
		}
	}
	for _, name := range []string{"Hidden", "Str"} {
		if _, ok := got[name]; ok {
			t.Errorf("%s is inside a comment or string", name)
		}
	}
}

func TestHandlebarsRefs(t *testing.T) {
	src := "<h1>{{title}}</h1>\n{{#each items}}{{formatDate created \"x.Str\"}}{{/each}}\n{{!-- user.Hidden --}}{{> footer}}{{user.name}}\n"
	res := parseAsIndexed(t, "views/page.hbs", src)
	got := map[string][2]int{}
	for _, r := range res.References {
		got[r.Name] = [2]int{r.Range.Start.Line, r.Range.Start.Col}
	}
	for name, at := range map[string][2]int{"title": {1, 6}, "each": {2, 3}, "items": {2, 8}, "formatDate": {2, 17}, "created": {2, 28}, "user": {3, 36}} {
		if got[name] != at {
			t.Errorf("reference %s at %v, want %v (all: %v)", name, got[name], at, got)
		}
	}
	for _, name := range []string{"Hidden", "Str", "footer", "name"} {
		if _, ok := got[name]; ok {
			t.Errorf("%s is a comment, string, partial or later path segment", name)
		}
	}
}
