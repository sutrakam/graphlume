package deps

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	manifest "github.com/satyendrakumarsingh/graphlume/internal/analyze/deps"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/supplychain"
	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// PythonOptions configures SelectPython.
type PythonOptions struct {
	// Env is the environment VIRTUAL_ENV is read from; nil is this
	// process's.
	Env []string
}

// SelectPython chooses the Python packages to index for the repository at
// repoRoot: each top-level module an import in imports names that a
// distribution installed in the active virtualenv provides, when the root
// pyproject.toml or a root requirements*.txt declares that distribution and
// the declaration (an == pin) or its lockfile (poetry.lock, uv.lock) pins
// one version, which must be the version installed.
//
// The virtualenv is $VIRTUAL_ENV, else .venv or venv in the repository. Its
// site-packages is read, never a python interpreter run, and nothing is
// installed. A declared distribution that is not installed, or installed at
// another version, is listed in Missing. An import that an installed
// distribution provides but nothing declares directly, and a declaration no
// lockfile pins, are listed in Excluded. Relative imports, and imports no
// installed or declared distribution accounts for (the standard library,
// the repository's own modules), are left out silently.
func SelectPython(repoRoot string, imports []string, opts PythonOptions) (Selection, error) {
	var sel Selection
	declared, err := pythonDeclarations(repoRoot)
	if err != nil || len(declared) == 0 {
		return sel, err
	}
	site, siteWhy := sitePackages(repoRoot, opts.Env)
	dists := map[string]pyDist{}
	providers := map[string][]string{}
	if site != "" {
		dists, providers = installedDists(site)
	}
	res := supplychain.NewResolver(repoReader(repoRoot))

	seen := map[string]bool{}
	for _, imp := range sortedUnique(imports) {
		if strings.HasPrefix(imp, ".") {
			continue
		}
		top, _, _ := strings.Cut(imp, ".")
		if top == "" || seen[top] || !pyIdentifier.MatchString(top) {
			continue
		}
		seen[top] = true

		var decl *pyDecl
		var provider string
		for _, n := range providers[top] {
			if d, ok := declared[n]; ok {
				decl, provider = &d, n
				break
			}
		}
		if decl == nil {
			if len(providers[top]) > 0 {
				sel.Excluded = append(sel.Excluded, Excluded{Ecosystem: EcosystemPyPI, ImportPath: top, Reason: fmt.Sprintf(
					"installed by %s, which pyproject.toml and requirements*.txt do not declare directly",
					dists[providers[top][0]].name)})
				continue
			}
			// Not installed: a declaration whose name matches the import
			// is a direct pin missing from the virtualenv. Anything else
			// is the standard library or the repository's own code.
			for _, n := range sortedKeys(declared) {
				d := declared[n]
				if manifest.Matches(d.dep, imp) {
					v, _, _ := pinnedVersion(res, d.dep, d.manifest)
					why := siteWhy
					if site != "" {
						why = d.dep.Name + " is not installed in " + site
					}
					sel.Missing = append(sel.Missing, Missing{Ecosystem: EcosystemPyPI, ImportPath: top,
						Module: d.dep.Name, Version: v, Reason: "not available locally: " + why + ", and GraphLume never runs pip"})
					break
				}
			}
			continue
		}

		v, src, why := pinnedVersion(res, decl.dep, decl.manifest)
		if v == "" {
			sel.Excluded = append(sel.Excluded, Excluded{Ecosystem: EcosystemPyPI, ImportPath: top, Reason: fmt.Sprintf(
				"%s declares %s %q and no lockfile pins one version (%s)", decl.manifest, decl.dep.Name, decl.dep.Version, why)})
			continue
		}
		dist := dists[provider]
		if !samePyVersion(dist.version, v) {
			sel.Missing = append(sel.Missing, Missing{Ecosystem: EcosystemPyPI, ImportPath: top, Module: decl.dep.Name,
				Version: v, Reason: fmt.Sprintf("not available locally: %s holds %s %s, but %s pins %s",
					site, dist.name, dist.version, src, v)})
			continue
		}
		c := Candidate{Ecosystem: EcosystemPyPI, ImportPath: top, Module: decl.dep.Name, Version: v}
		switch {
		case isDir(filepath.Join(site, top)):
			c.Dir = filepath.Join(site, top)
		case isFile(filepath.Join(site, top+".pyi")):
			c.Dir, c.Files = site, []string{top + ".pyi"}
		case isFile(filepath.Join(site, top+".py")):
			c.Dir, c.Files = site, []string{top + ".py"}
		default:
			sel.Missing = append(sel.Missing, Missing{Ecosystem: EcosystemPyPI, ImportPath: top, Module: decl.dep.Name,
				Version: v, Reason: fmt.Sprintf("not available locally: %s %s is installed, but %s holds no %s package or module",
					dist.name, dist.version, site, top)})
			continue
		}
		sel.Candidates = append(sel.Candidates, c)
	}
	return sel, nil
}

