package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/sutrakam/graphlume/internal/binname"
	"github.com/sutrakam/graphlume/internal/gitexec"
)

// Keeping the index current is a scheduling problem, and there are exactly two
// honest ways to solve it: watch the filesystem (`graphlume watch`, a process
// that must be running) or hook the moment the tree reaches a state worth
// indexing (a commit). The second needs no daemon and no editor integration,
// which is why it exists: a portal reading a three-day-old index is worse than
// one reading none, because it looks current.
//
// A commit hook is a file GraphLume writes into someone's repository, so the
// rules here are deliberately conservative:
//
//   - never clobber a hook that is already there; append inside markers;
//   - be idempotent — installing twice leaves one block, not two;
//   - remove exactly what was added and nothing else;
//   - never fail the commit. A re-index that errors must not cost work.
const (
	hookBegin = "# >>> graphlume post-commit (managed) >>>"
	hookEnd   = "# <<< graphlume post-commit (managed) <<<"

	// postCommitName is the primary hook GraphLume writes.
	postCommitName = "post-commit"
)

var managedHookNames = []string{"post-commit", "post-merge", "post-checkout", "post-rewrite"}

// hookBody generates the managed block for a specific git hook.
// It executes serialized background auto-index, folding overlapping runs
// and logging to .graphlume/logs/auto-index.log.
func hookBody(binary string, hookName ...string) string {
	name := postCommitName
	if len(hookName) > 0 && hookName[0] != "" {
		name = hookName[0]
	}
	var b strings.Builder
	b.WriteString(hookBegin + "\n")
	b.WriteString("# Re-indexes this repository after commits, merges and branch switches so the graph,\n")
	b.WriteString("# the portal and any connected agent describe the code you just updated.\n")
	b.WriteString("# Runs serialized background auto-index and never fails a git operation.\n")
	switch name {
	case "post-checkout":
		b.WriteString("# Only run on branch switches ($3 == 1), not on single-file checkouts ($3 == 0).\n")
		b.WriteString("if [ \"$3\" = \"1\" ] && command -v " + shellQuote(binary) + " >/dev/null 2>&1; then\n")
	case "post-rewrite":
		b.WriteString("# Once at the end of a rebase ($1 == rebase); an amend already ran post-commit.\n")
		b.WriteString("if [ \"$1\" = \"rebase\" ] && command -v " + shellQuote(binary) + " >/dev/null 2>&1; then\n")
	default:
		b.WriteString("if command -v " + shellQuote(binary) + " >/dev/null 2>&1; then\n")
	}
	// The work tree whose commit ran this hook, asked of Git rather than taken
	// from where the hook file lives: hooks are shared by every linked
	// worktree of a repository, so the file's location names none of them.
	args := "auto-index"
	if name == "post-rewrite" {
		args = "auto-index --after-rewrite"
	}
	b.WriteString("  (" + shellQuote(binary) + ` --project "$(git rev-parse --show-toplevel 2>/dev/null)" ` + args + ` >/dev/null 2>&1) &` + "\n")
	b.WriteString("fi\n")
	b.WriteString(hookEnd + "\n")
	return b.String()
}

// hooksInWorkTree reports whether the hook directory is part of the work tree,
// where it is committed, rather than inside .git or outside the repository.
func hooksInWorkTree(root string) bool {
	dir, err := hooksDir(root)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	first := strings.SplitN(filepath.ToSlash(rel), "/", 2)[0]
	return first != ".git"
}

// workTreeHookSnippet is the line to add to a hook that GraphLume does not
// manage: husky, lefthook or any hook directory committed in the work tree. It
// prefers the absolute path of the binary when one is known and falls back to
// whatever `command -v graphlume` finds, so a teammate whose binary lives
// elsewhere still gets the update, and a machine without it does nothing and
// never fails the git operation.
func workTreeHookSnippet(abs string) string {
	var b strings.Builder
	if filepath.IsAbs(abs) {
		b.WriteString("B=" + shellQuote(abs) + `; [ -x "$B" ] || B="$(command -v graphlume 2>/dev/null)"; `)
	} else {
		b.WriteString(`B="$(command -v graphlume 2>/dev/null)"; `)
	}
	b.WriteString(`[ -n "$B" ] && ("$B" --project "$(git rev-parse --show-toplevel 2>/dev/null)" auto-index >/dev/null 2>&1 &)`)
	return b.String()
}

