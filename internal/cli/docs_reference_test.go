package cli

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// The tests in this file hold docs/CLI.md, the CLI reference, to the command
// tree NewRoot builds. An auditor found the reference describing flags that no
// longer exist (setup --workspace), a command that never existed (missed),
// defaults that had changed (bus-factor --commits, the MCP profile) and a
// stale copy under docs/reference/. Each of those is a fact the code already
// states, so the reference is compared with the code instead of with a reader's
// memory of it.

// cliDoc is docs/CLI.md split into its headed sections.
type cliDoc struct {
	text     string
	headings []cliHeading
}

type cliHeading struct {
	level int
	title string
	body  string // the heading line and everything up to the next heading of the same or a higher level
}

func readCLIDoc(t *testing.T) cliDoc {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "CLI.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	lines := strings.Split(text, "\n")
	type at struct{ line, level int }
	var marks []at
	fence := false
	for i, l := range lines {
		if strings.HasPrefix(l, "```") {
			fence = !fence
			continue
		}
		if fence || !strings.HasPrefix(l, "#") {
			continue
		}
		n := len(l) - len(strings.TrimLeft(l, "#"))
		marks = append(marks, at{i, n})
	}
	doc := cliDoc{text: text}
	for k, m := range marks {
		end := len(lines)
		for _, next := range marks[k+1:] {
			if next.level <= m.level {
				end = next.line
				break
			}
		}
		doc.headings = append(doc.headings, cliHeading{
			level: m.level,
			title: lines[m.line],
			body:  strings.Join(lines[m.line:end], "\n"),
		})
	}
	return doc
}

// names reports whether a heading names the command path: "`index export`"
// or "`plan-change <symbol>`" name their command; "`index`" does not name
// "index export".
func (h cliHeading) names(path string) bool {
	return strings.Contains(h.title, "`"+path+"`") || strings.Contains(h.title, "`"+path+" ")
}

// section is the text of every heading that names path, joined.
func (d cliDoc) section(path string) string {
	var parts []string
	for _, h := range d.headings {
		if h.names(path) {
			parts = append(parts, h.body)
		}
	}
	return strings.Join(parts, "\n")
}

// visibleCommands walks the tree under root and returns every command a user
// can see in --help, keyed by its path without the root name.
func visibleCommands(root *cobra.Command) map[string]*cobra.Command {
	out := map[string]*cobra.Command{}
	var walk func(prefix string, c *cobra.Command)
	walk = func(prefix string, c *cobra.Command) {
		for _, sub := range c.Commands() {
			if sub.Hidden || sub.Name() == "help" {
				continue
			}
			path := strings.TrimSpace(prefix + " " + sub.Name())
			out[path] = sub
			if path != "completion" { // bash, zsh, fish, powershell: cobra's own
				walk(path, sub)
			}
		}
	}
	walk("", root)
	return out
}

func sortedKeys(m map[string]*cobra.Command) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// docSection is the reference text for the command at path: the sections of
// the headings that name it, or, for a subcommand no heading names, the
// section of its nearest named ancestor when that section mentions it
// (`indexers install` is documented inside ### `indexers`). It returns "" when
// neither holds.
func (d cliDoc) docSection(path string) string {
	if sec := d.section(path); sec != "" {
		return sec
	}
	words := strings.Fields(path)
	for i := len(words) - 1; i >= 1; i-- {
		sec := d.section(strings.Join(words[:i], " "))
		if sec == "" {
			continue
		}
		if strings.Contains(sec, "`"+path) || strings.Contains(sec, "graphlume "+path) {
			return sec
		}
		return ""
	}
	return ""
}

// TestEveryCommandAndSubcommandHasASection: TestEveryCommandIsDocumented
// looks at top-level commands only, so a subcommand (system index, workspace
// list) could be added and never documented.
func TestEveryCommandAndSubcommandHasASection(t *testing.T) {
	parallelTest(t)
	doc := readCLIDoc(t)
	cmds := visibleCommands(NewRoot())
	for _, path := range sortedKeys(cmds) {
		if doc.docSection(path) == "" {
			t.Errorf("docs/CLI.md does not document `%s`: name it in a heading (### `%s`), or describe it as `%s` in its parent's section; then run scripts/sync-cli-reference.sh", path, path, path)
		}
	}
}

// ownFlags are the flags --help lists for c under "Flags:", without --help.
func ownFlags(c *cobra.Command, fn func(*pflag.Flag)) {
	inherited := c.InheritedFlags()
	c.LocalFlags().VisitAll(func(f *pflag.Flag) {
		if f.Hidden || f.Name == "help" || inherited.Lookup(f.Name) != nil {
			return
		}
		fn(f)
	})
}

