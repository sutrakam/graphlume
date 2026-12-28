package tests

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Runner names the test runner a command is written for.
type Runner string

const (
	RunnerGo     Runner = "go"
	RunnerPytest Runner = "pytest"
	RunnerJest   Runner = "jest"
	RunnerVitest Runner = "vitest"
	RunnerMaven  Runner = "maven"
	RunnerGradle Runner = "gradle"
)

// RunCommand is one shell command that runs a set of discovered tests and,
// as far as the runner's own selection syntax allows, nothing else.
//
// The tests in one command share their strongest signal. A proven test and a
// test matched by its filename are never folded into one command, because
// then the command would carry one label for two different claims: Signal is
// the signal every test in it was found by, and Confidence is the weakest of
// their confidences, never an average.
type RunCommand struct {
	Runner Runner `json:"runner"`

	// Dir is the directory to run Command in, relative to the repository
	// root: the module, package or build root the runner needs. "." is the
	// root itself.
	Dir string `json:"dir"`

	Command string `json:"command"`

	// Tests are the test names the command selects, sorted. TestsTotal is how
	// many there are when Tests lists only the first of them (WithNames).
	Tests      []string `json:"tests"`
	TestsTotal int      `json:"tests_total,omitempty"`

	// Files are the test files those tests are in, relative to the
	// repository root and sorted.
	Files []string `json:"files"`

	Signal     Signal           `json:"signal"`
	Confidence model.Confidence `json:"confidence"`
}

// Unplanned is a discovered test no command could be written for, and why.
// It is still a test to run: the reader runs it by hand.
type Unplanned struct {
	Test   string `json:"test"`
	File   string `json:"file"`
	Reason string `json:"reason"`
}

// TestPlan is the minimal set of commands for a list of discovered tests.
type TestPlan struct {
	Commands  []RunCommand `json:"commands"`
	Unplanned []Unplanned  `json:"unplanned,omitempty"`
}

// WithNames is the plan with at most n names in each command's Tests. Command
// is whole: it runs, and where its runner takes names it holds, every test.
func (p TestPlan) WithNames(n int) TestPlan {
	out := p
	out.Commands = slices.Clone(p.Commands)
	for i, c := range out.Commands {
		if len(c.Tests) > n {
			out.Commands[i].Tests, out.Commands[i].TestsTotal = c.Tests[:n:n], len(c.Tests)
		}
	}
	return out
}

// Workspace reads the project files a runner is detected from: go.mod,
// package.json, pom.xml, build.gradle and the Gradle wrapper. Paths are
// relative to the repository root with forward slashes. ok is false when the
// file is absent or cannot be read.
type Workspace interface {
	ReadFile(rel string) (content []byte, ok bool)
}

// maxManifestBytes bounds one build-file read. A package.json or pom.xml is a
// few kilobytes; one larger than this is not read and its runner is not
// detected, which the plan reports as unplanned.
const maxManifestBytes = 1 << 20

// RootWorkspace reads build files from the working tree at root, through the
// same containment check every other repository read takes: a symlink out of
// the tree is not followed.
type RootWorkspace string

// ReadFile implements Workspace.
func (root RootWorkspace) ReadFile(rel string) ([]byte, bool) {
	if root == "" {
		return nil, false
	}
	b, _, err := security.ReadFileContained(string(root), rel, security.WithMaxBytes(maxManifestBytes))
	return b, err == nil
}

// readOnce is a Workspace that asks ws for each file once, absent files
// included. It lasts for one plan, so a build file edited afterwards is read
// again by the next.
type readOnce struct {
	ws   Workspace
	read map[string]readResult
}

type readResult struct {
	content []byte
	ok      bool
}

func (o readOnce) ReadFile(rel string) ([]byte, bool) {
	r, done := o.read[rel]
	if !done {
		r.content, r.ok = o.ws.ReadFile(rel)
		o.read[rel] = r
	}
	return r.content, r.ok
}