// shellQuote renders s safe to paste into a POSIX shell script. Paths with
// spaces are ordinary on macOS, and an unquoted one silently produces a hook
// that does nothing.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func newHooksCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hooks",
		Short: "Keep the index current by re-indexing on commits, merges and branch checkouts",
		Long: "Installs Git hooks (post-commit, post-merge, post-checkout and post-rewrite) that re-index\n" +
			"this repository after each commit, merge, or branch switch, so the portal\n" +
			"and any connected agent describe the code you just updated.\n\n" +
			"Hooks are written inside marked delimiters. Existing hooks are preserved,\n" +
			"and 'hooks uninstall' removes exactly the marked block. The hooks run\n" +
			"serialized in the background and cannot fail a git operation.",
	}
	cmd.AddCommand(newHooksInstallCmd(g), newHooksUninstallCmd(g), newHooksStatusCmd(g))
	return cmd
}

func newHooksInstallCmd(g *Global) *cobra.Command {
	var binary string
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Write managed hooks (post-commit, post-merge, post-checkout, post-rewrite) into this repository",
		RunE: func(cmd *cobra.Command, _ []string) error {
			root := g.Config().RepoRoot
			if binary == "" {
				binary = resolveOwnBinary(root)
			} else if err := checkHookBinary(binary); err != nil {
				return err
			}
			st, err := InstallCommitHook(root, binary)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if g.JSON {
				return emitJSON(out, map[string]any{
					"binary": binary, "result": st, "hooks": AllHooksStatus(root),
				})
			}
			switch {
			case st.AlreadyCurrent:
				fmt.Fprintf(out, "%sAlready installed — %s\n", donePrefix(out), st.Path)
			case st.Appended:
				fmt.Fprintf(out, "%sAppended GraphLume's block to existing hooks in %s\n", donePrefix(out), filepath.Dir(st.Path))
			default:
				fmt.Fprintf(out, "%sInstalled managed hooks (post-commit, post-merge, post-checkout, post-rewrite)\n  %s\n", donePrefix(out), filepath.Dir(st.Path))
			}
			if hooksInWorkTree(root) {
				// Shared hooks (husky, lefthook, .githooks) belong to the
				// team's tooling: say the exact line to add to theirs.
				abs := binary
				if !filepath.IsAbs(abs) {
					if exe, err := os.Executable(); err == nil {
						abs = exe
					}
				}
				fmt.Fprintf(out, "\n  These hooks are committed in the work tree. If your hook runner (husky, lefthook) manages them,\n"+
					"  add this line to the post-commit, post-merge, post-checkout and post-rewrite entries:\n    %s\n", workTreeHookSnippet(abs))
			}
			fmt.Fprintf(out, "  Runs: %s auto-index (serialized background pass, logs to .graphlume/logs/auto-index.log)\n", binary)
			// A hook that is not a shell script is left untouched; its block
			// went to an auxiliary script that git will not run by itself.
			rep := AllHooksStatus(root)
			for _, h := range []HookState{rep.PostCommit, rep.PostMerge, rep.PostCheckout, rep.PostRewrite} {
				if h.NeedsWiring {
					fmt.Fprintf(out, "\n  ACTION NEEDED: %s is not a shell script, so GraphLume did not edit it.\n"+
						"  Its block is in %s, which git will not run on its own.\n  %s\n",
						filepath.Base(h.Path), h.AuxiliaryPath, wiringHint(h))
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&binary, "binary", "",
		"path to the graphlume binary the hook should call (default: this executable)")
	return cmd
}

func newHooksUninstallCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "uninstall",
		Short: "Remove the hook blocks GraphLume wrote",
		RunE: func(cmd *cobra.Command, _ []string) error {
			removed, err := UninstallCommitHook(g.Config().RepoRoot)
			if err != nil {
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{"removed": removed})
			}
			if !removed {
				fmt.Fprintln(cmd.OutOrStdout(), "Nothing to remove — no GraphLume block in this repository's hooks.")
				return nil
			}
			fmt.Fprintln(cmd.OutOrStdout(), donePrefix(cmd.OutOrStdout())+"Removed GraphLume's block. Anything else in those hooks is untouched.")
			return nil
		},
	}
}

func newHooksStatusCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Report status of all managed Git hooks",
		RunE: func(cmd *cobra.Command, _ []string) error {
			rep := AllHooksStatus(g.Config().RepoRoot)
			out := cmd.OutOrStdout()
			if g.JSON {
				return emitJSON(out, rep)
			}
			// Outside a repository there are no hooks to install, and
			// 'hooks install' would only fail on it.
			if _, err := hooksDir(g.Config().RepoRoot); err != nil {
				fmt.Fprintf(out, "%s is not a Git repository, so it has no Git hooks to manage. "+
					"Run 'git init' first to have the index kept current on commits.\n", g.Config().RepoRoot)
				return nil //nolint:nilerr // not being a repository is the answer, not a failure
			}
			for _, h := range []struct {
				name string
				st   HookState
			}{{"post-commit", rep.PostCommit}, {"post-merge", rep.PostMerge}, {"post-checkout", rep.PostCheckout}, {"post-rewrite", rep.PostRewrite}} {
				if !colorSupported(out) {
					fmt.Fprintf(out, "%-15s%s\n", h.name+":", formatHookState(h.st))
					continue
				}
				mark := ansiGreen + "✔" + ansiReset
				if !h.st.Healthy() {
					mark = ansiYellow + "⚠" + ansiReset
				}
				fmt.Fprintf(out, "%s %s%s\n", mark, alignText(ansiBold+h.name+":"+ansiReset, 15), formatHookState(h.st))
			}
			if rep.PostCommit.Healthy() && rep.PostMerge.Healthy() && rep.PostCheckout.Healthy() && rep.PostRewrite.Healthy() {
				fmt.Fprintln(out, "The index is automatically kept current on commits, merges, branch switches and rebases.")
			} else {
				fmt.Fprintln(out, "Install all managed hooks with: graphlume hooks install")
			}
			return nil
		},
	}
}

func formatHookState(st HookState) string {
	switch {
	case st.Installed && st.BinaryError != "":
		return fmt.Sprintf("installed, %s (%s)", st.BinaryError, st.Path)
	case st.Installed && st.AuxiliaryPath != "":
		return fmt.Sprintf("installed, via %s called from your hook", filepath.Base(st.AuxiliaryPath))
	case st.Installed:
		return fmt.Sprintf("installed (%s)", st.Path)
	case st.NeedsWiring:
		return fmt.Sprintf("not active: %s was written, but your hook does not call it and git never runs it on its own", st.AuxiliaryPath)
	}
	return "not installed"
}

// HookState reports what an install actually did. Callers print it; the portal
// renders it.
type HookState struct {
	Path          string `json:"path"`
	AuxiliaryPath string `json:"auxiliary_path,omitempty"`
	// NeedsWiring is true when GraphLume wrote an auxiliary script beside a
	// hook it would not edit (not a shell script) and that hook does not call
	// it yet. Git never runs the auxiliary script by itself, so such a hook is
	// not Installed.
	NeedsWiring    bool   `json:"needs_wiring,omitempty"`
	Installed      bool   `json:"installed"`
	Appended       bool   `json:"appended,omitempty"`
	AlreadyCurrent bool   `json:"already_current,omitempty"`
	Binary         string `json:"binary,omitempty"`
	BinaryMissing  bool   `json:"binary_missing,omitempty"`
	BinaryError    string `json:"binary_error,omitempty"`
	// OtherBinary is the resolved path of a hook binary that is neither this
	// executable nor the one GraphLume installed. It is reported, never run.
	OtherBinary string `json:"other_binary,omitempty"`
}

// Healthy reports whether the hook is installed, wired, and calls GraphLume's
// own binary, which exists.
func (h HookState) Healthy() bool {
	return h.Installed && !h.NeedsWiring && !h.BinaryMissing && h.BinaryError == ""
}

// HooksReport reports status across all managed hooks.
type HooksReport struct {
	PostCommit   HookState `json:"post_commit"`
	PostMerge    HookState `json:"post_merge"`
	PostCheckout HookState `json:"post_checkout"`
	PostRewrite  HookState `json:"post_rewrite"`
}

