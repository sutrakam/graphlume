package cli

// `graphlume agent` prints the registration a user must paste. This writes it.
//
// The merge is deliberately conservative: an MCP client's config file is the
// user's, not ours. It holds other servers and unrelated settings, and losing
// one because GraphLume rewrote the file would be a far worse bug than failing
// to install. So each file is parsed, only GraphLume's own entry is touched,
// and a file that cannot be parsed safely is reported with the manual step
// rather than overwritten. The clients and their formats live in clients.go.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/claudeconfig"
	"github.com/sutrakam/graphlume/internal/instrfile"
)

// claudeDesktopPath resolves the cross-platform path to Claude Desktop's config file.
func claudeDesktopPath(home string) string {
	switch runtime.GOOS {
	case "windows":
		if appdata := os.Getenv("APPDATA"); appdata != "" {
			return filepath.Join(appdata, "Claude", "claude_desktop_config.json")
		}
		return filepath.Join(home, "AppData", "Roaming", "Claude", "claude_desktop_config.json")
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
	default:
		if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
			return filepath.Join(xdg, "Claude", "claude_desktop_config.json")
		}
		return filepath.Join(home, ".config", "Claude", "claude_desktop_config.json")
	}
}

// mergeMCPConfig inserts spec under mcpServers[name], preserving every other
// key. A nil or empty `existing` yields a fresh document.
func mergeMCPConfig(existing []byte, name string, spec agentServerSpec) ([]byte, error) {
	return mergeJSONKey(existing, "mcpServers", name, stdioEntry(spec))
}

// guidanceCreate is created when missing: most agents read AGENTS.md (Codex,
// Cursor, Copilot, Devin/Windsurf, Antigravity, Zed, Cline, Roo, Junie, Amp,
// Goose, Augment, Kiro, Warp, OpenCode, Qwen, CodeBuddy).
const guidanceCreate = "AGENTS.md"

// guidanceUpdate are agent-specific instruction files. They are updated when
// the repository already has them and never created, so --rules does not
// scatter a file per agent into the project.
var guidanceUpdate = []string{
	"CLAUDE.md",
	"GEMINI.md",
	"QWEN.md",
	"CODEBUDDY.md",
	"WARP.md",
	".cursorrules",
	".windsurfrules",
	".clinerules",
	".roorules",
	".github/copilot-instructions.md",
}

// cliGuidanceOpen marks the block for agents that cannot use MCP.
const (
	cliGuidanceOpen  = "<!-- graphlume:cli-guidance -->"
	cliGuidanceClose = "<!-- /graphlume:cli-guidance -->"
)

// cliGuidance is for agents without an MCP client (Aider, for example). They
// can run shell commands, so the same answers come from the CLI.
const cliGuidance = cliGuidanceOpen + `
## GraphLume (command line)

This repository has a GraphLume index. Run these commands instead of grepping;
add --json for machine-readable output.

- Before changing code: ` + "`graphlume context \"<the task in plain English>\"`" + `
- Who calls a symbol: ` + "`graphlume callers <symbol>`" + `
- What a change can break: ` + "`graphlume impact --base main --head HEAD`" + `
- Routes, tables and settings: ` + "`graphlume api`" + `, ` + "`graphlume db`" + `, ` + "`graphlume config`" + `

Every relationship says how sure it is: exact means a compiler proved it;
anything else is a lead to check. An empty result means nothing was found, not
that nothing exists. If the index is missing, run ` + "`graphlume index`" + ` then ` + "`graphlume resolve`" + `.
` + cliGuidanceClose + "\n"

// injectAgentGuidance writes the guidance block into every agent-specific
// instruction file the repository already has and, only when agentsMD is true,
// into AGENTS.md (created when missing). Files that already carry the block are
// left alone.
func injectAgentGuidance(cmd *cobra.Command, root string, dryRun, agentsMD bool) error {
	return injectAgentGuidanceTo(cmd.OutOrStdout(), root, dryRun, agentsMD)
}