// MinimalCommands writes the commands that run hits, strongest signal first.
//
// Only runnable tests are planned (see TestHit.Runnable): a helper in a test
// file is reached through the tests that call it, and those are in hits.
//
//   - Go: go test -race ./pkg -run '^(A|B)$', from the module that holds the
//     package, with -bench for benchmarks.
//   - pytest: python -m pytest <files> -k 'a or b', from the root.
//   - Jest or Vitest, whichever the nearest package.json names, by file: the
//     index names a JavaScript test by its helper function or its file, never
//     by the title a -t pattern would match.
//   - Maven: mvn test -Dtest='Class#m1+m2', from the nearest pom.xml.
//   - Gradle: gradle test --tests 'Class.m1', from the nearest build.gradle,
//     through the wrapper when there is one beside it.
//
// The result does not depend on the order of hits.
func MinimalCommands(hits []TestHit, ws Workspace) TestPlan {
	type group struct {
		cmd     RunCommand
		unit    string
		names   map[string]bool
		benches map[string]bool
		files   map[string]bool
		// wholeFile is set when a test is the top level of its file: the
		// command then runs the file, not names in it.
		wholeFile bool
	}
	groups := map[string]*group{}
	// Every test looks for its runner's build file from its own directory up
	// to the root, and tests share those directories.
	ws = readOnce{ws: ws, read: map[string]readResult{}}
	var plan TestPlan
	for _, h := range hits {
		if !h.Runnable {
			continue
		}
		sel, reason := selectorFor(h, ws)
		if reason != "" {
			plan.Unplanned = append(plan.Unplanned, Unplanned{Test: h.Name, File: h.FilePath, Reason: reason})
			continue
		}
		key := fmt.Sprintf("%d\x00%s\x00%s\x00%s\x00%t", h.Strongest.rank(), sel.runner, sel.dir, sel.unit, sel.wholeFile)
		g := groups[key]
		if g == nil {
			g = &group{
				cmd:       RunCommand{Runner: sel.runner, Dir: sel.dir, Signal: h.Strongest, Confidence: h.Confidence},
				unit:      sel.unit,
				names:     map[string]bool{},
				benches:   map[string]bool{},
				files:     map[string]bool{},
				wholeFile: sel.wholeFile,
			}
			groups[key] = g
		}
		if h.Confidence.Rank() < g.cmd.Confidence.Rank() {
			g.cmd.Confidence = h.Confidence
		}
		g.files[h.FilePath] = true
		switch {
		case sel.bench:
			g.benches[sel.name] = true
		default:
			g.names[sel.name] = true
		}
	}

	for _, g := range groups {
		names, benches, fileList := sortedSet(g.names), sortedSet(g.benches), sortedSet(g.files)
		g.cmd.Files = fileList
		g.cmd.Tests = sortedSet(setOf(append(append([]string(nil), names...), benches...)))
		g.cmd.Command = commandLine(g.cmd.Runner, g.cmd.Dir, g.unit, names, benches, fileList, g.wholeFile, ws)
		plan.Commands = append(plan.Commands, g.cmd)
	}
	sort.Slice(plan.Commands, func(i, j int) bool {
		a, b := plan.Commands[i], plan.Commands[j]
		if a.Signal.rank() != b.Signal.rank() {
			return a.Signal.rank() > b.Signal.rank()
		}
		if a.Runner != b.Runner {
			return a.Runner < b.Runner
		}
		if a.Dir != b.Dir {
			return a.Dir < b.Dir
		}
		return a.Command < b.Command
	})
	sort.Slice(plan.Unplanned, func(i, j int) bool {
		a, b := plan.Unplanned[i], plan.Unplanned[j]
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Test < b.Test
	})
	return plan
}

