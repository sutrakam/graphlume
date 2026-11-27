package deps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	manifest "github.com/satyendrakumarsingh/graphlume/internal/analyze/deps"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/supplychain"
	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// SelectNPM chooses the npm packages to index for the repository at
// repoRoot: each package an import in imports names that the root
// package.json declares in dependencies or devDependencies, at the one
// version the declaration or its lockfile (package-lock.json,
// npm-shrinkwrap.json, yarn.lock) pins, installed in node_modules at that
// version. Where the import's types come from DefinitelyTyped (its
// @types package is declared directly, and the package itself is not
// declared or ships no declarations), the @types package is read for it.
//
// Relative and absolute imports, Node's built-in modules and the package's
// own name are not dependencies and are left out silently. An import nothing
// declares, a peerDependency and a declaration no lockfile pins to one
// version are listed in Excluded. A package node_modules does not hold, or
// holds at another version, is listed in Missing: npm is never run. A
// repository with no package.json selects nothing.
func SelectNPM(repoRoot string, imports []string) (Selection, error) {
	var sel Selection
	mf, ok, err := readManifest(repoRoot, "package.json")
	if err != nil || !ok {
		return sel, err
	}
	declared := map[string]manifest.Dependency{}
	for _, d := range mf.Dependencies {
		// A name in both dependencies and peerDependencies is installed by
		// this package: the direct declaration wins.
		if prev, seen := declared[d.Name]; !seen || (prev.Indirect && !d.Indirect) {
			declared[d.Name] = d
		}
	}
	res := supplychain.NewResolver(repoReader(repoRoot))
	pins := map[string]npmPin{}
	excluded := map[string]bool{}
	exclude := func(pkg, why string) {
		sel.Excluded = append(sel.Excluded, Excluded{Ecosystem: EcosystemNPM, ImportPath: pkg, Reason: why})
		excluded[pkg] = true
	}
	for _, imp := range sortedUnique(imports) {
		pkg := npmPackageOf(imp)
		if pkg == "" || pkg == mf.Module {
			continue
		}
		if _, done := pins[pkg]; done || excluded[pkg] {
			continue
		}
		d, ok := declared[pkg]
		// DefinitelyTyped: @types/<pkg> declared directly is the pin of the
		// types the compiler reads for the import.
		types, hasTypes := declared[npmTypesPackage(pkg)]
		hasTypes = hasTypes && !types.Indirect
		switch {
		case !ok && hasTypes:
			d, hasTypes = types, false
		case !ok:
			exclude(pkg, "imported but not declared in package.json")
			continue
		case d.Indirect:
			exclude(pkg, "a peerDependency in package.json: whoever installs this package supplies it")
			continue
		}
		p, why := resolveNPMPin(res, d)
		if p.version == "" {
			exclude(pkg, why)
			continue
		}
		if hasTypes {
			if alt, _ := resolveNPMPin(res, types); alt.version != "" {
				p.types = &alt
			}
		}
		pins[pkg] = p
	}

	names := make([]string, 0, len(pins))
	for n := range pins {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		p := pins[name]
		dir, why := npmLocated(repoRoot, p)
		if dir != "" && p.types != nil && !npmShipsTypes(dir) {
			// The package ships no declarations of its own and its
			// @types package is a direct pin: those are its types.
			if tdir, _ := npmLocated(repoRoot, *p.types); tdir != "" {
				p, dir = *p.types, tdir
			}
		}
		if dir == "" {
			sel.Missing = append(sel.Missing, Missing{Ecosystem: EcosystemNPM, ImportPath: name, Module: p.module,
				Version: p.version, Reason: "not available locally: " + why})
			continue
		}
		sel.Candidates = append(sel.Candidates, Candidate{Ecosystem: EcosystemNPM, ImportPath: name,
			Module: p.module, Version: p.version, Dir: dir})
	}
	return sel, nil
}

// npmPin is the version a package.json declaration pins.
type npmPin struct {
	module, version, source string
	// types is the pin of the package's @types package, when that is
	// declared directly too.
	types *npmPin
}

func resolveNPMPin(res *supplychain.Resolver, d manifest.Dependency) (npmPin, string) {
	v, src, why := pinnedVersion(res, d, "package.json")
	if v == "" {
		return npmPin{}, fmt.Sprintf("package.json declares %s %q and no lockfile pins one version (%s)", d.Name, d.Version, why)
	}
	return npmPin{module: d.Name, version: v, source: src}, ""
}