// agentsMDSkipped is the one line the guidance step prints when AGENTS.md
// would have been created or changed but --agents-md was not given. An
// always-on context file costs the agent tokens on every task, so the generic
// block is opt-in.
const agentsMDSkipped = "AGENTS.md skipped: the GraphLume block there is opt-in; pass --agents-md to write it"

// agentsMDSkipNote is the skip line among the guidance step's lines, or "".
func agentsMDSkipNote(lines string) string {
	for _, l := range strings.Split(lines, "\n") {
		if strings.HasSuffix(strings.TrimSpace(l), agentsMDSkipped) {
			return agentsMDSkipped
		}
	}
	return ""
}

// guidanceBlock and cliBlock are the two blocks GraphLume writes.
var (
	guidanceBlock = instrfile.Block{Open: agentGuidanceOpen, Close: agentGuidanceClose, Body: agentGuidance}
	cliBlock      = instrfile.Block{Open: cliGuidanceOpen, Close: cliGuidanceClose, Body: cliGuidance}
)

// guidanceTarget is one instruction file the guidance can go into.
type guidanceTarget struct {
	rel    string
	block  instrfile.Block
	create bool
}

// injectAgentGuidanceTo is injectAgentGuidance writing its per-file lines to
// out, so `init` can say it in one line instead.
func injectAgentGuidanceTo(out io.Writer, root string, dryRun, agentsMD bool) error {
	t, err := instrfile.OpenTree(root)
	if err != nil {
		return err
	}
	defer func() { _ = t.Close() }()
	agentsTarget := guidanceTarget{rel: guidanceCreate, block: guidanceBlock, create: true}
	if agentsMD {
		if err := ensureTarget(out, t, agentsTarget, dryRun); err != nil {
			return err
		}
	} else {
		// Without --agents-md AGENTS.md is neither created nor changed, and
		// a block already there is left as it is. The skip is said only when
		// the file would have been written.
		var would strings.Builder
		if err := ensureTarget(&would, t, agentsTarget, true); err == nil && guidanceChanges(would.String()) {
			guidanceLine(out, "info", agentsMDSkipped)
		}
	}
	for _, name := range guidanceUpdate {
		if err := ensureTarget(out, t, guidanceTarget{rel: name, block: guidanceBlock}, dryRun); err != nil {
			return err
		}
	}
	_, aiderErr := exec.LookPath("aider")
	return ensureTarget(out, t, guidanceTarget{rel: "CONVENTIONS.md", block: cliBlock, create: aiderErr == nil}, dryRun)
}

// ensureBlock is ensureTarget for one file under root.
func ensureBlock(out io.Writer, root, name, block, marker, closer string, create, dryRun bool) error {
	t, err := instrfile.OpenTree(root)
	if err != nil {
		return err
	}
	defer func() { _ = t.Close() }()
	return ensureTarget(out, t, guidanceTarget{
		rel: filepath.ToSlash(name), block: instrfile.Block{Open: marker, Close: closer, Body: block}, create: create,
	}, dryRun)
}

// ensureTarget brings one file's block up to date. A file GraphLume refuses to
// touch is reported as skipped and is not an error.
func ensureTarget(out io.Writer, t *instrfile.Tree, tg guidanceTarget, dryRun bool) error {
	f, err := t.Read(tg.rel)
	if errors.Is(err, fs.ErrNotExist) {
		if !tg.create {
			return nil
		}
		if dryRun {
			guidanceLine(out, "info", fmt.Sprintf("would create %s with guidance", tg.rel))
			return nil
		}
		if err := t.Create(tg.rel, createdGuidance(tg.block)); err != nil {
			return skipOrFail(out, tg.rel, err)
		}
		guidanceLine(out, "done", fmt.Sprintf("created %s with guidance", tg.rel))
		return nil
	}
	if err != nil {
		return skipOrFail(out, tg.rel, err)
	}
	next, edit := planGuidance(f.Data, tg.block)
	switch edit {
	case editNone:
		guidanceLine(out, "same", fmt.Sprintf("guidance already present in %s", tg.rel))
		return nil
	case editUnterminated:
		guidanceLine(out, "warn", fmt.Sprintf("guidance in %s has no end marker, so it was left as it is", tg.rel))
		return nil
	}
	done, would := "appended guidance to ", "would append guidance to "
	if edit == editUpdate {
		done, would = "updated guidance in ", "would update guidance in "
	}
	if dryRun {
		if err := t.Writable(f); err != nil {
			return skipOrFail(out, tg.rel, err)
		}
		guidanceLine(out, "info", would+tg.rel)
		return nil
	}
	if err := t.Write(f, next); err != nil {
		return skipOrFail(out, tg.rel, err)
	}
	guidanceLine(out, "done", done+tg.rel)
	return nil
}