// StrongestPerTest keeps one hit per test (by symbol id): the most confident,
// and at equal confidence the one found by the stronger signal. A test that
// several changed symbols share is then planned, and run, once. The order of
// the result follows the first appearance of each test.
func StrongestPerTest(hits []TestHit) []TestHit {
	best := map[int64]int{}
	var out []TestHit
	for _, h := range hits {
		i, ok := best[h.ID]
		if !ok {
			best[h.ID] = len(out)
			out = append(out, h)
			continue
		}
		cur := out[i]
		if h.Confidence.Rank() > cur.Confidence.Rank() ||
			(h.Confidence.Rank() == cur.Confidence.Rank() && h.Strongest.rank() > cur.Strongest.rank()) {
			out[i] = h
		}
	}
	return out
}

// selector is where one test goes: which runner, from which directory, and
// under what name.
type selector struct {
	runner Runner
	dir    string
	// unit is the part of the command the test shares with its neighbours:
	// the Go package, or the Java class. Empty when one command can hold
	// every test of the runner.
	unit string
	// name is the test's name. A command selected by file (wholeFile) lists
	// it without selecting by it.
	name      string
	bench     bool
	wholeFile bool
}

func selectorFor(h TestHit, ws Workspace) (selector, string) {
	file := h.FilePath
	dir := path.Dir(file)
	fileLevel := h.Symbol.Kind == registry.FileCallerKind
	switch ext := path.Ext(file); ext {
	case ".go":
		mod, ok := nearest(ws, dir, "go.mod")
		if !ok {
			return selector{}, "no go.mod above " + file
		}
		if fileLevel {
			return selector{}, "the top level of a Go test file is not a test the runner selects"
		}
		pkg := "."
		if rel := relTo(mod, dir); rel != "." {
			pkg = "./" + rel
		}
		return selector{
			runner: RunnerGo, dir: mod, unit: pkg, name: h.Name,
			bench: strings.HasPrefix(h.Name, "Benchmark"),
		}, ""
	case ".py":
		if fileLevel {
			return selector{runner: RunnerPytest, dir: ".", unit: file, name: h.Name, wholeFile: true}, ""
		}
		return selector{runner: RunnerPytest, dir: ".", name: h.Name}, ""
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		pkgDir, ok := nearest(ws, dir, "package.json")
		if !ok {
			return selector{}, "no package.json above " + file
		}
		manifest := path.Join(pkgDir, "package.json")
		raw, _ := ws.ReadFile(manifest)
		runner := jsRunner(raw)
		if runner == "" {
			return selector{}, manifest + " names neither jest nor vitest"
		}
		return selector{runner: runner, dir: pkgDir, name: h.Name, wholeFile: true}, ""
	case ".java", ".kt", ".kts", ".groovy", ".scala":
		root, runner, ok := nearestBuild(ws, dir)
		if !ok {
			return selector{}, "no pom.xml or build.gradle above " + file
		}
		class := jvmClass(h)
		if ext == ".kt" && h.Symbol.Kind == string(model.KindFunction) && !ownedByType(h) {
			return selector{}, "a top-level Kotlin function is not a test the JVM runners select"
		}
		if fileLevel || h.Symbol.Kind == string(model.KindClass) || h.Name == class {
			return selector{runner: runner, dir: root, unit: class, name: h.Name, wholeFile: true}, ""
		}
		return selector{runner: runner, dir: root, unit: class, name: h.Name}, ""
	default:
		if ext == "" {
			ext = path.Base(file)
		}
		return selector{}, "no runner command is written for " + ext + " tests"
	}
}