// pyDecl is one declared distribution and the manifest that declares it.
type pyDecl struct {
	dep      manifest.Dependency
	manifest string
}

// pythonDeclarations reads the root pyproject.toml, then each root
// requirements*.txt in name order, keyed by normalised distribution name;
// the first declaration of a name wins.
func pythonDeclarations(repoRoot string) (map[string]pyDecl, error) {
	files := []string{"pyproject.toml"}
	reqs, err := filepath.Glob(filepath.Join(repoRoot, "requirements*.txt"))
	if err != nil {
		return nil, err
	}
	for _, r := range reqs {
		files = append(files, filepath.Base(r))
	}
	sort.Strings(files[1:])
	out := map[string]pyDecl{}
	for _, f := range files {
		src, err := repoReader(repoRoot)(f)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", f, err)
		}
		// The manifest parser knows two requirements file names; any other
		// requirements*.txt is read as the one its name is closer to.
		as := f
		if strings.HasPrefix(f, "requirements") {
			as = "requirements.txt"
			if strings.Contains(f, "dev") {
				as = "requirements-dev.txt"
			}
		}
		m, ok := manifest.Parse(as, src)
		if !ok {
			continue
		}
		for _, d := range m.Dependencies {
			n := pyNormalize(d.Name)
			if _, dup := out[n]; !dup {
				out[n] = pyDecl{dep: d, manifest: f}
			}
		}
	}
	return out, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var (
	pySeparators = regexp.MustCompile(`[-_.]+`)
	pyIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// pyNormalize is PEP 503 name normalisation.
func pyNormalize(name string) string {
	return pySeparators.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-")
}

// samePyVersion compares two versions as PEP 440 spells them, ignoring case
// and a leading "v".
func samePyVersion(a, b string) bool {
	norm := func(s string) string { return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "v") }
	return norm(a) == norm(b)
}

// sitePackages finds the active virtualenv's site-packages: $VIRTUAL_ENV,
// else .venv or venv in the repository. Where a virtualenv holds more than
// one Python's (lib/python3.11 and lib/python3.12), the newest is taken.
func sitePackages(repoRoot string, env []string) (dir, why string) {
	if env == nil {
		env = os.Environ()
	}
	var venvs []string
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, "VIRTUAL_ENV") && v != "" {
			venvs = append(venvs, v)
		}
	}
	venvs = append(venvs, filepath.Join(repoRoot, ".venv"), filepath.Join(repoRoot, "venv"))
	for _, venv := range venvs {
		if !isFile(filepath.Join(venv, "pyvenv.cfg")) {
			continue
		}
		if win := filepath.Join(venv, "Lib", "site-packages"); isDir(win) {
			return win, ""
		}
		matches, _ := filepath.Glob(filepath.Join(venv, "lib", "*", "site-packages"))
		sort.Slice(matches, func(i, j int) bool { return pyVersionLess(matches[i], matches[j]) })
		if len(matches) > 0 {
			return matches[len(matches)-1], ""
		}
	}
	return "", "no virtualenv is active ($VIRTUAL_ENV is unset) and the repository has no .venv or venv"
}

var pyLibVersion = regexp.MustCompile(`(\d+)\.(\d+)`)

