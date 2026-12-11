// Package architecture enforces the layering rules as tests rather than an audit.
//
// These rules had been checked by hand twice and re-litigated both times,
// which is the argument for the file existing: a standard nothing executes
// drifts from the code until someone re-derives it, and the second derivation
// disagrees with the first. Every assertion below names the clause it enforces
// so a failure points at the rule rather than at a package list.
package architecture

import (
	"os/exec"
	"strings"
	"testing"
)

// imports returns a package's direct imports, via the toolchain rather than by
// parsing files — build tags, generated files and test-only imports are the
// toolchain's job to resolve correctly, and reimplementing that is how an
// architecture test starts reporting things that are not true.
func imports(t *testing.T, pkg string) []string {
	t.Helper()
	out, err := exec.Command("go", "list", "-f", "{{join .Imports \"\\n\"}}", pkg).Output()
	if err != nil {
		t.Fatalf("go list %s: %v", pkg, err)
	}
	var got []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line != "" {
			got = append(got, line)
		}
	}
	return got
}

// TestDomainCoreIsPure enforces §1: "Zero external dependencies on SQLite,
// HTTP, or MCP protocols. This is the one package where that rule is absolute."
//
// pkg/model is where the confidence model, the edge invariants and the entity
// vocabulary live. Anything it imports becomes a dependency of every consumer
// of those types, which is most of the product.
func TestDomainCoreIsPure(t *testing.T) {
	allowed := map[string]bool{"fmt": true, "strings": true, "time": true, "errors": true}
	for _, imp := range imports(t, "github.com/satyendrakumarsingh/graphlume/pkg/model") {
		if strings.Contains(imp, "github.com/satyendrakumarsingh/graphlume/internal") {
			t.Errorf("layering rule: pkg/model imports %q — the domain core must not depend on any adapter", imp)
		}
		if !allowed[imp] && strings.Contains(imp, ".") {
			t.Errorf("layering rule: pkg/model imports the third-party package %q", imp)
		}
	}
}

// TestRepositoryAdapterDoesNotDependUpward enforces §1's adapter clause: an
// adapter may depend on the domain; the domain and the layers above must not
// depend back on it.
//
// The concrete violation this catches: internal/registry imported
// internal/analyze/deps to decide whether an import path used a declared
// dependency. It compiles, it works, and it inverts the arrow — the storage
// layer acquires an opinion about package managers. The remedy is a
// caller-supplied ImportMatcher.
func TestRepositoryAdapterDoesNotDependUpward(t *testing.T) {
	// Everything at or below the Repository adapter. A dependency on anything
	// else is upward.
	permitted := map[string]bool{
		"github.com/satyendrakumarsingh/graphlume/pkg/model":       true,
		"github.com/satyendrakumarsingh/graphlume/internal/store":  true,
		"github.com/satyendrakumarsingh/graphlume/internal/search": true,
	}
	for _, imp := range imports(t, "github.com/satyendrakumarsingh/graphlume/internal/registry") {
		if !strings.HasPrefix(imp, "github.com/satyendrakumarsingh/graphlume/") {
			continue
		}
		if !permitted[imp] {
			t.Errorf("layering rule: internal/registry imports %q, which sits above it. "+
				"An adapter may depend on the domain, never on a higher layer — inject a "+
				"port instead (see registry.ImportMatcher).", imp)
		}
	}
}

// TestSQLDriverIsConfinedToTheStore enforces §1's adapter boundary at the point
// it matters most: exactly one package may know which database this is.
func TestSQLDriverIsConfinedToTheStore(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "github.com/satyendrakumarsingh/graphlume/internal/store").Output()
	if err != nil {
		t.Fatalf("go list -deps: %v", err)
	}
	if !strings.Contains(string(out), "modernc.org/sqlite") {
		t.Skip("driver not reachable from internal/store; the layout has changed")
	}

	for _, pkg := range []string{
		"github.com/satyendrakumarsingh/graphlume/internal/analyze",
		"github.com/satyendrakumarsingh/graphlume/internal/analyze/db",
		"github.com/satyendrakumarsingh/graphlume/internal/analyze/api",
		"github.com/satyendrakumarsingh/graphlume/internal/analyze/deps",
		"github.com/satyendrakumarsingh/graphlume/internal/analyze/config",
		"github.com/satyendrakumarsingh/graphlume/internal/arch",
		"github.com/satyendrakumarsingh/graphlume/internal/compile",
		"github.com/satyendrakumarsingh/graphlume/internal/bench",
		"github.com/satyendrakumarsingh/graphlume/internal/trace",
		"github.com/satyendrakumarsingh/graphlume/internal/edit",
	} {
		for _, imp := range imports(t, pkg) {
			if strings.Contains(imp, "sqlite") || strings.Contains(imp, "database/sql") {
				t.Errorf("layering rule: %s imports %q — analysis and reporting packages "+
					"must not know about the database at all", pkg, imp)
			}
		}
	}
}