// guidanceLine prints one guidance outcome. At a terminal it carries the
// mark every "what changed" line carries; written anywhere else (a buffer
// the summary reads back, a pipe) it is the bare line.
func guidanceLine(out io.Writer, kind, msg string) {
	if !colorSupported(out) {
		_, _ = fmt.Fprintln(out, msg)
		return
	}
	mark := map[string]string{
		"done": ansiGreen + "✔" + ansiReset, "same": ansiDim + "○" + ansiReset,
		"warn": ansiYellow + "⚠" + ansiReset, "info": ansiCyan + "ℹ" + ansiReset,
	}[kind]
	_, _ = fmt.Fprintf(out, "%s %s\n", mark, msg)
}

// skipOrFail reports a refusal as a skip, which is not an error, and returns
// any other error unchanged for the caller to count.
func skipOrFail(out io.Writer, rel string, err error) error {
	if r, ok := instrfile.IsRefusal(err); ok {
		guidanceLine(out, "warn", fmt.Sprintf("skipped %s (%s): %s", rel, r.Reason, r.Advice()))
		return nil
	}
	return err
}

// guidanceEdit is what ensureTarget does to an existing file.
type guidanceEdit int

const (
	editNone guidanceEdit = iota
	editAppend
	editUpdate
	editUnterminated
)

// planGuidance returns content with b brought up to date, and what that took.
// The block takes the file's line ends, so a CRLF file stays CRLF.
func planGuidance(content []byte, b instrfile.Block) ([]byte, guidanceEdit) {
	s := string(content)
	eol := eolOf(s)
	start := strings.Index(s, b.Open)
	if start < 0 {
		return []byte(appendGuidance(s, withEOL(b.Body, eol))), editAppend
	}
	end := strings.Index(s[start:], b.Close)
	if end < 0 {
		return content, editUnterminated
	}
	end += start + len(b.Close)
	end += eolAt(s, end)
	current := strings.ReplaceAll(s[start:end], "\r\n", "\n")
	body := withBrief(b.Body, current)
	if strings.TrimSpace(current) == strings.TrimSpace(body) {
		return content, editNone
	}
	return []byte(s[:start] + withEOL(body, eol) + s[end:]), editUpdate
}

// guidanceSeparator is what goes between a file's own text and the block
// appended after it: always one line end more than a blank line, whatever the
// text ends with, so taking the block out (stripDelimited) can take exactly
// this off again and give back the file's bytes.
func guidanceSeparator(eol string) string { return eol + eol }

// appendGuidance appends body (already in s's line ends) to s.
func appendGuidance(s, body string) string {
	if s == "" {
		return body
	}
	return s + guidanceSeparator(eolOf(s)) + body
}