// hooksDir resolves where Git expects hooks for this repository, honouring
// core.hooksPath. A repository that has moved its hooks elsewhere would
// otherwise get a file Git never runs — installed, reported as working, and
// silently inert.
func hooksDir(root string) (string, error) {
	// Git itself answers where hooks live: --git-path hooks honours
	// core.hooksPath, and in a linked worktree it names the main repository's
	// hooks directory, which is the one Git reads. The worktree's own
	// .git/worktrees/<name>/hooks is never consulted.
	gitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if out, err := gitexec.Command(gitCtx, root, "rev-parse", "--git-path", "hooks").Output(); err == nil {
		if p := strings.TrimSpace(string(out)); p != "" {
			if filepath.IsAbs(p) {
				return filepath.Clean(p), nil
			}
			// A relative answer is relative to the directory git ran in.
			return filepath.Join(root, p), nil
		}
	}
	return hooksDirFromFiles(root)
}

// hooksDirFromFiles is the answer when the git binary cannot be asked: it
// reads core.hooksPath and the .git entry directly.
func hooksDirFromFiles(root string) (string, error) {
	gitDir := filepath.Join(root, ".git")
	info, err := os.Stat(gitDir)
	if err != nil {
		return "", fmt.Errorf("hooks: %s is not a Git repository: %w", root, err)
	}
	if !info.IsDir() {
		// A linked worktree: .git is a file naming the worktree's own git
		// directory, whose commondir file points at the shared one that
		// holds the hooks.
		data, readErr := os.ReadFile(gitDir)
		if readErr != nil {
			return "", fmt.Errorf("hooks: read %s: %w", gitDir, readErr)
		}
		p := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(data)), "gitdir:"))
		if p == "" {
			return "", fmt.Errorf("hooks: %s does not name a git directory", gitDir)
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(root, p)
		}
		if cd, err := os.ReadFile(filepath.Join(p, "commondir")); err == nil { //nolint:gosec // G304: a path read from the repository's own .git file
			c := strings.TrimSpace(string(cd))
			if !filepath.IsAbs(c) {
				c = filepath.Join(p, c)
			}
			p = filepath.Clean(c)
		}
		// The .git file and commondir are repository content, so they can
		// name any directory on the machine, and the hook writer's own
		// repository check passes outside every repository. A real linked
		// worktree's shared git directory lies outside the checkout but has
		// HEAD and objects/; anything else is refused.
		if !resolvesInside(root, p) && !looksLikeGitDir(p) {
			return "", fmt.Errorf("hooks: %s names %s, which is outside %s and not a git directory", gitDir, p, root)
		}
		return filepath.Join(p, "hooks"), nil
	}
	return filepath.Join(gitDir, "hooks"), nil
}

// resolvesInside reports whether dir exists and, symbolic links followed, is
// root or lies beneath it.
func resolvesInside(root, dir string) bool {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(realRoot, realDir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// looksLikeGitDir reports whether dir has what every git directory has: a
// HEAD file and an objects directory.
func looksLikeGitDir(dir string) bool {
	head, err := os.Lstat(filepath.Join(dir, "HEAD"))
	if err != nil || !head.Mode().IsRegular() {
		return false
	}
	objects, err := os.Stat(filepath.Join(dir, "objects"))
	return err == nil && objects.IsDir()
}

// posixShells are the interpreters the managed block runs under: it is POSIX
// sh (`if [ ... ]; then`, `command -v`, `&`).
var posixShells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "mksh": true, "ash": true}

// isShellShebang reports whether the first line names a POSIX-compatible shell.
//
// By the interpreter's name, not by whether the line contains "sh": fish,
// pwsh, csh and tcsh all contain it and none of them runs the block, so a
// hook in one of them got a block it could not execute instead of the
// separate script it needs.
func isShellShebang(firstLine string) bool {
	firstLine = strings.TrimSpace(firstLine)
	if !strings.HasPrefix(firstLine, "#!") {
		return true // git runs a hook with no shebang through sh
	}
	fields := strings.Fields(strings.TrimPrefix(firstLine, "#!"))
	if len(fields) == 0 {
		return true
	}
	interp := path.Base(fields[0])
	if interp == "env" {
		interp = ""
		for _, f := range fields[1:] {
			if strings.HasPrefix(f, "-") || strings.Contains(f, "=") {
				continue // env -S, env VAR=value
			}
			interp = path.Base(f)
			break
		}
	}
	return posixShells[strings.ToLower(interp)]
}

// hasTerminalExit reports whether the script ends in a top-level exit statement.
func hasTerminalExit(text string) bool {
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "exit ") || trimmed == "exit" {
			return true
		}
		break
	}
	return false
}

