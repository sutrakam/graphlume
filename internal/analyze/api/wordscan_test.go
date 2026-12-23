package api

import (
	"regexp"
	"testing"
)

// jsParamName is what jsWrapperDef captures as a parameter.
var jsParamName = regexp.MustCompile(`^[a-zA-Z_$][\w$]*$`)

func wordRegexp(s, w string) bool {
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(w) + `\b`).MatchString(s)
}

func TestContainsWordMatchesTheRegexp(t *testing.T) {
	cases := []struct{ s, w string }{
		{"(BASE + path, opts)", "path"},
		{"(BASE + paths, opts)", "path"},
		{"(BASE + _path)", "path"},
		{"(`${base}${path}`)", "path"},
		{"(a$p)", "$p"},
		{"( $p)", "$p"},
		{"(é path)", "path"},
		{"(\xffpath)", "path"},
		{"", "path"},
		{"path", "path"},
	}
	for _, c := range cases {
		if got, want := containsWord(c.s, c.w), wordRegexp(c.s, c.w); got != want {
			t.Errorf("containsWord(%q, %q) = %v, the regexp says %v", c.s, c.w, got, want)
		}
	}
}

func FuzzContainsWordMatchesTheRegexp(f *testing.F) {
	f.Add("fetch(url, opts)", "url")
	f.Add("fetch(BASE + $p)", "$p")
	f.Add("a$p", "$p")
	f.Fuzz(func(t *testing.T, s, w string) {
		if !jsParamName.MatchString(w) {
			t.Skip()
		}
		if got, want := containsWord(s, w), wordRegexp(s, w); got != want {
			t.Fatalf("containsWord(%q, %q) = %v, the regexp says %v", s, w, got, want)
		}
	})
}
