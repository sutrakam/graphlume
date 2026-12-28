package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/sutrakam/graphlume/internal/claudeconfig"
	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/sharedstore"
)

// The cleanup engine. A project's footprint is a fixed list of parts; every
// scope (this project, some projects, every registered project, the whole
// machine) runs the same part functions on each project it covers, so one
// scope can never clean less than another. The `clean` command and the
// portal's Indexes page both call it: a plan is the dry run of an apply.

// cleanPart is one kind of thing GraphLume leaves in a project.
type cleanPart string

const (
	partProcesses cleanPart = "processes" // the project's own watch and serve processes
	partClaude    cleanPart = "claude"    // hooks and status line in the project's .claude/settings*.json
	partHooks     cleanPart = "hooks"     // git hooks
	partGuidance  cleanPart = "guidance"  // blocks in CLAUDE.md, AGENTS.md, .cursorrules, ...
	partIgnore    cleanPart = "ignore"    // the log directory's line in .gitignore and .claudeignore
	partMCP       cleanPart = "mcp"       // project-level MCP configs (.mcp.json, .cursor/mcp.json)
	partIndex     cleanPart = "index"     // .graphlume/
	partCache     cleanPart = "cache"     // the compiler index cache
	partRegistry  cleanPart = "registry"  // the project's entry in ~/.graphlume/registry.json
)

// cleanParts is every part in the order they are applied: what points at the
// index goes before the index, and the registry entry goes last.
var cleanParts = []cleanPart{
	partProcesses, partClaude, partHooks, partGuidance, partIgnore, partMCP,
	partIndex, partCache, partRegistry,
}

// partSet is a set of parts.
type partSet map[cleanPart]bool

func allParts() partSet {
	s := partSet{}
	for _, p := range cleanParts {
		s[p] = true
	}
	return s
}

// names lists the set in application order.
func (s partSet) names() []string {
	var out []string
	for _, p := range cleanParts {
		if s[p] {
			out = append(out, string(p))
		}
	}
	return out
}

func partNames() string {
	var out []string
	for _, p := range cleanParts {
		out = append(out, string(p))
	}
	return strings.Join(out, ", ")
}

// parseParts reads a comma-separated list of part names.
func parseParts(spec string) (partSet, error) {
	s := partSet{}
	for _, f := range strings.Split(spec, ",") {
		f = strings.ToLower(strings.TrimSpace(f))
		if f == "" {
			continue
		}
		ok := false
		for _, p := range cleanParts {
			if string(p) == f {
				s[p], ok = true, true
			}
		}
		if !ok {
			return nil, exitUsage(fmt.Errorf("unknown part %q; the parts are %s", f, partNames()))
		}
	}
	if len(s) == 0 {
		return nil, fmt.Errorf("no part named; the parts are %s", partNames())
	}
	return s, nil
}

// resolveParts is what --only and --keep ask for; neither means every part.
func resolveParts(only, keep string) (partSet, error) {
	switch {
	case only != "" && keep != "":
		return nil, errors.New("--only and --keep cannot be used together")
	case only != "":
		return parseParts(only)
	case keep != "":
		kept, err := parseParts(keep)
		if err != nil {
			return nil, err
		}
		s := allParts()
		for p := range kept {
			delete(s, p)
		}
		if len(s) == 0 {
			return nil, errors.New("--keep names every part; nothing would be cleaned")
		}
		return s, nil
	}
	return allParts(), nil
}

// cleanTarget is one project a cleanup covers.
type cleanTarget struct {
	ID      string `json:"id,omitempty"`
	Name    string `json:"name"`
	Root    string `json:"path"`
	Missing bool   `json:"missing,omitempty"` // the directory is gone: only the cache and registry entry can go
}