// insertBeforeTerminalExit inserts content before the final top-level exit command.
func insertBeforeTerminalExit(text, block string) string {
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "exit ") || trimmed == "exit" {
			return strings.Join(lines[:i], "\n") + "\n" + block + "\n" + strings.Join(lines[i:], "\n")
		}
		break
	}
	return ensureTrailingNewline(text) + block
}

// InstallCommitHook writes (or updates) the managed block in post-commit,
// post-merge (on git pull/merge), post-checkout (on branch switch) and
// post-rewrite (once at the end of a rebase).
func InstallCommitHook(root, binary string) (HookState, error) {
	dir, err := hooksDir(root)
	if err != nil {
		return HookState{}, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return HookState{}, fmt.Errorf("hooks: create %s: %w", dir, err)
	}

	var primary HookState
	for _, name := range managedHookNames {
		block := hookBody(binary, name)
		st, err := installSingleHook(filepath.Join(dir, name), name, block)
		if err != nil {
			return HookState{}, err
		}
		if name == postCommitName {
			primary = st
		}
	}
	return primary, nil
}

func installSingleHook(path, name, block string) (HookState, error) {
	existing, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		content := "#!/bin/sh\n" + block
		if err := writeFileAtomicMode(path, []byte(content), 0o755); err != nil {
			return HookState{}, fmt.Errorf("hooks: write %s: %w", path, err)
		}
		return HookState{Path: path, Installed: true}, nil
	case err != nil:
		return HookState{}, fmt.Errorf("hooks: read %s: %w", path, err)
	}

	text := string(existing)

	// Check shebang: if non-shell (e.g. Python, Node), do NOT append shell syntax.
	// Write an auxiliary hook instead to prevent syntax errors.
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && !isShellShebang(lines[0]) {
		auxPath := path + "-graphlume"
		auxContent := "#!/bin/sh\n" + block
		if err := writeFileAtomicMode(auxPath, []byte(auxContent), 0o755); err != nil {
			return HookState{}, fmt.Errorf("hooks: write auxiliary %s: %w", auxPath, err)
		}
		wired := strings.Contains(text, filepath.Base(auxPath))
		return HookState{Path: path, AuxiliaryPath: auxPath, Installed: wired, NeedsWiring: !wired}, nil
	}

	if stripped, had := stripBlock(text); had {
		if stripped+block == text || strings.Contains(text, block) {
			return HookState{Path: path, Installed: true, AlreadyCurrent: true}, nil
		}
		// A block from an older version: replace it
		newContent := ensureTrailingNewline(stripped) + block
		if hasTerminalExit(stripped) {
			newContent = insertBeforeTerminalExit(stripped, block)
		}
		if err := writeHook(path, newContent); err != nil {
			return HookState{}, err
		}
		return HookState{Path: path, Installed: true, Appended: true}, nil
	}

	newContent := ensureTrailingNewline(text) + block
	if hasTerminalExit(text) {
		newContent = insertBeforeTerminalExit(text, block)
	}
	if err := writeHook(path, newContent); err != nil {
		return HookState{}, err
	}
	return HookState{Path: path, Installed: true, Appended: true}, nil
}

func writeHook(path, content string) error {
	if err := writeFileAtomicMode(path, []byte(content), 0o755); err != nil {
		return fmt.Errorf("hooks: write %s: %w", path, err)
	}
	// An existing file keeps its own mode through the write, and a hook Git
	// cannot execute is a hook that silently never runs.
	if err := os.Chmod(path, 0o755); err != nil {
		return fmt.Errorf("hooks: chmod %s: %w", path, err)
	}
	return nil
}

