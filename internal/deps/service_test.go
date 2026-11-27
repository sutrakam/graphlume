package deps

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	acqfs "github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
)

// acmeRepo is an npm repository that declares, locks and installs
// @acme/payments at 2.3.1 and imports it.
func acmeRepo(t *testing.T) string {
	t.Helper()
	root := npmRepo(t, `{"name": "shop", "dependencies": {"@acme/payments": "^2.3.0"}}`, npmLock("@acme/payments", "2.3.1"))
	writeNodeModule(t, root, "@acme/payments", "2.3.1", map[string]string{"index.d.ts": acmeIndexDTS})
	return root
}

func staticImports(im Imports) func(context.Context) (Imports, error) {
	return func(context.Context) (Imports, error) { return im, nil }
}

func newService(t *testing.T, root string, lazy bool, im Imports) *Service {
	t.Helper()
	s := NewService(ServiceOptions{RepoRoot: root, MaxBytes: 1 << 20, Imports: staticImports(im), LazyFill: lazy})
	t.Cleanup(s.Close)
	return s
}

func ask(t *testing.T, s *Service, req Request) Answer {
	t.Helper()
	a, err := s.Lookup(context.Background(), req)
	if err != nil {
		t.Fatalf("Lookup(%+v): %v", req, err)
	}
	return a
}

func notesSay(a Answer, sub string) bool {
	for _, n := range a.Notes {
		if strings.Contains(n, sub) {
			return true
		}
	}
	return false
}