// pyVersionLess orders lib/python3.9 before lib/python3.12.
func pyVersionLess(a, b string) bool {
	va, vb := pyLibVersion.FindStringSubmatch(filepath.Base(filepath.Dir(a))), pyLibVersion.FindStringSubmatch(filepath.Base(filepath.Dir(b)))
	if va != nil && vb != nil {
		for i := 1; i <= 2; i++ {
			x, _ := strconv.Atoi(va[i])
			y, _ := strconv.Atoi(vb[i])
			if x != y {
				return x < y
			}
		}
	}
	return a < b
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func isFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// pyDist is one installed distribution.
type pyDist struct {
	name, version string
	// tops are the top-level modules it provides.
	tops []string
}

// installedDists reads every *.dist-info in site-packages: each
// distribution's name and version from METADATA, and the top-level modules
// it provides from top_level.txt, else from the paths RECORD lists.
// providers maps a top-level module to the normalised names that provide
// it, sorted.
func installedDists(site string) (dists map[string]pyDist, providers map[string][]string) {
	dists, providers = map[string]pyDist{}, map[string][]string{}
	entries, err := os.ReadDir(site)
	if err != nil {
		return dists, providers
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasSuffix(e.Name(), ".dist-info") {
			continue
		}
		info := filepath.Join(site, e.Name())
		d, ok := readDistInfo(info)
		if !ok {
			continue
		}
		n := pyNormalize(d.name)
		if _, dup := dists[n]; dup {
			continue
		}
		dists[n] = d
		for _, t := range d.tops {
			providers[t] = append(providers[t], n)
		}
	}
	for t := range providers {
		sort.Strings(providers[t])
	}
	return dists, providers
}

// maxDistInfoBytes bounds METADATA, top_level.txt and RECORD.
const maxDistInfoBytes = 4 << 20

func readDistInfo(dir string) (pyDist, bool) {
	var d pyDist
	meta, _, err := security.ReadFileContained(dir, "METADATA", security.WithMaxBytes(maxDistInfoBytes))
	if err != nil {
		return d, false
	}
	sc := bufio.NewScanner(bytes.NewReader(meta))
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			break // the headers end at the first blank line
		}
		if v, ok := strings.CutPrefix(line, "Name:"); ok && d.name == "" {
			d.name = strings.TrimSpace(v)
		}
		if v, ok := strings.CutPrefix(line, "Version:"); ok && d.version == "" {
			d.version = strings.TrimSpace(v)
		}
	}
	if d.name == "" || d.version == "" {
		return d, false
	}
	tops := map[string]bool{}
	if tl, _, err := security.ReadFileContained(dir, "top_level.txt", security.WithMaxBytes(maxDistInfoBytes)); err == nil {
		for _, l := range strings.Split(string(tl), "\n") {
			if l = strings.TrimSpace(l); pyIdentifier.MatchString(l) {
				tops[l] = true
			}
		}
	} else if rec, _, err := security.ReadFileContained(dir, "RECORD", security.WithMaxBytes(maxDistInfoBytes)); err == nil {
		for _, l := range strings.Split(string(rec), "\n") {
			p, _, _ := strings.Cut(strings.TrimSpace(l), ",")
			first, rest, nested := strings.Cut(p, "/")
			switch {
			case nested && rest != "" && pyIdentifier.MatchString(first):
				tops[first] = true
			case !nested && (strings.HasSuffix(first, ".py") || strings.HasSuffix(first, ".pyi")):
				if stem := strings.TrimSuffix(strings.TrimSuffix(first, ".pyi"), ".py"); pyIdentifier.MatchString(stem) {
					tops[stem] = true
				}
			}
		}
	}
	for t := range tops {
		if t != "__pycache__" {
			d.tops = append(d.tops, t)
		}
	}
	sort.Strings(d.tops)
	return d, true
}

