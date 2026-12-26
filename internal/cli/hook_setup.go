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

	"github.com/sutrakam/graphlume/internal/claudeconfig"
	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/hookrouter"
	"github.com/sutrakam/graphlume/internal/tee"
)

const teeIgnore = tee.Dir + "/"

// ignoreFiles are the files that keep raw logs out of commits and out of what
// Claude reads.
var ignoreFiles = []string{".gitignore", ".claudeignore"}

// setupClaudeHook registers the hook in the project's .claude/settings.json,
// writes the default pipeline.toml when there is none, and lists the log
// directory in the ignore files. It returns what it changed.
//
// Every file is the repository's, and a checkout can hold a link in place of
// any of them, so each is written only when it is inside the project.
func setupClaudeHook(root string) ([]string, error) {
	return setupClaudeHookMode(root, hookModeCommand, claudeSharedSettings)
}

// The project settings files init --claude writes the hooks into: the shared
// one the repository commits, or with --personal the one Claude Code keeps
// out of it.
const (
	claudeSharedSettings   = "settings.json"
	claudePersonalSettings = "settings.local.json"
)

// The forms the PreToolUse hook is installed in (init --hook).
const (
	hookModeCommand = "command" // a process per tool call
	hookModeMCP     = "mcp"     // an mcp_tool call to the running server
)

// setupClaudeHookMode is setupClaudeHook for the form mode names, into the
// settings file named under .claude.
func setupClaudeHookMode(root, mode, file string) ([]string, error) {
	set := claudeconfig.SetHooks
	if mode == hookModeMCP {
		set = claudeconfig.SetHooksMCP
	}
	var did []string
	settings := filepath.Join(root, ".claude", file)
	if err := insideProject(root, settings); err != nil {
		return nil, err
	}
	for _, name := range ignoreFiles {
		if err := insideProject(root, filepath.Join(root, name)); err != nil {
			return nil, err
		}
	}
	// Tried before anything is written: a settings file that cannot be edited
	// leaves the project as it was.
	if data, err := claudeconfig.ReadFile(settings); err == nil || errors.Is(err, fs.ErrNotExist) {
		if _, err := set(data); err != nil {
			return nil, fmt.Errorf("register the hook: %s: %w", settings, err)
		}
	} else {
		return nil, fmt.Errorf("register the hook: %w", err)
	}
	if fi, err := os.Lstat(filepath.Join(root, IndexDir)); err == nil && !fi.IsDir() {
		return nil, fmt.Errorf("%s is not a directory; nothing was written", filepath.Join(root, IndexDir))
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return did, err
	}
	defer func() { _ = dir.Close() }()
	if err := dir.Mkdir(IndexDir, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
		return did, err
	}
	f, err := dir.OpenFile(filepath.FromSlash(hookrouter.ConfigFile), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	switch {
	case err == nil:
		_, err = f.WriteString(hookrouter.DefaultFile())
		if err = errors.Join(err, f.Close()); err != nil {
			return did, err
		}
		did = append(did, "wrote "+hookrouter.ConfigFile)
	case !errors.Is(err, fs.ErrExist):
		return did, err
	}
	for _, name := range ignoreFiles {
		added, err := addLine(filepath.Join(root, name), teeIgnore)
		if err != nil {
			return did, err
		}
		if added {
			did = append(did, "listed "+teeIgnore+" in "+name)
		}
	}
	// Made now, so the first tool calls find it ready instead of racing to
	// create it.
	if l, err := hookledger.Open(context.Background(), root); err == nil {
		_ = l.Close()
	}
	// Last, so the hook never runs in a project that is half set up.
	changed, err := claudeconfig.Edit(settings, set)
	if err != nil {
		return did, fmt.Errorf("register the hook: %w", err)
	}
	if changed {
		pre := "'" + claudeconfig.HookCommand + "'"
		if mode == hookModeMCP {
			pre = "an mcp_tool call to the running server's " + claudeconfig.HookMCPTool
		}
		did = append(did, "registered "+pre+" and '"+claudeconfig.PostHookCommand+"' in .claude/"+file)
	}
	return did, nil
}

// insideProject refuses a path whose file, or whose directory when the file
// does not exist, is a link out of the project.
func insideProject(root, path string) error {
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	for p := path; ; p = filepath.Dir(p) {
		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		at, err := filepath.EvalSymlinks(p)
		if err != nil {
			return fmt.Errorf("%s: %w; nothing was written", path, err)
		}
		if rel, err := filepath.Rel(real, at); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("%s leads outside the project (to %s); nothing was written", path, at)
		}
		return nil
	}
}

// listed reports whether an ignore file has the line.
func listed(data []byte, line string) bool {
	for _, l := range strings.Split(string(data), "\n") {
		if l = strings.TrimSpace(l); l == line || l == "/"+line {
			return true
		}
	}
	return false
}

