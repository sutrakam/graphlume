package parse

import (
	"context"
	"testing"
)

// An exported destructuring defines each name it binds, whatever object it
// reads: RTK Query's generated hooks (`export const { useGetPostQuery } =
// apiSlice`) and a renamed selector (`export const { selectById:
// selectUserById } = adapter.getSelectors()`) are imported by other files.
// They hold what this file built, so they are no alias of a global.
func TestScriptExportedDestructuringDefines(t *testing.T) {
	src := `import { createEntityAdapter } from '@reduxjs/toolkit'
const apiSlice = createApi({})
const adapter = createEntityAdapter()
export const { useGetPostQuery, useAddPostMutation } = apiSlice
export const { selectById: selectUserById } = adapter.getSelectors()
const { hidden } = apiSlice
`
	for _, language := range []string{"javascript", "typescript", "tsx"} {
		res := parseScript(t, language, "src/api.js", src)
		got := map[string]bool{}
		for _, s := range res.Symbols {
			if s.Kind == "constant" || s.Kind == "variable" {
				got[s.Name] = s.Alias
			}
		}
		for _, name := range []string{"useGetPostQuery", "useAddPostMutation", "selectUserById"} {
			if alias, ok := got[name]; !ok || alias {
				t.Errorf("%s: %s is an exported definition, not an alias (defined %v, alias %v)", language, name, ok, alias)
			}
		}
		// Not exported, read from an object the file defines: no definition.
		for _, name := range []string{"hidden", "selectById"} {
			if _, ok := got[name]; ok {
				t.Errorf("%s: %s is no definition", language, name)
			}
		}
	}
}

// A type written in a type position is a use of that type, kept apart from
// calls: Angular's constructor injection, a field's type, inject(X).
func TestTSTypePositionsAreTypeUses(t *testing.T) {
	src := `export class ArticleComponent {
  private readonly router = inject(Router);
  list: ArticleList<Article>;
  constructor(private articlesService: ArticlesService) {}
  load(): Observable<Article> { return this.articlesService.get(); }
}
`
	for _, language := range []string{"typescript", "tsx"} {
		res := parseScript(t, language, "src/a.ts", src)
		types := map[string]bool{}
		for _, r := range res.References {
			if r.Kind == "reference.type" {
				types[r.Name] = true
			}
			if r.Kind == "reference.call" && (r.Name == "ArticlesService" || r.Name == "Router") {
				t.Errorf("%s: %s is a type use, not a call", language, r.Name)
			}
		}
		for _, name := range []string{"ArticlesService", "Router", "ArticleList", "Observable"} {
			if !types[name] {
				t.Errorf("%s: no type use of %s; got %v", language, name, types)
			}
		}
	}
}

// Dart records what a class extends, mixes in and implements, and an `is`
// test or a type argument (Bloc's `on<Event>`) names a type.
func TestDartInheritanceAndTypeUses(t *testing.T) {
	src := `class NumberTriviaRepositoryImpl extends Base with Cached implements NumberTriviaRepository {
  void f(event) {
    if (event is GetTriviaForConcreteNumber) {}
    on<GetTriviaForRandomNumber>((e, emit) {});
  }
}
`
	p, err := parserForLanguage("dart")
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.Parse(context.Background(), "lib/repo.dart", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range res.References {
		got[r.Name] = r.Kind
	}
	for name, kind := range map[string]string{
		"Base":                       "reference.extends",
		"Cached":                     "reference.implementation",
		"NumberTriviaRepository":     "reference.implementation",
		"GetTriviaForConcreteNumber": "reference.type",
		"GetTriviaForRandomNumber":   "reference.type",
	} {
		if got[name] != kind {
			t.Errorf("%s: kind %q, want %q", name, got[name], kind)
		}
	}
}
