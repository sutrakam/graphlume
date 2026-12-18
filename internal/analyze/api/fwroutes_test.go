package api

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/parse"
)

// fixtureRoutes reads every file of a fixture application the way the indexer
// does, one file at a time, and renders each route as
// `METHOD /path -> Recv.handler [confidence] file:line`.
func fixtureRoutes(t *testing.T, app string) []string {
	t.Helper()
	root := filepath.Join("testdata", "fwroutes", app)
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if rel == "expected.routes" {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, r := range Extract(rel, src) {
			h := r.Handler
			if r.HandlerRecv != "" {
				h = r.HandlerRecv + "." + h
			}
			if h == "" {
				h = "-"
			}
			out = append(out, fmt.Sprintf("%s -> %s [%s] %s:%d", r.Signature(), h, r.Confidence, rel, r.Line))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// TestFrameworkFixtureApps holds one small application per framework pattern.
// expected.routes lists every route the application declares, and after a
// line `# absent`, signatures (`METHOD /path`) the application does not
// declare and that must therefore never be reported.
//
// GRAPHLUME_UPDATE_FWROUTES=1 rewrites the declared half from what Extract
// returns; the absent half is written by hand and never rewritten.
func TestFrameworkFixtureApps(t *testing.T) {
	apps, err := os.ReadDir(filepath.Join("testdata", "fwroutes"))
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range apps {
		if !a.IsDir() {
			continue
		}
		t.Run(a.Name(), func(t *testing.T) {
			file := filepath.Join("testdata", "fwroutes", a.Name(), "expected.routes")
			raw, _ := os.ReadFile(file)
			var want, absent []string
			inAbsent := false
			for _, l := range strings.Split(string(raw), "\n") {
				l = strings.TrimSpace(l)
				switch {
				case l == "# absent":
					inAbsent = true
				case l == "" || strings.HasPrefix(l, "#"):
				case inAbsent:
					absent = append(absent, l)
				default:
					want = append(want, l)
				}
			}
			got := fixtureRoutes(t, a.Name())
			if os.Getenv("GRAPHLUME_UPDATE_FWROUTES") != "" {
				body := strings.Join(got, "\n") + "\n# absent\n" + strings.Join(absent, "\n") + "\n"
				if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			sort.Strings(want)
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("routes differ\n got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
			}
			if len(absent) == 0 {
				t.Errorf("%s lists no absent route: every fixture names what must not be reported", file)
			}
			for _, sig := range absent {
				for _, g := range got {
					if strings.HasPrefix(g, sig+" -> ") {
						t.Errorf("route %q is not declared by the application and was reported: %s", sig, g)
					}
				}
			}
		})
	}
}

// A routes file with no syntax tree (no grammar in the build, a parse that
// stopped early) is still read by the line scan.
func TestRoutesDSLFallsBackWithoutATree(t *testing.T) {
	saved := dslSyntax
	dslSyntax = func(string, []byte) (*parse.SyntaxNode, bool) { return nil, false }
	defer func() { dslSyntax = saved }()
	got := Extract("config/routes.rb", []byte("Rails.application.routes.draw do\n  resources :tags, only: [:index]\nend\n"))
	if len(got) != 1 || got[0].Signature() != "GET /tags" {
		t.Fatalf("rails fallback: %v", got)
	}
	got = Extract("app.rb", []byte("require 'sinatra'\nget '/a' do\n  1\nend\n"))
	if len(got) != 1 || got[0].Signature() != "GET /a" {
		t.Fatalf("sinatra fallback: %v", got)
	}
}

// url() mounts a urlconf as path() does, and an entry whose view is on the
// next line is still declared on the urlconf.
func TestDjangoURLIncludeIsAMount(t *testing.T) {
	root, _ := os.ReadFile(filepath.Join("testdata", "fwroutes", "django-conduit", "conduit", "urls.py"))
	r := PythonRouters(root)
	var got []string
	for _, m := range r.Mounts {
		got = append(got, m.Module+" @"+m.Prefix)
	}
	if strings.Join(got, ",") != "conduit.apps.articles.urls @api/,conduit.apps.authentication.urls @api/" {
		t.Errorf("mounts = %v", got)
	}
	arts, _ := os.ReadFile(filepath.Join("testdata", "fwroutes", "django-conduit", "conduit", "apps", "articles", "urls.py"))
	if recv := PythonRouters(arts).Receivers[16]; recv != DjangoURLPatterns {
		t.Errorf("receiver of the two-line entry = %q", recv)
	}
}