// npmLocated is node_modules/<module> when it holds the pinned version, or
// why it is not available.
func npmLocated(repoRoot string, p npmPin) (dir, why string) {
	dir, installed, why := npmInstalled(repoRoot, p.module)
	switch {
	case dir == "":
		return "", why
	case installed != p.version:
		return "", fmt.Sprintf("node_modules/%s holds %s, but %s pins %s", p.module, installed, p.source, p.version)
	}
	return dir, ""
}

// npmTypesPackage is the DefinitelyTyped package for pkg: @types/lodash for
// lodash, @types/scope__pkg for @scope/pkg.
func npmTypesPackage(pkg string) string {
	if scope, name, ok := strings.Cut(strings.TrimPrefix(pkg, "@"), "/"); ok && strings.HasPrefix(pkg, "@") {
		return "@types/" + scope + "__" + name
	}
	return "@types/" + pkg
}

// npmShipsTypes reports whether an installed package carries its own
// declarations: a types or typings entry, or an index.d.ts at its root.
func npmShipsTypes(dir string) bool {
	if pj, err := readPackageJSON(dir); err == nil && (pj.Types != "" || pj.Typings != "") {
		return true
	}
	return isFile(filepath.Join(dir, "index.d.ts"))
}

// npmPackageOf is the package an import specifier names: "lodash" for
// "lodash/fp", "@scope/pkg" for "@scope/pkg/sub". It is "" for what no
// package supplies: a relative or absolute path, a URL, a Node built-in, a
// bare "@scope".
func npmPackageOf(spec string) string {
	if spec == "" || strings.HasPrefix(spec, ".") || strings.HasPrefix(spec, "/") ||
		strings.HasPrefix(spec, "node:") || strings.Contains(spec, ":") || strings.Contains(spec, `\`) {
		return ""
	}
	parts := strings.Split(spec, "/")
	name := parts[0]
	if strings.HasPrefix(name, "@") {
		if len(parts) < 2 || parts[1] == "" || name == "@" {
			return ""
		}
		name += "/" + parts[1]
	} else if nodeBuiltins[name] {
		return ""
	}
	if !npmName.MatchString(name) {
		return ""
	}
	return name
}

// npmName is what npm accepts as a package name (lower-case, URL-safe),
// which keeps a crafted specifier from naming a path outside node_modules.
var npmName = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._~-]*/)?[a-z0-9][a-z0-9._~-]*$`)

// nodeBuiltins are Node's own modules, importable without the "node:"
// prefix. No package supplies them.
var nodeBuiltins = map[string]bool{
	"assert": true, "async_hooks": true, "buffer": true, "child_process": true, "cluster": true,
	"console": true, "constants": true, "crypto": true, "dgram": true, "diagnostics_channel": true,
	"dns": true, "domain": true, "events": true, "fs": true, "http": true, "http2": true,
	"https": true, "inspector": true, "module": true, "net": true, "os": true, "path": true,
	"perf_hooks": true, "process": true, "punycode": true, "querystring": true, "readline": true,
	"repl": true, "stream": true, "string_decoder": true, "sys": true, "timers": true,
	"tls": true, "trace_events": true, "tty": true, "url": true, "util": true, "v8": true,
	"vm": true, "wasi": true, "worker_threads": true, "zlib": true,
}

// npmPackageJSON is what is read of an installed package's package.json.
type npmPackageJSON struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Types   string `json:"types"`
	Typings string `json:"typings"`
	Main    string `json:"main"`
	Module  string `json:"module"`
}

func readPackageJSON(dir string) (npmPackageJSON, error) {
	var pj npmPackageJSON
	src, _, err := security.ReadFileContained(dir, "package.json", security.WithMaxBytes(maxManifestBytes))
	if err != nil {
		return pj, err
	}
	if err := json.Unmarshal(src, &pj); err != nil {
		return pj, fmt.Errorf("package.json: %w", err)
	}
	return pj, nil
}