// addLine appends a line to a file that does not have it, creating the file,
// in the file's own line ending.
func addLine(path, line string) (bool, error) {
	data, err := claudeconfig.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if listed(data, line) {
		return false, nil
	}
	text, nl := string(data), "\n"
	if strings.Contains(text, "\r\n") {
		nl = "\r\n"
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += nl
	}
	if errors.Is(err, fs.ErrNotExist) {
		// 0644: a file of the repository's, for everyone who checks it out.
		return true, writeFileAtomicMode(path, []byte(line+nl), 0o644)
	}
	return true, writeFileAtomic(path, []byte(text+line+nl))
}

// printClaudeHookSetup says what setupClaudeHook did.
func printClaudeHookSetup(out io.Writer, did []string) {
	if len(did) == 0 {
		_, _ = fmt.Fprintf(out, "%sThe Claude Code hook is already set up.\n", donePrefix(out))
		return
	}
	_, _ = fmt.Fprintf(out, "%sClaude Code hook:\n", donePrefix(out))
	for _, d := range did {
		_, _ = fmt.Fprintf(out, "  %s\n", d)
	}
	_, _ = fmt.Fprintln(out, "  Restart Claude Code in this project to start using it.")
}

// hookRegistered says whether a Claude Code settings file doctor reads
// names the GraphLume hook. A file that cannot be read counts as not naming it.
func hookRegistered(home, root string) bool {
	for _, path := range claudeSettings(home, root) {
		data, err := claudeconfig.ReadFile(path)
		if err != nil {
			continue
		}
		hooks, err := claudeconfig.PreToolHooks(data)
		if err != nil {
			continue
		}
		for _, h := range hooks {
			if h.Ours() {
				return true
			}
		}
	}
	return false
}

// hookChecks is what doctor says about the Claude Code hook. A project that
// does not use it is told so without a warning: it is optional.
func hookChecks(ctx context.Context, home, root string, lookPath func(string) (string, error)) []check {
	var ours, others, session []string
	var unreadable string
	caller := false
	onPath, sessionOnPath := true, true
	for _, path := range claudeSettings(home, root) {
		data, err := claudeconfig.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		var hooks []claudeconfig.Hook
		if err == nil {
			hooks, err = claudeconfig.PreToolHooks(data)
		}
		if err != nil {
			unreadable = path + ": " + err.Error()
			continue
		}
		// The SessionStart hook `setup --session-hook` writes runs graphlume at
		// every session start, so it is checked like the PreToolUse one.
		starts, _ := claudeconfig.SessionStartHooks(data)
		for _, h := range starts {
			if h.OursSession() {
				session = append(session, path)
				if strings.HasPrefix(h.Command, "graphlume ") {
					if _, err := lookPath("graphlume"); err != nil {
						sessionOnPath = false
					}
				}
			}
		}
		for _, h := range hooks {
			switch {
			case h.OursCaller():
				caller = true
			case h.Ours():
				ours = append(ours, path)
				if strings.HasPrefix(h.Command, "graphlume ") {
					if _, err := lookPath("graphlume"); err != nil {
						onPath = false
					}
				}
			case h.Covers("Bash"):
				// The program only: the rest of a command is the user's.
				others = append(others, hookProgram(h.Command)+" in "+path)
			}
		}
	}
	if unreadable != "" {
		return []check{{Name: "Claude hook", Status: "warn", Detail: unreadable,
			Impact: "the hook leaves every command alone while it cannot read the permission rules in that file", Remedy: "fix that file"}}
	}
	var sessionChecks []check
	if len(session) > 0 {
		sc := check{Name: "Claude session hook", Status: "ok", Detail: "SessionStart registered in " + strings.Join(session, ", ")}
		switch {
		case !sessionOnPath:
			sc.Status, sc.Detail = "warn", sc.Detail+", but graphlume is not on PATH"
			sc.Impact = "every session starts with a failing hook and without GraphLume's guidance"
			sc.Remedy = "put graphlume on PATH, or remove the hook with 'graphlume clean --agents'"
		case len(session) > 1:
			sc.Status = "warn"
			sc.Impact, sc.Remedy = "the guidance is printed once per registration at every session start", "keep one"
		}
		sessionChecks = append(sessionChecks, sc)
	}
	if len(ours) == 0 {
		return append([]check{{Name: "Claude hook", Status: "ok", Detail: "not registered (optional: graphlume init --claude)"}}, sessionChecks...)
	}
	var out []check
	reg := check{Name: "Claude hook", Status: "ok", Detail: "registered in " + strings.Join(ours, ", ")}
	switch {
	case !onPath:
		reg.Status, reg.Detail = "warn", reg.Detail+", but graphlume is not on PATH"
		reg.Remedy = "put graphlume on PATH, or write its full path in the hook's command"
	case len(ours) > 1:
		reg.Status = "warn"
		reg.Impact, reg.Remedy = "each registration with a different command runs on every call", "keep one"
	}
	out = append(append(out, reg), sessionChecks...)
	if !caller {
		out = append(out, check{Name: "Claude helper agents", Status: "ok",
			Detail: "the hooks are from an earlier version, so a helper agent may be pointed to text only its parent was sent; 'graphlume init --claude' adds the hook that tells them apart"})
	}

	if len(others) > 0 {
		sort.Strings(others)
		out = append(out, check{Name: "other Bash hooks", Status: "warn", Detail: strings.Join(others, ", "),
			Impact: "two hooks that rewrite Bash commands run at once on the same call, and which rewrite is used is not defined: a command can be wrapped twice or lose one of them",
			Remedy: "if the other hook rewrites commands, keep one: 'graphlume clean --agents' takes GraphLume's out, or remove the other from that file"})
	}
	if _, err := hookrouter.LoadConfig(root); err != nil {
		out = append(out, check{Name: "hook configuration", Status: "warn", Detail: err.Error(),
			Impact: "the hook passes every call through until it can be read", Remedy: "fix " + hookrouter.ConfigFile + ", or delete it and run 'graphlume init --claude'"})
	}
	if rules := hookRules(home, root, root); rules.CoversWrapper() {
		out = append(out, check{Name: "hook permissions", Status: "warn", Detail: "an allow rule covers 'graphlume hook wrap' for any command",
			Impact: "typed by hand or by an agent, 'graphlume hook wrap -- <command>' runs whatever it is given without asking; the hook itself wraps only what your other rules also allow",
			Remedy: "narrow it, for example to Bash(graphlume hook wrap -- go test *)"})
	}
	out = append(out, ledgerCheck(ctx, root))

	var missing []string
	for _, name := range ignoreFiles {
		data, err := claudeconfig.ReadFile(filepath.Join(root, name))
		if err != nil || !listed(data, teeIgnore) {
			missing = append(missing, name)
		}
	}
	ign := check{Name: "tee ignore rules", Status: "ok", Detail: teeIgnore + " is listed in " + strings.Join(ignoreFiles, " and ")}
	if len(missing) > 0 {
		ign = check{Name: "tee ignore rules", Status: "warn", Detail: teeIgnore + " is not listed in " + strings.Join(missing, " and "),
			Impact: "raw logs of failed commands, which are not redacted, could be committed or read back", Remedy: "run 'graphlume init --claude'"}
	}
	return append(out, ign)
}