// eolOf is the line end s uses: CRLF when it has one, LF otherwise.
func eolOf(s string) string {
	if strings.Contains(s, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// withEOL returns s, written with LF line ends, with eol in their place.
func withEOL(s, eol string) string {
	if eol == "\n" {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", eol)
}

// eolAt is the length of the line end at s[i:], 0 when there is none.
func eolAt(s string, i int) int {
	switch {
	case strings.HasPrefix(s[i:], "\r\n"):
		return 2
	case strings.HasPrefix(s[i:], "\n"):
		return 1
	}
	return 0
}

// createdGuidance is the content of a file created to hold b.
func createdGuidance(b instrfile.Block) []byte { return []byte(b.Body) }

// installResult is what happened to one client.
type installResult struct {
	Client string `json:"client"`
	Path   string `json:"path"`
	Action string `json:"action"` // created, updated, unchanged, skipped, manual
	Note   string `json:"note,omitempty"`
	Hook   string `json:"hook,omitempty"`
}

// matchClient checks if client name matches any of the filter strings in only.
func matchClient(name string, only []string) bool {
	if len(only) == 0 {
		return true
	}
	norm := func(s string) string {
		var b strings.Builder
		for _, r := range strings.ToLower(s) {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				b.WriteRune(r)
			}
		}
		return b.String()
	}
	nName := norm(name)
	for _, o := range only {
		nO := norm(o)
		if nO != "" && (strings.Contains(nName, nO) || strings.Contains(nO, nName)) {
			return true
		}
	}
	return false
}

// installClients writes GraphLume into every detected client (every client
// with createAll, or matching only). When projectOnly is true, only configurations
// located within root (such as .mcp.json, .cursor/mcp.json, .vscode/mcp.json) are written.
// It never stops at one client's problem: a file it cannot
// merge is reported as a manual step and the rest still install.
func installClients(home, root string, spec agentServerSpec, createAll, dryRun, projectOnly bool, only []string) ([]installResult, error) {
	clients := mcpClients(home, root)
	sort.Slice(clients, func(i, j int) bool { return clients[i].Name < clients[j].Name })

	var results []installResult
	for _, c := range clients {
		if projectOnly && !isProjectScoped(c, root) {
			continue
		}
		if !matchClient(c.Name, only) {
			continue
		}
		if c.OnlyIfExists {
			if _, err := os.Stat(c.Path); err != nil {
				continue
			}
		} else if named := projectOnly && len(only) > 0; !createAll && !named && !clientInstalled(c) {
			// A client named for this project is wanted here: its folder is
			// what this makes, so its absence says nothing.
			results = append(results, installResult{Client: c.Name, Path: c.Path, Action: "skipped", Note: "not detected"})
			continue
		}

		// A file its owner made read-only is a decision about it: install
		// replaced it anyway, through a rename that kept the 0444 mode.
		if fi, err := os.Stat(c.Path); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o200 == 0 {
			results = append(results, installResult{Client: c.Name, Path: c.Path, Action: "manual",
				Note: "the file is read-only; make it writable to let install edit it, or add the entry by hand"})
			continue
		}

		// A project config is a file of the repository, which can commit it
		// as a link out of the checkout: neither read nor written then.
		if isProjectScoped(c, root) {
			if err := refuseWriteOutOfRepository(c.Path); err != nil {
				results = append(results, installResult{Client: c.Name, Path: c.Path, Action: "manual", Note: err.Error()})
				continue
			}
		}
		var entry agentServerSpec
		if isProjectScoped(c, root) {
			entry = projectLevelSpec(spec, root)
			if c.WorkspaceVar != "" {
				entry.Args = append([]string{"--project", c.WorkspaceVar}, entry.Args...)
			}
		} else {
			entry = userLevelSpec(spec, root)
			if c.GUI {
				entry.Command = guiCommand(entry.Command)
			}
		}
		// The client may rewrite its own file while it is edited here
		// (Claude Code does, while it runs): claudeconfig.Apply checks the
		// file did not move under the edit, redoes it once, then gives up.
		if p := entryProfile(c, specProfile(entry)); p != "" && specProfile(entry) == "" {
			entry = withProfile(entry, p)
		}
		warning := toolLimitWarning(c, specProfile(entry))
		var readErr, mergeErr error
		var write func([]byte) error
		if !dryRun {
			write = func(merged []byte) error {
				if err := os.MkdirAll(filepath.Dir(c.Path), 0o750); err != nil {
					return fmt.Errorf("create directory for %s: %w", c.Name, err)
				}
				if err := writeFileAtomic(c.Path, merged); err != nil {
					return fmt.Errorf("write %s config: %w", c.Name, err)
				}
				return nil
			}
		}
		existing, merged, err := claudeconfig.Apply(c.Path,
			func() ([]byte, error) {
				b, err := readClientConfig(c, root)
				readErr = err
				return b, err
			},
			func(before []byte) ([]byte, error) {
				m, err := mergeClientConfig(c, before, entry)
				mergeErr = err
				return m, err
			}, write)
		switch {
		case readErr != nil && !errors.Is(readErr, os.ErrNotExist):
			results = append(results, installResult{Client: c.Name, Path: c.Path, Action: "manual", Note: "could not read: " + readErr.Error()})
			continue
		case mergeErr != nil:
			results = append(results, installResult{Client: c.Name, Path: c.Path, Action: "manual", Note: mergeErr.Error() + "; see " + c.Docs})
			continue
		case errors.Is(err, claudeconfig.ErrBusy):
			results = append(results, installResult{Client: c.Name, Path: c.Path, Action: "manual", Note: err.Error()})
			continue
		case err != nil:
			return results, err
		}

		action := "updated"
		switch {
		case existing == nil:
			action = "created"
		case string(existing) == string(merged):
			action = "unchanged"
		}
		if action == "created" && !dryRun {
			recordCreatedConfig(home, root, c.Path)
		}
		hook, err := installClientHook(home, root, c, dryRun)
		if err != nil {
			return results, err
		}
		results = append(results, installResult{Client: c.Name, Path: c.Path, Action: action, Note: warning, Hook: hook})
	}
	return results, nil
}

// wouldVerb turns a past-tense action into its dry-run form.
func wouldVerb(action string) string {
	switch action {
	case "created":
		return "would create"
	case "updated":
		return "would update"
	}
	return action
}

func printInstallResults(w io.Writer, results []installResult, dryRun bool) (written int) {
	for _, r := range results {
		switch r.Action {
		case "skipped":
			continue
		case "manual":
			_, _ = fmt.Fprintf(w, "manual  %-28s %s\n        %s\n", r.Client, r.Path, r.Note)
			continue
		}
		verb := r.Action
		if dryRun {
			verb = wouldVerb(r.Action)
		}
		if colorSupported(w) {
			// The action as a mark and a word, the client in bold: the same
			// shape as every other "what changed" list.
			mark := ansiGreen + "✔" + ansiReset
			if dryRun {
				mark = infoMark(w)
			} else if r.Action == "unchanged" {
				mark = ansiDim + "○" + ansiReset
			}
			_, _ = fmt.Fprintf(w, "%s %s%s%s\n", mark, alignText(verb, 13), alignText(ansiBold+r.Client+ansiReset, 29), dimText(r.Path))
		} else {
			_, _ = fmt.Fprintf(w, "%-13s %-28s %s\n", verb, r.Client, r.Path)
		}
		if r.Note != "" {
			_, _ = fmt.Fprintf(w, "              warning: %s\n", r.Note)
		}
		if r.Hook != "" {
			_, _ = fmt.Fprintf(w, "              hook: %s\n", r.Hook)
		}
		written++
	}
	return written
}

// clientShortName is the name --client and --only accept for a client: its
// lower-case words joined with hyphens ("Claude Code" is "claude-code").
func clientShortName(name string) string {
	var words []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			words = append(words, cur.String())
			cur.Reset()
		}
	}
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return strings.Join(words, "-")
}