func ensureTrailingNewline(s string) string {
	if s == "" || strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}

// stripBlock removes any managed GraphLume block and reports whether one was present.
func stripBlock(text string) (string, bool) {
	start := strings.Index(text, hookBegin)
	if start < 0 {
		return text, false
	}
	end := strings.Index(text[start:], hookEnd)
	if end < 0 {
		// Truncated block — treat everything from the marker on as ours.
		return strings.TrimRight(text[:start], "\n") + "\n", true
	}
	end += start + len(hookEnd)
	for end < len(text) && text[end] == '\n' {
		end++
	}
	return text[:start] + text[end:], true
}

// UninstallCommitHook removes the managed block from post-commit, post-merge,
// and post-checkout, leaving any other hook content exactly as it was.
// Reports whether anything was removed.
func UninstallCommitHook(root string) (bool, error) {
	dir, err := hooksDir(root)
	if err != nil {
		return false, err
	}
	anyRemoved := false
	for _, name := range managedHookNames {
		removed, err := uninstallSingleHook(filepath.Join(dir, name))
		if err != nil {
			return false, err
		}
		if removed {
			anyRemoved = true
		}
	}
	return anyRemoved, nil
}

func uninstallSingleHook(path string) (bool, error) {
	// Also clean auxiliary script if present
	_ = os.Remove(path + "-graphlume")

	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("hooks: read %s: %w", path, err)
	}
	stripped, had := stripBlock(string(data))
	if !had {
		return false, nil
	}
	// If nothing but the shebang survives, the file was ours alone.
	if strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(stripped), "#!/bin/sh")) == "" {
		if err := os.Remove(path); err != nil {
			return false, fmt.Errorf("hooks: remove %s: %w", path, err)
		}
		return true, nil
	}
	if err := writeHook(path, stripped); err != nil {
		return false, err
	}
	return true, nil
}

// CommitHookStatus reports primary post-commit installation status.
func CommitHookStatus(root string) HookState {
	return checkHook(root, postCommitName)
}

// AllHooksStatus reports status across post-commit, post-merge, and post-checkout.
// The hooks directory is asked of git once for all four: each ask starts a
// git process, and the portal reads this on every page it opens (upkeep).
func AllHooksStatus(root string) HooksReport {
	dir, err := hooksDir(root)
	if err != nil {
		return HooksReport{}
	}
	return HooksReport{
		PostCommit:   checkHookIn(dir, root, "post-commit"),
		PostMerge:    checkHookIn(dir, root, "post-merge"),
		PostCheckout: checkHookIn(dir, root, "post-checkout"),
		PostRewrite:  checkHookIn(dir, root, "post-rewrite"),
	}
}

func checkHook(root, name string) HookState {
	dir, err := hooksDir(root)
	if err != nil {
		return HookState{}
	}
	return checkHookIn(dir, root, name)
}

// checkHookIn reports hook name in the hooks directory dir of root.
func checkHookIn(dir, root, name string) HookState {
	path := filepath.Join(dir, name)
	auxPath := path + "-graphlume"
	hasAux := false
	if auxData, errAux := os.ReadFile(auxPath); errAux == nil && strings.Contains(string(auxData), "# >>> graphlume") { //nolint:gosec // G304: a hook path this package derives
		hasAux = true
	}
	data, err := os.ReadFile(path) //nolint:gosec // G304: a hook path this package derives
	if err != nil {
		if hasAux {
			// The user's hook is gone, so nothing calls the auxiliary script.
			return HookState{Path: path, AuxiliaryPath: auxPath, NeedsWiring: true}
		}
		return HookState{Path: path}
	}
	str := string(data)
	if strings.Contains(str, "# >>> graphlume") {
		st := HookState{Path: path, Installed: true}
		inspectHookBinary(&st, root, str)
		return st
	}
	if hasAux {
		// Git runs only the hook named after the event. The auxiliary script
		// counts once the user's hook calls it, and not before.
		wired := strings.Contains(str, filepath.Base(auxPath))
		st := HookState{Path: path, AuxiliaryPath: auxPath, Installed: wired, NeedsWiring: !wired}
		if auxData, errAux := os.ReadFile(auxPath); errAux == nil { //nolint:gosec // G304: a hook path this package derives
			inspectHookBinary(&st, root, string(auxData))
		}
		return st
	}
	return HookState{Path: path}
}