// TestNoPackageLevelMutableStateInTheEngines enforces §4.2 where it was
// actually violated: a process-wide cache in internal/context, shared by every
// caller and invisible in every signature.
//
// Checked by absence of the specific escape hatch rather than by scanning for
// `var`, because compiled regexps, lookup tables and sentinel errors are
// immutable and idiomatic — they are not what the rule targets, and a test that
// flagged them would be turned off within a week.
func TestNoPackageLevelMutableStateInTheEngines(t *testing.T) {
	out, err := exec.Command("grep", "-rn", "--include=*.go",
		"^var defaultCatalogueCache", "../../internal/").Output()
	if err == nil && len(out) > 0 {
		t.Errorf("no process-wide caches: a process-wide cache is back:\n%s\n"+
			"State belongs to a struct, injected by its owner — see context.Assembler.", out)
	}
}

// TestCLIOpensTheIndexThroughOneDoor enforces the single-door rule for the
// one invariant that has already broken silently: schema currency.
//
// Calling store.Migrate only from `graphlume init` would leave every other command
// opening the database at whatever version it happens to be and using it as-is.
// Upgrading the binary would then never upgrade the index — a new migration's
// indexes would never be created for existing users, and an older index would
// meet a query expecting a table it does not have and die on a raw driver error.
//
// Every open is funnelled through openWritable/openReadOnly in
// internal/cli/opendb.go, which assert the schema. That only stays true if new
// commands use the same door, so the door is enforced here rather than left to
// review. init is exempt: it creates the database and migrates it explicitly.
func TestCLIOpensTheIndexThroughOneDoor(t *testing.T) {
	// internal/store's Open only: sharedstore.Open (and any other package's
	// Open whose name ends in "store") opens no index and is not this door.
	out, err := exec.Command("grep", "-rnE", `(^|[^A-Za-z0-9_])store\.Open\(`, "../../internal/cli/").Output()
	if err != nil && len(out) == 0 {
		t.Fatalf("grep failed: %v", err)
	}

	// file -> why a raw open is correct there.
	exempt := map[string]string{
		"opendb.go":        "defines the sanctioned doors",
		"commands.go":      "init creates the database and migrates it explicitly",
		"init.go":          "init creates the database and migrates it explicitly",
		"setup.go":         "setup creates the database and migrates it explicitly",
		"doctor_engine.go": "opens its own throwaway copies of the index to run each engine on; the source index goes through openReadOnlySingle",
		"bundle.go":        "probes a throwaway in-memory database for the SQLite version and FTS5; never opens the index",
	}

	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" || strings.Contains(line, "_test.go") {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		file := parts[0]
		if i := strings.LastIndex(file, "/"); i >= 0 {
			file = file[i+1:]
		}
		if _, ok := exempt[file]; ok {
			continue
		}
		t.Errorf("single-door rule: %s calls store.Open directly — use openWritable or "+
			"openReadOnly (internal/cli/opendb.go) so the schema version is asserted", line)
	}
}

// TestSemanticModelCannotDialOrGrade enforces two invariants of the opt-in
// semantic search plan: loading and running the embedding model makes no
// network request (the download, when consented to, lives elsewhere), and a
// semantic hit is a discovery mode, never a confidence tier — so the package
// that produces vectors must not reach the network or the confidence model.
func TestSemanticModelCannotDialOrGrade(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "github.com/satyendrakumarsingh/graphlume/internal/semantic").Output()
	if err != nil {
		t.Fatalf("go list -deps: %v", err)
	}
	for _, dep := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		switch {
		case dep == "net" || strings.HasPrefix(dep, "net/"):
			t.Errorf("semantic invariant: internal/semantic depends on %q — the model must never touch the network", dep)
		case dep == "github.com/satyendrakumarsingh/graphlume/pkg/model":
			t.Errorf("semantic invariant: internal/semantic depends on pkg/model — a semantic hit is a discovery mode, not a confidence")
		case dep == "github.com/satyendrakumarsingh/graphlume/internal/mcp":
			t.Errorf("semantic invariant: internal/semantic depends on internal/mcp")
		}
	}
}

// TestNoMCPPathCanEnableSemantic enforces the plan's second invariant: no
// agent can trigger a model download. The MCP server must not reach the
// package that downloads the model (or the download path at all), and must
// not write the user's consent.
func TestNoMCPPathCanEnableSemantic(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "github.com/satyendrakumarsingh/graphlume/internal/mcp").Output()
	if err != nil {
		t.Fatalf("go list -deps: %v", err)
	}
	for _, dep := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		switch dep {
		case "github.com/satyendrakumarsingh/graphlume/internal/semantic/fetch",
			"github.com/satyendrakumarsingh/graphlume/internal/download":
			t.Errorf("semantic invariant: internal/mcp depends on %q — no MCP tool may enable semantic search or download a model", dep)
		}
	}
	grep, err := exec.Command("grep", "-rln", "--include=*.go", "-e", "RecordSemanticConsent", "-e", "ClearSemanticConsent", "../../internal/mcp/").Output()
	if err == nil {
		for _, f := range strings.Split(strings.TrimSpace(string(grep)), "\n") {
			if f != "" && !strings.HasSuffix(f, "_test.go") {
				t.Errorf("semantic invariant: %s changes the semantic consent — only the CLI may", f)
			}
		}
	}
}