// registryTargets is every project the global registry holds.
func registryTargets(home string) ([]cleanTarget, error) {
	if home == "" {
		return nil, nil
	}
	reg, err := multirepo.LoadGlobalRegistry(home)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []cleanTarget
	for _, p := range reg.Projects {
		if p.RootPath == "" {
			continue
		}
		canon := multirepo.CanonicalPath(p.RootPath)
		if seen[canon] {
			continue
		}
		seen[canon] = true
		out = append(out, targetFor(p.ID, p.Name, p.RootPath))
	}
	return out, nil
}

func targetFor(id, name, root string) cleanTarget {
	t := cleanTarget{ID: id, Name: name, Root: root}
	if t.Name == "" {
		t.Name = filepath.Base(root)
	}
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		t.Missing = true
	}
	return t
}

// resolveTargets turns what a person typed (a registry id, a project name or a
// directory) into projects. A name that two projects share is refused, with
// the ids that tell them apart.
func resolveTargets(home string, specs []string) ([]cleanTarget, error) {
	known, err := registryTargets(home)
	if err != nil {
		return nil, err
	}
	var out []cleanTarget
	seen := map[string]bool{}
	var bad []string
	for _, spec := range specs {
		spec = strings.TrimSpace(spec)
		var hit []cleanTarget
		for _, t := range known {
			if t.ID == spec {
				hit = []cleanTarget{t}
				break
			}
		}
		if len(hit) == 0 {
			if abs, err := filepath.Abs(spec); err == nil {
				canon := multirepo.CanonicalPath(abs)
				for _, t := range known {
					if multirepo.CanonicalPath(t.Root) == canon {
						hit = append(hit, t)
					}
				}
				if len(hit) == 0 {
					if fi, err := os.Stat(abs); err == nil && fi.IsDir() {
						hit = []cleanTarget{targetFor("", "", abs)}
					}
				}
			}
		}
		if len(hit) == 0 {
			for _, t := range known {
				if t.Name == spec {
					hit = append(hit, t)
				}
			}
		}
		switch {
		case len(hit) == 0:
			bad = append(bad, fmt.Sprintf("%q is not a registered project, a project name or a directory", spec))
			continue
		case len(hit) > 1:
			var ids []string
			for _, t := range hit {
				ids = append(ids, t.ID+" ("+t.Root+")")
			}
			bad = append(bad, fmt.Sprintf("%q names %d projects; use an id or a path: %s", spec, len(hit), strings.Join(ids, ", ")))
			continue
		}
		canon := multirepo.CanonicalPath(hit[0].Root)
		if !seen[canon] {
			seen[canon] = true
			out = append(out, hit[0])
		}
	}
	if len(bad) > 0 {
		return out, errors.New(strings.Join(bad, "; "))
	}
	return out, nil
}

// cleanAction is one thing a part did, or would do.
type cleanAction struct {
	Part cleanPart `json:"part"`
	Text string    `json:"text"`
}

// projectResult is what a cleanup did, or would do, to one project.
type projectResult struct {
	cleanTarget
	Skipped string        `json:"skipped,omitempty"` // why nothing was done: a refusal
	Actions []cleanAction `json:"actions"`
	Err     error         `json:"-"`
	Error   string        `json:"error,omitempty"`
}

func (r projectResult) texts() []string {
	out := make([]string, 0, len(r.Actions))
	for _, a := range r.Actions {
		out = append(out, a.Text)
	}
	return out
}

func (r projectResult) has(p cleanPart) bool {
	for _, a := range r.Actions {
		if a.Part == p {
			return true
		}
	}
	return false
}

// missingRefusal is projectCleanRefusal for a directory that is gone: there is
// nothing on disk to inspect, so only the places that can never be a project's
// own directory are refused.
func missingRefusal(root, home string) string {
	if strings.TrimSpace(root) == "" {
		return "no project directory"
	}
	r := multirepo.CanonicalPath(root)
	if r == string(filepath.Separator) || filepath.Dir(r) == r {
		return "it is the filesystem root"
	}
	if home != "" && r == multirepo.CanonicalPath(home) {
		return "it is your home directory, whose .graphlume is GraphLume's global state"
	}
	return ""
}