func extractHookBinary(script string) string {
	const prefix = "command -v "
	for _, line := range strings.Split(script, "\n") {
		idx := strings.Index(line, prefix)
		if idx < 0 {
			continue
		}
		rest := strings.TrimSpace(line[idx+len(prefix):])
		if strings.HasPrefix(rest, "'") {
			// Parse single-quoted shell string with '\'' escapes.
			var b strings.Builder
			for i := 1; i < len(rest); i++ {
				if rest[i] == '\'' {
					if strings.HasPrefix(rest[i:], `'\''`) {
						b.WriteByte('\'')
						i += 3
						continue
					}
					return b.String()
				}
				b.WriteByte(rest[i])
			}
		}
		if sp := strings.IndexByte(rest, ' '); sp >= 0 {
			return rest[:sp]
		}
		return rest
	}
	return ""
}

// inspectHookBinary records which binary a hook calls and whether it is
// GraphLume's own. It only looks the binary up; it never runs it, since a
// committed hook directory can name any program.
func inspectHookBinary(st *HookState, root, script string) {
	bin := extractHookBinary(script)
	if bin == "" {
		return
	}
	st.Binary = bin
	resolved, ok := resolveHookBinary(root, bin)
	if !ok {
		st.BinaryMissing = true
		st.BinaryError = fmt.Sprintf("hook binary missing: %s", bin)
		return
	}
	if isOwnBinary(root, resolved) {
		return
	}
	st.OtherBinary = resolved
	st.BinaryError = fmt.Sprintf("hook runs a different binary: %s", resolved)
}

// resolveHookBinary finds the file a hook would run. Git runs hooks from the
// top of the work tree, so a relative path is taken from root.
func resolveHookBinary(root, bin string) (string, bool) {
	if filepath.IsAbs(bin) || strings.ContainsAny(bin, "/\\") {
		p := bin
		if !filepath.IsAbs(p) && root != "" {
			p = filepath.Join(root, p)
		}
		if _, err := os.Stat(p); err != nil {
			return "", false
		}
		return p, true
	}
	p, err := exec.LookPath(bin)
	if err != nil {
		return "", false
	}
	return p, true
}

// isOwnBinary reports whether resolved is this executable or the binary
// GraphLume would install into the hook for root.
func isOwnBinary(root, resolved string) bool {
	if exe, err := os.Executable(); err == nil && sameExecutable(resolved, exe) {
		return true
	}
	if own, ok := resolveHookBinary(root, resolveOwnBinary(root)); ok && sameExecutable(resolved, own) {
		return true
	}
	return false
}

func sameExecutable(a, b string) bool {
	fa, errA := os.Stat(a)
	fb, errB := os.Stat(b)
	if errA != nil || errB != nil {
		return false
	}
	return os.SameFile(fa, fb)
}

func gitHooksDoctorChecks(root string) []check {
	if strings.TrimSpace(root) == "" {
		return nil
	}
	rep := AllHooksStatus(root)
	var issues []string
	for _, h := range []struct {
		name string
		st   HookState
	}{
		{"post-commit", rep.PostCommit},
		{"post-merge", rep.PostMerge},
		{"post-checkout", rep.PostCheckout},
		{"post-rewrite", rep.PostRewrite},
	} {
		if h.st.Installed {
			if h.st.BinaryError != "" {
				issues = append(issues, fmt.Sprintf("%s: %s", h.name, h.st.BinaryError))
			}
		}
	}
	if len(issues) > 0 {
		return []check{{
			Name:   "git hooks",
			Status: "warn",
			Detail: strings.Join(issues, "; "),
			Remedy: "run 'graphlume hooks install' to update the managed hooks",
		}}
	}
	if rep.PostCommit.Installed {
		return []check{{
			Name:   "git hooks",
			Status: "ok",
			Detail: "installed and healthy",
		}}
	}
	return nil
}