// TestStackTraceParserReadsTextOnly keeps the stack-trace parser a parser: it
// turns pasted text into frames and knows nothing of the index, the disk or
// the network. Which frames belong to the repository is the resolver's
// question (internal/capability/tracelookup), and keeping the two apart is
// what lets the parsers be fuzzed on bytes alone.
func TestStackTraceParserReadsTextOnly(t *testing.T) {
	for _, imp := range imports(t, "github.com/satyendrakumarsingh/graphlume/internal/stacktrace") {
		switch {
		case strings.HasPrefix(imp, "github.com/satyendrakumarsingh/graphlume/"):
			t.Errorf("layering rule: internal/stacktrace imports %q — the parser must not depend on the index or any other layer", imp)
		case imp == "os" || imp == "net" || strings.HasPrefix(imp, "net/") || strings.HasPrefix(imp, "database/"):
			t.Errorf("layering rule: internal/stacktrace imports %q — the parser reads the text it is given and nothing else", imp)
		}
	}
}

// TestGeneratedHeaderReaderReadsTextOnly keeps the generated-file header
// reader a parser of the bytes it is handed: which indexed file a header's
// source names is the redirect's question (internal/capability/redirect),
// asked of the index at lookup time, never of the disk.
func TestGeneratedHeaderReaderReadsTextOnly(t *testing.T) {
	for _, imp := range imports(t, "github.com/satyendrakumarsingh/graphlume/internal/analyze/generated") {
		switch {
		case strings.HasPrefix(imp, "github.com/satyendrakumarsingh/graphlume/"):
			t.Errorf("layering rule: internal/analyze/generated imports %q — the header reader must not depend on any other layer", imp)
		case imp == "os" || imp == "net" || strings.HasPrefix(imp, "net/") || strings.HasPrefix(imp, "database/"):
			t.Errorf("layering rule: internal/analyze/generated imports %q — it reads the bytes it is given and nothing else", imp)
		}
	}
}

// TestWorkspaceManifestsAreReadNeverRun enforces the --workspace promise:
// go.work, pnpm-workspace.yaml, pom.xml and BUILD files are read as text,
// never handed to go, pnpm, mvn or bazel, and never fetched. The package
// that reads them must not reach a process, the network or another layer.
func TestWorkspaceManifestsAreReadNeverRun(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "github.com/satyendrakumarsingh/graphlume/internal/acquire/monorepo").Output()
	if err != nil {
		t.Fatalf("go list -deps: %v", err)
	}
	for _, dep := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		switch {
		case dep == "os/exec" || dep == "syscall/exec":
			t.Errorf("workspace rule: internal/acquire/monorepo depends on %q — a manifest is read, never run", dep)
		case dep == "net" || strings.HasPrefix(dep, "net/"):
			t.Errorf("workspace rule: internal/acquire/monorepo depends on %q — nothing a manifest names is fetched", dep)
		// internal/globmatch is the one "**" matcher every package must use
		// (internal/archtest: TestArchNoRecursiveDoubleStar); it is pure text
		// matching, and the checks above still cover what it imports.
		case strings.HasPrefix(dep, "github.com/satyendrakumarsingh/graphlume/") &&
			dep != "github.com/satyendrakumarsingh/graphlume/internal/acquire/monorepo" &&
			dep != "github.com/satyendrakumarsingh/graphlume/internal/globmatch":
			t.Errorf("workspace rule: internal/acquire/monorepo depends on %q — it reads manifests and nothing else", dep)
		}
	}
}

// TestDepsIndexCannotDownload enforces the deps.db invariant (roadmap §5b):
// a dependency's source is read from where its ecosystem already put it and
// is never fetched. The package that fills deps.db must therefore not reach
// an HTTP or TLS client, nor the packages that download indexers and models,
// and no download decision exists in it for the policy lock to have to gate.
// (It may reach "net" itself: the SQLite driver and the path checks import
// it for address types, which open no connection.)
func TestDepsIndexCannotDownload(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "github.com/satyendrakumarsingh/graphlume/internal/deps").Output()
	if err != nil {
		t.Fatalf("go list -deps: %v", err)
	}
	for _, dep := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		switch {
		case dep == "net/http" || strings.HasPrefix(dep, "net/http/") || dep == "crypto/tls":
			t.Errorf("deps invariant: internal/deps depends on %q; deps.db is filled from local sources only", dep)
		case dep == "github.com/satyendrakumarsingh/graphlume/internal/download",
			dep == "github.com/satyendrakumarsingh/graphlume/internal/semantic/fetch":
			t.Errorf("deps invariant: internal/deps depends on %q, which downloads", dep)
		}
	}
}

// The status line runs every few seconds inside another program's interface:
// the package behind it must not reach a file, process, network or database.
func TestCacheObservationIsPure(t *testing.T) {
	allowed := map[string]bool{"encoding/json": true, "fmt": true, "io": true, "math": true, "strings": true, "time": true}
	for _, imp := range imports(t, "github.com/satyendrakumarsingh/graphlume/internal/cacheobs") {
		if !allowed[imp] {
			t.Errorf("internal/cacheobs imports %q", imp)
		}
	}
}
