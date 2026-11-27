package deps

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const acmeIndexDTS = `/** Payments is the entry point. */
export declare class Payments {
  constructor(apiKey: string);
}
/** createClient makes a client. */
export declare function createClient(apiKey: string): Payments;
`

const acmeInit = `"""Acme payments."""


def configure(api_key: str) -> None:
    """Set the API key."""
`

func excludedReasons(sel Selection) map[string]string {
	out := map[string]string{}
	for _, x := range sel.Excluded {
		out[x.ImportPath] = x.Reason
	}
	return out
}

func missingByPath(sel Selection) map[string]Missing {
	out := map[string]Missing{}
	for _, m := range sel.Missing {
		out[m.ImportPath] = m
	}
	return out
}

func checkExclusions(t *testing.T, sel Selection, want map[string]string, never []string) {
	t.Helper()
	got := excludedReasons(sel)
	for path, why := range want {
		if !strings.Contains(got[path], why) {
			t.Errorf("%s excluded with %q, want a reason saying %q", path, got[path], why)
		}
	}
	for _, n := range never {
		if _, ok := got[n]; ok {
			t.Errorf("%s is not a dependency import and must not be listed at all", n)
		}
	}
	if len(got) != len(want) {
		t.Errorf("excluded = %v, want exactly %v", got, want)
	}
}

