// Package monorepo reads a monorepo's workspace manifests to decide which of
// its members a sparse index covers: the roots a person works in, plus every
// member those roots depend on inside the repository.
//
// # What it reads, and what it never does
//
// go.work and each used module's go.mod; pnpm-workspace.yaml and each
// package's package.json; a Maven reactor's pom.xml <modules>, recursively;
// and Bazel BUILD and BUILD.bazel files for their "//package" labels. Every
// file is read as text, by this package's own parsers. Nothing is executed:
// no go, pnpm, mvn or bazel runs, so a hostile manifest can only describe a
// dependency, never cause one to be fetched or built.
//
// Every path a manifest names is repository content, so it is held inside
// the repository: a "use ../../elsewhere" or a module outside the root is
// ignored, every read goes through an os.Root so a symlink cannot lead out,
// and each manifest is read up to MaxManifestBytes.
//
// # What a scope is
//
// The members in scope are the roots' own members and, transitively, every
// member one of them depends on: a Go module it requires (or replaces with a
// local path), a pnpm package it lists in any dependency block, a Maven
// module it declares as a dependency, a Bazel package one of its labels
// names. Every other member is excluded, unless it contains or sits inside
// something in scope: excluding services/ would take services/orders with it,
// and a member's own subdirectory is part of that member.
//
// Files that belong to no member (the root's tooling, shared configuration)
// are not touched: the scope only adds exclusions.
package monorepo

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/globmatch"
	"gopkg.in/yaml.v3"
)

// MaxManifestBytes bounds one manifest read. A larger file is read up to
// this size: workspace manifests are small, and a huge one is not a reason
// to spend memory.
const MaxManifestBytes = 1 << 20

// MaxManifestGlobs bounds the globs one manifest may list. Every listed
// directory is matched against every glob, so the count is a multiplier on
// the walk; a manifest over the limit declares no members, and says so.
const MaxManifestGlobs = 256

// maxBazelPackages bounds how many BUILD files are read, and maxWalkDirs how
// many directories are listed looking for them and for pnpm packages.
const (
	maxBazelPackages = 20000
	maxWalkDirs      = 200000
)

// Ecosystem names the manifest a member was found through.
type Ecosystem string

const (
	// Go is a module a go.work uses.
	Go Ecosystem = "go"
	// PNPM is a package pnpm-workspace.yaml's globs reach.
	PNPM Ecosystem = "pnpm"
	// Maven is a module of the root pom.xml's reactor.
	Maven Ecosystem = "maven"
	// Bazel is a package: a directory with a BUILD or BUILD.bazel file.
	Bazel Ecosystem = "bazel"
)

// Member is one workspace member: a Go module, a pnpm package, a Maven
// module or a Bazel package.
type Member struct {
	Ecosystem Ecosystem `json:"ecosystem"`
	// Dir is the member's directory, repository-relative with forward
	// slashes; "." for the root.
	Dir string `json:"dir"`
	// Name is what other members depend on it by: a module path, a package
	// name, groupId:artifactId, or "//dir" for Bazel.
	Name string `json:"name"`
	// Deps are the names this member depends on, sorted. Most are outside
	// the repository; only the ones naming a member matter.
	Deps []string `json:"deps,omitempty"`
}

// Scope is what a sparse index covers.
type Scope struct {
	// Roots are the directories asked for, cleaned.
	Roots []string `json:"roots"`
	// Members are every member the manifests declare, sorted by directory.
	Members []Member `json:"members"`
	// InScope are the members the roots reach, sorted by directory.
	InScope []Member `json:"in_scope"`
	// Exclude are the directories of the members out of scope, as index
	// exclude globs ("services/billing/**"), sorted.
	Exclude []string `json:"exclude"`
	// Manifests are the files read, sorted.
	Manifests []string `json:"manifests"`
	// Problems are manifests that could not be parsed, one sentence each,
	// sorted. Such a manifest declares nothing, so the index is narrowed
	// less than it might have been, never more.
	Problems []string `json:"problems,omitempty"`
}

// ErrOutsideRoot is a root that is absolute or climbs out of the repository.
var ErrOutsideRoot = errors.New("workspace root must be a path inside the repository")