// onDirParts are the parts that need the project's directory.
func onDirPart(p cleanPart) bool {
	return p != partCache && p != partRegistry
}

// runProject applies the parts to one project, or with dryRun only says what
// it would do. A part that fails does not stop the others: the project is
// cleaned as far as it can be, and the error says what was left.
func runProject(t cleanTarget, home string, parts partSet, dryRun bool) projectResult {
	res := projectResult{cleanTarget: t}
	if t.Missing {
		res.Skipped = missingRefusal(t.Root, home)
	} else {
		res.Skipped = projectCleanRefusal(t.Root, home)
	}
	if res.Skipped != "" {
		return res
	}
	return runParts(t, home, parts, dryRun)
}

// runParts is runProject without the refusal: the caller has decided that t
// is a project to clean.
func runParts(t cleanTarget, home string, parts partSet, dryRun bool) projectResult {
	res := projectResult{cleanTarget: t}
	var errs []error
	for _, p := range cleanParts {
		if !parts[p] || (t.Missing && onDirPart(p)) {
			continue
		}
		acts, err := partRunners[p](t.Root, home, dryRun)
		for _, a := range acts {
			res.Actions = append(res.Actions, cleanAction{Part: p, Text: a})
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p, err))
		}
	}
	if len(errs) > 0 {
		res.Err = errors.Join(errs...)
		res.Error = res.Err.Error()
	}
	return res
}

type partRun func(root, home string, dryRun bool) ([]string, error)

var partRunners map[cleanPart]partRun

func init() {
	partRunners = map[cleanPart]partRun{
		partProcesses: cleanProjectProcesses,
		partClaude:    cleanProjectClaude,
		partHooks:     cleanProjectGitHooks,
		partGuidance:  func(root, _ string, dryRun bool) ([]string, error) { return cleanProjectGuidance(root, dryRun) },
		partIgnore:    cleanProjectIgnore,
		partMCP:       cleanProjectMCP,
		partIndex:     cleanProjectIndex,
		partCache:     cleanProjectCache,
		partRegistry:  cleanProjectRegistry,
	}
}

func cleanProjectProcesses(root, _ string, dryRun bool) ([]string, error) {
	pids := stopProjectProcesses(root, dryRun)
	if len(pids) == 0 {
		return nil, nil
	}
	return []string{fmt.Sprintf("Stopped %d running GraphLume process(es) for this project (PIDs: %s)", len(pids), joinPIDs(pids))}, nil
}

// projectClaudeSettings are the settings files that live in the project. The
// user's own ~/.claude/settings.json is not the project's and is left to
// --agents.
func projectClaudeSettings(root string) []string {
	var out []string
	for _, name := range []string{"settings.json", "settings.local.json"} {
		path := filepath.Join(root, ".claude", name)
		if insideProject(root, path) == nil {
			out = append(out, path)
		}
	}
	return out
}

func cleanProjectClaude(root, _ string, dryRun bool) ([]string, error) {
	paths := projectClaudeSettings(root)
	return append(cleanClaudeHooksAt(paths, dryRun), cleanStatusLinesAt(paths, dryRun)...), nil
}