// listedClients is the clients `install` configures automatically, by name.
func listedClients(home, root string) []mcpClient {
	clients := mcpClients(home, root)
	sort.Slice(clients, func(i, j int) bool { return clients[i].Name < clients[j].Name })
	out := clients[:0]
	for _, c := range clients {
		if !c.OnlyIfExists {
			out = append(out, c)
		}
	}
	return out
}

// printClientList shows every supported client: its short name, whether it
// was detected, the file GraphLume writes, and the agents that need a manual
// step.
func printClientList(w io.Writer, home, root string, spec agentServerSpec) {
	_, _ = fmt.Fprintln(w, "Configured automatically by `graphlume install` (the name is what --client accepts):")
	for _, c := range listedClients(home, root) {
		state := "not detected"
		if clientInstalled(c) {
			state = "detected"
		}
		_, _ = fmt.Fprintf(w, "  %-44s %-24s %-13s %s\n      %s\n", c.Name, clientShortName(c.Name), state, c.Path, hookSupport(c))
	}
	_, _ = fmt.Fprintln(w, "\nSet up by hand (their own command or settings screen):")
	for _, m := range manualClients() {
		_, _ = fmt.Fprintf(w, "  %s\n    %s\n", m.Name, m.Step(spec))
	}
	_, _ = fmt.Fprintln(w, "\nNo MCP client (use the CLI): Aider, Plandex. `graphlume install --rules` writes CONVENTIONS.md for Aider.")
	_, _ = fmt.Fprintln(w, "Remote MCP only: ChatGPT, Android Studio. Run `graphlume serve --http 127.0.0.1:7788` and see docs/guides/coding-agents.md.")
}