// hookProgram is the program a hook command runs, or "a command" when that
// cannot be told from what might be a secret: an assignment, an argument.
func hookProgram(command string) string {
	for _, f := range strings.Fields(command) {
		if strings.Contains(f, "=") {
			continue
		}
		name := filepath.Base(filepath.ToSlash(strings.Trim(f, `"'`)))
		for _, r := range name {
			if r != '-' && r != '_' && r != '.' && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
				return "a command"
			}
		}
		if len(name) > 40 {
			return "a command"
		}
		return name
	}
	return "a command"
}

func ledgerCheck(ctx context.Context, root string) check {
	c := check{Name: "hook ledger", Status: "ok"}
	l, err := hookledger.OpenReadOnly(ctx, root)
	if errors.Is(err, fs.ErrNotExist) {
		c.Detail = "not created yet"
		return c
	}
	var quick, journal string
	if err == nil {
		quick, journal, err = l.Health(ctx)
		_ = l.Close()
	}
	switch {
	case err != nil:
		c.Status, c.Detail = "warn", err.Error()
	case quick != "ok":
		c.Status, c.Detail = "warn", "quick_check: "+quick
	case journal != "wal":
		c.Status, c.Detail = "warn", "journal mode is "+journal+", not wal"
		c.Impact = "the hook's writes block each other"
	default:
		c.Detail = "SQLite quick_check ok, WAL"
	}
	if c.Status == "warn" {
		c.Remedy = "delete .graphlume/" + hookledger.File + "; it is recreated, and only the savings history is lost"
	}
	return c
}

// cleanClaudeHooks takes GraphLume's hook out of Claude Code's settings, where
// it would otherwise run a command that is gone.
func cleanClaudeHooks(home, root string, dryRun bool) []string {
	return cleanClaudeHooksAt(claudeSettings(home, root), dryRun)
}

// cleanClaudeHooksAt is cleanClaudeHooks for the settings files named.
func cleanClaudeHooksAt(paths []string, dryRun bool) []string {
	var actions []string
	for _, path := range paths {
		data, err := claudeconfig.ReadFile(path)
		if err != nil {
			continue
		}
		after, err := claudeconfig.RemoveHook(data)
		if err != nil || string(after) == string(data) {
			continue
		}
		if !dryRun {
			if changed, err := claudeconfig.Edit(path, claudeconfig.RemoveHook); err != nil || !changed {
				continue
			}
		}
		actions = append(actions, fmt.Sprintf("Claude Code hook (%s)", path))
	}
	return actions
}