// lookupInTree finds name among the flags of c and of every command under it.
func lookupInTree(c *cobra.Command, name string) bool {
	if c.Flags().Lookup(name) != nil || c.InheritedFlags().Lookup(name) != nil {
		return true
	}
	for _, sub := range c.Commands() {
		if lookupInTree(sub, name) {
			return true
		}
	}
	return false
}

// TestEveryFlagIsInItsCommandsSection: a flag --help lists and the reference
// never mentions is a flag nobody finds; a flag the reference tables for a
// command that does not have it is worse (setup --workspace, setup
// --keep-nested).
func TestEveryFlagIsInItsCommandsSection(t *testing.T) {
	parallelTest(t)
	doc := readCLIDoc(t)
	cmds := visibleCommands(NewRoot())
	for _, path := range sortedKeys(cmds) {
		c := cmds[path]
		sec := doc.docSection(path)
		if sec == "" {
			continue // reported by TestEveryCommandAndSubcommandHasASection
		}
		ownFlags(c, func(f *pflag.Flag) {
			if !mentionsFlag(sec, f.Name) {
				t.Errorf("`%s --%s` is not mentioned in the docs/CLI.md section for `%s`", path, f.Name, path)
			}
		})
		// A flag table under a heading that names only this command lists
		// flags of this command or of its subcommands.
		for _, h := range doc.headings {
			if !h.names(path) || !headingNamesOnly(h.title, path) {
				continue
			}
			for _, name := range tableFlags(ownText(h.body)) {
				if !lookupInTree(c, name) {
					t.Errorf("docs/CLI.md's flag table for `%s` lists --%s, which neither `%s` nor its subcommands have", path, name, path)
				}
			}
		}
	}
}

// defaultAllowed are flag-table defaults that are not the cobra default
// because the flag's default is worked out when the command runs; the prose
// says how, and the reason is recorded here.
var defaultAllowed = map[string]string{
	"snapshot pack --out":            "empty flag; the command fills in .graphlume/snapshot.tar.gz",
	"resolve --timeout":              "zero flag; the configured accuracy.indexers.timeout applies, 10m by default",
	"doctor --compare-to":            "the row's stated default is --tolerance's, named in the same row",
	"doctor --enrich-log":            "empty flag; .graphlume/logs/enrich.log is read when present",
	"scope --max-files":              "zero flag; the command's budget is 10",
	"sbom --timestamp":               "empty flag; no timestamp is written",
	"rename --max-sites":             "zero flag; 2000 applies",
	"rename --contract-out":          "empty flag; the command fills in .graphlume/rename-contract.json",
	"docs --out":                     "empty flag means stdout",
	"impact --head":                  "empty flag means HEAD",
	"impact --min-confidence":        "empty flag; medium applies",
	"impact --limit":                 "zero flag; 40 rows per section, 200 impacted rows with --json, 100 sites with --enumerate",
	"pr-impact --base":               "empty flag; origin/main, main or master, whichever exists",
	"system impact --min-confidence": "empty flag; medium applies, as for impact",
	"communities --algorithm":        "empty flag; leiden applies",
	"communities --min-confidence":   "empty flag; medium applies",
	"serve --audit-log":              "empty flag; $GRAPHLUME_AUDIT_LOG applies",
	"serve --profile":                "empty flag; mcp.profile, else minimal (config.DefaultProfile)",
	"ui --port":                      "7777 unless $GRAPHLUME_UI_PORT is set; the row says both",
	"resolve --workers":              "zero flag; $GRAPHLUME_GOTYPES_WORKERS applies, else the CPUs",
	"handoff --client":               "empty flag; the brief is written for claude-code",
	"affected --head":                "empty flag means HEAD, as for impact",
	"deprecated --min-confidence":    "empty flag; callers of every tier count",
}

// docDefault pulls the default a flag-table row states: "(default 50)",
// "(default `medium`)", "default `minimal`". ok is false when the row states
// none, or states it in words ("default: the working tree against HEAD").
var (
	defaultTicked = regexp.MustCompile("[Dd]efault:? `([^`]*)`")
	defaultBare   = regexp.MustCompile(`\([Dd]efault:? ([^\s;,)]+)[;,)]`)
)

func docDefault(row string) (string, bool) {
	cells := strings.Split(row, "|")
	if len(cells) < 3 {
		return "", false
	}
	text := strings.Join(cells[2:], "|")
	if m := defaultTicked.FindStringSubmatch(text); m != nil {
		return m[1], true
	}
	if m := defaultBare.FindStringSubmatch(text); m != nil {
		return m[1], true
	}
	return "", false
}