func cleanProjectGitHooks(root, _ string, dryRun bool) ([]string, error) {
	had := false
	if dryRun {
		had = hasManagedHooks(root)
	} else {
		// A failed removal leaves hooks that keep running graphlume on every
		// commit, so it is reported like any other part's failure. A project
		// that is not a Git repository simply has no hooks.
		var err error
		had, err = UninstallCommitHook(root)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	if !had {
		return nil, nil
	}
	return []string{"Uninstalled git hooks (.git/hooks/)"}, nil
}

// removeLine takes a line out of an ignore file, in the file's own line
// ending, and leaves everything else as it was. The file stays even when it
// ends up empty: it may be tracked, and an empty file is harmless.
func removeLine(path, line string) (bool, error) {
	data, err := claudeconfig.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !listed(data, line) {
		return false, nil
	}
	nl := "\n"
	if strings.Contains(string(data), "\r\n") {
		nl = "\r\n"
	}
	var kept []string
	for _, l := range strings.Split(string(data), "\n") {
		if t := strings.TrimSpace(l); t == line || t == "/"+line {
			continue
		}
		kept = append(kept, l)
	}
	out := strings.Join(kept, "\n")
	if nl == "\r\n" {
		out = strings.ReplaceAll(strings.ReplaceAll(out, "\r\n", "\n"), "\n", "\r\n")
	}
	return true, writeFileAtomic(path, []byte(out))
}

func cleanProjectIgnore(root, _ string, dryRun bool) ([]string, error) {
	var acts []string
	for _, name := range ignoreFiles {
		path := filepath.Join(root, name)
		if insideProject(root, path) != nil {
			continue
		}
		if dryRun {
			if data, err := claudeconfig.ReadFile(path); err == nil && listed(data, teeIgnore) {
				acts = append(acts, "Removed "+teeIgnore+" from "+name)
			}
			continue
		}
		changed, err := removeLine(path, teeIgnore)
		if err != nil {
			return acts, fmt.Errorf("%s: %w", name, err)
		}
		if changed {
			acts = append(acts, "Removed "+teeIgnore+" from "+name)
		}
	}
	return acts, nil
}

func cleanProjectMCP(root, home string, dryRun bool) ([]string, error) {
	var acts []string
	for _, c := range mcpClients(home, root) {
		if !isProjectScoped(c, root) {
			continue
		}
		data, err := readClientConfig(c, root)
		if err != nil {
			continue
		}
		unmerged, removed, err := unmergeClientConfig(c, data, agentMCPName)
		if err != nil || !removed {
			continue
		}
		if !dryRun {
			if err := writeUnmerged(home, root, c, unmerged); err != nil {
				return acts, fmt.Errorf("write %s: %w", c.Path, err)
			}
		}
		acts = append(acts, fmt.Sprintf("Removed MCP registration from %s", c.Path))
	}
	return acts, nil
}

func cleanProjectIndex(root, _ string, dryRun bool) ([]string, error) {
	p := filepath.Join(root, IndexDir)
	if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("look at %s: %w", p, err)
	}
	// The shared store the checkout points at is kept: the repository's
	// other worktrees and clones start from it. clean --everything removes
	// it with ~/.graphlume.
	ptr, shared := sharedstore.ReadPointer(root)
	if !dryRun {
		if err := os.RemoveAll(p); err != nil {
			return nil, fmt.Errorf("remove %s: %w", p, err)
		}
	}
	acts := []string{fmt.Sprintf("Removed %s directory", IndexDir)}
	if shared {
		acts = append(acts, "The shared index store "+ptr.Dir+" stays: other checkouts of this repository start from it (clean --everything removes it)")
	}
	return acts, nil
}

func cleanProjectCache(root, _ string, dryRun bool) ([]string, error) {
	dir, err := pipeline.CompilerCacheDir(root)
	if err != nil {
		return nil, fmt.Errorf("find the compiler cache: %w", err)
	}
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("look at %s: %w", dir, err)
	}
	if !dryRun {
		if err := os.RemoveAll(dir); err != nil {
			return nil, fmt.Errorf("remove %s: %w", dir, err)
		}
	}
	return []string{"Removed the compiler index cache " + dir}, nil
}

func cleanProjectRegistry(root, home string, dryRun bool) ([]string, error) {
	if home == "" {
		return nil, nil
	}
	reg, err := multirepo.LoadGlobalRegistry(home)
	if err != nil {
		return nil, fmt.Errorf("read the project registry: %w", err)
	}
	if !projectRegistered(reg, root) {
		return nil, nil
	}
	if !dryRun {
		if err := multirepo.UnregisterProject(context.Background(), home, root); err != nil {
			return nil, err
		}
	}
	return []string{"Removed the project from ~/.graphlume/registry.json"}, nil
}