// clientListJSON is `install --list --json`.
type clientListJSON struct {
	Clients []clientListEntry `json:"clients"`
	Manual  []manualListEntry `json:"manual"`
}

type clientListEntry struct {
	Name     string `json:"name"`
	Client   string `json:"client"`
	Detected bool   `json:"detected"`
	Path     string `json:"path"`
	Hooks    string `json:"hooks"`
}

type manualListEntry struct {
	Client string `json:"client"`
	Step   string `json:"step"`
}

func clientListDoc(home, root string, spec agentServerSpec) clientListJSON {
	doc := clientListJSON{Clients: []clientListEntry{}, Manual: []manualListEntry{}}
	for _, c := range listedClients(home, root) {
		doc.Clients = append(doc.Clients, clientListEntry{
			Name: clientShortName(c.Name), Client: c.Name, Detected: clientInstalled(c),
			Path: c.Path, Hooks: hookSupport(c),
		})
	}
	for _, m := range manualClients() {
		doc.Manual = append(doc.Manual, manualListEntry{Client: m.Name, Step: m.Step(spec)})
	}
	return doc
}

func newInstallCmd(g *Global) *cobra.Command {
	var (
		dryRun      bool
		createAll   bool
		withRules   bool
		list        bool
		links       bool
		profileFlag string
		onlyClients []string
		clientFlag  []string
		noAgentsMD  bool
		agentsMD    bool
		noRules     bool
		localOnly   bool
	)
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Register GraphLume as an MCP server with detected coding agents",
		Long: `Writes GraphLume's MCP registration into the config file of every
detected coding agent, preserving every other server and setting already there.

Supported: Amp, Antigravity, Augment, Claude Code, Claude Desktop, Cline CLI,
Codebuff, CodeBuddy CLI, Codex CLI, Continue, Copilot CLI, Cursor (and its CLI),
Devin Desktop, Factory Droid, Gemini CLI, Goose, Junie, Kilo Code, Kimi Code CLI,
Kiro, LM Studio, mcphub.nvim, Qoder CLI, Qwen Code, Tabnine CLI, VS Code
(Copilot), Visual Studio (Windows), Warp, Windsurf and Zed. Run --list to see
which are detected here and the manual step for the rest.

A client counts as detected when its config file, config directory or command
exists. Pass --create to write every client's file regardless; --local with
--client <name> writes that client's project file without detecting it. A file GraphLume
cannot merge safely (for example JSON with comments) is reported with the manual
step and left untouched.

Pass --only <name> to restrict configuration to specific clients (e.g. --only claude-code).

Guidance goes into any agent instruction file the project already has
(CLAUDE.md, GEMINI.md, .cursorrules, ...), so the agent asks GraphLume before it
searches; --no-rules skips it. AGENTS.md is opt-in: pass --agents-md to create
it or add the GraphLume block to it.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, err := os.UserHomeDir()
			if err != nil {
				return fmt.Errorf("resolve home directory: %w", err)
			}
			root := g.Config().RepoRoot
			if profileFlag != "" {
				if err := checkProfileFlag(profileFlag); err != nil {
					return err
				}
			}
			spec := serverSpec(root, profileFlag)
			out := cmd.OutOrStdout()

			if (g.JSON || jsonFlag(cmd)) && !list {
				return fmt.Errorf("%w: '%s' prints text only and has no --json output unless it is --list; run it without --json", errInvalidArgument, cmd.CommandPath())
			}
			if list {
				if g.JSON || jsonFlag(cmd) {
					return emitJSON(out, clientListDoc(home, root, spec))
				}
				printClientList(out, home, root, spec)
				return nil
			}
			if links {
				printInstallLinks(out, root, profileFlag)
				return nil
			}

			if agentsMD && (noRules || noAgentsMD) {
				return fmt.Errorf("%w: --agents-md writes guidance into AGENTS.md and --no-rules/--no-agents-md skip it; pass one", errInvalidArgument)
			}
			onlyClients = pickClients(cmd, clientFlag, onlyClients, "only")
			if err := checkOnlyClients(home, root, onlyClients); err != nil {
				return err
			}
			results, err := installClients(home, root, spec, createAll, dryRun, localOnly, onlyClients)
			written := printInstallResults(out, results, dryRun)
			if err != nil {
				return err
			}

			if withRules && !noRules {
				if err := injectAgentGuidance(cmd, root, dryRun, agentsMD); err != nil {
					return err
				}
			}

			if written == 0 {
				_, _ = fmt.Fprintln(out, "\nNo coding agent was detected. Run 'graphlume install --list' to see every supported agent, or 'graphlume install --create' to write all their configs.")
				return nil
			}
			if dryRun {
				_, _ = fmt.Fprintln(out, "\nNothing was written. Run without --dry-run to apply.")
				return nil
			}
			_, _ = fmt.Fprintln(out, "\nRestart your agent, then ask it to use GraphLume.")
			if noRules || !withRules {
				noteLine(out, "Tip: ", "add guidance so your agent reaches for GraphLume instead of grepping: graphlume install --rules")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "report what would be written without writing it")
	cmd.Flags().BoolVar(&createAll, "create", false, "write every supported client's config, even where the client was not detected")
	cmd.Flags().BoolVar(&withRules, "rules", true, "add agent guidance to existing agent instruction files (and to AGENTS.md with --agents-md)")
	cmd.Flags().BoolVar(&noRules, "no-rules", false, "skip creating or updating AGENTS.md and instruction files")
	cmd.Flags().BoolVar(&agentsMD, "agents-md", false, "also create AGENTS.md or write the GraphLume block into it (opt-in)")
	cmd.Flags().BoolVar(&list, "list", false, "list every supported agent, whether it is detected, and manual steps for the rest")
	cmd.Flags().BoolVar(&links, "links", false, "display 1-click install deep links for Cursor, VS Code, Windsurf and LM Studio")
	addProfileFlag(cmd, &profileFlag, "")
	cmd.Flags().StringSliceVar(&clientFlag, "client", nil, "install only for specific clients (e.g. --client claude-code, --client cursor)")
	cmd.Flags().StringSliceVar(&onlyClients, "only", nil, "deprecated alias for --client")
	_ = cmd.Flags().MarkDeprecated("only", "use --client")
	cmd.Flags().BoolVar(&noAgentsMD, "no-agents-md", false, "deprecated: AGENTS.md is skipped unless --agents-md is given")
	_ = cmd.Flags().MarkDeprecated("no-agents-md", "AGENTS.md is skipped unless --agents-md is given")
	cmd.Flags().BoolVar(&localOnly, "local", false, "write only project-scoped configs (.mcp.json, .cursor/mcp.json, .vscode/mcp.json, ...)")
	cmd.Flags().BoolVar(&localOnly, "project-scope", false, "alias for --local")
	return cmd
}

// userLevelSpec is the entry for a config shared by every project on the
// machine (~/.claude.json, ~/.cursor/mcp.json, ...). It names no project:
// `graphlume serve` finds the index from the folder the agent runs in. Pinning
// it to root made the last project set up answer for every other one.
func userLevelSpec(spec agentServerSpec, root string) agentServerSpec {
	out := spec
	out.Args = nil
	for i := 0; i < len(spec.Args); i++ {
		a := spec.Args[i]
		if (a == "--project" || a == "--audit-log") && i+1 < len(spec.Args) {
			if a == "--project" || strings.HasPrefix(spec.Args[i+1], root) {
				i++
				continue
			}
		}
		out.Args = append(out.Args, a)
	}
	return out
}

// ownExecutable is this program's path, a variable so a test can name one.
var ownExecutable = os.Executable

// guiCommand is the command a desktop client's entry runs. Such a client does
// not start from a shell, so a bare "graphlume" is found only if its own PATH
// holds the folder the binary is in, which it usually does not. The path of
// this binary is written instead: the package manager's stable shim when it
// is one (the rule git hooks follow), so an upgrade does not break it. A
// command that is already a path is kept.
func guiCommand(command string) string {
	if filepath.IsAbs(command) {
		return command
	}
	exe, err := ownExecutable()
	if err != nil {
		return command
	}
	home, _ := os.UserHomeDir()
	if isStableShimPath(exe, home) {
		return exe
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved
	}
	return exe
}

// projectLevelSpec is the entry for a config inside the project (.mcp.json,
// .cursor/mcp.json, ...), a file teams commit. It carries no path of this
// machine: the agent starts the server in the project, so `graphlume serve`
// finds the index from there, and the audit log is named relative to the
// project root, where serve resolves it. Absolute paths made the committed
// file one person's.
func projectLevelSpec(spec agentServerSpec, root string) agentServerSpec {
	out := spec
	out.Args = nil
	for i := 0; i < len(spec.Args); i++ {
		a := spec.Args[i]
		if a == "--project" && i+1 < len(spec.Args) {
			i++
			continue
		}
		if a == "--audit-log" && i+1 < len(spec.Args) {
			p := spec.Args[i+1]
			if rel, err := filepath.Rel(root, p); err == nil && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel) {
				out.Args = append(out.Args, a, filepath.ToSlash(rel))
				i++
				continue
			}
		}
		out.Args = append(out.Args, a)
	}
	return out
}

// guidanceSummary turns injectAgentGuidance's per-file lines into the one line
// `init` prints: it reported every file and then the same thing again as a
// summary, and a fifth run of `init --all` said it all a fifth time.
func guidanceSummary(lines string) string {
	var created, appended, updated, present []string
	for _, l := range strings.Split(strings.TrimSpace(lines), "\n") {
		switch {
		case strings.HasPrefix(l, "created ") && strings.HasSuffix(l, " with guidance"):
			created = append(created, strings.TrimSuffix(strings.TrimPrefix(l, "created "), " with guidance"))
		case strings.HasPrefix(l, "appended guidance to "):
			appended = append(appended, strings.TrimPrefix(l, "appended guidance to "))
		case strings.HasPrefix(l, "updated guidance in "):
			updated = append(updated, strings.TrimPrefix(l, "updated guidance in "))
		case strings.HasPrefix(l, "guidance already present in "):
			present = append(present, strings.TrimPrefix(l, "guidance already present in "))
		}
	}
	var parts []string
	if len(created) > 0 {
		parts = append(parts, "created "+strings.Join(created, ", "))
	}
	if len(appended) > 0 {
		parts = append(parts, "added to "+strings.Join(appended, ", "))
	}
	if len(updated) > 0 {
		parts = append(parts, "updated in "+strings.Join(updated, ", "))
	}
	if len(parts) == 0 {
		if len(present) == 0 {
			return ""
		}
		return "Agent guidance already in " + strings.Join(present, ", ")
	}
	return "Agent guidance: " + strings.Join(parts, "; ")
}