// npmInstalled finds node_modules/<name> under the repository root and the
// version its package.json states. The directory may be a link (pnpm links
// node_modules/<name> into node_modules/.pnpm), but it must resolve inside
// the repository.
func npmInstalled(repoRoot, name string) (dir, version, why string) {
	p := filepath.Join(repoRoot, "node_modules", filepath.FromSlash(name))
	real, err := filepath.EvalSymlinks(p)
	if errors.Is(err, fs.ErrNotExist) {
		return "", "", "node_modules/" + name + " is not installed, and GraphLume never runs npm"
	}
	if err != nil {
		return "", "", "node_modules/" + name + " cannot be read: " + err.Error()
	}
	if !inDir(repoRoot, real) {
		return "", "", "node_modules/" + name + " resolves outside the repository"
	}
	if fi, err := os.Stat(real); err != nil || !fi.IsDir() {
		return "", "", "node_modules/" + name + " is not a directory"
	}
	pj, err := readPackageJSON(real)
	if err != nil {
		return "", "", "node_modules/" + name + " has no readable package.json"
	}
	if pj.Name != name {
		return "", "", fmt.Sprintf("node_modules/%s holds the package %q", name, pj.Name)
	}
	return real, pj.Version, ""
}

// maxPackageFiles bounds how many files one package contributes. A package
// with more is read in path order up to the bound, and the rest are counted
// as skipped.
const maxPackageFiles = 2000

