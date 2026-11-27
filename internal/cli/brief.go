package cli

import (
	stdctx "context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/tests"
	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// ---------------------------------------------------------------- brief
//
// A project brief is the managed guidance block (agentGuidanceOpen ..
// agentGuidanceClose) with the facts about THIS repository an agent would
// otherwise spend its first turns finding: how to build and test, where
// requests enter, which tables it writes, which settings it reads, what to
// always do, ask about and never do, and the declared policy.
//
// It is the same block `init --rules` writes, not a second one: one marker
// pair, so `agent --check`, `clean` and `init` keep working on it, and text
// outside the markers is never touched. At the root the block opens with the
// canonical guidance unchanged and the brief follows it under
// briefHeading; init leaves that brief in place when it refreshes the
// guidance (see withBrief). A subdirectory's AGENTS.md gets a shorter block
// scoped to that directory, which points at the root one for the rest.
//
// Every list is capped so the block stays at most briefRootMaxLines lines at
// the root and briefDirMaxLines in a subdirectory, and every name in it comes
// from the index through briefName, which keeps only characters that cannot
// close the comment markers or start Markdown of their own. Nothing here
// depends on the index revision or the clock, so --check reports drift only
// when what the brief says has changed.

// briefHeading opens the generated part of a root block.
const briefHeading = "\n## Repository brief\n"

const (
	// briefRootMaxLines and briefDirMaxLines are the most lines a block may
	// have, markers included: our own limit, short enough to read in one
	// screen at a subdirectory and a few at the root.
	briefRootMaxLines = 120
	briefDirMaxLines  = 60

	briefRootEntries = 8
	briefDirEntries  = 5
	briefTables      = 10
	briefKeys        = 12
	briefPolicyLines = 10
	briefNameRunes   = 80

	// briefDirSymbolScan is how many same-named definitions (main) a
	// directory's brief reads to find the ones in it.
	briefDirSymbolScan = 1000
)

// briefRules are the ALWAYS / ASK / NEVER lines, the same at every level.
var briefRules = []string{
	"- ALWAYS call `context` with the task before changing code, and run the test commands above before you finish.",
	"- ALWAYS read `impact` (or `callers`) for a symbol before you edit it.",
	"- ASK before changing how a table listed above is written, or its schema.",
	"- ASK before adding, renaming or removing a configuration key.",
	"- ASK before a change a policy rule below would fail.",
	"- NEVER treat an empty result as proof that nothing calls or uses a symbol: it is unresolved, not absent.",
	"- NEVER act on a relationship below `exact` without checking it; only a compiler proves `exact`.",
	"- NEVER read, print or commit credential files (.env files, private keys, keystores).",
}

func newBriefCmd(g *Global) *cobra.Command {
	var (
		agentsMD bool
		dir      string
		check    bool
	)
	cmd := &cobra.Command{
		Use:   "brief",
		Short: "Write this repository's brief into the GraphLume block of AGENTS.md",
		Long: `Regenerates the GraphLume guidance block in AGENTS.md with a brief of this
repository, read from the index: the build and test commands, the entry points
that reach the most, the tables the code writes and the configuration keys it
reads (names only, never values), ALWAYS / ASK / NEVER rules, and the declared
policy rules in a line each.

  graphlume brief --agents-md                     the root AGENTS.md
  graphlume brief --agents-md --dir services/api  services/api/AGENTS.md
  graphlume brief --agents-md --check             exit 1 when it has drifted

Only the block between <!-- graphlume:guidance --> and <!-- /graphlume:guidance -->
is written; everything else in the file is kept byte for byte. A file without
the block gets it appended, and a missing file is created. The root block keeps
the standard guidance and adds the brief after it, in at most 120 lines; a
subdirectory's block is scoped to that directory, in at most 60.

--check writes nothing. It exits 0 when the file already says what the index
says, and 1 when it does not, so a CI job can catch a stale brief.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !agentsMD {
				return errors.New("pass --agents-md: it is the one brief format, written into AGENTS.md")
			}
			return runBrief(cmd, g, dir, check)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&agentsMD, "agents-md", false, "write the brief into the GraphLume block of AGENTS.md")
	f.StringVar(&dir, "dir", "", "a subdirectory to brief, relative to the project root (default: the root)")
	f.BoolVar(&check, "check", false, "write nothing; exit 1 when AGENTS.md differs from the brief the index gives")
	return cmd
}

// briefResult is what brief did, for --json.
type briefResult struct {
	Path   string `json:"path"`
	Action string `json:"action"` // created, updated, unchanged, current, drift
	Lines  int    `json:"lines"`
	Block  string `json:"block"`
}

func runBrief(cmd *cobra.Command, g *Global, dir string, check bool) error {
	ctx := cmd.Context()
	root := g.Config().RepoRoot

	dir, err := briefDir(root, dir)
	if err != nil {
		return err
	}
	rel := "AGENTS.md"
	if dir != "" {
		rel = dir + "/AGENTS.md"
	}

	s, err := openQuery(ctx, g)
	if err != nil {
		return err
	}
	defer s.close()

	facts, err := gatherBrief(ctx, s, g.Config().Policy, root, dir)
	if err != nil {
		return err
	}
	block := renderBrief(facts)

	current, exists, err := readBriefTarget(root, rel)
	if err != nil {
		return err
	}
	want, err := mergeGuidanceBlock(current, block)
	if err != nil {
		return fmt.Errorf("brief: %s: %w", rel, err)
	}

	res := briefResult{Path: rel, Lines: strings.Count(block, "\n"), Block: block}
	out := cmd.OutOrStdout()
	switch {
	case check && exists && current == want:
		res.Action = "current"
	case check:
		res.Action = "drift"
	case exists && current == want:
		res.Action = "unchanged"
	default:
		res.Action = "updated"
		if !exists {
			res.Action = "created"
		}
		if err := writeBriefTarget(root, rel, want, exists); err != nil {
			return err
		}
	}

	if g.JSON {
		if err := emitJSON(out, res); err != nil {
			return err
		}
	} else {
		switch res.Action {
		case "current":
			fmt.Fprintf(out, "%s is current: its GraphLume block says what the index says.\n", rel)
		case "drift":
			why := "its GraphLume block differs from the brief the index gives"
			if !exists {
				why = "it does not exist"
			}
			fmt.Fprintf(out, "%s has drifted: %s. Run 'graphlume brief --agents-md%s' to rewrite the block.\n",
				rel, why, briefDirFlag(dir))
		default:
			fmt.Fprintf(out, "%s %s: the GraphLume block is %d lines; text outside it was not touched.\n",
				res.Action, rel, res.Lines)
		}
	}
	if res.Action == "drift" {
		return &ExitCodeError{Code: 1, Silent: true}
	}
	return nil
}

func briefDirFlag(dir string) string {
	if dir == "" {
		return ""
	}
	return " --dir " + dir
}

// briefDir validates --dir: a directory inside the project root, reached
// without a symlink out of it. "" and "." mean the root.
func briefDir(root, dir string) (string, error) {
	dir = strings.TrimSuffix(strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(dir)), "./"), "/")
	if dir == "" || dir == "." {
		return "", nil
	}
	resolved, err := security.ContainedPath(root, dir)
	if err != nil {
		return "", fmt.Errorf("--dir %q: %w", dir, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("--dir %q: %w", dir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("--dir %q is a file; name the directory whose AGENTS.md to write", dir)
	}
	return path.Clean(dir), nil
}

// readBriefTarget reads the AGENTS.md to merge into. A symlinked file is
// refused rather than followed: the write would land wherever it points.
func readBriefTarget(root, rel string) (content string, exists bool, err error) {
	full := filepath.Join(root, filepath.FromSlash(rel))
	switch info, err := os.Lstat(full); {
	case errors.Is(err, os.ErrNotExist):
		return "", false, nil
	case err != nil:
		return "", false, fmt.Errorf("brief: inspect %s: %w", rel, err)
	case info.Mode()&os.ModeSymlink != 0:
		return "", false, fmt.Errorf("brief: %s is a symlink; GraphLume writes only a regular file", rel)
	case !info.Mode().IsRegular():
		return "", false, fmt.Errorf("brief: %s is not a regular file", rel)
	}
	b, _, err := security.ReadFileContained(root, rel)
	if err != nil {
		return "", false, fmt.Errorf("brief: read %s: %w", rel, err)
	}
	return string(b), true, nil
}

// writeBriefTarget writes the merged file. An existing file keeps its mode:
// os.WriteFile applies the permission only when it creates one.
func writeBriefTarget(root, rel, content string, exists bool) error {
	verb := "update"
	if !exists {
		verb = "create"
	}
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(content), 0o600); err != nil {
		return fmt.Errorf("brief: %s %s: %w", verb, rel, err)
	}
	return nil
}

// mergeGuidanceBlock puts block in place of the guidance block in content,
// keeping every byte outside the markers. Content without the block gets it
// appended after a blank line; an opening marker with no closing one after
// it is refused, because where the block ends cannot be known.
func mergeGuidanceBlock(content, block string) (string, error) {
	start := strings.Index(content, agentGuidanceOpen)
	if start < 0 {
		switch {
		case content == "":
			return block, nil
		case strings.HasSuffix(content, "\n\n"):
			return content + block, nil
		case strings.HasSuffix(content, "\n"):
			return content + "\n" + block, nil
		}
		return content + "\n\n" + block, nil
	}
	end := strings.Index(content[start:], agentGuidanceClose)
	if end < 0 {
		return "", fmt.Errorf("it has %s with no %s after it; fix the markers by hand", agentGuidanceOpen, agentGuidanceClose)
	}
	end += start + len(agentGuidanceClose)
	if strings.HasPrefix(content[end:], "\n") {
		end++
	}
	return content[:start] + block + content[end:], nil
}

// withBrief keeps a repository brief across a refresh of the canonical
// guidance: when current, a guidance block in a file, carries one, the
// refreshed block is the new guidance followed by that brief. It returns
// block unchanged otherwise.
func withBrief(block, current string) string {
	i := strings.Index(current, briefHeading)
	j := strings.LastIndex(current, agentGuidanceClose)
	if !strings.HasPrefix(block, agentGuidanceOpen) || i < 0 || j < i {
		return block
	}
	return strings.TrimSuffix(block, agentGuidanceClose+"\n") + current[i:j] + agentGuidanceClose + "\n"
}

// briefFacts is what one brief says.
type briefFacts struct {
	Dir         string
	Commands    []string
	Entries     []string
	MoreEntries bool
	Tables      []string
	MoreTables  int
	Keys        []string
	MoreKeys    int
	Policy      []string
	MorePolicy  int
}

func gatherBrief(ctx stdctx.Context, s *session, pol policy.Policy, root, dir string) (briefFacts, error) {
	f := briefFacts{Dir: dir}
	ws := tests.RootWorkspace(root)
	f.Commands = briefCommands(ws, dir)

	within := ""
	if dir != "" {
		within = dir + "/"
	}

	limit := briefRootEntries
	if dir != "" {
		limit = briefDirEntries
	}
	stops, err := buildTour(ctx, briefTourSource{Registry: s.reg, within: within}, s.runID, tourOptions{
		Stops: limit + 1, Depth: 2, Width: 5, MinConfidence: model.ConfidenceHigh,
	})
	if err != nil {
		return f, fmt.Errorf("brief: entry points: %w", err)
	}
	if len(stops) > limit {
		f.MoreEntries = true
		stops = stops[:limit]
	}
	for _, st := range stops {
		name := briefName(st.Entry)
		if name == "" {
			continue
		}
		line := "- `" + name + "`"
		var routes []string
		for _, r := range st.Routes {
			if r = briefName(r); r != "" {
				routes = append(routes, r)
			}
		}
		if len(routes) > 0 {
			sort.Strings(routes)
			if len(routes) > 2 {
				routes = append(routes[:2], fmt.Sprintf("+%d more", len(routes)-2))
			}
			line += " (" + strings.Join(routes, ", ") + ")"
		}
		if where := briefName(st.Where); where != "" {
			line += " in `" + where + "`"
		}
		f.Entries = append(f.Entries, line)
	}

	usage, err := s.reg.TableUsageReportWithin(ctx, s.runID, within)
	if err != nil {
		return f, fmt.Errorf("brief: tables: %w", err)
	}
	writes := map[string]int{}
	for _, u := range usage {
		if u.Writers > 0 {
			if name := briefName(u.Table); name != "" {
				writes[name] += u.Writers
			}
		}
	}
	tables := make([]string, 0, len(writes))
	for t := range writes {
		tables = append(tables, t)
	}
	sort.Slice(tables, func(i, j int) bool {
		if writes[tables[i]] != writes[tables[j]] {
			return writes[tables[i]] > writes[tables[j]]
		}
		return tables[i] < tables[j]
	})
	f.Tables, f.MoreTables = capNames(tables, briefTables)

	keys, err := s.reg.ConfigKeysReadWithin(ctx, s.runID, within)
	if err != nil {
		return f, fmt.Errorf("brief: configuration keys: %w", err)
	}
	var clean []string
	seen := map[string]bool{}
	for _, k := range keys {
		if k = briefName(k); k != "" && !seen[k] {
			seen[k] = true
			clean = append(clean, k)
		}
	}
	f.Keys, f.MoreKeys = capNames(clean, briefKeys)

	lines, err := briefPolicy(ctx, s, pol, within)
	if err != nil {
		return f, err
	}
	f.Policy, f.MorePolicy = capNames(lines, briefPolicyLines)
	return f, nil
}

// briefPolicy is every declared rule for the root, and for a directory the
// rules that govern a file the index holds in it.
func briefPolicy(ctx stdctx.Context, s *session, pol policy.Policy, within string) ([]string, error) {
	var lines []policy.RuleLine
	if within == "" {
		lines = pol.Lines()
	} else {
		paths, err := s.reg.FilePaths(ctx, s.runID)
		if err != nil {
			return nil, fmt.Errorf("brief: files: %w", err)
		}
		files := make([]string, 0, len(paths))
		for _, p := range paths {
			if strings.HasPrefix(p, within) {
				files = append(files, p)
			}
		}
		sort.Strings(files)
		governing := map[string]bool{}
		for _, f := range files {
			for _, l := range pol.Governing(f) {
				governing[l.Line] = true
			}
		}
		for _, l := range pol.Lines() {
			if governing[l.Line] {
				lines = append(lines, l)
			}
		}
	}
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, "- "+briefText(l.Line))
	}
	return out, nil
}

func capNames(names []string, n int) ([]string, int) {
	if len(names) <= n {
		return names, 0
	}
	return names[:n], len(names) - n
}

// briefCommands are the build and test commands the project's manifests
// name, for the directory when one is given. Script names from package.json
// are used only when they are one of a fixed few, so nothing the manifest
// says reaches the brief as text.
func briefCommands(ws tests.Workspace, dir string) []string {
	var out []string
	add := func(label, command, from string) {
		where := ""
		if from != "" && from != "." {
			where = " (in `" + from + "`)"
		}
		out = append(out, "- "+label+": `"+command+"`"+where)
	}
	if mod, ok := briefNearest(ws, dir, "go.mod"); ok {
		pkg := "./..."
		if rel := briefRel(mod, dir); rel != "." {
			pkg = "./" + rel + "/..."
		}
		add("Build", "go build "+pkg, mod)
		add("Test", "go test "+pkg, mod)
		add("Vet", "go vet "+pkg, mod)
	}
	if pkgDir, ok := briefNearest(ws, dir, "package.json"); ok {
		raw, _ := ws.ReadFile(path.Join(pkgDir, "package.json"))
		var manifest struct {
			Scripts map[string]json.RawMessage `json:"scripts"`
		}
		if json.Unmarshal(raw, &manifest) == nil {
			pm := "npm"
			switch {
			case briefHas(ws, pkgDir, "pnpm-lock.yaml"):
				pm = "pnpm"
			case briefHas(ws, pkgDir, "yarn.lock"):
				pm = "yarn"
			}
			for _, script := range []string{"build", "test", "lint", "typecheck"} {
				if _, ok := manifest.Scripts[script]; ok {
					add(strings.ToUpper(script[:1])+script[1:], pm+" run "+script, pkgDir)
				}
			}
		}
	}
	for _, py := range []string{"pyproject.toml", "pytest.ini", "setup.cfg"} {
		if d, ok := briefNearest(ws, dir, py); ok {
			add("Test", "python -m pytest", d)
			break
		}
	}
	if d, ok := briefNearest(ws, dir, "pom.xml"); ok {
		add("Test", "mvn test", d)
	}
	for _, gradle := range []string{"build.gradle", "build.gradle.kts"} {
		if d, ok := briefNearest(ws, dir, gradle); ok {
			cmd := "gradle test"
			if briefHas(ws, d, "gradlew") {
				cmd = "./gradlew test"
			}
			add("Test", cmd, d)
			break
		}
	}
	if d, ok := briefNearest(ws, dir, "Cargo.toml"); ok {
		add("Build", "cargo build", d)
		add("Test", "cargo test", d)
	}
	out = append(out,
		"- Before a change: `graphlume context \"<the task in plain English>\"`",
		"- Before you commit: `graphlume verify` (what the change broke, left untested or newly writes)")
	return out
}

// briefNearest finds name in dir or the nearest directory above it, up to the
// root, and returns the directory that holds it.
func briefNearest(ws tests.Workspace, dir, name string) (string, bool) {
	d := dir
	if d == "" {
		d = "."
	}
	for {
		if briefHas(ws, d, name) {
			return d, true
		}
		if d == "." {
			return "", false
		}
		d = path.Dir(d)
	}
}

// briefRel is p, a directory relative to the root ("" for the root), relative
// to base, a directory at or above it.
func briefRel(base, p string) string {
	switch {
	case p == "" || p == base:
		return "."
	case base == ".":
		return p
	}
	return strings.TrimPrefix(p, base+"/")
}

func briefHas(ws tests.Workspace, dir, name string) bool {
	_, ok := ws.ReadFile(path.Join(dir, name))
	return ok
}

// renderBrief writes the block.
func renderBrief(f briefFacts) string {
	var b strings.Builder
	line := func(s string) { b.WriteString(s + "\n") }
	section := func(title string, lines []string) {
		line("")
		line("### " + title)
		for _, l := range lines {
			line(l)
		}
	}

	if f.Dir == "" {
		b.WriteString(strings.TrimSuffix(agentGuidance, agentGuidanceClose+"\n"))
		b.WriteString(briefHeading)
		line("")
		line("Written by `graphlume brief --agents-md` from the index; rerun it after a")
		line("large change. Text between the GraphLume markers is replaced: keep your own notes outside them.")
	} else {
		line(agentGuidanceOpen)
		line("## GraphLume: " + briefText(f.Dir))
		line("")
		line("Written by `graphlume brief --agents-md --dir " + briefText(f.Dir) + "` from the index, for this directory.")
		line("The repository's root AGENTS.md has the full GraphLume guidance. In short:")
		line("")
		line("- Before changing code here, call `context` with the task in plain English.")
		line("- Before editing a symbol, read its `impact` (or `callers`).")
		line("- Every relationship carries a confidence; only `exact` was proven by a compiler.")
		line("- An empty result means UNRESOLVED, not absent.")
	}

	section("Commands", f.Commands)

	entries := f.Entries
	if len(entries) == 0 {
		entries = []string{"- None found: the index holds no route with a bound handler and no `main` that calls something it bound here."}
	}
	if f.MoreEntries {
		entries = append(entries, "- More: `graphlume tour`.")
	}
	section("Entry points", entries)

	section("Data and configuration (names only)", []string{
		"- Tables written: " + nameList(f.Tables, f.MoreTables, "`graphlume db`"),
		"- Configuration keys read: " + nameList(f.Keys, f.MoreKeys, "`graphlume config`") + ". Values are never read.",
	})

	section("ALWAYS / ASK / NEVER", briefRules)

	pol := f.Policy
	if len(pol) == 0 {
		if f.Dir == "" {
			pol = []string{"- No policy rule is declared in .graphlume.yml."}
		} else {
			pol = []string{"- No declared policy rule governs a file here."}
		}
	}
	if f.MorePolicy > 0 {
		pol = append(pol, fmt.Sprintf("- %d more: `graphlume policy explain`.", f.MorePolicy))
	}
	section("Policy", pol)

	line(agentGuidanceClose)
	return b.String()
}

func nameList(names []string, more int, cmd string) string {
	if len(names) == 0 {
		return "none found in the index (unresolved, not absent: " + cmd + ")"
	}
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = "`" + n + "`"
	}
	s := strings.Join(quoted, ", ")
	if more > 0 {
		s += fmt.Sprintf(", +%d more (%s)", more, cmd)
	}
	return s
}

