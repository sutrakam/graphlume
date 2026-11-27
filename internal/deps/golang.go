package deps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	manifest "github.com/satyendrakumarsingh/graphlume/internal/analyze/deps"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// GoOptions configures SelectGo.
type GoOptions struct {
	// GoCommand is the go binary; empty finds "go" on PATH.
	GoCommand string
	// Env is the environment the go command starts from; nil is this
	// process's. The settings that keep it offline are forced on top.
	Env []string
}

// goOffline is forced over the caller's environment for every go command
// this package runs. GOPROXY=off, GOVCS=*:off and GOSUMDB=off leave the
// go command no source to fetch a module, its checksum or its code from;
// GOTOOLCHAIN=local stops it switching to (and downloading) another
// toolchain a go.mod asks for; GOFLAGS=-mod=mod makes it read the module
// cache even where a vendor directory exists; GOWORK=off keeps a go.work
// outside the repository from changing what is pinned.
var goOffline = []string{
	"GOFLAGS=-mod=mod",
	"GOPROXY=off",
	"GOTOOLCHAIN=local",
	"GOSUMDB=off",
	"GOVCS=*:off",
	"GOWORK=off",
	"GO111MODULE=on",
}

func offlineEnv(base []string) []string {
	if base == nil {
		base = os.Environ()
	}
	forced := map[string]bool{}
	for _, kv := range goOffline {
		k, _, _ := strings.Cut(kv, "=")
		forced[k] = true
	}
	out := make([]string, 0, len(base)+len(goOffline))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		// Upper-cased because Windows environment names ignore case.
		if forced[strings.ToUpper(k)] {
			continue
		}
		out = append(out, kv)
	}
	return append(out, goOffline...)
}

// maxGoModBytes bounds go.mod, which arrives with the repository.
const maxGoModBytes = 2 << 20

// goListTimeout bounds one go command. Listing modules from the cache takes
// well under a second; a go command that runs longer is stuck.
const goListTimeout = time.Minute

// maxGoListOutput bounds what a go command may print.
const maxGoListOutput = 16 << 20

// SelectGo chooses the Go packages to index for the repository at repoRoot:
// each import in imports that belongs to a module its go.mod requires
// without `// indirect`, located in the module cache at the pinned version.
//
// The standard library and the repository's own packages are not
// dependencies and are left out silently; an import nothing pins, or one
// whose module is pinned only as indirect, is listed in Excluded. A package
// the cache does not hold is listed in Missing. A repository with no go.mod
// selects nothing.
func SelectGo(ctx context.Context, repoRoot string, imports []string, opts GoOptions) (Selection, error) {
	var sel Selection
	src, _, err := security.ReadFileContained(repoRoot, "go.mod", security.WithMaxBytes(maxGoModBytes))
	if errors.Is(err, fs.ErrNotExist) {
		return sel, nil
	}
	if err != nil {
		return sel, fmt.Errorf("read go.mod: %w", err)
	}
	mf, ok := manifest.Parse("go.mod", src)
	if !ok {
		return sel, nil
	}

	pins := map[string]manifest.Dependency{}
	for _, d := range mf.Dependencies {
		pins[d.Name] = d
	}
	byModule := map[string][]string{}
	for _, imp := range sortedUnique(imports) {
		if isGoStd(imp) || within(imp, mf.Module) {
			continue
		}
		pin, ok := longestPin(pins, imp)
		switch {
		case !ok:
			sel.Excluded = append(sel.Excluded, Excluded{Ecosystem: EcosystemGo, ImportPath: imp, Reason: "imported but not pinned in go.mod"})
		case pin.Indirect:
			sel.Excluded = append(sel.Excluded, Excluded{Ecosystem: EcosystemGo, ImportPath: imp,
				Reason: "its module " + pin.Name + " is pinned only as // indirect in go.mod"})
		default:
			byModule[pin.Name] = append(byModule[pin.Name], imp)
		}
	}
	if len(byModule) == 0 {
		return sel, nil
	}
	modules := make([]string, 0, len(byModule))
	for m := range byModule {
		modules = append(modules, m)
	}
	sort.Strings(modules)

	located := locateGoModules(ctx, repoRoot, src, modules, opts)
	for _, mod := range modules {
		loc := located[mod]
		version := loc.version
		if version == "" {
			version = pins[mod].Version
		}
		for _, imp := range byModule[mod] {
			if loc.dir == "" {
				sel.Missing = append(sel.Missing, Missing{Ecosystem: EcosystemGo, ImportPath: imp, Module: mod,
					Version: version, Reason: "not available locally: " + loc.reason})
				continue
			}
			dir := filepath.Join(loc.dir, filepath.FromSlash(strings.TrimPrefix(strings.TrimPrefix(imp, mod), "/")))
			if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
				sel.Missing = append(sel.Missing, Missing{Ecosystem: EcosystemGo, ImportPath: imp, Module: mod,
					Version: version, Reason: "module " + mod + "@" + version + " has no package " + imp})
				continue
			}
			sel.Candidates = append(sel.Candidates, Candidate{Ecosystem: EcosystemGo, ImportPath: imp,
				Module: mod, Version: version, Dir: dir})
		}
	}
	return sel, nil
}

