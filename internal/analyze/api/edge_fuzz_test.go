package api

import (
	"strings"
	"testing"
	"time"
)

// FuzzTemplateURL: the URL reducer never panics on any argument text, and a
// path it reports is a route path: it starts with '/', holds no query or
// fragment, and comes back the same on a second call.
func FuzzTemplateURL(f *testing.F) {
	for _, s := range []string{
		`"/api/users"`, `f"{base}/api/users/{id}?x=1"`, `BASE_URL + "/api/x/" + id`,
		`url="https://h/api#frag"`, `URI.create("http://h")`, `format!("{}/x", base)`,
		`$"{_base}/v1/{id}"`, `"$host/api/{$id}"`, "`${API}/a/${b}`", `new URL(`, `"`,
		`url=`, `=`, `+`, `URI(`, `"://"`, `"{{{}}}"`, `session.get(User, 1)`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, arg string) {
		start := time.Now()
		path, dynamic, ok := templateURL(arg)
		if d := time.Since(start); d > 2*time.Second {
			t.Fatalf("templateURL took %s on %d bytes", d, len(arg))
		}
		if !ok && path != "" {
			t.Fatalf("not a URL but a path %q was returned", path)
		}
		if path != "" {
			if !strings.HasPrefix(path, "/") {
				t.Fatalf("path %q does not start with '/' (arg %q)", path, arg)
			}
			if strings.ContainsAny(path, "?#") {
				t.Fatalf("path %q keeps a query or fragment (arg %q)", path, arg)
			}
		}
		p2, d2, ok2 := templateURL(arg)
		if p2 != path || d2 != dynamic || ok2 != ok {
			t.Fatalf("templateURL is not deterministic on %q", arg)
		}
	})
}

// FuzzRootFields: the GraphQL selection-set reader never panics, never runs
// in more than linear-ish time, and every field it names is an identifier
// that occurs in the body.
func FuzzRootFields(f *testing.F) {
	for _, s := range []string{
		"user(id: 1) { name } posts { id }\n}", "a b c }", "...Frag on X }",
		"# c\n a(x: \"{\") { b } }", "alias: field { x } }", "a(((( }", "a)))) b }",
		"fragment on }", "{{{{{ }}}}} x }", "a @include(if: $x) { b } c }",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, body string) {
		start := time.Now()
		fields := rootFields(body)
		if d := time.Since(start); d > 2*time.Second {
			t.Fatalf("rootFields took %s on %d bytes", d, len(body))
		}
		for _, fl := range fields {
			if fl == "" || !strings.Contains(body, fl) {
				t.Fatalf("field %q is not in the body %q", fl, body)
			}
			c := fl[0]
			if c != '_' && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
				t.Fatalf("field %q is not an identifier", fl)
			}
		}
		if len(fields) > len(body) {
			t.Fatalf("%d fields from %d bytes", len(fields), len(body))
		}
	})
}

// A large body of whitespace-separated fields at depth one is read in time
// close to linear: rootFields trims the rest of the body on every separator,
// which is quadratic if it runs once per byte.
func TestEdgeRootFieldsIsNotQuadratic(t *testing.T) {
	small := strings.Repeat("a ", 2000) + "}"
	big := strings.Repeat("a ", 64000) + "}"
	t0 := time.Now()
	_ = rootFields(small)
	ds := time.Since(t0)
	t0 = time.Now()
	_ = rootFields(big)
	db := time.Since(t0)
	if db > 2*time.Second {
		t.Fatalf("rootFields on %d bytes took %s (on %d bytes %s)", len(big), db, len(small), ds)
	}
	// Separators that are not followed by a field: "a" then a long run of
	// commas and spaces, repeated.
	pathological := strings.Repeat("a"+strings.Repeat(" ,", 2000), 40) + "}"
	t0 = time.Now()
	_ = rootFields(pathological)
	if d := time.Since(t0); d > 2*time.Second {
		t.Fatalf("rootFields on %d bytes of separators took %s", len(pathological), d)
	}
}
