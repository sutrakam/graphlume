package codeowners

import (
	"reflect"
	"testing"
)

func TestCodeownersPrecedence(t *testing.T) {
	f := Parse([]byte(`# comment
* @all
/docs/ @docs-team
*.go @gophers
/internal/api/ @api-team @lead  # trailing comment
internal/api/legacy.go
`))
	cases := []struct {
		path string
		want []string
	}{
		{"README.md", []string{"@all"}},
		{"docs/guide/a.md", []string{"@docs-team"}},
		{"main.go", []string{"@gophers"}},
		{"internal/api/x.go", []string{"@api-team", "@lead"}},
		// last match wins, and a rule with no owners unsets ownership
		{"internal/api/legacy.go", nil},
		{"src/docs/a.md", []string{"@all"}},
	}
	for _, c := range cases {
		got := f.Match(c.path)
		if !reflect.DeepEqual(got.Owners, c.want) {
			t.Errorf("%s: owners %v, want %v", c.path, got.Owners, c.want)
		}
	}
}

func TestCodeownersGitLabSections(t *testing.T) {
	f := Parse([]byte(`[Docs] @doc-default
*.md
^[Optional] @maybe
*.md @opt-owner
[Backend][2]
/svc/ @be
`))
	m := f.Match("svc/a.md")
	if !reflect.DeepEqual(m.Owners, []string{"@doc-default", "@opt-owner", "@be"}) {
		t.Fatalf("owners %v", m.Owners)
	}
	if !reflect.DeepEqual(m.Required, []string{"@doc-default", "@be"}) {
		t.Fatalf("required %v", m.Required)
	}
}