// commandLine renders one group. unit is the Go package or the JVM class the
// group shares.
func commandLine(r Runner, dir, unit string, names, benches, files []string, wholeFile bool, ws Workspace) string {
	rel := make([]string, len(files))
	for i, f := range files {
		rel[i] = shellQuote(relTo(dir, f))
	}
	switch r {
	case RunnerGo:
		var b strings.Builder
		b.WriteString("go test -race " + shellQuote(unit))
		switch {
		case len(names) > 0:
			b.WriteString(" -run " + shellQuote(anchored(names)))
		case len(benches) > 0:
			b.WriteString(" -run '^$'")
		}
		if len(benches) > 0 {
			b.WriteString(" -bench " + shellQuote(anchored(benches)))
		}
		return b.String()
	case RunnerPytest:
		line := "python -m pytest " + strings.Join(rel, " ")
		if !wholeFile && len(names) > 0 {
			line += " -k " + shellQuote(strings.Join(names, " or "))
		}
		return line
	case RunnerJest:
		return "npx jest --runTestsByPath " + strings.Join(rel, " ")
	case RunnerVitest:
		return "npx vitest run " + strings.Join(rel, " ")
	case RunnerMaven:
		selection := unit
		if !wholeFile {
			selection += "#" + strings.Join(names, "+")
		}
		return "mvn test -Dtest=" + shellQuote(selection)
	case RunnerGradle:
		gradle := "gradle"
		if _, ok := ws.ReadFile(path.Join(dir, "gradlew")); ok {
			gradle = "./gradlew"
		}
		var b strings.Builder
		b.WriteString(gradle + " test")
		if wholeFile {
			return b.String() + " --tests " + shellQuote(unit)
		}
		for _, n := range names {
			b.WriteString(" --tests " + shellQuote(unit+"."+n))
		}
		return b.String()
	}
	return ""
}

// ownedByType reports whether the qualified name (path:Owner.method) names an
// owner.
func ownedByType(h TestHit) bool {
	return strings.Contains(h.FQN[strings.LastIndex(h.FQN, ":")+1:], ".")
}

// jvmClass is the class a JVM test belongs to, without its package: the owner
// the index recorded in the qualified name (path:Owner.method), a nested one
// written Outer$Inner as Surefire and Gradle match it, the type itself when the
// hit is one, or the file's base name when no owner was recorded.
func jvmClass(h TestHit) string {
	q := h.FQN
	if i := strings.LastIndex(q, ":"); i >= 0 {
		q = q[i+1:]
	}
	if h.Symbol.Kind == string(model.KindClass) && q != "" {
		return strings.ReplaceAll(q, ".", "$")
	}
	if i := strings.LastIndex(q, "."); i > 0 {
		return strings.ReplaceAll(q[:i], ".", "$")
	}
	return strings.TrimSuffix(path.Base(h.FilePath), path.Ext(h.FilePath))
}

// jsRunner reads which of Jest and Vitest a package.json uses: a dependency
// first, then the test script. Vitest wins a tie, because a project that has
// moved to Vitest often keeps a Jest dependency for its types.
func jsRunner(raw []byte) Runner {
	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
		Scripts         map[string]string `json:"scripts"`
	}
	if json.Unmarshal(raw, &pkg) != nil {
		return ""
	}
	has := func(name string) bool {
		_, dep := pkg.Dependencies[name]
		_, dev := pkg.DevDependencies[name]
		return dep || dev
	}
	switch {
	case has("vitest"):
		return RunnerVitest
	case has("jest"):
		return RunnerJest
	}
	script := pkg.Scripts["test"]
	switch {
	case strings.Contains(script, "vitest"):
		return RunnerVitest
	case strings.Contains(script, "jest"):
		return RunnerJest
	}
	return ""
}

// nearest walks up from dir to the root and returns the first directory that
// holds name.
func nearest(ws Workspace, dir, name string) (string, bool) {
	for d := dir; ; d = path.Dir(d) {
		if _, ok := ws.ReadFile(path.Join(d, name)); ok {
			return d, true
		}
		if d == "." || d == "/" || d == "" {
			return "", false
		}
	}
}

