package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/phasetrace"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/gotypes"
	"github.com/sutrakam/graphlume/internal/resolve/scip"
	"github.com/sutrakam/graphlume/internal/resolve/scipimport"
	"github.com/sutrakam/graphlume/internal/security"
)

// GoTypesOptions configures the built-in Go type check.
type GoTypesOptions struct {
	// Root is the repository root on disk.
	Root string
	// Env overrides the environment lookups (GOROOT, PATH, GOMODCACHE,
	// GOPATH); nil means the process environment.
	Env func(string) string
	// Timeout and MemoryLimit override the package defaults when non-zero.
	Timeout     time.Duration
	MemoryLimit uint64
	// Files limits the check to these Go files (see ScopedGoFiles); nil
	// checks every indexed Go file. With a limit, stale proof is retracted
	// only in these files: a pass over some files cannot speak for the rest.
	Files []string
	// Workers is how many packages are checked at once; zero is the
	// checker's default. See gotypes.Options.Workers.
	Workers int
	// Session keeps the checked dependencies between the checks of one
	// process; nil checks without one. See gotypes.Session.
	Session *gotypes.Session
	// GOOS and Tags are the extra build configurations to check besides the
	// host's (index.go_goos, index.go_build_tags).
	GOOS, Tags []string
}

// GoVariants carries index.go_goos and index.go_build_tags to the type check.
type GoVariants struct{ GOOS, Tags []string }

// GoTypesOutcome is what CheckGoTypes did, for resolve to print.
type GoTypesOutcome struct {
	// Ran is false when there was nothing to check; Reason says why.
	Ran    bool
	Reason string

	Check gotypes.Stats
	// Unchecked are Go files no checked build configuration accepted.
	Unchecked []string
	Import    scipimport.ImportResult
	Err       error
}

// CheckGoTypes type-checks the Go packages of the repository with the standard
// library's own type checker and lands what it proves as exact edges.
//
// It runs after the heuristic pass, so an edge the heuristic found is raised
// to exact where the compiler agrees, edges the heuristic could not bind are
// added, and an edge the compiler no longer proves is retracted. A failure of
// any kind is returned in the outcome and never as an error: the heuristic
// graph is already complete and a type checker that could not run must not
// take resolve down with it.
func CheckGoTypes(ctx context.Context, reg *registry.Registry, runID int64, opts GoTypesOptions) GoTypesOutcome {
	defer reg.MarkMutated(ctx, runID)
	var out GoTypesOutcome
	files, err := reg.Files(ctx, runID)
	if err != nil {
		out.Err = fmt.Errorf("read indexed files: %w", err)
		return out
	}
	var goFiles []string
	for _, f := range files {
		if f.Language == "go" && f.ParseStatus != "failed" && f.ParseStatus != "skipped" {
			goFiles = append(goFiles, f.Path)
		}
	}
	if opts.Files != nil {
		want := make(map[string]bool, len(opts.Files))
		for _, f := range opts.Files {
			want[f] = true
		}
		kept := goFiles[:0]
		for _, f := range goFiles {
			if want[f] {
				kept = append(kept, f)
			}
		}
		goFiles = kept
	}
	if len(goFiles) == 0 {
		out.Reason = "no Go files indexed"
		return out
	}
	endCheck := phasetrace.Begin("go/types", "type-check packages", "files", strconv.Itoa(len(goFiles)))
	res, err := gotypes.Check(ctx, gotypes.Options{
		Root: opts.Root, Files: goFiles, Env: opts.Env,
		Timeout: opts.Timeout, MemoryLimit: opts.MemoryLimit, Session: opts.Session,
		Workers: opts.Workers, ExtraGOOS: opts.GOOS, ExtraTags: opts.Tags,
	})
	endCheck()
	if err != nil {
		out.Err = err
		return out
	}
	out.Check = res.Stats
	out.Unchecked = res.Unchecked
	if res.Stats.Packages == 0 {
		out.Reason = "Go files found but no go.mod covers them"
		return out
	}
	out.Ran = true
	dir, derr := CompilerCacheDir(opts.Root)
	if derr == nil && os.MkdirAll(dir, 0o700) == nil {
		data, _ := json.Marshal(map[string]any{
			"stubbed_imports":     res.Stats.MissingCount,
			"packages_with_stubs": res.Stats.WithStubs,
			"packages":            res.Stats.Packages,
			"files_checked":       res.Stats.FilesChecked,
			"missing_imports":     res.Stats.MissingImports,
			"unchecked_files":     capStrings(res.Unchecked, 200),
			"unchecked_total":     len(res.Unchecked),
		})
		_ = os.WriteFile(filepath.Join(dir, "gotypes.json"), data, 0o600)
	}
	imp := scipimport.NewImporter(reg, runID, scip.Options{RepoRoot: opts.Root})
	if opts.Files != nil {
		imp.LimitRetraction(goFiles)
	}
	imp.Protect(unjudgedProtector(res.Unjudged))
	facts := res.CallSites()
	sites := make([]scipimport.CallSite, len(facts))
	for i, f := range facts {
		sites[i] = scipimport.CallSite{Path: f.Path, Line: f.Line, Col: f.Col, CallLine: f.CallLine, CallCol: f.CallCol, Name: f.Name, Known: f.Known, DstFQN: f.DstFQN, External: f.External}
	}
	endImport := phasetrace.Begin("go/types", "import what the compiler proved", "call_sites", strconv.Itoa(len(sites)))
	out.Import, out.Err = imp.ImportFacts(ctx, res.FileFacts(), sites, gotypes.Tool, gotypes.Detail)
	endImport()
	return out
}