// briefName keeps a name from the index safe to put in a Markdown code span
// inside an HTML comment's block: letters, digits and a few punctuation marks
// names and routes use. Anything else (a backtick, an angle bracket, a
// newline, a control character) is dropped, so no indexed name can close the
// markers or start Markdown of its own. Long names are cut.
func briefName(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n == briefNameRunes {
			break
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._-/:@$()[]{}*,= ", r) {
			b.WriteRune(r)
			n++
		}
	}
	return strings.TrimSpace(b.String())
}

// briefText is briefName for prose GraphLume wrote around a name (a policy
// line, a directory): the same characters plus quotes, uncut.
func briefText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._-/:@$()[]{}*,=\"' ", r) {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

// briefTourSource is the registry with its entry points narrowed to within,
// so a directory's brief ranks the entry points defined there.
type briefTourSource struct {
	*registry.Registry
	within string
}

func (b briefTourSource) EndpointReport(ctx stdctx.Context, runID int64) ([]registry.Endpoint, error) {
	all, err := b.Registry.EndpointReport(ctx, runID)
	if err != nil || b.within == "" {
		return all, err
	}
	var out []registry.Endpoint
	for _, e := range all {
		if strings.HasPrefix(e.HandlerPath, b.within) {
			out = append(out, e)
		}
	}
	return out, nil
}

func (b briefTourSource) FindSymbolsByName(ctx stdctx.Context, runID int64, name, kind string, limit int) ([]registry.SymbolHit, error) {
	if b.within == "" {
		return b.Registry.FindSymbolsByName(ctx, runID, name, kind, limit)
	}
	// The tour asks for a few; the ones in this directory may come after
	// many elsewhere, so a directory reads a wider page and keeps its own.
	all, err := b.Registry.FindSymbolsByName(ctx, runID, name, kind, max(limit, briefDirSymbolScan))
	if err != nil {
		return nil, err
	}
	var out []registry.SymbolHit
	for _, h := range all {
		if strings.HasPrefix(h.FilePath, b.within) {
			out = append(out, h)
		}
	}
	return out, nil
}