// nearestBuild finds the nearest Maven or Gradle build. Maven wins when both
// sit in one directory.
func nearestBuild(ws Workspace, dir string) (string, Runner, bool) {
	for d := dir; ; d = path.Dir(d) {
		if _, ok := ws.ReadFile(path.Join(d, "pom.xml")); ok {
			return d, RunnerMaven, true
		}
		for _, g := range []string{"build.gradle", "build.gradle.kts"} {
			if _, ok := ws.ReadFile(path.Join(d, g)); ok {
				return d, RunnerGradle, true
			}
		}
		if d == "." || d == "/" || d == "" {
			return "", "", false
		}
	}
}

// relTo is p relative to base, both relative to the root.
func relTo(base, p string) string {
	if base == "." || base == "" {
		return p
	}
	if p == base {
		return "."
	}
	return strings.TrimPrefix(p, base+"/")
}

// anchored is a Go -run pattern matching exactly names.
func anchored(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = regexp.QuoteMeta(n)
	}
	return "^(" + strings.Join(q, "|") + ")$"
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_./=+:,@-]+$`)

// ShellQuote quotes s for a POSIX shell when it needs quoting.
func ShellQuote(s string) string {
	return shellQuote(s)
}

// CommandLine returns the runnable shell command line, cd-ing into Dir first
// when Dir is not ".".
func (c RunCommand) CommandLine() string {
	if c.Dir == "." || c.Dir == "" {
		return c.Command
	}
	return "cd " + ShellQuote(c.Dir) + " && " + c.Command
}

// Wider is the narrowest command line of at most limit bytes that runs every
// test of c and may run others: its files or their folders, its package or its
// class. When none fits it is the one that runs everything in Dir.
func (c RunCommand) Wider(limit int) string {
	var last string
	for _, cmd := range c.wider() {
		w := c
		w.Command = cmd
		if last = w.CommandLine(); len(last) <= limit {
			break
		}
	}
	return last
}

// wider is the commands Wider chooses from, the narrowest first.
func (c RunCommand) wider() []string {
	var files, dirs []string
	seen := map[string]bool{}
	for _, f := range c.Files {
		rel := relTo(c.Dir, f)
		files = append(files, shellQuote(rel))
		if d := path.Dir(rel); !seen[d] {
			seen[d] = true
			dirs = append(dirs, shellQuote(d))
		}
	}
	inFiles, inDirs := strings.Join(files, " "), strings.Join(dirs, " ")
	switch c.Runner {
	case RunnerGo:
		// One command is one package, so one folder.
		pkg := "."
		if inDirs != "." && inDirs != "" {
			pkg = shellQuote("./" + path.Dir(relTo(c.Dir, c.Files[0])))
		}
		cmd := "go test -race " + pkg
		if strings.Contains(c.Command, " -bench ") {
			cmd += " -bench ."
		}
		return []string{cmd}
	case RunnerPytest:
		return []string{"python -m pytest " + inFiles, "python -m pytest " + inDirs, "python -m pytest"}
	case RunnerJest:
		return []string{"npx jest --runTestsByPath " + inFiles, "npx jest " + inDirs, "npx jest"}
	case RunnerVitest:
		return []string{"npx vitest run " + inFiles, "npx vitest run " + inDirs, "npx vitest run"}
	case RunnerMaven:
		// 'Class#method+method' without the methods.
		_, selection, _ := strings.Cut(c.Command, "-Dtest=")
		class, _, _ := strings.Cut(strings.Trim(selection, "'"), "#")
		return []string{"mvn test -Dtest=" + shellQuote(class), "mvn test"}
	case RunnerGradle:
		// The first --tests 'Class.method' without the method.
		gradle, rest, _ := strings.Cut(c.Command, " --tests ")
		first, _, _ := strings.Cut(rest, " ")
		class := strings.Trim(first, "'")
		if i := strings.LastIndexByte(class, '.'); i > 0 {
			class = class[:i]
		}
		return []string{gradle + " --tests " + shellQuote(class), gradle}
	}
	return []string{c.Command}
}

// shellQuote quotes s for a POSIX shell when it needs quoting.
func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func setOf(items []string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, s := range items {
		m[s] = true
	}
	return m
}

func sortedSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