// sameDefault compares a stated default with pflag's DefValue: numbers by
// value (0.10 is 0.1), slices by their elements, strings after quotes.
func sameDefault(doc, def string) bool {
	doc = strings.Trim(doc, `"'`)
	if doc == def {
		return true
	}
	if a, err := strconv.ParseFloat(doc, 64); err == nil {
		if b, err := strconv.ParseFloat(def, 64); err == nil {
			return a == b
		}
	}
	if strings.HasPrefix(def, "[") && strings.HasSuffix(def, "]") {
		return strings.ReplaceAll(doc, " ", "") == strings.Trim(def, "[]")
	}
	return false
}

// TestFlagTableDefaultsMatchTheCode: --commits was "(default 500)" in the
// reference and 5000 in the code; the MCP profile was "default `compact`"
// and "standard (default)" against minimal. A default a flag-table row states
// must be the one --help prints, unless defaultAllowed explains why not.
func TestFlagTableDefaultsMatchTheCode(t *testing.T) {
	parallelTest(t)
	doc := readCLIDoc(t)
	cmds := visibleCommands(NewRoot())
	for _, h := range doc.headings {
		// The commands this heading names.
		var named []string
		for _, path := range sortedKeys(cmds) {
			if h.names(path) {
				named = append(named, path)
			}
		}
		if len(named) == 0 {
			continue
		}
		for _, row := range strings.Split(ownText(h.body), "\n") {
			m := tableRowFlag.FindStringSubmatch(row)
			if m == nil {
				continue
			}
			stated, ok := docDefault(row)
			if !ok {
				if strings.Contains(row, "(default)") || strings.Contains(row, "` (default)") {
					stated, ok = defaultMarkedValue(row)
				}
				if !ok {
					continue
				}
			}
			name := m[1]
			for _, path := range named {
				f := cmds[path].Flags().Lookup(name)
				if f == nil {
					continue
				}
				key := path + " --" + name
				if _, allowed := defaultAllowed[key]; allowed {
					continue
				}
				if !sameDefault(stated, f.DefValue) {
					t.Errorf("docs/CLI.md says `%s` defaults to %q; --help says %q", key, stated, f.DefValue)
				}
			}
		}
	}
}

// defaultMarkedValue reads "`minimal`, `standard` (default), `full`": the
// value written just before "(default)".
func defaultMarkedValue(row string) (string, bool) {
	i := strings.Index(row, "` (default)")
	if i < 0 {
		return "", false
	}
	j := strings.LastIndex(row[:i], "`")
	if j < 0 {
		return "", false
	}
	return row[j+1 : i], true
}

// syncCLIReference is what scripts/sync-cli-reference.sh does: docs/CLI.md
// with every relative link given one more "../", since the copy lives one
// directory deeper.
var mdLink = regexp.MustCompile(`\]\(([^)\s]+)\)`)

func syncCLIReference(src string) string {
	return mdLink.ReplaceAllStringFunc(src, func(m string) string {
		target := m[2 : len(m)-1]
		for _, p := range []string{"http:", "https:", "mailto:", "#", "/"} {
			if strings.HasPrefix(target, p) {
				return m
			}
		}
		return "](../" + target + ")"
	})
}

// TestTheCLIReferenceCopyMatches: the reference copy of the CLI page is
// written from docs/CLI.md by a sync script, and had drifted by 175 lines
// (rust-analyzer and scip-clang pins, a sub-folders section) with nothing
// failing. The copy is not in every checkout; where it is absent there is
// nothing to compare.
func TestTheCLIReferenceCopyMatches(t *testing.T) {
	parallelTest(t)
	src, err := os.ReadFile(filepath.Join("..", "..", "docs", "CLI.md"))
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join("..", "..", "docs", "reference", "cli.md") // publish: private path
	cp, err := os.ReadFile(copyPath)
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("no reference copy of the CLI page in this checkout")
	}
	if err != nil {
		t.Fatal(err)
	}
	if want := syncCLIReference(string(src)); want != string(cp) {
		wl, gl := strings.Split(want, "\n"), strings.Split(string(cp), "\n")
		line := 0
		for line < len(wl) && line < len(gl) && wl[line] == gl[line] {
			line++
		}
		t.Errorf("%s is not the sync of docs/CLI.md (first difference at line %d); run the CLI reference sync script", copyPath, line+1)
	}
}