// wiringHint is the line a user adds to a hook GraphLume would not edit, so
// that the hook calls the auxiliary script.
func wiringHint(st HookState) string {
	return fmt.Sprintf("Add a call to it at the end of %s, passing the hook's arguments through, e.g.\n"+
		"      shell:  %s \"$@\"\n"+
		"      python: subprocess.run([os.path.join(os.path.dirname(__file__), %q)] + sys.argv[1:])",
		st.Path, shellQuote(st.AuxiliaryPath), filepath.Base(st.AuxiliaryPath))
}

// resolveOwnBinary names the executable to call from the hook.
//
// A hook directory in the work tree (core.hooksPath = .husky, .githooks) is
// committed and shared, so it gets the bare name "graphlume". Otherwise, if
// os.Executable() is a stable package-manager shim (/opt/homebrew/bin,
// /usr/local/bin, ~/.local/bin, or a Scoop shim), keep the unresolved shim path
// so upgrades (like brew upgrade) do not break hooks. If exec.LookPath
// resolves "graphlume" to the same file, return "graphlume"; otherwise fall
// back to the symlink-resolved executable path.
func resolveOwnBinary(root string) string {
	exe, err := os.Executable()
	if err != nil {
		return "graphlume"
	}
	home, _ := os.UserHomeDir()
	return resolveOwnBinaryFrom(root, exe, home, exec.LookPath)
}

func resolveOwnBinaryFrom(root, exe, home string, lookPath func(string) (string, error)) string {
	if hooksInWorkTree(root) {
		return "graphlume"
	}
	exe = canonicalExecutable(exe)
	if isStableShimPath(exe, home) {
		return exe
	}
	if lookPath != nil {
		if lp, err := lookPath("graphlume"); err == nil && sameExecutable(exe, lp) {
			return "graphlume"
		}
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved
	}
	return exe
}

// canonicalExecutable turns exe, when it is the gl link, into the graphlume
// beside it, or failing that the file the link resolves to: hooks and
// settings name graphlume, which a later run recognises and which outlives
// the link.
func canonicalExecutable(exe string) string {
	if binname.Invoked(exe) != binname.Short {
		return exe
	}
	// graphlume beside it, with gl's own extension (gl.exe -> graphlume.exe):
	// the same file through a link, or the binary install.ps1 copied gl.exe
	// from when its marker says so.
	sibling := filepath.Join(filepath.Dir(exe), binname.Canonical+filepath.Ext(exe))
	if sameExecutable(exe, sibling) {
		return sibling
	}
	if _, err := os.Stat(sibling); err == nil && hasShortCopy(filepath.Dir(exe)) {
		return sibling
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && binname.Invoked(resolved) != binname.Short {
		return resolved
	}
	return exe
}

func isStableShimPath(exe, home string) bool {
	dir := filepath.ToSlash(filepath.Clean(filepath.Dir(exe)))
	if strings.HasSuffix(dir, "/opt/homebrew/bin") || strings.HasSuffix(dir, "/usr/local/bin") || strings.HasSuffix(dir, "/scoop/shims") {
		return true
	}
	if home != "" {
		localBin := filepath.ToSlash(filepath.Clean(filepath.Join(home, ".local", "bin")))
		if dir == localBin || strings.HasSuffix(dir, "/.local/bin") {
			return true
		}
	}
	return false
}

// checkHookBinary refuses a --binary that names no program: the hooks test
// it with 'command -v' and do nothing when it fails, so a typo installed
// hooks that never ran, and install said "Installed".
func checkHookBinary(binary string) error {
	if strings.ContainsRune(binary, '/') || strings.ContainsRune(binary, filepath.Separator) {
		fi, err := os.Stat(binary)
		if err != nil {
			return exitUsage(fmt.Errorf("%w: --binary %s: %w", errInvalidArgument, binary, err))
		}
		if fi.IsDir() || (runtime.GOOS != "windows" && fi.Mode().Perm()&0o111 == 0) {
			return exitUsage(fmt.Errorf("%w: --binary %s is not an executable file", errInvalidArgument, binary))
		}
		return nil
	}
	if _, err := exec.LookPath(binary); err != nil {
		return exitUsage(fmt.Errorf("%w: --binary %s: no such program on PATH", errInvalidArgument, binary))
	}
	return nil
}