// ScopedGoFiles is the Files limit for a type check after dirty changed, or
// nil to check everything: when the scope is full, when the scope cannot be
// worked out, or when it covers every package anyway. changedMethods are the
// method names added or removed in the dirty files.
func ScopedGoFiles(ctx context.Context, reg *registry.Registry, runID int64, root, scope string, dirty []string, changedMethods map[string]bool) []string {
	if scope != config.GoTypesScopeAffected || len(dirty) == 0 || root == "" {
		return nil
	}
	facts, err := reg.GoPackages(ctx, runID, goModules(root))
	if err != nil {
		return nil
	}
	pkgs := make([]GoPackage, len(facts))
	total := 0
	for i, f := range facts {
		pkgs[i] = GoPackage{Dir: f.Dir, ImportPath: f.ImportPath, Files: f.Files, Imports: f.Imports, InterfaceMethods: f.InterfaceMethods}
		total += len(f.Files)
	}
	files := GoTypesScope(pkgs, dirty, changedMethods)
	if files == nil {
		return nil
	}
	files = withDependencies(pkgs, files)
	if len(files) >= total {
		return nil
	}
	return files
}

// withDependencies adds to files the files of every package the files' packages
// import, transitively. The checker loads only the directories it is given, so
// a package left out is stubbed and the proof of every call into it is lost;
// what it re-proves in a dependency is what a full check proves there too.
func withDependencies(pkgs []GoPackage, files []string) []string {
	byDir := make(map[string]int, len(pkgs))
	byImport := make(map[string]int, len(pkgs))
	for i, p := range pkgs {
		byDir[p.Dir] = i
		if p.ImportPath != "" {
			byImport[p.ImportPath] = i
		}
	}
	in := map[int]bool{}
	var queue []int
	add := func(i int) {
		if !in[i] {
			in[i] = true
			queue = append(queue, i)
		}
	}
	for _, f := range files {
		if i, ok := byDir[path.Dir(f)]; ok {
			add(i)
		}
	}
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		for _, imp := range pkgs[i].Imports {
			if j, ok := byImport[imp]; ok {
				add(j)
			}
		}
	}
	var out []string
	for i := range in {
		out = append(out, pkgs[i].Files...)
	}
	sort.Strings(out)
	return out
}

// goModules finds every go.mod under root (skipping vendor and dot
// directories) and returns module directory -> module path.
func goModules(root string) map[string]string {
	out := map[string]string{}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable entry is skipped; module discovery is best-effort
		}
		if d.IsDir() && p != root && (d.Name() == "vendor" || strings.HasPrefix(d.Name(), ".")) {
			return filepath.SkipDir
		}
		if d.IsDir() || d.Name() != "go.mod" {
			return nil
		}
		b, err := security.ReadRegularFile(p, security.MaxManifestBytes)
		if err != nil {
			return nil //nolint:nilerr // an unreadable go.mod is skipped like an absent one
		}
		if mp := api.GoModulePath(string(b)); mp != "" {
			rel, _ := filepath.Rel(root, filepath.Dir(p))
			rel = filepath.ToSlash(rel)
			if rel == "." {
				rel = ""
			}
			out[rel] = mp
		}
		return nil
	})
	return out
}

// unjudgedProtector says which compiler edges a check that skipped packages
// for a syntax error could not judge: an edge evidenced in a file of a skipped
// variant, or into a file of a package whose own files did not parse. Such an
// edge keeps the compiler's proof from the last build that could parse the
// package; the answer says so (registry.CarriedDetail).
func unjudgedProtector(u gotypes.Unjudged) registry.Protector {
	if len(u.Files) == 0 && len(u.Targets) == 0 {
		return nil
	}
	files := make(map[string]struct{}, len(u.Files))
	for _, f := range u.Files {
		files[f] = struct{}{}
	}
	targets := make(map[string]struct{}, len(u.Targets))
	for _, f := range u.Targets {
		targets[f] = struct{}{}
	}
	return func(evidence, dst string) (string, bool) {
		if _, ok := targets[dst]; ok {
			return packageOf(dst), true
		}
		if _, ok := files[evidence]; ok {
			return packageOf(evidence), true
		}
		return "", false
	}
}

// packageOf names the package of a repository file by its directory; the root
// package is ".".
func packageOf(file string) string { return path.Dir(file) }

// capStrings is the first n of s, so a sidecar file stays small.
func capStrings(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