// TestFlagUsageHasNoAccidentalPlaceholder: pflag reads the first `quoted`
// word of a flag's usage as the name of its value, so init's
// "... this is `graphlume semantic enable`" printed as
// "--semantic graphlume semantic enable". A backtick in a usage string is
// allowed only as a deliberate placeholder: one upper-case word, such as
// `FILE`.
func TestFlagUsageHasNoAccidentalPlaceholder(t *testing.T) {
	parallelTest(t)
	placeholder := regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	var walk func(path string, c *cobra.Command)
	walk = func(path string, c *cobra.Command) {
		c.LocalFlags().VisitAll(func(f *pflag.Flag) {
			if !strings.Contains(f.Usage, "`") {
				return
			}
			name, _ := pflag.UnquoteUsage(f)
			if placeholder.MatchString(name) {
				return
			}
			key := strings.TrimSpace(path + " --" + f.Name)
			if reason, ok := placeholderAllowed[key]; ok {
				t.Logf("%s: allowed for now: %s", key, reason)
				return
			}
			t.Errorf("`%s`: its usage quotes %q in backticks, which --help prints as the flag's value name (\"--%s %s\"); use quotes or plain words", key, name, f.Name, name)
		})
		for _, sub := range c.Commands() {
			walk(strings.TrimSpace(path+" "+sub.Name()), sub)
		}
	}
	walk("", NewRoot())
}

// placeholderAllowed lists offenders in files another change owns at the
// time of writing; each entry goes when its usage string is fixed.
var placeholderAllowed = map[string]string{}

// ownText is a section without its sub-sections: a "#### Sparse workspaces"
// under `index` can table flags of other commands.
func ownText(body string) string {
	lines := strings.Split(body, "\n")
	for i, l := range lines[1:] {
		if strings.HasPrefix(l, "#") {
			return strings.Join(lines[:i+1], "\n")
		}
	}
	return body
}

// headingNamesOnly reports whether every backticked command in title is path
// (with or without argument placeholders).
func headingNamesOnly(title, path string) bool {
	for _, m := range regexp.MustCompile("`([^`]*)`").FindAllStringSubmatch(title, -1) {
		if m[1] != path && !strings.HasPrefix(m[1], path+" <") && !strings.HasPrefix(m[1], path+" [") {
			return false
		}
	}
	return true
}

var flagMention = regexp.MustCompile(`--([a-z0-9][a-z0-9-]*)`)

func mentionsFlag(text, name string) bool {
	for _, m := range flagMention.FindAllStringSubmatch(text, -1) {
		if m[1] == name {
			return true
		}
	}
	return false
}

// tableFlags returns the flags named in the first cell of a Markdown table row.
var tableRowFlag = regexp.MustCompile("^\\|\\s*`(?:-[a-zA-Z], )?--([a-z0-9][a-z0-9-]*)")

func tableFlags(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if m := tableRowFlag.FindStringSubmatch(l); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}

// TestDocsSyncGlobalFlags: every flag the root gives every command is in
// docs/CLI.md, as a row of the "Global flags" table or in a section headed by
// a global flag (### `--pprof` also covers --pprof-out), and every row of
// that table names a real global flag. --allow-root, which decides whether a
// command runs as root at all, would otherwise go unnamed.
func TestDocsSyncGlobalFlags(t *testing.T) {
	parallelTest(t)
	doc := readCLIDoc(t)
	rows := map[string]bool{}
	var elsewhere strings.Builder
	found := false
	for _, h := range doc.headings {
		title := strings.TrimSpace(strings.TrimLeft(h.title, "#"))
		switch {
		case title == "Global flags":
			found = true
			for _, l := range strings.Split(h.body, "\n") {
				cells := strings.Split(l, "|")
				if len(cells) < 3 || strings.HasPrefix(strings.TrimSpace(cells[1]), "---") {
					continue
				}
				for _, m := range flagMention.FindAllStringSubmatch(cells[1], -1) {
					rows[m[1]] = true
				}
			}
		case strings.HasPrefix(title, "`--"):
			elsewhere.WriteString(h.body)
		}
	}
	if !found {
		t.Fatal(`docs/CLI.md has no "Global flags" section`)
	}
	pf := NewRoot().PersistentFlags()
	pf.VisitAll(func(f *pflag.Flag) {
		if f.Hidden || rows[f.Name] || mentionsFlag(elsewhere.String(), f.Name) {
			return
		}
		t.Errorf("global flag --%s is neither in docs/CLI.md's Global flags table nor in a section headed by a global flag", f.Name)
	})
	for name := range rows {
		if pf.Lookup(name) == nil {
			t.Errorf("docs/CLI.md's Global flags table lists --%s, which is not a global flag", name)
		}
	}
}