// readPythonPackage reads an installed Python package's public
// declarations: a one-module package's file, or every module of a package
// directory except private (_name) and test modules and __pycache__. Where
// a module has a .pyi stub beside its .py, only the stub is read: it states
// the types the source leaves out.
func readPythonPackage(ctx context.Context, reg parse.Registry, c Candidate) ([]Symbol, int, error) {
	files := append([]string(nil), c.Files...)
	prefix := ""
	if len(files) == 0 {
		prefix = c.ImportPath
		stubs := map[string]bool{}
		var sources []string
		err := filepath.WalkDir(c.Dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := d.Name()
			if d.IsDir() {
				if p != c.Dir && (name == "__pycache__" || name == "tests" || name == "test" ||
					strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || (strings.HasPrefix(name, "_") && !strings.HasPrefix(name, "__init__.")) {
				return nil
			}
			rel, err := filepath.Rel(c.Dir, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			switch {
			case strings.HasSuffix(name, ".pyi"):
				stubs[strings.TrimSuffix(rel, ".pyi")] = true
				files = append(files, rel)
			case strings.HasSuffix(name, ".py"):
				sources = append(sources, rel)
			}
			return nil
		})
		if err != nil {
			return nil, 0, fmt.Errorf("read %s: %w", c.ImportPath, err)
		}
		for _, s := range sources {
			if !stubs[strings.TrimSuffix(s, ".py")] {
				files = append(files, s)
			}
		}
	}
	sort.Strings(files)
	skipped := 0
	if len(files) > maxPackageFiles {
		skipped, files = len(files)-maxPackageFiles, files[:maxPackageFiles]
	}
	var out []Symbol
	for _, rel := range files {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		syms, ok := readSourceFile(ctx, reg, c.Dir, filepath.FromSlash(rel), path.Join(prefix, rel), pythonDialect)
		if !ok {
			skipped++
			continue
		}
		out = append(out, syms...)
	}
	return dedupe(out), skipped, nil
}

// pyPublic reports a name a module's user is meant to reach: no leading
// underscore, or a dunder (__init__, __call__, __version__).
func pyPublic(name string) bool {
	if !strings.HasPrefix(name, "_") {
		return name != ""
	}
	return len(name) > 4 && strings.HasPrefix(name, "__") && strings.HasSuffix(name, "__")
}

var pythonDialect = dialect{
	keep: func(_ any, _ []string, s model.Symbol, container string) bool {
		if !pyPublic(s.Name) {
			return false
		}
		if container == "" {
			return true
		}
		for _, part := range strings.Split(container, ".") {
			if !pyPublic(part) {
				return false
			}
		}
		return true
	},
	tidy:         tidyPython,
	docBelow:     true,
	hashComments: true,
}

// tidyPython drops the ":" or ": ..." a def or class line ends with, which
// is syntax rather than signature.
func tidyPython(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "def ") || strings.HasPrefix(s, "async def ") || strings.HasPrefix(s, "class ") {
		s = strings.TrimSuffix(s, "...")
		s = strings.TrimSpace(s)
		s = strings.TrimSuffix(s, ":")
	}
	return strings.TrimSpace(s)
}

// cutHashComment cuts s at a "#" outside a string literal.
func cutHashComment(s string) string {
	var quote rune
	for i, r := range s {
		switch {
		case quote != 0:
			if r == quote && (i == 0 || s[i-1] != '\\') {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
		case r == '#':
			return s[:i]
		}
	}
	return s
}

// docstringBelow is the first line of the docstring that opens the body of
// the def or class declared at line start (1-based).
func docstringBelow(lines []string, start int) string {
	i := start - 1
	if i < 0 || i >= len(lines) {
		return ""
	}
	head := strings.TrimSpace(lines[i])
	if !strings.HasPrefix(head, "def ") && !strings.HasPrefix(head, "async def ") && !strings.HasPrefix(head, "class ") {
		return ""
	}
	// The body starts after the line the header's ":" ends.
	for n := 0; ; i, n = i+1, n+1 {
		if i >= len(lines) || n >= maxDeclLines {
			return ""
		}
		t := strings.TrimSpace(cutHashComment(lines[i]))
		if strings.HasSuffix(t, ":") {
			break
		}
		if strings.HasSuffix(t, "...") {
			return "" // a one-line stub body has no docstring
		}
	}
	for i++; i < len(lines) && i < start+maxDocBlockLines; i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		for _, p := range []string{"r", "u", "R", "U"} {
			if strings.HasPrefix(t, p+`"""`) || strings.HasPrefix(t, p+`'''`) {
				t = t[1:]
			}
		}
		var q string
		switch {
		case strings.HasPrefix(t, `"""`):
			q = `"""`
		case strings.HasPrefix(t, `'''`):
			q = `'''`
		default:
			return ""
		}
		t = strings.TrimSpace(strings.TrimPrefix(t, q))
		if t == "" && i+1 < len(lines) {
			t = strings.TrimSpace(lines[i+1])
		}
		t = strings.TrimSpace(strings.TrimSuffix(t, q))
		if utf8.RuneCountInString(t) > maxDeclChars {
			t = string([]rune(t)[:maxDeclChars-1]) + "…"
		}
		clean, _ := security.Redact(t)
		return clean
	}
	return ""
}