// inventoryRow says what GraphLume has left in one project.
type inventoryRow struct {
	cleanTarget
	Present    []string `json:"present"` // the parts that have something to clean
	IndexBytes int64    `json:"index_bytes"`
	Refused    string   `json:"refused,omitempty"`
}

// cleanInventory finds, by a dry run of every part, what each project holds:
// the same code that would clean it says what is there, so the two cannot
// disagree.
func cleanInventory(home string, targets []cleanTarget) []inventoryRow {
	rows := make([]inventoryRow, 0, len(targets))
	for _, t := range targets {
		res := runProject(t, home, allParts(), true)
		row := inventoryRow{cleanTarget: t, Refused: res.Skipped}
		for _, p := range cleanParts {
			if res.has(p) {
				row.Present = append(row.Present, string(p))
			}
		}
		if !t.Missing {
			row.IndexBytes = dirSize(filepath.Join(t.Root, IndexDir))
		}
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Root < rows[j].Root })
	return rows
}

// dirSize is the bytes under a directory; an unreadable one counts what could
// be read.
func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // an unreadable entry counts for nothing; the rest is still summed
		}
		if fi, err := d.Info(); err == nil {
			n += fi.Size()
		}
		return nil
	})
	return n
}

// mergeTargets is a followed by the targets of b that are not already in it.
func mergeTargets(a, b []cleanTarget) []cleanTarget {
	seen := map[string]bool{}
	var out []cleanTarget
	for _, t := range append(append([]cleanTarget{}, a...), b...) {
		canon := multirepo.CanonicalPath(t.Root)
		if seen[canon] {
			continue
		}
		seen[canon] = true
		out = append(out, t)
	}
	return out
}

// printCleanList writes the registered projects and what each holds.
func printCleanList(out io.Writer, home string) error {
	targets, err := registryTargets(home)
	if err != nil {
		return fmt.Errorf("read the project registry: %w", err)
	}
	if len(targets) == 0 {
		_, _ = fmt.Fprintln(out, "No projects are registered.")
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "NAME\tID\tINDEX\tHOLDS\tPATH")
	for _, r := range cleanInventory(home, targets) {
		size, holds := humanBytes(r.IndexBytes), strings.Join(r.Present, ",")
		switch {
		case r.Missing:
			size, holds = "-", "directory is gone ("+holds+")"
		case r.Refused != "":
			size, holds = "-", "not cleanable: "+r.Refused
		case holds == "":
			holds = "nothing"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.Name, r.ID, size, holds, r.Root)
	}
	return tw.Flush()
}

// cleanPreview is the JSON answer of `clean --dry-run --json`: what a cleanup
// would do, by step, in the same units the text lists.
type cleanPreview struct {
	DryRun         bool            `json:"dry_run"`
	LoginService   string          `json:"login_service,omitempty"` // the login service's definition file or task name
	Processes      []int           `json:"processes"`
	Agents         []string        `json:"agents"`
	Projects       []projectResult `json:"projects"`
	Global         []string        `json:"global"`
	Binary         string          `json:"binary,omitempty"`
	ShortName      []string        `json:"short_name,omitempty"`
	PackageManager string          `json:"package_manager,omitempty"` // the manager that owns the binary, which is left in place
	Failed         int             `json:"failed,omitempty"`
	StepFailures   []string        `json:"step_failures,omitempty"`
}

// printCleanListJSON is printCleanList as one document: the inventory rows.
func printCleanListJSON(out io.Writer, home string) error {
	targets, err := registryTargets(home)
	if err != nil {
		return fmt.Errorf("read the project registry: %w", err)
	}
	rows := cleanInventory(home, targets)
	if rows == nil {
		rows = []inventoryRow{}
	}
	return emitJSON(out, map[string]any{"projects": rows})
}
