package deps

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const stripeCharge = `package stripe

import "context"

// Charge is one payment.
// It is captured later.
type Charge struct {
	ID string
}

// Capture captures an authorised charge.
func (c *Charge) Capture(ctx context.Context, amount int64) (*Charge, error) {
	return c, nil
}

func (c *Charge) refund() {}

// New makes a client.
func New(key string) *Client { return &Client{key: key} }

func helper() {}
`

const stripeClient = `package stripe

// Client talks to the API.
type Client struct {
	key string
}
`

const billingInvoice = `package billing

// Invoice bills a customer.
type Invoice struct{}

// Finalize closes the invoice.
func (i *Invoice) Finalize() error { return nil }
`

// fixtureCache is a module cache holding the modules the selection tests
// pin, imported or not, direct or not.
func fixtureCache(t *testing.T) string {
	t.Helper()
	cache := t.TempDir()
	writeModule(t, cache, "example.com/stripe", "v1.2.0", map[string]string{
		"charge.go":          stripeCharge,
		"client.go":          stripeClient,
		"billing/invoice.go": billingInvoice,
	})
	writeModule(t, cache, "example.com/indirectonly", "v0.1.0", map[string]string{
		"x.go": "package indirectonly\n\n// X is reached only through another module.\nfunc X() {}\n",
	})
	writeModule(t, cache, "example.com/unimported", "v1.0.0", map[string]string{
		"y.go": "package unimported\n\n// Y is pinned and never imported.\nfunc Y() {}\n",
	})
	writeModule(t, cache, "example.com/cloud", "v1.0.0", map[string]string{
		"cloud.go": "package cloud\n\n// Dial connects.\nfunc Dial() {}\n",
	})
	writeModule(t, cache, "example.com/cloud/storage", "v1.4.0", map[string]string{
		"storage.go": "package storage\n\n// Bucket holds objects.\ntype Bucket struct{}\n",
	})
	return cache
}

const fixtureGoMod = `module example.com/app

go 1.21

require (
	example.com/cloud v1.0.0
	example.com/stripe v1.2.0
	example.com/unimported v1.0.0
)

require (
	example.com/cloud/storage v1.4.0 // indirect
	example.com/indirectonly v0.1.0 // indirect
)
`

func fixtureRepo(t *testing.T, gomod string) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), gomod)
	writeFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n")
	return root
}

// TestDepsIndexesDirectImportsOnly: a package is indexed only when it is
// both imported by the repository and pinned directly, in every ecosystem.
func TestDepsIndexesDirectImportsOnly(t *testing.T) {
	t.Run("go", testGoDirectImportsOnly)
	t.Run("npm", testNPMDirectImportsOnly)
	t.Run("pypi", testPythonDirectImportsOnly)
}