// testNPMDirectImportsOnly: a package is a candidate only when package.json
// declares it in dependencies or devDependencies and a lockfile pins one
// version. A peerDependency, a declaration no lockfile pins, a package that
// is installed but not declared and a declared package nothing imports are
// left out, and so are relative imports and Node's built-ins.
func testNPMDirectImportsOnly(t *testing.T) {
	ctx := context.Background()
	root := npmRepo(t, `{
  "name": "shop",
  "dependencies": {"@acme/payments": "^2.3.0", "left-pad": "^1.0.0", "unimported": "1.0.0"},
  "devDependencies": {"lodash": "^4.17.0"},
  "peerDependencies": {"react": "^18.0.0"}
}`, npmLock("@acme/payments", "2.3.1", "lodash", "4.17.21", "transitive", "0.4.0", "unimported", "1.0.0"))
	writeNodeModule(t, root, "@acme/payments", "2.3.1", map[string]string{"index.d.ts": acmeIndexDTS})
	writeNodeModule(t, root, "lodash", "4.17.21", map[string]string{"index.d.ts": "export declare function chunk<T>(a: T[], size?: number): T[][];\n"})
	writeNodeModule(t, root, "left-pad", "1.3.0", map[string]string{"index.d.ts": "export default function leftPad(s: string, n: number): string;\n"})
	writeNodeModule(t, root, "transitive", "0.4.0", map[string]string{"index.d.ts": "export declare const t: number;\n"})
	writeNodeModule(t, root, "unimported", "1.0.0", map[string]string{"index.d.ts": "export declare const u: number;\n"})
	writeNodeModule(t, root, "react", "18.2.0", map[string]string{"index.d.ts": "export declare const r: number;\n"})

	sel, err := SelectNPM(root, []string{
		"@acme/payments", "lodash/fp", "react", "left-pad", "transitive",
		"fs", "node:path", "./local", "../up", "@/alias", "shop/internal",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := importPaths(sel.Candidates), []string{"@acme/payments", "lodash"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("candidates = %v, want %v (missing %+v, excluded %+v)", got, want, sel.Missing, sel.Excluded)
	}
	for _, c := range sel.Candidates {
		if want := map[string]string{"@acme/payments": "2.3.1", "lodash": "4.17.21"}[c.ImportPath]; c.Version != want || c.Ecosystem != EcosystemNPM {
			t.Errorf("candidate %+v: want version %s from the lockfile", c, want)
		}
	}
	checkExclusions(t, sel, map[string]string{
		"react":      "peerDependency",
		"left-pad":   "no lockfile pins",
		"transitive": "not declared in package.json",
	}, []string{"fs", "node:path", "./local", "unimported", "shop"})

	s, _ := newStore(t)
	if _, err := s.Fill(ctx, sel, FillOptions{MaxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"react", "left-pad", "transitive", "unimported"} {
		if r := lookup(t, s, Query{Ecosystem: EcosystemNPM, ImportPath: p}); r.Status != StatusNotIndexed {
			t.Errorf("%s: %s, want %s", p, r.Status, StatusNotIndexed)
		}
	}
	r := lookup(t, s, Query{Ecosystem: EcosystemNPM, ImportPath: "@acme/payments", Symbol: "createClient"})
	if len(r.Symbols) != 1 || r.Symbols[0].Signature != "export declare function createClient(apiKey: string): Payments" ||
		r.Symbols[0].Doc != "createClient makes a client." || r.Symbols[0].Confidence != "high" {
		t.Fatalf("createClient = %+v", r)
	}
}

// testPythonDirectImportsOnly: a top-level module is a candidate only when
// the distribution that provides it is declared in pyproject.toml or a
// requirements file and pinned to one version. A distribution installed only
// as another's dependency and a declaration no lockfile pins are left out,
// and so are the standard library, the repository's own modules, relative
// imports and a declared distribution nothing imports.
func testPythonDirectImportsOnly(t *testing.T) {
	ctx := context.Background()
	root, site := pythonRepo(t, `[project]
name = "shop"
dependencies = [
  "acme-pay>=3.0",
  "unpinned-lib>=1",
  "unimported==1.0",
]
`, uvLock("acme-pay", "3.1.0"))
	writeFile(t, filepath.Join(root, "requirements.txt"), "PyYAML==6.0.1\n")
	writeDist(t, site, "acme-pay", "3.1.0", "acmepay", map[string]string{"__init__.py": acmeInit})
	writeDist(t, site, "PyYAML", "6.0.1", "yaml", map[string]string{"__init__.py": "def safe_load(stream):\n    \"\"\"Parse one document.\"\"\"\n"})
	writeDist(t, site, "urllib3", "2.0.0", "urllib3", map[string]string{"__init__.py": "def request(): ...\n"})
	writeDist(t, site, "unpinned-lib", "1.2.0", "unpinned_lib", map[string]string{"__init__.py": "def u(): ...\n"})
	writeDist(t, site, "unimported", "1.0", "unimported", map[string]string{"__init__.py": "def v(): ...\n"})

	sel, err := SelectPython(root, []string{
		"acmepay.client", "acmepay", "yaml", "urllib3", "unpinned_lib", "os", "json", "app.main", ".sibling",
	}, PythonOptions{Env: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := importPaths(sel.Candidates), []string{"acmepay", "yaml"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("candidates = %v, want %v (missing %+v, excluded %+v)", got, want, sel.Missing, sel.Excluded)
	}
	for _, c := range sel.Candidates {
		want := map[string][2]string{"acmepay": {"acme-pay", "3.1.0"}, "yaml": {"PyYAML", "6.0.1"}}[c.ImportPath]
		if c.Module != want[0] || c.Version != want[1] || c.Ecosystem != EcosystemPyPI {
			t.Errorf("candidate %+v: want %s %s", c, want[0], want[1])
		}
	}
	if len(sel.Missing) != 0 {
		t.Errorf("missing = %+v, want none", sel.Missing)
	}
	checkExclusions(t, sel, map[string]string{
		"urllib3":      "do not declare directly",
		"unpinned_lib": "no lockfile pins",
	}, []string{"os", "json", "app", "unimported"})

	s, _ := newStore(t)
	if _, err := s.Fill(ctx, sel, FillOptions{MaxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	r := lookup(t, s, Query{Ecosystem: EcosystemPyPI, ImportPath: "yaml", Symbol: "safe_load"})
	if len(r.Symbols) != 1 || r.Symbols[0].Signature != "def safe_load(stream)" || r.Symbols[0].Doc != "Parse one document." {
		t.Fatalf("safe_load = %+v", r)
	}
	for _, p := range []string{"urllib3", "unpinned_lib", "unimported"} {
		if r := lookup(t, s, Query{Ecosystem: EcosystemPyPI, ImportPath: p}); r.Status != StatusNotIndexed {
			t.Errorf("%s: %s, want %s", p, r.Status, StatusNotIndexed)
		}
	}
}

// installEnv is the environment settings that would make npm, pip, uv or an
// HTTP client fetch from the trap if anything here honoured them.
func (tr *trap) installEnv(venv string) []string {
	return []string{
		"HTTP_PROXY=" + tr.srv.URL,
		"HTTPS_PROXY=" + tr.srv.URL,
		"http_proxy=" + tr.srv.URL,
		"https_proxy=" + tr.srv.URL,
		"npm_config_registry=" + tr.srv.URL,
		"NPM_CONFIG_REGISTRY=" + tr.srv.URL,
		"PIP_INDEX_URL=" + tr.srv.URL,
		"PIP_EXTRA_INDEX_URL=" + tr.srv.URL,
		"UV_INDEX_URL=" + tr.srv.URL,
		"VIRTUAL_ENV=" + venv,
	}
}

// testNPMNeverDownloads: with nothing installed, every declared and locked
// import is reported as not available locally, nothing reaches the network,
// and nothing is written into the repository.
func testNPMNeverDownloads(t *testing.T) {
	tr := newTrap(t)
	root := npmRepo(t, `{"name": "shop", "dependencies": {"@acme/payments": "^2.3.0"}}`, npmLock("@acme/payments", "2.3.1"))
	for _, kv := range tr.installEnv(filepath.Join(root, ".venv")) {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	before := dirEntries(t, root)
	sel, err := SelectNPM(root, []string{"@acme/payments"})
	if err != nil {
		t.Fatal(err)
	}
	if n := tr.hits.Load(); n != 0 {
		t.Fatalf("selection made %d network requests", n)
	}
	m := missingByPath(sel)["@acme/payments"]
	if len(sel.Candidates) != 0 || m.Version != "2.3.1" || !strings.Contains(m.Reason, "not available locally") ||
		!strings.Contains(m.Reason, "never runs npm") {
		t.Fatalf("selection = %+v, want @acme/payments 2.3.1 not available locally", sel)
	}
	if after := dirEntries(t, root); !reflect.DeepEqual(after, before) {
		t.Fatalf("selection wrote into the repository: %v, was %v", after, before)
	}
}

// testPythonNeverDownloads: with an empty virtualenv, a declared and pinned
// import is reported as not available locally, nothing reaches the network,
// and nothing is installed.
func testPythonNeverDownloads(t *testing.T) {
	tr := newTrap(t)
	root, site := pythonRepo(t, "[project]\nname = \"shop\"\ndependencies = [\"requests==2.31.0\"]\n", "")
	before := dirEntries(t, root)
	sel, err := SelectPython(root, []string{"requests"}, PythonOptions{Env: tr.installEnv(filepath.Join(root, ".venv"))})
	if err != nil {
		t.Fatal(err)
	}
	if n := tr.hits.Load(); n != 0 {
		t.Fatalf("selection made %d network requests", n)
	}
	m := missingByPath(sel)["requests"]
	if len(sel.Candidates) != 0 || m.Version != "2.31.0" || !strings.Contains(m.Reason, "not available locally") ||
		!strings.Contains(m.Reason, "never runs pip") {
		t.Fatalf("selection = %+v, want requests 2.31.0 not available locally", sel)
	}
	if left, _ := os.ReadDir(site); len(left) != 0 {
		t.Fatalf("selection installed into site-packages: %v", left)
	}
	if after := dirEntries(t, root); !reflect.DeepEqual(after, before) {
		t.Fatalf("selection wrote into the repository: %v, was %v", after, before)
	}
}

// testNPMMissingReported: a package installed at another version than the
// lockfile pins, and a declared package that is not installed, are both
// reported with the pinned version and not stored.
func testNPMMissingReported(t *testing.T) {
	ctx := context.Background()
	root := npmRepo(t, `{"name": "shop", "dependencies": {"@acme/payments": "^2.3.0", "lodash": "4.17.21"}}`,
		npmLock("@acme/payments", "2.3.1"))
	writeNodeModule(t, root, "@acme/payments", "2.2.0", map[string]string{"index.d.ts": acmeIndexDTS})

	sel, err := SelectNPM(root, []string{"@acme/payments", "lodash"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sel.Candidates) != 0 || len(sel.Missing) != 2 {
		t.Fatalf("selection = %+v, want two missing", sel)
	}
	m := missingByPath(sel)
	if p := m["@acme/payments"]; p.Version != "2.3.1" || !strings.Contains(p.Reason, "holds 2.2.0") {
		t.Errorf("@acme/payments: %+v, want 2.3.1 with node_modules holding 2.2.0", p)
	}
	if p := m["lodash"]; p.Version != "4.17.21" || !strings.Contains(p.Reason, "not installed") {
		t.Errorf("lodash: %+v, want 4.17.21 not installed", p)
	}
	s, _ := newStore(t)
	rep, err := s.Fill(ctx, sel, FillOptions{MaxBytes: 1 << 20})
	if err != nil || len(rep.Indexed) != 0 || len(rep.Missing) != 2 {
		t.Fatalf("fill = %+v, %v", rep, err)
	}
}

// testPythonMissingReported: a distribution installed at another version
// than its lock pins, a declared one not installed, and a repository with
// no virtualenv at all are each reported with the pinned version.
func testPythonMissingReported(t *testing.T) {
	ctx := context.Background()
	root, site := pythonRepo(t, "[project]\nname = \"shop\"\ndependencies = [\"acme-pay>=3.0\", \"requests==2.31.0\"]\n",
		uvLock("acme-pay", "3.1.0"))
	writeDist(t, site, "acme-pay", "3.0.0", "acmepay", map[string]string{"__init__.py": acmeInit})

	sel, err := SelectPython(root, []string{"acmepay", "requests"}, PythonOptions{Env: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if len(sel.Candidates) != 0 || len(sel.Missing) != 2 {
		t.Fatalf("selection = %+v, want two missing", sel)
	}
	m := missingByPath(sel)
	if p := m["acmepay"]; p.Version != "3.1.0" || !strings.Contains(p.Reason, "acme-pay 3.0.0") || !strings.Contains(p.Reason, "uv.lock") {
		t.Errorf("acmepay: %+v, want 3.1.0 with 3.0.0 installed", p)
	}
	if p := m["requests"]; p.Version != "2.31.0" || !strings.Contains(p.Reason, "requests is not installed") {
		t.Errorf("requests: %+v, want 2.31.0 not installed", p)
	}
	s, _ := newStore(t)
	if rep, err := s.Fill(ctx, sel, FillOptions{MaxBytes: 1 << 20}); err != nil || len(rep.Indexed) != 0 {
		t.Fatalf("fill = %+v, %v", rep, err)
	}

	if err := os.RemoveAll(filepath.Join(root, ".venv")); err != nil {
		t.Fatal(err)
	}
	sel, err = SelectPython(root, []string{"requests"}, PythonOptions{Env: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if p := missingByPath(sel)["requests"]; p.Version != "2.31.0" || !strings.Contains(p.Reason, "no virtualenv is active") {
		t.Errorf("with no virtualenv: %+v", sel)
	}
}

// testNPMVersionChange: the lockfile moving a package to a version that is
// installed replaces the stored rows; moving it to one that is not installed
// drops them.
func testNPMVersionChange(t *testing.T) {
	ctx := context.Background()
	pkgJSON := `{"name": "shop", "dependencies": {"@acme/payments": "^2.3.0"}}`
	root := npmRepo(t, pkgJSON, npmLock("@acme/payments", "2.3.1"))
	writeNodeModule(t, root, "@acme/payments", "2.3.1", map[string]string{"index.d.ts": acmeIndexDTS})
	s, _ := newStore(t)
	fill := func() FillReport {
		t.Helper()
		sel, err := SelectNPM(root, []string{"@acme/payments"})
		if err != nil {
			t.Fatal(err)
		}
		rep, err := s.Fill(ctx, sel, FillOptions{MaxBytes: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	fill()

	writeFile(t, filepath.Join(root, "package-lock.json"), npmLock("@acme/payments", "2.4.0"))
	writeNodeModule(t, root, "@acme/payments", "2.4.0", map[string]string{
		"package.json": `{"name": "@acme/payments", "version": "2.4.0"}`,
		"index.d.ts":   acmeIndexDTS + "/** refund returns money. */\nexport declare function refund(id: string): Promise<void>;\n",
	})
	rep := fill()
	if len(rep.Indexed) != 1 || rep.Indexed[0].Version != "2.4.0" || len(rep.Invalidated) != 1 || rep.Invalidated[0].Version != "2.3.1" {
		t.Fatalf("fill after the lock moved = %+v", rep)
	}
	if r := lookup(t, s, Query{Ecosystem: EcosystemNPM, ImportPath: "@acme/payments", Version: "2.4.0", Symbol: "refund"}); len(r.Symbols) != 1 {
		t.Fatalf("refund at 2.4.0: %+v", r)
	}

	writeFile(t, filepath.Join(root, "package-lock.json"), npmLock("@acme/payments", "2.5.0"))
	rep = fill()
	if len(rep.Invalidated) != 1 || rep.Invalidated[0].Version != "2.4.0" {
		t.Fatalf("fill after the lock moved past node_modules = %+v", rep)
	}
	if r := lookup(t, s, Query{Ecosystem: EcosystemNPM, ImportPath: "@acme/payments"}); r.Status != StatusNotIndexed {
		t.Fatalf("after the pin moved to a version not installed: %s", r.Status)
	}
}

// testPythonVersionChange: the lockfile moving a distribution to the version
// installed replaces the stored rows; moving it past what is installed drops
// them.
func testPythonVersionChange(t *testing.T) {
	ctx := context.Background()
	pyproject := "[project]\nname = \"shop\"\ndependencies = [\"acme-pay>=3.0\"]\n"
	root, site := pythonRepo(t, pyproject, uvLock("acme-pay", "3.1.0"))
	writeDist(t, site, "acme-pay", "3.1.0", "acmepay", map[string]string{"__init__.py": acmeInit})
	s, _ := newStore(t)
	fill := func() FillReport {
		t.Helper()
		sel, err := SelectPython(root, []string{"acmepay"}, PythonOptions{Env: []string{}})
		if err != nil {
			t.Fatal(err)
		}
		rep, err := s.Fill(ctx, sel, FillOptions{MaxBytes: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	fill()

	if err := os.RemoveAll(filepath.Join(site, "acme_pay-3.1.0.dist-info")); err != nil {
		t.Fatal(err)
	}
	writeDist(t, site, "acme-pay", "3.2.0", "acmepay", map[string]string{
		"__init__.py": acmeInit + "\n\ndef refund(charge_id: str) -> None:\n    \"\"\"Refund a charge.\"\"\"\n",
	})
	writeFile(t, filepath.Join(root, "uv.lock"), uvLock("acme-pay", "3.2.0"))
	rep := fill()
	if len(rep.Indexed) != 1 || rep.Indexed[0].Version != "3.2.0" || len(rep.Invalidated) != 1 || rep.Invalidated[0].Version != "3.1.0" {
		t.Fatalf("fill after the lock moved = %+v", rep)
	}
	if r := lookup(t, s, Query{Ecosystem: EcosystemPyPI, ImportPath: "acmepay", Version: "3.2.0", Symbol: "refund"}); len(r.Symbols) != 1 {
		t.Fatalf("refund at 3.2.0: %+v", r)
	}

	writeFile(t, filepath.Join(root, "uv.lock"), uvLock("acme-pay", "3.3.0"))
	rep = fill()
	if len(rep.Invalidated) != 1 || rep.Invalidated[0].Version != "3.2.0" {
		t.Fatalf("fill after the lock moved past site-packages = %+v", rep)
	}
	if r := lookup(t, s, Query{Ecosystem: EcosystemPyPI, ImportPath: "acmepay"}); r.Status != StatusNotIndexed {
		t.Fatalf("after the pin moved to a version not installed: %s", r.Status)
	}
}

const ghToken = "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789"

func checkSkipped(t *testing.T, s *Store, eco, pkg string, wantSkipped int, banned []string, tokenSymbol string) {
	t.Helper()
	r := lookup(t, s, Query{Ecosystem: eco, ImportPath: pkg})
	if r.Status != StatusFound || r.Package.FilesSkipped != wantSkipped {
		t.Fatalf("%s: %+v, want it found with %d files skipped", pkg, r.Package, wantSkipped)
	}
	names := map[string]bool{}
	for _, n := range symbolNames(r) {
		names[n] = true
	}
	for _, b := range banned {
		if names[b] {
			t.Errorf("%s was indexed from a file the rules skip", b)
		}
	}
	tok := lookup(t, s, Query{Ecosystem: eco, ImportPath: pkg, Symbol: tokenSymbol})
	if len(tok.Symbols) != 1 {
		t.Fatalf("%s: %+v", tokenSymbol, tok)
	}
	if strings.Contains(tok.Symbols[0].Signature, ghToken) || strings.Contains(tok.Symbols[0].Doc, ghToken) {
		t.Fatalf("a secret reached deps.db: %+v", tok.Symbols[0])
	}
}

// testNPMSecretsSkipped: a secret-bearing .d.ts and a generated one
// contribute nothing, and a token in a kept declaration is redacted.
func testNPMSecretsSkipped(t *testing.T) {
	ctx := context.Background()
	c := Candidate{Ecosystem: EcosystemNPM, ImportPath: "@acme/payments", Module: "@acme/payments", Version: "2.3.1",
		Dir: filepath.Join(t.TempDir(), "pkg")}
	writeTree(t, c.Dir, map[string]string{
		"package.json":        `{"name": "@acme/payments", "version": "2.3.1"}`,
		"index.d.ts":          acmeIndexDTS + "/** connect authenticates. */\nexport declare function connect(token?: \"" + ghToken + "\"): void;\n",
		"credentials.d.ts":    "/** apiKey is the live key. */\nexport declare function apiKey(): string;\n",
		"wire.generated.d.ts": "// @generated by protoc-gen-ts\nexport interface Wire {}\n",
		"stubs.d.ts":          "// Code generated by stubgen. DO NOT EDIT.\nexport declare function generated(): void;\n",
	})
	s, _ := newStore(t)
	if _, err := s.Fill(ctx, Selection{Candidates: []Candidate{c}}, FillOptions{MaxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	checkSkipped(t, s, EcosystemNPM, "@acme/payments", 3, []string{"apiKey", "Wire", "generated"}, "connect")
}

// testPythonSecretsSkipped: a secret-bearing module and a generated one
// contribute nothing, and a token in a kept declaration is redacted.
func testPythonSecretsSkipped(t *testing.T) {
	ctx := context.Background()
	site := filepath.Join(t.TempDir(), "site-packages")
	c := Candidate{Ecosystem: EcosystemPyPI, ImportPath: "acmepay", Module: "acme-pay", Version: "3.1.0",
		Dir: filepath.Join(site, "acmepay")}
	writeTree(t, c.Dir, map[string]string{
		"__init__.py":    acmeInit + "\nDEFAULT_TOKEN = \"" + ghToken + "\"\n",
		"secrets.py":     "API_KEY = \"sk_live_x\"\n",
		"wire_pb2.py":    "# Generated by the protocol buffer compiler.  DO NOT EDIT!\nclass Wire:\n    pass\n",
		"credentials.py": "def load_credentials():\n    pass\n",
	})
	s, _ := newStore(t)
	if _, err := s.Fill(ctx, Selection{Candidates: []Candidate{c}}, FillOptions{MaxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	checkSkipped(t, s, EcosystemPyPI, "acmepay", 3, []string{"API_KEY", "Wire", "load_credentials"}, "DEFAULT_TOKEN")
}

// TestDepsNPMReadsDefinitelyTyped: an import whose types come from
// DefinitelyTyped is read from its @types package when that is declared
// directly: for a module the host supplies (vscode, declared only as
// @types/vscode) and for a package that ships no declarations of its own.
// A package that ships its own keeps them.
func TestDepsNPMReadsDefinitelyTyped(t *testing.T) {
	root := npmRepo(t, `{"name": "ext",
  "dependencies": {"express": "4.18.2", "@acme/payments": "2.3.1"},
  "devDependencies": {"@types/vscode": "~1.125.0", "@types/express": "4.17.21", "@types/acme__payments": "2.0.0"}}`,
		npmLock("@types/vscode", "1.125.0"))
	writeNodeModule(t, root, "@types/vscode", "1.125.0", map[string]string{
		"index.d.ts": "declare module 'vscode' {\n  export namespace window {\n    /** Shows a message. */\n" +
			"    export function showInformationMessage(message: string): Thenable<string | undefined>;\n  }\n" +
			"  /** A '{' in a string does not open a block. */\n  export const brace: \"{\";\n" +
			"  export function topLevel(): void;\n}\n",
	})
	writeNodeModule(t, root, "express", "4.18.2", map[string]string{"index.js": "module.exports = function () {};\n"})
	writeNodeModule(t, root, "@types/express", "4.17.21", map[string]string{
		"index.d.ts": "/** Creates an app. */\ndeclare function e(): e.Express;\ndeclare namespace e {\n  interface Express { listen(port: number): void; }\n}\nexport = e;\n",
	})
	writeNodeModule(t, root, "@acme/payments", "2.3.1", map[string]string{"index.d.ts": acmeIndexDTS})
	writeNodeModule(t, root, "@types/acme__payments", "2.0.0", map[string]string{"index.d.ts": "export declare function stale(): void;\n"})

	sel, err := SelectNPM(root, []string{"vscode", "express", "@acme/payments"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range sel.Candidates {
		got[c.ImportPath] = c.Module + "@" + c.Version
	}
	want := map[string]string{"vscode": "@types/vscode@1.125.0", "express": "@types/express@4.17.21", "@acme/payments": "@acme/payments@2.3.1"}
	if !reflect.DeepEqual(got, want) || len(sel.Missing)+len(sel.Excluded) != 0 {
		t.Fatalf("candidates = %v, want %v (missing %+v, excluded %+v)", got, want, sel.Missing, sel.Excluded)
	}
	s, _ := newStore(t)
	if _, err := s.Fill(context.Background(), sel, FillOptions{MaxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	r := lookup(t, s, Query{Ecosystem: EcosystemNPM, ImportPath: "vscode", Symbol: "window.showInformationMessage"})
	if len(r.Symbols) != 1 || r.Symbols[0].Doc != "Shows a message." || r.Package.Module != "@types/vscode" {
		t.Fatalf("vscode window.showInformationMessage = %+v", r)
	}
	if r := lookup(t, s, Query{Ecosystem: EcosystemNPM, ImportPath: "vscode", Symbol: "topLevel"}); len(r.Symbols) != 1 || r.Symbols[0].Container != "" {
		t.Fatalf("a declaration after the namespace block closed = %+v", r)
	}
	if r := lookup(t, s, Query{Ecosystem: EcosystemNPM, ImportPath: "express", Symbol: "Express.listen"}); len(r.Symbols) != 1 {
		t.Fatalf("express Express.listen = %+v", r)
	}
}

// TestDepsDeclarationDropsBlockComments: a /* */ comment inside a
// declaration, even one spanning lines, is not part of its signature, and a
// "/*" inside a string literal is kept.
func TestDepsDeclarationDropsBlockComments(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want string
	}{
		{"static from(...disposableLikes: {\n\t/**\n\t * Function to clean up resources.\n\t */\n\tdispose: () => any;\n}[]): Disposable;\n",
			"static from(...disposableLikes: { dispose: () => any; }[]): Disposable;"},
		{"func Open(path string /* absolute */, mode int) error {\n\treturn nil\n}\n", "func Open(path string, mode int) error"},
		{"export declare function glob(pattern?: \"/*\"): string[];\n", "export declare function glob(pattern?: \"/*\"): string[];"},
	} {
		if got := declaration(strings.Split(tc.src, "\n"), 1, "function", false); got != tc.want {
			t.Errorf("declaration(%q) = %q, want %q", tc.src, got, tc.want)
		}
	}
}