// CleanRoot is a workspace root as a repository-relative directory, or
// ErrOutsideRoot.
func CleanRoot(r string) (string, error) {
	p := strings.ReplaceAll(strings.TrimSpace(r), `\`, "/")
	if p == "" || strings.HasPrefix(p, "/") || (len(p) >= 2 && p[1] == ':') {
		return "", fmt.Errorf("%w: %q", ErrOutsideRoot, r)
	}
	p = path.Clean(p)
	if p == ".." || strings.HasPrefix(p, "../") {
		return "", fmt.Errorf("%w: %q", ErrOutsideRoot, r)
	}
	return p, nil
}

// Resolve reads repo's workspace manifests and returns the scope reached
// from roots. A root need not be a member: one inside a member brings that
// member in, and one above several brings them all. A cancelled ctx stops
// the walk, and Resolve returns its error.
func Resolve(ctx context.Context, repo string, roots []string) (Scope, error) {
	if err := ctx.Err(); err != nil {
		return Scope{}, err
	}
	if len(roots) == 0 {
		return Scope{}, errors.New("workspace: no roots")
	}
	root, err := os.OpenRoot(repo)
	if err != nil {
		return Scope{}, fmt.Errorf("workspace: %w", err)
	}
	defer func() { _ = root.Close() }()
	rd := &reader{ctx: ctx, root: root, read: map[string]bool{}}

	var sc Scope
	seen := map[string]bool{}
	for _, r := range roots {
		c, err := CleanRoot(r)
		if err != nil {
			return Scope{}, err
		}
		if !seen[c] {
			seen[c] = true
			sc.Roots = append(sc.Roots, c)
		}
	}
	sort.Strings(sc.Roots)

	var members []Member
	for _, find := range []func() ([]Member, error){rd.goWork, rd.pnpm, rd.maven, rd.bazel} {
		ms, err := find()
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			return Scope{}, err
		}
		members = append(members, ms...)
	}
	sort.Slice(members, func(i, j int) bool {
		if members[i].Dir != members[j].Dir {
			return members[i].Dir < members[j].Dir
		}
		if members[i].Ecosystem != members[j].Ecosystem {
			return members[i].Ecosystem < members[j].Ecosystem
		}
		return members[i].Name < members[j].Name
	})
	sc.Members = members
	for p := range rd.read {
		sc.Manifests = append(sc.Manifests, p)
	}
	sort.Strings(sc.Manifests)
	sc.Problems = append(sc.Problems, rd.problems...)
	sort.Strings(sc.Problems)

	in := reach(members, sc.Roots)
	keep := append([]string(nil), sc.Roots...)
	for i, m := range members {
		if in[i] {
			sc.InScope = append(sc.InScope, m)
			keep = append(keep, m.Dir)
		}
	}
	excluded := map[string]bool{}
	for i, m := range members {
		if in[i] || m.Dir == "." || excluded[m.Dir] || related(m.Dir, keep) {
			continue
		}
		excluded[m.Dir] = true
		sc.Exclude = append(sc.Exclude, m.Dir+"/**")
	}
	sort.Strings(sc.Exclude)
	return sc, nil
}

// reach marks the members the roots seed and, transitively, every member a
// marked one depends on within its ecosystem.
func reach(members []Member, roots []string) []bool {
	in := make([]bool, len(members))
	byName := map[Ecosystem]map[string][]int{}
	for i, m := range members {
		if byName[m.Ecosystem] == nil {
			byName[m.Ecosystem] = map[string][]int{}
		}
		byName[m.Ecosystem][m.Name] = append(byName[m.Ecosystem][m.Name], i)
	}
	var queue []int
	mark := func(i int) {
		if !in[i] {
			in[i] = true
			queue = append(queue, i)
		}
	}
	for _, r := range roots {
		// The member a root is in (the deepest of each ecosystem), and every
		// member under it.
		deepest := map[Ecosystem]int{}
		for i, m := range members {
			switch {
			case within(m.Dir, r):
				mark(i)
			case within(r, m.Dir) && m.Dir != ".":
				if j, ok := deepest[m.Ecosystem]; !ok || len(m.Dir) > len(members[j].Dir) {
					deepest[m.Ecosystem] = i
				}
			}
		}
		eco := make([]string, 0, len(deepest))
		for e := range deepest {
			eco = append(eco, string(e))
		}
		sort.Strings(eco)
		for _, e := range eco {
			mark(deepest[Ecosystem(e)])
		}
	}
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		m := members[i]
		for _, d := range m.Deps {
			for _, j := range byName[m.Ecosystem][d] {
				mark(j)
			}
		}
	}
	return in
}

// within reports whether dir is base or inside it.
func within(dir, base string) bool {
	return base == "." || dir == base || strings.HasPrefix(dir, base+"/")
}

// related reports whether dir contains, or sits inside, one of keep.
func related(dir string, keep []string) bool {
	for _, k := range keep {
		if within(dir, k) || within(k, dir) {
			return true
		}
	}
	return false
}

// reader reads manifests inside one repository, through an os.Root: a path
// or symlink that leads out of the repository is refused by the file system
// layer, not by a prefix check that could be raced.
type reader struct {
	// ctx stops the walk and the per-directory reads when cancelled.
	ctx  context.Context
	root *os.Root
	// read records every manifest read, repository-relative.
	read map[string]bool
	// problems are the manifests that did not parse.
	problems []string
	// listed caches dirs: pnpm and Bazel both need it.
	listed []string
}

// problem records a manifest that did not parse.
func (r *reader) problem(rel string, err error) {
	r.problems = append(r.problems, fmt.Sprintf("%s does not parse (%v), so it declares no members", rel, err))
}

// file reads rel, a repository-relative path, if it is a regular file inside
// the repository. A missing or refused file is (nil, nil): a manifest that is
// not there declares nothing.
func (r *reader) file(rel string) ([]byte, error) {
	clean, err := CleanRoot(rel)
	if err != nil {
		return nil, nil
	}
	f, err := r.root.Open(clean)
	if err != nil {
		return nil, nil
	}
	defer func() { _ = f.Close() }()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, nil
	}
	b, err := io.ReadAll(io.LimitReader(f, MaxManifestBytes))
	if err != nil {
		return nil, fmt.Errorf("workspace: read %s: %w", clean, err)
	}
	r.read[clean] = true
	return b, nil
}

// dirs lists every directory of the repository, repository-relative and
// sorted, skipping hidden directories, node_modules and Bazel's output
// links, up to maxWalkDirs. Symlinked directories are not followed.
func (r *reader) dirs() []string {
	if r.listed != nil {
		return r.listed
	}
	fsys := r.root.FS()
	var out []string
	var walk func(rel string)
	walk = func(rel string) {
		if len(out) >= maxWalkDirs || r.ctx.Err() != nil {
			return
		}
		out = append(out, rel)
		entries, err := iofs.ReadDir(fsys, rel)
		if err != nil {
			return
		}
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() || strings.HasPrefix(name, ".") || name == "node_modules" ||
				strings.HasPrefix(name, "bazel-") {
				continue
			}
			walk(path.Join(rel, name))
		}
	}
	walk(".")
	sort.Strings(out)
	r.listed = out
	return out
}

// ---------------------------------------------------------------- Go

func (r *reader) goWork() ([]Member, error) {
	work, err := r.file("go.work")
	if err != nil || work == nil {
		return nil, err
	}
	var out []Member
	for _, dir := range goDirectives(work, "use") {
		d, err := CleanRoot(dir)
		if err != nil {
			continue
		}
		mod, err := r.file(path.Join(d, "go.mod"))
		if err != nil {
			return nil, err
		}
		if mod == nil {
			continue
		}
		m := Member{Ecosystem: Go, Dir: d}
		if names := goDirectives(mod, "module"); len(names) > 0 {
			m.Name = names[0]
		}
		deps := map[string]bool{}
		for _, req := range goDirectives(mod, "require") {
			deps[req] = true
		}
		// A replace with a local path makes the replaced module this
		// member's dependency whatever version it requires.
		for _, rep := range goReplaces(mod) {
			deps[rep] = true
		}
		m.Deps = sortedKeys(deps)
		if m.Name != "" {
			out = append(out, m)
		}
	}
	return out, nil
}

// goDirectives returns the first field of every line of a directive, in its
// single-line and block forms, with // comments removed.
func goDirectives(src []byte, directive string) []string {
	var out []string
	block := false
	sc := bufio.NewScanner(bytes.NewReader(src))
	sc.Buffer(make([]byte, 64<<10), MaxManifestBytes)
	for sc.Scan() {
		line := sc.Text()
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if block {
			if f[0] == ")" {
				block = false
				continue
			}
			out = append(out, unquote(f[0]))
			continue
		}
		if f[0] != directive || len(f) < 2 {
			continue
		}
		if f[1] == "(" {
			block = true
			continue
		}
		out = append(out, unquote(f[1]))
	}
	return out
}

// goReplaces returns the modules a go.mod replaces with a local directory.
func goReplaces(src []byte) []string {
	var out []string
	block := false
	sc := bufio.NewScanner(bytes.NewReader(src))
	sc.Buffer(make([]byte, 64<<10), MaxManifestBytes)
	for sc.Scan() {
		line := sc.Text()
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		switch {
		case block && f[0] == ")":
			block = false
			continue
		case !block && f[0] == "replace" && len(f) >= 2 && f[1] == "(":
			block = true
			continue
		case !block && f[0] == "replace":
			f = f[1:]
		case !block:
			continue
		}
		arrow := -1
		for i, x := range f {
			if x == "=>" {
				arrow = i
			}
		}
		if arrow < 1 || arrow+1 >= len(f) {
			continue
		}
		target := unquote(f[arrow+1])
		if strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../") {
			out = append(out, unquote(f[0]))
		}
	}
	return out
}

func unquote(s string) string { return strings.Trim(s, "\"`") }

// ---------------------------------------------------------------- pnpm

func (r *reader) pnpm() ([]Member, error) {
	src, err := r.file("pnpm-workspace.yaml")
	if err != nil || src == nil {
		return nil, err
	}
	var ws struct {
		Packages []string `yaml:"packages"`
	}
	if err := yaml.Unmarshal(src, &ws); err != nil {
		r.problem("pnpm-workspace.yaml", err)
		return nil, nil
	}
	if len(ws.Packages) > MaxManifestGlobs {
		r.problem("pnpm-workspace.yaml", fmt.Errorf("it lists %d globs, more than the %d allowed", len(ws.Packages), MaxManifestGlobs))
		return nil, nil
	}
	var include, exclude []string
	for _, g := range ws.Packages {
		g = strings.TrimSuffix(strings.TrimSpace(g), "/")
		if strings.HasPrefix(g, "!") {
			exclude = append(exclude, strings.TrimPrefix(g, "!"))
		} else if g != "" {
			include = append(include, g)
		}
	}
	var out []Member
	for _, d := range r.dirs() {
		if err := r.ctx.Err(); err != nil {
			return nil, err
		}
		if !matchAny(include, d) || matchAny(exclude, d) {
			continue
		}
		pkg, err := r.file(path.Join(d, "package.json"))
		if err != nil {
			return nil, err
		}
		if pkg == nil {
			continue
		}
		var pj struct {
			Name                 string            `json:"name"`
			Dependencies         map[string]string `json:"dependencies"`
			DevDependencies      map[string]string `json:"devDependencies"`
			PeerDependencies     map[string]string `json:"peerDependencies"`
			OptionalDependencies map[string]string `json:"optionalDependencies"`
		}
		if err := json.Unmarshal(pkg, &pj); err != nil {
			r.problem(path.Join(d, "package.json"), err)
			continue
		}
		if pj.Name == "" {
			continue
		}
		deps := map[string]bool{}
		for _, block := range []map[string]string{pj.Dependencies, pj.DevDependencies, pj.PeerDependencies, pj.OptionalDependencies} {
			for name := range block {
				deps[name] = true
			}
		}
		out = append(out, Member{Ecosystem: PNPM, Dir: d, Name: pj.Name, Deps: sortedKeys(deps)})
	}
	return out, nil
}

// matchAny reports whether dir matches one of the pnpm globs, through the
// shared linear matcher: a glob is repository content, and a recursive "**"
// search would let one with many "**" segments hang the walk.
func matchAny(globs []string, dir string) bool {
	for _, g := range globs {
		if globmatch.Path(g, dir) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- Maven

type pom struct {
	GroupID    string `xml:"groupId"`
	ArtifactID string `xml:"artifactId"`
	Parent     struct {
		GroupID string `xml:"groupId"`
	} `xml:"parent"`
	Modules      []string `xml:"modules>module"`
	Dependencies []struct {
		GroupID    string `xml:"groupId"`
		ArtifactID string `xml:"artifactId"`
	} `xml:"dependencies>dependency"`
}

func (r *reader) maven() ([]Member, error) {
	var out []Member
	seen := map[string]bool{}
	var visit func(dir string, depth int) error
	visit = func(dir string, depth int) error {
		if seen[dir] || depth > 32 {
			return nil
		}
		seen[dir] = true
		src, err := r.file(path.Join(dir, "pom.xml"))
		if err != nil || src == nil {
			return err
		}
		var p pom
		dec := xml.NewDecoder(bytes.NewReader(src))
		// No DTDs or external entities: encoding/xml expands neither, and
		// Strict mode refuses the malformed input that would otherwise be
		// read leniently.
		dec.Strict = true
		if err := dec.Decode(&p); err != nil {
			r.problem(path.Join(dir, "pom.xml"), err)
			return nil
		}
		group := strings.TrimSpace(p.GroupID)
		if group == "" {
			group = strings.TrimSpace(p.Parent.GroupID)
		}
		if a := strings.TrimSpace(p.ArtifactID); a != "" && dir != "." {
			deps := map[string]bool{}
			for _, d := range p.Dependencies {
				deps[strings.TrimSpace(d.GroupID)+":"+strings.TrimSpace(d.ArtifactID)] = true
			}
			out = append(out, Member{Ecosystem: Maven, Dir: dir, Name: group + ":" + a, Deps: sortedKeys(deps)})
		}
		for _, mod := range p.Modules {
			child, err := CleanRoot(path.Join(dir, strings.TrimSpace(mod)))
			if err != nil || child == "." {
				continue
			}
			if err := visit(child, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(".", 0); err != nil {
		return nil, err
	}
	return out, nil
}

// ---------------------------------------------------------------- Bazel

// bazelLabel finds "//package" and "//package:target" labels in a BUILD
// file's strings. "@repo//..." labels name other repositories and are left
// out; "@//..." is this one.
var bazelLabel = regexp.MustCompile(`"(@?)//([A-Za-z0-9_\-./+]*)(?::[^"]*)?"`)

func (r *reader) bazel() ([]Member, error) {
	if !r.exists("WORKSPACE") && !r.exists("WORKSPACE.bazel") && !r.exists("MODULE.bazel") {
		return nil, nil
	}
	var out []Member
	for _, d := range r.dirs() {
		if err := r.ctx.Err(); err != nil {
			return nil, err
		}
		if len(out) >= maxBazelPackages {
			break
		}
		var src []byte
		for _, name := range []string{"BUILD.bazel", "BUILD"} {
			b, err := r.file(path.Join(d, name))
			if err != nil {
				return nil, err
			}
			if b != nil {
				src = b
				break
			}
		}
		if src == nil {
			continue
		}
		deps := map[string]bool{}
		for _, m := range bazelLabel.FindAllSubmatch(src, -1) {
			pkg := strings.TrimSuffix(string(m[2]), "/")
			if pkg == "" {
				pkg = "."
			}
			if c, err := CleanRoot(pkg); err == nil && c != d {
				deps["//"+c] = true
			}
		}
		out = append(out, Member{Ecosystem: Bazel, Dir: d, Name: "//" + d, Deps: sortedKeys(deps)})
	}
	return out, nil
}

func (r *reader) exists(rel string) bool {
	st, err := r.root.Stat(rel)
	return err == nil && st.Mode().IsRegular()
}

func sortedKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