// readNPMPackage reads an installed npm package's declarations: its .d.ts
// (.d.mts, .d.cts) files when it ships any, which state its public types;
// otherwise the export statements of its JavaScript entry point. Nested
// node_modules are other packages and are not read.
func readNPMPackage(ctx context.Context, reg parse.Registry, c Candidate) ([]Symbol, int, error) {
	var decls []string
	err := filepath.WalkDir(c.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != c.Dir && (d.Name() == "node_modules" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && isDeclarationFile(d.Name()) {
			rel, err := filepath.Rel(c.Dir, p)
			if err != nil {
				return err
			}
			decls = append(decls, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("read %s: %w", c.ImportPath, err)
	}
	dial := tsDeclarationDialect
	if len(decls) == 0 {
		pj, err := readPackageJSON(c.Dir)
		if err != nil {
			return nil, 0, fmt.Errorf("read %s: %w", c.ImportPath, err)
		}
		entry := firstNonEmpty(pj.Module, pj.Main, "index.js")
		entry = path.Clean(strings.TrimPrefix(filepath.ToSlash(entry), "./"))
		if path.Ext(entry) == "" {
			entry += ".js"
		}
		decls, dial = []string{entry}, jsEntryDialect
	}
	sort.Strings(decls)
	skipped := 0
	if len(decls) > maxPackageFiles {
		skipped, decls = len(decls)-maxPackageFiles, decls[:maxPackageFiles]
	}
	var out []Symbol
	for _, rel := range decls {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		syms, ok := readSourceFile(ctx, reg, c.Dir, filepath.FromSlash(rel), rel, dial)
		if !ok {
			skipped++
			continue
		}
		out = append(out, syms...)
	}
	return dedupe(out), skipped, nil
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

func isDeclarationFile(name string) bool {
	return strings.HasSuffix(name, ".d.ts") || strings.HasSuffix(name, ".d.mts") || strings.HasSuffix(name, ".d.cts")
}

// tsFile is what the TypeScript dialects read from a whole file.
type tsFile struct {
	// module is true when the file has a top-level import or export: its
	// top-level declarations are then private unless exported.
	module bool
	// exported are the names a statement exports after declaring them
	// (`export = X`, `export default X`, `export { A, B as C }`,
	// `export as namespace X`).
	exported map[string]bool
	// namespace is, per line, the dotted path of the namespace blocks the
	// line is inside ("" outside any).
	namespace []string
}

var (
	tsModuleStmt  = regexp.MustCompile(`^(import|export)\b`)
	tsExportName  = regexp.MustCompile(`^export\s*(?:=|default|as\s+namespace)\s*([A-Za-z_$][\w$]*)`)
	tsExportList  = regexp.MustCompile(`^export\s*(?:type\s*)?\{([^}]*)\}`)
	tsListElement = regexp.MustCompile(`^\s*(?:type\s+)?([A-Za-z_$][\w$]*)`)
)

// tsNamespaceOpen is a namespace (or dotted module) declaration that opens a
// block: `export declare namespace Stripe {`, `namespace a.b {`. A quoted
// `declare module "x"` names the package itself and adds no container.
var tsNamespaceOpen = regexp.MustCompile(`^(?:export\s+)?(?:declare\s+)?(?:namespace|module)\s+([A-Za-z_$][\w$.]*)\s*\{?`)

// tsNamespaces is, per line, the dotted namespace path the line is inside.
// Braces are counted outside strings and comments, so a block's members are
// told from what follows it.
func tsNamespaces(lines []string) []string {
	type open struct {
		name  string
		depth int
	}
	out := make([]string, len(lines))
	var stack []open
	depth, pending := 0, ""
	inBlock := false
	for i, l := range lines {
		names := make([]string, len(stack))
		for j, o := range stack {
			names[j] = o.name
		}
		out[i] = strings.Join(names, ".")
		if m := tsNamespaceOpen.FindStringSubmatch(strings.TrimSpace(l)); m != nil && !inBlock {
			pending = m[1]
		}
		var quote byte
		for k := 0; k < len(l); k++ {
			c := l[k]
			switch {
			case inBlock:
				if c == '*' && k+1 < len(l) && l[k+1] == '/' {
					inBlock = false
					k++
				}
			case quote != 0:
				switch c {
				case '\\':
					k++
				case quote:
					quote = 0
				}
			case c == '"' || c == '\'' || c == '`':
				quote = c
			case c == '/' && k+1 < len(l) && l[k+1] == '/':
				k = len(l)
			case c == '/' && k+1 < len(l) && l[k+1] == '*':
				inBlock = true
				k++
			case c == '{':
				depth++
				if pending != "" {
					stack = append(stack, open{name: pending, depth: depth})
					pending = ""
				}
			case c == '}':
				if n := len(stack); n > 0 && stack[n-1].depth == depth {
					stack = stack[:n-1]
				}
				depth--
			}
		}
	}
	return out
}

func prepareTS(lines []string) any {
	f := tsFile{exported: map[string]bool{}, namespace: tsNamespaces(lines)}
	for _, l := range lines {
		if l == "" || l[0] == ' ' || l[0] == '\t' {
			continue
		}
		if tsModuleStmt.MatchString(l) {
			f.module = true
		}
		if m := tsExportName.FindStringSubmatch(l); m != nil {
			f.exported[m[1]] = true
		}
		if m := tsExportList.FindStringSubmatch(l); m != nil {
			for _, el := range strings.Split(m[1], ",") {
				if n := tsListElement.FindStringSubmatch(el); n != nil {
					f.exported[n[1]] = true
				}
			}
		}
	}
	return f
}

// tsDeclarationDialect keeps what a .d.ts file makes public: members of a
// class or interface unless private, declarations nested in a namespace or
// module block (exported implicitly), and top-level declarations that are
// exported, or that are global because the file is a script.
var tsDeclarationDialect = dialect{
	prepare: prepareTS,
	keep: func(file any, lines []string, s model.Symbol, container string) bool {
		line := declLine(lines, s)
		trimmed := strings.TrimSpace(line)
		if container != "" {
			return !strings.HasPrefix(trimmed, "private ") && !strings.HasPrefix(trimmed, "#")
		}
		if line != "" && (line[0] == ' ' || line[0] == '\t') {
			return true
		}
		f := file.(tsFile)
		return !f.module || strings.HasPrefix(trimmed, "export") || f.exported[s.Name]
	},
	tidy: func(s string) string { return strings.TrimSpace(strings.TrimSuffix(s, ";")) },
	scope: func(file any, s model.Symbol) string {
		ns := file.(tsFile).namespace
		if i := s.Range.Start.Line - 1; i >= 0 && i < len(ns) {
			return ns[i]
		}
		return ""
	},
}

// jsEntryDialect keeps the top-level declarations a JavaScript entry point
// exports by name.
var jsEntryDialect = dialect{
	prepare: prepareTS,
	keep: func(file any, lines []string, s model.Symbol, container string) bool {
		line := declLine(lines, s)
		if container != "" || line == "" || line[0] == ' ' || line[0] == '\t' {
			return false
		}
		return strings.HasPrefix(line, "export ") || file.(tsFile).exported[s.Name]
	},
	tidy: func(s string) string { return strings.TrimSpace(strings.TrimSuffix(s, ";")) },
}

// declLine is the source line a declaration starts on, or "".
func declLine(lines []string, s model.Symbol) string {
	if i := s.Range.Start.Line - 1; i >= 0 && i < len(lines) {
		return strings.TrimRight(lines[i], "\r")
	}
	return ""
}