// testServiceReadOnly: a service lookup never writes in the request. Without
// lazy fills it never creates deps.db; with them, what it queues runs after
// the request, under the deps lock, so a lock held elsewhere leaves deps.db
// byte for byte as it was and the next answer says the fill failed.
func testServiceReadOnly(t *testing.T) {
	root := acmeRepo(t)
	im := Imports{NPM: []string{"@acme/payments"}}

	reader := newService(t, root, false, im)
	a := ask(t, reader, Request{Package: "@acme/payments", Symbol: "createClient"})
	if a.Result.Status != StatusNotIndexed || !a.Incomplete || a.Filling || !notesSay(a, "deps warm") {
		t.Fatalf("lookup without lazy fills = %+v", a)
	}
	reader.Wait()
	if _, err := os.Stat(filepath.Join(root, ".graphlume")); !os.IsNotExist(err) {
		t.Fatalf("a read-only service created .graphlume: %v", err)
	}

	// A deps.db with one package, then the lock held as another filler would.
	st, err := Open(context.Background(), Path(root))
	if err != nil {
		t.Fatal(err)
	}
	other := goCandidate(t, "example.com/other", "v1.0.0", padded("other", "O", 1))
	if _, err := st.Fill(context.Background(), Selection{Candidates: []Candidate{other}}, FillOptions{MaxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	lock, err := acqfs.TryLock(LockPath(Path(root)))
	if err != nil {
		t.Fatal(err)
	}
	before := fileDigest(t, Path(root))

	lazy := newService(t, root, true, im)
	a = ask(t, lazy, Request{Package: "@acme/payments/resources", Symbol: "createClient"})
	if a.Result.Status != StatusNotIndexed || !a.Incomplete || !a.Filling || a.Package != "@acme/payments" {
		t.Fatalf("lazy lookup = %+v", a)
	}
	if fileDigest(t, Path(root)) != before {
		t.Fatal("the lookup wrote deps.db in the request")
	}
	lazy.Wait()
	if fileDigest(t, Path(root)) != before {
		t.Fatal("a fill wrote deps.db while another held the deps lock")
	}
	a = ask(t, lazy, Request{Package: "@acme/payments", Symbol: "createClient"})
	if !notesSay(a, "another process is filling deps.db") {
		t.Fatalf("after a fill turned away by the lock: %+v", a)
	}
	_ = lock.Unlock()
}

// TestDepsServiceLazyFill: the first lookup of a package deps.db does not
// hold queues a fill of that package alone and says the answer is
// incomplete; once the fill has run, the next lookup is served, and the
// access it records keeps the package from being evicted first.
func TestDepsServiceLazyFill(t *testing.T) {
	root := acmeRepo(t)
	writeNodeModule(t, root, "lodash", "4.17.21", map[string]string{"index.d.ts": "export declare function chunk(a: unknown[]): unknown[][];\n"})
	writeFile(t, filepath.Join(root, "package.json"), `{"name": "shop", "dependencies": {"@acme/payments": "^2.3.0", "lodash": "4.17.21"}}`)
	s := newService(t, root, true, Imports{NPM: []string{"@acme/payments", "lodash"}})

	a := ask(t, s, Request{Ecosystem: EcosystemNPM, Package: "@acme/payments", Symbol: "createClient"})
	if !a.Incomplete || !a.Filling || len(a.Result.Symbols) != 0 {
		t.Fatalf("first lookup = %+v, want incomplete with a fill queued", a)
	}
	s.Wait()
	a = ask(t, s, Request{Package: "@acme/payments", Symbol: "createClient"})
	if a.Result.Status != StatusFound || a.Incomplete || len(a.Result.Symbols) != 1 || a.Pinned != "2.3.1" ||
		a.Result.Symbols[0].Signature != "export declare function createClient(apiKey: string): Payments" {
		t.Fatalf("second lookup = %+v", a)
	}
	s.Wait()

	ro, err := OpenReadOnly(context.Background(), Path(root))
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	st, err := ro.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(st.List) != 1 || st.List[0].ImportPath != "@acme/payments" {
		t.Fatalf("deps.db holds %+v, want only the package that was asked for", st.List)
	}
	if st.List[0].LastAccess != 2 || st.Clock != 2 {
		t.Fatalf("access clock = %d, package tick %d: want the served lookup recorded as tick 2", st.Clock, st.List[0].LastAccess)
	}
}

// TestDepsServiceSaysWhyNotIndexed: once a fill has reached a package it
// could not store, lookups say why instead of queueing the same fill again.
func TestDepsServiceSaysWhyNotIndexed(t *testing.T) {
	root := acmeRepo(t)
	writeFile(t, filepath.Join(root, "package.json"), `{"name": "shop", "dependencies": {"@acme/payments": "^2.3.0", "lodash": "4.17.21"}}`)
	s := newService(t, root, true, Imports{NPM: []string{"@acme/payments", "lodash", "chalk"}})
	for pkg, why := range map[string]string{
		"lodash":  "not installed",
		"chalk":   "not declared in package.json",
		"left-ok": "not imported by any file",
	} {
		ask(t, s, Request{Ecosystem: EcosystemNPM, Package: pkg})
		s.Wait()
		a := ask(t, s, Request{Ecosystem: EcosystemNPM, Package: pkg})
		if a.Incomplete || a.Filling || !notesSay(a, why) {
			t.Errorf("%s after a fill: %+v, want a note saying %q", pkg, a, why)
		}
	}
}

// TestDepsServiceStalePin: a package stored at a version the lockfile no
// longer pins is not served; the lookup queues a refill, after which the
// new version is.
func TestDepsServiceStalePin(t *testing.T) {
	root := acmeRepo(t)
	s := newService(t, root, true, Imports{NPM: []string{"@acme/payments"}})
	ask(t, s, Request{Package: "@acme/payments"})
	s.Wait()

	writeFile(t, filepath.Join(root, "package-lock.json"), npmLock("@acme/payments", "2.4.0"))
	writeNodeModule(t, root, "@acme/payments", "", map[string]string{
		"package.json": `{"name": "@acme/payments", "version": "2.4.0"}`,
		"index.d.ts":   acmeIndexDTS + "export declare function refund(id: string): Promise<void>;\n",
	})
	a := ask(t, s, Request{Package: "@acme/payments", Symbol: "createClient"})
	if a.Result.Status != StatusStale || len(a.Result.Symbols) != 0 || !a.Incomplete || !a.Filling || a.Pinned != "2.4.0" {
		t.Fatalf("lookup after the pin moved = %+v", a)
	}
	s.Wait()
	a = ask(t, s, Request{Package: "@acme/payments", Symbol: "refund"})
	if a.Result.Status != StatusFound || a.Result.Package.Version != "2.4.0" || len(a.Result.Symbols) != 1 {
		t.Fatalf("lookup after the refill = %+v", a)
	}
}

// TestDepsBind reads which dependency symbol a call names from its file's
// imports, in each ecosystem's spelling, and binds nothing it cannot read.
func TestDepsBind(t *testing.T) {
	goImports := []ImportBinding{{Path: "example.com/stripe"}, {Path: "example.com/payments/v2", Alias: "pay"},
		{Path: "gopkg.in/yaml.v3"}, {Path: "github.com/go-git/go-git/v5"}}
	tsImports := []ImportBinding{{Path: "@acme/payments"}, {Path: "@acme/payments", Alias: ".Payments"},
		{Path: "@acme/payments", Alias: ".mk=createClient"}, {Path: "lodash/fp", Alias: "fp"}}
	pyImports := []ImportBinding{{Path: "requests"}, {Path: "yaml", Alias: "y"}, {Path: "requests.adapters", Alias: ".HTTPAdapter"},
		{Path: "acmepay.client", Alias: ".C=Client"}}
	for _, tc := range []struct {
		lang, name, recv, kind string
		imports                []ImportBinding
		want                   Binding
		ok                     bool
	}{
		{"go", "New", "stripe", "name", goImports, Binding{PackageKey{EcosystemGo, "example.com/stripe"}, "New"}, true},
		{"go", "Capture", "stripe.Charge", "type", goImports, Binding{PackageKey{EcosystemGo, "example.com/stripe"}, "Charge.Capture"}, true},
		{"go", "Charge", "pay", "name", goImports, Binding{PackageKey{EcosystemGo, "example.com/payments/v2"}, "Charge"}, true},
		{"go", "Unmarshal", "yaml", "name", goImports, Binding{PackageKey{EcosystemGo, "gopkg.in/yaml.v3"}, "Unmarshal"}, true},
		{"go", "PlainOpen", "git", "name", goImports, Binding{PackageKey{EcosystemGo, "github.com/go-git/go-git/v5"}, "PlainOpen"}, true},
		{"go", "Capture", "c", "value", goImports, Binding{}, false},
		{"typescript", "Payments", "", "bare", tsImports, Binding{PackageKey{EcosystemNPM, "@acme/payments"}, "Payments"}, true},
		{"typescript", "mk", "", "bare", tsImports, Binding{PackageKey{EcosystemNPM, "@acme/payments"}, "createClient"}, true},
		{"tsx", "map", "fp", "name", tsImports, Binding{PackageKey{EcosystemNPM, "lodash"}, "map"}, true},
		{"typescript", "create", "s.charges", "path", tsImports, Binding{}, false},
		{"python", "get", "requests", "name", pyImports, Binding{PackageKey{EcosystemPyPI, "requests"}, "get"}, true},
		{"python", "safe_load", "y", "name", pyImports, Binding{PackageKey{EcosystemPyPI, "yaml"}, "safe_load"}, true},
		{"python", "HTTPAdapter", "", "bare", pyImports, Binding{PackageKey{EcosystemPyPI, "requests"}, "HTTPAdapter"}, true},
		{"python", "C", "", "bare", pyImports, Binding{PackageKey{EcosystemPyPI, "acmepay"}, "Client"}, true},
		{"python", "get", "?", "expr", pyImports, Binding{}, false},
		{"java", "get", "requests", "name", pyImports, Binding{}, false},
	} {
		got, ok := Bind(Call{Language: tc.lang, Name: tc.name, Receiver: tc.recv, ReceiverKind: tc.kind, Imports: tc.imports})
		if ok != tc.ok || got != tc.want {
			t.Errorf("%s %s.%s (%s): %+v %v, want %+v %v", tc.lang, tc.recv, tc.name, tc.kind, got, ok, tc.want, tc.ok)
		}
	}
}

// TestDepsSignaturesForCitedCalls: the calls a pack cites get the stored
// signatures they name, with their sites, at high confidence; a call into a
// package deps.db has not filled is reported as incomplete.
func TestDepsSignaturesForCitedCalls(t *testing.T) {
	root := acmeRepo(t)
	s := newService(t, root, true, Imports{NPM: []string{"@acme/payments", "lodash"}})
	imports := []ImportBinding{{Path: "@acme/payments", Alias: ".createClient"}, {Path: "lodash", Alias: "_"}}
	calls := []Call{
		{Language: "typescript", File: "src/b.ts", Line: 9, Name: "createClient", ReceiverKind: "bare", Imports: imports},
		{Language: "typescript", File: "src/a.ts", Line: 3, Name: "createClient", ReceiverKind: "bare", Imports: imports},
		{Language: "typescript", File: "src/a.ts", Line: 4, Name: "chunk", Receiver: "_", ReceiverKind: "name", Imports: imports},
		{Language: "typescript", File: "src/a.ts", Line: 5, Name: "local", ReceiverKind: "bare", Imports: imports},
	}
	ctx := context.Background()
	if _, err := s.Lookup(ctx, Request{Package: "@acme/payments"}); err != nil {
		t.Fatal(err)
	}
	s.Wait()
	sigs, notes, err := s.Signatures(ctx, calls, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(sigs) != 1 || sigs[0].Symbol.Name != "createClient" || sigs[0].Version != "2.3.1" ||
		sigs[0].Symbol.Confidence != "high" || !reflect.DeepEqual(sigs[0].Sites, []string{"src/a.ts:3", "src/b.ts:9"}) {
		t.Fatalf("signatures = %+v", sigs)
	}
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "INCOMPLETE") || !strings.Contains(notes[0], "lodash") {
		t.Fatalf("notes = %q, want lodash reported as not filled", notes)
	}
}