func sortedUnique(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	n := 0
	for i, s := range out {
		if s == "" || (i > 0 && s == out[i-1]) {
			continue
		}
		out[n] = s
		n++
	}
	return out[:n]
}

// isGoStd reports a standard-library import: its first element has no dot.
func isGoStd(imp string) bool {
	first, _, _ := strings.Cut(imp, "/")
	return !strings.Contains(first, ".")
}

// within reports whether import path p is module m or below it.
func within(p, m string) bool {
	return m != "" && (p == m || strings.HasPrefix(p, m+"/"))
}

// longestPin finds the required module an import belongs to: the longest
// module path it is under, direct or not, so that an import inside a nested
// module pinned as indirect is not credited to its direct parent.
func longestPin(pins map[string]manifest.Dependency, imp string) (manifest.Dependency, bool) {
	for p := imp; p != "." && p != "/" && p != ""; p = path.Dir(p) {
		if d, ok := pins[p]; ok {
			return d, true
		}
	}
	return manifest.Dependency{}, false
}

// goModule is one record of `go list -m -json`.
type goModule struct {
	Path    string
	Version string
	Dir     string
	Replace *goModule
}

// goLocation is where a module's source is, or why it is not available.
type goLocation struct {
	version string
	dir     string
	reason  string
}

// locateGoModules asks the go command, offline, where the module cache holds
// each module at the version the build list selects. It runs against a
// temporary copy of go.mod, so whatever the go command would add to go.mod
// or go.sum lands in a directory that is then deleted. Only a directory
// inside the module cache is accepted: a module replaced by a local
// directory is not a cached dependency.
func locateGoModules(ctx context.Context, repoRoot string, gomod []byte, modules []string, opts GoOptions) map[string]goLocation {
	out := make(map[string]goLocation, len(modules))
	fail := func(reason string) map[string]goLocation {
		for _, m := range modules {
			out[m] = goLocation{reason: reason}
		}
		return out
	}
	goBin := opts.GoCommand
	if goBin == "" {
		goBin = "go"
	}
	goBin, err := exec.LookPath(goBin)
	if err != nil {
		return fail("there is no go command to read the module cache with")
	}
	tmp, err := os.MkdirTemp("", "graphlume-deps-")
	if err != nil {
		return fail("cannot make a scratch go.mod: " + err.Error())
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	env := offlineEnv(opts.Env)
	envOut, err := runGo(ctx, goBin, tmp, env, "env", "GOMODCACHE", "GOVERSION")
	vars := strings.Split(strings.TrimSpace(string(envOut)), "\n")
	if err != nil || len(vars) != 2 || strings.TrimSpace(vars[0]) == "" {
		return fail("the go command does not name a module cache")
	}
	cache := strings.TrimSpace(vars[0])
	modfile := filepath.Join(tmp, "go.mod")
	if err := os.WriteFile(modfile, fitGoDirective(gomod, strings.TrimSpace(vars[1])), 0o600); err != nil {
		return fail("cannot make a scratch go.mod: " + err.Error())
	}
	listOut, err := runGo(ctx, goBin, repoRoot, env, append([]string{"list", "-modfile=" + modfile, "-m", "-e", "-json"}, modules...)...)
	if err != nil && len(listOut) == 0 {
		return fail("go list could not read the build list: " + err.Error())
	}
	dec := json.NewDecoder(bytes.NewReader(listOut))
	for {
		var m goModule
		if err := dec.Decode(&m); err != nil {
			break
		}
		loc := goLocation{version: m.Version, dir: m.Dir}
		if m.Replace != nil {
			if m.Replace.Version != "" {
				loc.version = m.Version + " => " + m.Replace.Path + " " + m.Replace.Version
			} else {
				loc.reason = "replaced by the local directory " + m.Replace.Path + ", which is not a cached dependency"
				loc.dir = ""
			}
		}
		switch {
		case loc.reason != "":
		case loc.dir == "":
			loc.reason = "not in the module cache, and GraphLume never downloads it"
		case !inDir(cache, loc.dir):
			loc.reason = "its directory is outside the module cache"
			loc.dir = ""
		}
		out[m.Path] = loc
	}
	for _, m := range modules {
		if _, ok := out[m]; !ok {
			out[m] = goLocation{reason: "go list did not report it"}
		}
	}
	return out
}

// fitGoDirective lowers the scratch go.mod's go directive to the local
// toolchain's version, and drops its toolchain line, when the repository asks
// for a newer Go than the go command on PATH. With GOTOOLCHAIN=local that go
// command refuses such a go.mod outright instead of switching toolchains,
// which is what keeps it from downloading one; listing the module graph
// needs only the require lines, which are kept as they are. local is
// GOVERSION ("go1.24.2"); an unreadable one leaves go.mod as it is.
func fitGoDirective(gomod []byte, local string) []byte {
	have, ok := goVersionParts(strings.TrimPrefix(local, "go"))
	if !ok {
		return gomod
	}
	lines := strings.Split(string(gomod), "\n")
	want := []int(nil)
	for _, l := range lines {
		if f := strings.Fields(l); len(f) == 2 && f[0] == "go" {
			want, _ = goVersionParts(f[1])
		}
	}
	if want == nil || !versionLess(have, want) {
		return gomod
	}
	out := lines[:0]
	for _, l := range lines {
		f := strings.Fields(l)
		switch {
		case len(f) == 2 && f[0] == "go":
			out = append(out, "go "+strings.TrimPrefix(local, "go"))
		case len(f) == 2 && f[0] == "toolchain":
		default:
			out = append(out, l)
		}
	}
	return []byte(strings.Join(out, "\n"))
}

// goVersionParts reads "1.24.2", "1.24" or "1.24rc1" as its numbers.
func goVersionParts(v string) ([]int, bool) {
	if i := strings.IndexAny(v, "abcdefghijklmnopqrstuvwxyz-+ "); i >= 0 {
		v = v[:i]
	}
	var out []int
	for _, p := range strings.Split(v, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, len(out) >= 2
}

func versionLess(a, b []int) bool {
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// runGo runs one go command, bounded in time and output. The error carries
// the first lines of what it printed to stderr.
func runGo(ctx context.Context, goBin, dir string, env []string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, goListTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, goBin, args...)
	cmd.Dir = dir
	cmd.Env = env
	stdout := &capped{max: maxGoListOutput}
	stderr := &capped{max: 64 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	if err != nil {
		if msg := firstLines(stderr.buf.String(), 3); msg != "" {
			err = fmt.Errorf("%w: %s", err, msg)
		}
	}
	if stdout.over {
		return nil, fmt.Errorf("go %s printed more than %d bytes", args[0], maxGoListOutput)
	}
	return stdout.buf.Bytes(), err
}

// firstLines joins the first n non-empty lines of s: a go command's error
// often names the file on one line and the problem on the next.
func firstLines(s string, n int) string {
	var keep []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" && len(keep) < n {
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, " ")
}

// capped keeps the first max bytes written to it and notes any excess.
type capped struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	room := c.max - c.buf.Len()
	if len(p) > room {
		c.over = true
		if room > 0 {
			c.buf.Write(p[:room])
		}
		return len(p), nil
	}
	return c.buf.Write(p)
}

// inDir reports whether p is root or inside it, after resolving symlinks in
// both (a module cache under /tmp is under /private/tmp on macOS).
func inDir(root, p string) bool {
	resolve := func(s string) string {
		if r, err := filepath.EvalSymlinks(s); err == nil {
			return r
		}
		return filepath.Clean(s)
	}
	rel, err := filepath.Rel(resolve(root), resolve(p))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