// testGoDirectImportsOnly: a module pinned only as `// indirect`, an import
// nothing pins, a direct pin nothing imports, the standard library and the
// repository's own packages are all left out, and an import inside a nested
// module is that module's, not its parent's.
func testGoDirectImportsOnly(t *testing.T) {
	ctx := context.Background()
	cache := fixtureCache(t)
	root := fixtureRepo(t, fixtureGoMod)
	imports := []string{
		"context",
		"net/http",
		"example.com/app/internal/server",
		"example.com/stripe",
		"example.com/stripe/billing",
		"example.com/indirectonly",
		"example.com/unpinned/pkg",
		"example.com/cloud/storage",
		"example.com/stripe",
	}
	sel, err := SelectGo(ctx, root, imports, GoOptions{Env: goEnv(cache)})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := importPaths(sel.Candidates), []string{"example.com/stripe", "example.com/stripe/billing"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("candidates = %v, want %v (missing: %+v)", got, want, sel.Missing)
	}
	for _, c := range sel.Candidates {
		if c.Module != "example.com/stripe" || c.Version != "v1.2.0" || c.Ecosystem != EcosystemGo {
			t.Errorf("candidate %+v: want module example.com/stripe at v1.2.0", c)
		}
	}
	if len(sel.Missing) != 0 {
		t.Errorf("nothing is missing from the cache, got %+v", sel.Missing)
	}
	excluded := map[string]string{}
	for _, x := range sel.Excluded {
		excluded[x.ImportPath] = x.Reason
	}
	for path, why := range map[string]string{
		"example.com/indirectonly":  "indirect",
		"example.com/cloud/storage": "indirect",
		"example.com/unpinned/pkg":  "not pinned",
	} {
		if !strings.Contains(excluded[path], why) {
			t.Errorf("%s excluded with %q, want a reason saying %q", path, excluded[path], why)
		}
	}
	for _, never := range []string{"context", "net/http", "example.com/app/internal/server", "example.com/unimported", "example.com/cloud"} {
		if _, ok := excluded[never]; ok {
			t.Errorf("%s is not a dependency import and must not be listed at all", never)
		}
	}

	s, _ := newStore(t)
	rep, err := s.Fill(ctx, sel, FillOptions{MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Indexed) != 2 {
		t.Fatalf("indexed %+v, want the two imported stripe packages", rep.Indexed)
	}
	for _, path := range []string{"example.com/indirectonly", "example.com/unimported", "example.com/cloud", "example.com/cloud/storage"} {
		if r := lookup(t, s, Query{Ecosystem: EcosystemGo, ImportPath: path}); r.Status != StatusNotIndexed {
			t.Errorf("%s: status %s, want %s", path, r.Status, StatusNotIndexed)
		}
	}
	r := lookup(t, s, Query{Ecosystem: EcosystemGo, ImportPath: "example.com/stripe", Symbol: "Charge.Capture"})
	if r.Status != StatusFound || len(r.Symbols) != 1 {
		t.Fatalf("Charge.Capture: %+v", r)
	}
	got := r.Symbols[0]
	if got.Signature != "func (c *Charge) Capture(ctx context.Context, amount int64) (*Charge, error)" ||
		got.Doc != "Capture captures an authorised charge." || got.Kind != "method" ||
		got.File != "charge.go" || got.Confidence != "high" {
		t.Errorf("Charge.Capture = %+v", got)
	}
}

// TestDepsNeverDownloads runs selection in an environment that would fetch
// if any of it were honoured, against empty caches, in every ecosystem.
func TestDepsNeverDownloads(t *testing.T) {
	t.Run("go", testGoNeverDownloads)
	t.Run("npm", testNPMNeverDownloads)
	t.Run("pypi", testPythonNeverDownloads)
}

// testGoNeverDownloads: against an empty module cache nothing reaches the
// network, nothing lands in the cache or the repository, and the pinned
// package is reported as not available locally.
func testGoNeverDownloads(t *testing.T) {
	ctx := context.Background()
	tr := newTrap(t)
	cache := t.TempDir()
	root := fixtureRepo(t, "module example.com/app\n\ngo 1.21\n\ntoolchain go1.999.0\n\nrequire example.com/stripe v1.2.0\n")
	gomodBefore, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}

	sel, err := SelectGo(ctx, root, []string{"example.com/stripe"}, GoOptions{Env: tr.hostileEnv(cache)})
	if err != nil {
		t.Fatal(err)
	}
	if n := tr.hits.Load(); n != 0 {
		t.Fatalf("selection made %d network requests", n)
	}
	if len(sel.Candidates) != 0 {
		t.Fatalf("a package came from an empty cache: %+v", sel.Candidates)
	}
	if len(sel.Missing) != 1 || sel.Missing[0].ImportPath != "example.com/stripe" ||
		sel.Missing[0].Version != "v1.2.0" || !strings.Contains(sel.Missing[0].Reason, "not available locally: not in the module cache") {
		t.Fatalf("missing = %+v, want example.com/stripe v1.2.0 not available locally, as the go command reported it", sel.Missing)
	}
	if left := dirEntries(t, cache); len(left) != 0 {
		t.Fatalf("selection wrote into the module cache: %v", left)
	}
	if after := dirEntries(t, root); !reflect.DeepEqual(after, []string{"go.mod", "main.go"}) {
		t.Fatalf("selection wrote into the repository: %v", after)
	}
	if after, _ := os.ReadFile(filepath.Join(root, "go.mod")); !bytes.Equal(after, gomodBefore) {
		t.Fatal("selection rewrote the repository's go.mod")
	}

	s, _ := newStore(t)
	rep, err := s.Fill(ctx, sel, FillOptions{MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Indexed) != 0 || len(rep.Missing) != 1 {
		t.Fatalf("fill report = %+v, want nothing indexed and one missing", rep)
	}
	if n := tr.hits.Load(); n != 0 {
		t.Fatalf("fill made %d network requests", n)
	}

	// Control: the same environment, without what SelectGo forces over it,
	// does reach the trap, so the zero above is not a trap that sees nothing.
	cmd := exec.Command("go", "version")
	cmd.Dir, cmd.Env = t.TempDir(), tr.hostileEnv(t.TempDir())
	_ = cmd.Run()
	if tr.hits.Load() == 0 {
		t.Fatal("the hostile environment never reached the trap; the test proves nothing")
	}
}

// TestDepsMissingPackageReportedNotFetched: a pinned package that is not on
// disk at the pinned version is reported with the version, and neither
// fetched nor stored, in every ecosystem.
func TestDepsMissingPackageReportedNotFetched(t *testing.T) {
	t.Run("go", testGoMissingReported)
	t.Run("npm", testNPMMissingReported)
	t.Run("pypi", testPythonMissingReported)
}

// testGoMissingReported: a pinned version absent from the cache (another
// version being present does not stand in for it) and an imported package
// the cached module does not contain are both reported.
func testGoMissingReported(t *testing.T) {
	ctx := context.Background()
	tr := newTrap(t)
	cache := t.TempDir()
	writeModule(t, cache, "example.com/stripe", "v1.2.0", map[string]string{"charge.go": stripeCharge})
	writeModule(t, cache, "example.com/other", "v0.3.0", map[string]string{"o.go": "package other\n\n// O is here.\nfunc O() {}\n"})
	root := fixtureRepo(t, "module example.com/app\n\ngo 1.21\n\nrequire (\n\texample.com/other v0.3.0\n\texample.com/stripe v1.3.0\n)\n")

	sel, err := SelectGo(ctx, root, []string{"example.com/stripe", "example.com/other/nope"}, GoOptions{Env: tr.hostileEnv(cache)})
	if err != nil {
		t.Fatal(err)
	}
	if n := tr.hits.Load(); n != 0 {
		t.Fatalf("selection made %d network requests", n)
	}
	if len(sel.Candidates) != 0 {
		t.Fatalf("candidates = %+v, want none", sel.Candidates)
	}
	if len(sel.Missing) != 2 {
		t.Fatalf("missing = %+v, want two", sel.Missing)
	}
	byPath := map[string]Missing{}
	for _, m := range sel.Missing {
		byPath[m.ImportPath] = m
	}
	if m := byPath["example.com/stripe"]; m.Version != "v1.3.0" || !strings.Contains(m.Reason, "not available locally: not in the module cache") {
		t.Errorf("stripe: %+v, want v1.3.0 not available locally", m)
	}
	if m := byPath["example.com/other/nope"]; m.Version != "v0.3.0" || !strings.Contains(m.Reason, "no package") {
		t.Errorf("other/nope: %+v, want a reason saying the module has no such package", m)
	}
	if _, err := os.Stat(filepath.Join(cache, "example.com", "stripe@v1.3.0")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("v1.3.0 appeared in the cache: %v", err)
	}

	s, _ := newStore(t)
	rep, err := s.Fill(ctx, sel, FillOptions{MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Missing) != 2 || len(rep.Indexed) != 0 {
		t.Fatalf("fill report = %+v", rep)
	}
	if r := lookup(t, s, Query{Ecosystem: EcosystemGo, ImportPath: "example.com/stripe"}); r.Status != StatusNotIndexed {
		t.Fatalf("stripe after fill: %s", r.Status)
	}
}

// goCandidate is a package laid out on disk without the go command, for the
// store tests that are about the cap and the clock rather than selection.
func goCandidate(t *testing.T, importPath, version string, files map[string]string) Candidate {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "src")
	writeTree(t, dir, files)
	return Candidate{Ecosystem: EcosystemGo, ImportPath: importPath, Module: importPath, Version: version, Dir: dir}
}

func padded(pkg, name string, n int) map[string]string {
	return map[string]string{"a.go": "package " + pkg + "\n\n// " + name + " " + strings.Repeat("is padded ", n) + "\nfunc " + name + "() {}\n"}
}

// manyFuncs is a package of n documented functions.
func manyFuncs(pkg string, n int) map[string]string {
	var b strings.Builder
	b.WriteString("package " + pkg + "\n")
	for i := 0; i < n; i++ {
		name := "Func" + strings.Repeat("X", i+1)
		b.WriteString("\n// " + name + " is one of many.\nfunc " + name + "(a, b int) error { return nil }\n")
	}
	return map[string]string{"many.go": b.String()}
}

// TestDepsLRUEvictionEnforcesCap: the store never holds more than the cap.
// Filling past it evicts the least recently used package by the access
// clock (a lookup Touch makes recent), and a package larger than the whole
// cap is refused without evicting anything.
func TestDepsLRUEvictionEnforcesCap(t *testing.T) {
	ctx := context.Background()
	a := goCandidate(t, "example.com/a", "v1.0.0", padded("a", "A", 20))
	b := goCandidate(t, "example.com/b", "v1.0.0", padded("b", "B", 20))
	c := goCandidate(t, "example.com/c", "v1.0.0", padded("c", "C", 20))
	huge := goCandidate(t, "example.com/huge", "v1.0.0", manyFuncs("huge", 40))

	// Measure one package, then set the cap to hold two and not three.
	probe, _ := newStore(t)
	if _, err := probe.Fill(ctx, Selection{Candidates: []Candidate{a}}, FillOptions{MaxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	one, err := probe.Status(ctx)
	if err != nil || one.Bytes <= 0 {
		t.Fatalf("status = %+v, %v", one, err)
	}
	limit := 2*one.Bytes + one.Bytes/2

	s, _ := newStore(t)
	fill := func(cands ...Candidate) FillReport {
		t.Helper()
		rep, err := s.Fill(ctx, Selection{Candidates: cands}, FillOptions{MaxBytes: limit})
		if err != nil {
			t.Fatal(err)
		}
		st, err := s.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.Bytes > limit {
			t.Fatalf("store holds %d bytes, over the %d cap", st.Bytes, limit)
		}
		return rep
	}
	fill(a)
	fill(b)
	if err := s.Touch(ctx, EcosystemGo, "example.com/a"); err != nil {
		t.Fatal(err)
	}
	rep := fill(c)
	if len(rep.Evicted) != 1 || rep.Evicted[0].ImportPath != "example.com/b" {
		t.Fatalf("evicted %+v, want example.com/b (least recently used)", rep.Evicted)
	}
	for path, want := range map[string]LookupStatus{
		"example.com/a": StatusFound, "example.com/b": StatusNotIndexed, "example.com/c": StatusFound,
	} {
		if r := lookup(t, s, Query{Ecosystem: EcosystemGo, ImportPath: path}); r.Status != want {
			t.Errorf("%s: %s, want %s", path, r.Status, want)
		}
	}

	rep = fill(huge)
	if len(rep.Evicted) != 0 || len(rep.Skipped) != 1 || !strings.Contains(rep.Skipped[0].Reason, "cap") {
		t.Fatalf("a package over the whole cap: %+v, want it skipped and nothing evicted", rep)
	}
	if st, _ := s.Status(ctx); st.Packages != 2 {
		t.Fatalf("after refusing the huge package the store holds %d packages, want 2", st.Packages)
	}
}

// TestDepsVersionChangeInvalidates: a package stored at one version is
// replaced when the pin moves, in every ecosystem.
func TestDepsVersionChangeInvalidates(t *testing.T) {
	t.Run("store", testStoreVersionChange)
	t.Run("npm", testNPMVersionChange)
	t.Run("pypi", testPythonVersionChange)
}

// testStoreVersionChange: a lookup that names the pinned version is told the
// stored one is stale instead of being served it, and a pin moved to a
// version not available locally drops the old rows.
func testStoreVersionChange(t *testing.T) {
	ctx := context.Background()
	v1 := goCandidate(t, "example.com/stripe", "v1.2.0", map[string]string{"charge.go": stripeCharge})
	v2 := goCandidate(t, "example.com/stripe", "v1.3.0", map[string]string{
		"charge.go": "package stripe\n\n// CaptureNow captures at once.\nfunc CaptureNow() error { return nil }\n",
	})
	s, _ := newStore(t)
	if _, err := s.Fill(ctx, Selection{Candidates: []Candidate{v1}}, FillOptions{MaxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	if r := lookup(t, s, Query{Ecosystem: EcosystemGo, ImportPath: "example.com/stripe", Version: "v1.3.0"}); r.Status != StatusStale || len(r.Symbols) != 0 || r.Package.Version != "v1.2.0" {
		t.Fatalf("lookup at the new pin before a fill = %+v, want stale with no symbols", r)
	}
	rep, err := s.Fill(ctx, Selection{Candidates: []Candidate{v2}}, FillOptions{MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Indexed) != 1 || rep.Indexed[0].Version != "v1.3.0" || len(rep.Invalidated) != 1 || rep.Invalidated[0].Version != "v1.2.0" {
		t.Fatalf("fill report = %+v, want v1.3.0 indexed and v1.2.0 invalidated", rep)
	}
	r := lookup(t, s, Query{Ecosystem: EcosystemGo, ImportPath: "example.com/stripe", Version: "v1.3.0"})
	if r.Status != StatusFound || !reflect.DeepEqual(symbolNames(r), []string{"CaptureNow"}) {
		t.Fatalf("after the version change: %+v", r)
	}
	if r := lookup(t, s, Query{Ecosystem: EcosystemGo, ImportPath: "example.com/stripe", Symbol: "Charge.Capture"}); len(r.Symbols) != 0 {
		t.Fatalf("v1.2.0's Charge.Capture outlived its version: %+v", r.Symbols)
	}

	// Filling the same version again reads nothing and changes nothing.
	rep, err = s.Fill(ctx, Selection{Candidates: []Candidate{v2}}, FillOptions{MaxBytes: 1 << 20})
	if err != nil || len(rep.Current) != 1 || len(rep.Indexed) != 0 {
		t.Fatalf("refill at the same version = %+v, %v; want it current", rep, err)
	}

	// The pin moves to a version that is not in the cache.
	rep, err = s.Fill(ctx, Selection{Missing: []Missing{{
		Ecosystem: EcosystemGo, ImportPath: "example.com/stripe", Module: "example.com/stripe",
		Version: "v1.4.0", Reason: "not available locally",
	}}}, FillOptions{MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Invalidated) != 1 || rep.Invalidated[0].Version != "v1.3.0" {
		t.Fatalf("fill report = %+v, want v1.3.0 invalidated", rep)
	}
	if r := lookup(t, s, Query{Ecosystem: EcosystemGo, ImportPath: "example.com/stripe"}); r.Status != StatusNotIndexed {
		t.Fatalf("after the pin moved to an absent version: %s", r.Status)
	}
}

func fileDigest(t *testing.T, path string) [32]byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(b)
}

// TestDepsQueryPathReadOnly: the query path never writes, through the store
// or through the service the dependency tool and context answer from.
func TestDepsQueryPathReadOnly(t *testing.T) {
	t.Run("store", testStoreReadOnly)
	t.Run("service", testServiceReadOnly)
}

// testStoreReadOnly: a lookup through the read-only store changes nothing on
// disk, records no access, and refuses every write.
func testStoreReadOnly(t *testing.T) {
	ctx := context.Background()
	s, path := newStore(t)
	v1 := goCandidate(t, "example.com/stripe", "v1.2.0", map[string]string{"charge.go": stripeCharge})
	if _, err := s.Fill(ctx, Selection{Candidates: []Candidate{v1}}, FillOptions{MaxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before := fileDigest(t, path)
	entries := dirEntries(t, filepath.Dir(path))

	ro, err := OpenReadOnly(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	clock := func() int64 {
		t.Helper()
		st, err := ro.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return st.Clock
	}
	tick := clock()
	for _, q := range []Query{
		{Ecosystem: EcosystemGo, ImportPath: "example.com/stripe"},
		{Ecosystem: EcosystemGo, ImportPath: "example.com/stripe", Symbol: "New"},
		{Ecosystem: EcosystemGo, ImportPath: "example.com/stripe", Version: "v9.9.9"},
		{Ecosystem: EcosystemGo, ImportPath: "example.com/absent"},
	} {
		lookup(t, ro, q)
	}
	if clock() != tick {
		t.Fatal("a lookup advanced the access clock")
	}
	if err := ro.Touch(ctx, EcosystemGo, "example.com/stripe"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("Touch through the read-only store = %v, want ErrReadOnly", err)
	}
	if _, err := ro.Fill(ctx, Selection{Candidates: []Candidate{v1}}, FillOptions{MaxBytes: 1 << 20}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("Fill through the read-only store = %v, want ErrReadOnly", err)
	}
	if err := ro.Close(); err != nil {
		t.Fatal(err)
	}
	if fileDigest(t, path) != before {
		t.Fatal("the query path changed deps.db")
	}
	// SQLite gives a reader of a WAL database its -shm and -wal files; an
	// empty -wal is the proof that no transaction was written.
	var after []string
	for _, e := range dirEntries(t, filepath.Dir(path)) {
		if e == "deps.db-shm" || e == "deps.db-wal" {
			continue
		}
		after = append(after, e)
	}
	if !reflect.DeepEqual(after, entries) {
		t.Fatalf("the query path left files behind: %v, was %v", after, entries)
	}
	if fi, err := os.Stat(path + "-wal"); err == nil && fi.Size() != 0 {
		t.Fatalf("the query path wrote %d bytes of WAL", fi.Size())
	}

	missing := filepath.Join(t.TempDir(), ".graphlume", "deps.db")
	if _, err := OpenReadOnly(ctx, missing); err == nil {
		t.Fatal("a read-only open of a missing deps.db succeeded")
	}
	if _, err := os.Stat(filepath.Dir(missing)); err == nil {
		t.Fatal("a read-only open created .graphlume")
	}
}

// TestDepsSecretsAndGeneratedSkipped: the secret and generated-file rules
// the repository index follows apply to a dependency too, in every
// ecosystem.
func TestDepsSecretsAndGeneratedSkipped(t *testing.T) {
	t.Run("go", testGoSecretsSkipped)
	t.Run("npm", testNPMSecretsSkipped)
	t.Run("pypi", testPythonSecretsSkipped)
}

// testGoSecretsSkipped: a secret-bearing file, a generated file and a test
// file contribute nothing, and a secret in a signature that is kept is
// redacted.
func testGoSecretsSkipped(t *testing.T) {
	ctx := context.Background()
	const token = "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789"
	c := goCandidate(t, "example.com/stripe", "v1.2.0", map[string]string{
		"charge.go":      stripeCharge,
		"credentials.go": "package stripe\n\n// APIKey is the live key.\nconst APIKey = \"sk_live_x\"\n",
		"zz_generated.go": "// Code generated by stubgen. DO NOT EDIT.\n\npackage stripe\n\n" +
			"// Generated is machine output.\nfunc Generated() {}\n",
		"api.pb.go":      "package stripe\n\n// Proto is a protobuf type.\ntype Proto struct{}\n",
		"charge_test.go": "package stripe\n\nfunc TestCharge() {}\n",
		"token.go":       "package stripe\n\n// DefaultToken authenticates.\nconst DefaultToken = \"" + token + "\"\n",
	})
	s, _ := newStore(t)
	rep, err := s.Fill(ctx, Selection{Candidates: []Candidate{c}}, FillOptions{MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Indexed) != 1 || rep.Indexed[0].FilesSkipped != 3 {
		t.Fatalf("fill report = %+v, want one package with 3 files skipped", rep)
	}
	r := lookup(t, s, Query{Ecosystem: EcosystemGo, ImportPath: "example.com/stripe"})
	names := symbolNames(r)
	for _, banned := range []string{"APIKey", "Generated", "Proto", "TestCharge"} {
		for _, n := range names {
			if n == banned {
				t.Errorf("%s was indexed from a file the rules skip", banned)
			}
		}
	}
	if r.Package.FilesSkipped != 3 {
		t.Errorf("lookup says %d files were skipped, want 3: an absent symbol there is not proof it does not exist", r.Package.FilesSkipped)
	}
	tok := lookup(t, s, Query{Ecosystem: EcosystemGo, ImportPath: "example.com/stripe", Symbol: "DefaultToken"})
	if len(tok.Symbols) != 1 {
		t.Fatalf("DefaultToken: %+v", tok)
	}
	if strings.Contains(tok.Symbols[0].Signature, token) {
		t.Fatalf("a secret reached deps.db: %q", tok.Symbols[0].Signature)
	}
}

// TestDepsFillIsDeterministic: two fills of the same selection, given in
// different orders, store the same rows with the same access ticks.
func TestDepsFillIsDeterministic(t *testing.T) {
	ctx := context.Background()
	a := goCandidate(t, "example.com/a", "v1.0.0", padded("a", "A", 1))
	b := goCandidate(t, "example.com/b", "v1.0.0", padded("b", "B", 1))
	dump := func(cands ...Candidate) []Package {
		t.Helper()
		s, _ := newStore(t)
		if _, err := s.Fill(ctx, Selection{Candidates: cands}, FillOptions{MaxBytes: 1 << 20}); err != nil {
			t.Fatal(err)
		}
		st, err := s.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return st.List
	}
	if x, y := dump(a, b), dump(b, a); !reflect.DeepEqual(x, y) {
		t.Fatalf("fill order changed the store:\n%+v\n%+v", x, y)
	}
}

// TestDepsFillHoldsTheLock: a second writer is turned away while one has
// deps.db open, rather than both filling it, and gets in once it closes.
func TestDepsFillHoldsTheLock(t *testing.T) {
	ctx := context.Background()
	s, path := newStore(t)
	if _, err := Open(ctx, path); !errors.Is(err, ErrBusy) {
		t.Fatalf("Open while another writer holds deps.db = %v, want ErrBusy", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	other, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("Open after the first writer closed: %v", err)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDepsFillRefusesAMissingCap(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.Fill(context.Background(), Selection{}, FillOptions{}); err == nil {
		t.Fatal("a fill with no cap succeeded")
	}
}

// TestDepsGoCommandMissing: with no go command there is no way to read the
// module cache, so every direct import is reported as not available, never
// fetched another way.
func TestDepsGoCommandMissing(t *testing.T) {
	root := fixtureRepo(t, fixtureGoMod)
	sel, err := SelectGo(context.Background(), root, []string{"example.com/stripe"},
		GoOptions{GoCommand: filepath.Join(t.TempDir(), "no-go-here"), Env: goEnv(t.TempDir())})
	if err != nil {
		t.Fatal(err)
	}
	if len(sel.Missing) != 1 || !strings.Contains(sel.Missing[0].Reason, "not available locally") {
		t.Fatalf("missing = %+v", sel.Missing)
	}
}

func TestDepsNoGoModSelectsNothing(t *testing.T) {
	sel, err := SelectGo(context.Background(), t.TempDir(), []string{"example.com/stripe"}, GoOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(sel.Candidates)+len(sel.Missing)+len(sel.Excluded) != 0 {
		t.Fatalf("a repository with no go.mod pinned something: %+v", sel)
	}
}

// TestDepsPruneDropsAndShrinksToCap: prune removes what keep rejects, then
// evicts the least recently used of the rest until the store fits a cap
// lowered since it was filled; a read-only store refuses it.
func TestDepsPruneDropsAndShrinksToCap(t *testing.T) {
	ctx := context.Background()
	s, path := newStore(t)
	var cands []Candidate
	for _, n := range []string{"a", "b", "c"} {
		cands = append(cands, goCandidate(t, "example.com/"+n, "v1.0.0", padded(n, strings.ToUpper(n), 5)))
	}
	if _, err := s.Fill(ctx, Selection{Candidates: cands}, FillOptions{MaxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	if err := s.Touch(ctx, EcosystemGo, "example.com/a"); err != nil {
		t.Fatal(err)
	}
	st, _ := s.Status(ctx)
	one := st.Bytes / 3
	removed, evicted, err := s.Prune(ctx, func(p Package) bool { return p.ImportPath != "example.com/c" }, one+one/2)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 1 || removed[0].ImportPath != "example.com/c" {
		t.Fatalf("removed %+v, want example.com/c", removed)
	}
	if len(evicted) != 1 || evicted[0].ImportPath != "example.com/b" {
		t.Fatalf("evicted %+v, want example.com/b, the least recently used of what was kept", evicted)
	}
	if st, _ := s.Status(ctx); st.Packages != 1 || st.List[0].ImportPath != "example.com/a" {
		t.Fatalf("after prune: %+v", st.List)
	}
	if removed, _, err := s.Prune(ctx, nil, 1<<20); err != nil || len(removed) != 1 {
		t.Fatalf("prune everything: %+v, %v", removed, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if _, _, err := ro.Prune(ctx, nil, 1); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("prune through the read-only store = %v, want ErrReadOnly", err)
	}
}

// TestDepsGoModNewerThanTheLocalToolchain: a go.mod asking for a newer Go
// than the go command on PATH (which, with GOTOOLCHAIN=local, would refuse
// it rather than download a toolchain) still has its pins read from the
// module cache, and the repository's own go.mod is untouched.
func TestDepsGoModNewerThanTheLocalToolchain(t *testing.T) {
	ctx := context.Background()
	tr := newTrap(t)
	cache := t.TempDir()
	writeModule(t, cache, "example.com/stripe", "v1.2.0", map[string]string{"charge.go": stripeCharge})
	gomod := "module example.com/app\n\ngo 1.999.0\n\ntoolchain go1.999.1\n\nrequire example.com/stripe v1.2.0\n"
	root := fixtureRepo(t, gomod)
	sel, err := SelectGo(ctx, root, []string{"example.com/stripe"}, GoOptions{Env: tr.hostileEnv(cache)})
	if err != nil {
		t.Fatal(err)
	}
	if len(sel.Candidates) != 1 || sel.Candidates[0].Version != "v1.2.0" {
		t.Fatalf("selection = %+v, want example.com/stripe v1.2.0 from the cache", sel)
	}
	if n := tr.hits.Load(); n != 0 {
		t.Fatalf("selection made %d network requests", n)
	}
	if after, _ := os.ReadFile(filepath.Join(root, "go.mod")); string(after) != gomod {
		t.Fatal("selection rewrote the repository's go.mod")
	}

	for _, tc := range []struct{ in, local, want string }{
		{"module m\n\ngo 1.26.0\n\ntoolchain go1.26.11\n\nrequire a v1\n", "go1.24.2", "module m\n\ngo 1.24.2\n\n\nrequire a v1\n"},
		{"module m\n\ngo 1.21\n", "go1.24.2", "module m\n\ngo 1.21\n"},
		{"module m\n\ngo 1.24.2\n", "go1.24.2", "module m\n\ngo 1.24.2\n"},
		{"module m\n\ngo 1.30\n", "devel +abc", "module m\n\ngo 1.30\n"},
	} {
		if got := string(fitGoDirective([]byte(tc.in), tc.local)); got != tc.want {
			t.Errorf("fitGoDirective(%q, %s) = %q, want %q", tc.in, tc.local, got, tc.want)
		}
	}
}
