# WS7 Git history features (G5 hooks, E1 co-change, E4 ownership + CODEOWNERS) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Close the verified defects in the git hooks (G5), the co-change companions (E1) and the ownership surfaces (E4), and add CODEOWNERS as declared data, without regressing anything that verification already showed working.

**Architecture:**
- Hooks stay in `internal/cli/hooks.go`, where gosec exclusions already cover hook file writes. Hook managers become explicit: plain git, Husky v9 and Lefthook.
  - Husky v9: blocks go into the committed `.husky/<hook>` file, never into the regenerated `.husky/_` directory.
  - Lefthook: GraphLume prints the YAML snippet to add and edits nothing.
  - `status` reports a block as installed only when git will actually reach it.
- `auto-index`:
  - does nothing in a tree with no index;
  - bounds each pass with `hooks.auto_index_timeout`;
  - queues one waiter, so a trigger folded behind another writer still gets a pass.
- The incremental re-index never opens a non-regular file, and the binary exits when a signal's grace period runs out.
- New pure package `internal/capability/cochange` holds the single admission rule (merge, more than 30 files, distinct paths) plus rename lineage. Both `hotspots` and `impact` use it.
  - `git.Repo.RenamesWithin` supplies renames with bounded `git log -M --diff-filter=R`, or go-git `DiffTreeWithOptions` when the binary is not used.
- New pure package `internal/capability/authors` holds the one author-identity rule (the mailmapped name). Both `ownership` and `knowledge` use it.
- `.mailmap` is honoured: `%aN/%aE` on the git binary, and a parser on the go-git path.
- New pure package `internal/capability/codeowners` parses CODEOWNERS, including GitLab sections. Its facts are attached as `confidence: high, source: config`.
- `verify` gains two ports, `CoChangeSource` and `CodeOwnersSource`, following the `ArchitectureSource` pattern.
- The walker honours `.git/info/exclude`.
- No migration. Everything is computed on demand.

**Tech Stack:**
- Go (CGO_ENABLED=0), cobra
- go-git v5.19.3: `object.DiffTreeWithOptions`
- optional `git` binary
- modernc SQLite (untouched)

---

## Scope

| ID | defect/gap | task |
|---|---|---|
| G5 D1 | A block appended after a terminal `exec` is inert, but status still says installed | 1 |
| G5 D2a | A gitignored `core.hooksPath` is classed as committed, so the bare binary name is used | 2 |
| G5 D2b/c | Husky v9: re-running husky wipes the block in `.husky/_`, and `. h` ends with `exit $c` so the block never runs; status checks only the marker | 3 |
| G5 D2 | Lefthook rewrites `.git/hooks`, so an edit made there is lost | 4 |
| G5 minor | `--json hooks status` prints text | 5 |
| G5 minor | After uninstall, a user hook still calls the removed helper script, and nothing warns | 6 |
| G5 minor | A bare-name hook ran an older graphlume on PATH, failed with "schema v2 > v1", and nothing said why | 7 |
| G5 D2 | Doctor check for hook problems | 8 |
| G5 D3 | `git worktree add` leaves an untracked `.graphlume/` behind, plus a logged error | 9 |
| G5 D4a | A FIFO hangs the incremental pass. The same path also reads through symlinks that escape the root (found while planning; see Task 10) | 10 |
| G5 D4b | No deadline on an auto-index pass | 11 |
| G5 D4c | `index` ignores SIGTERM while blocked in a syscall | 12 |
| G5 GAP | A trigger folded into `reindex.pending` behind a non-auto-index writer is never consumed | 13 |
| E1 | Merges are double-counted in impact; one shared rule with hotspots | 14 |
| E1 | Shallow clones: the low-history rule admits companions on a truncated window | 15 |
| E1 | `CoChangedFile` has no confidence/source; symmetric raw ratio | 16 |
| E1 | MCP `changes` never renders `CoChangedFiles` | 17 |
| E1 | Renames: a file's own former path is reported as its companion; hotspots loses history across a rename | 18, 19, 20 |
| E1 | verify: lead "co-change companion not in the changed set" | 21 |
| E4 | One identity rule; owners shows duplicate "Frank" rows; Identity field is an email | 22 |
| E4 | Merge authors counted in bus-factor (and owners) | 23 |
| E4 | `owners` prints emails by default | 24 |
| E4 | `.mailmap` ignored | 25 |
| E4 | CODEOWNERS parser (new) | 26 |
| E4 | CODEOWNERS attached to impact, MCP changes, owners (CLI and MCP) | 27 |
| E4 | CODEOWNERS attached to verify findings (port) | 28 |
| E4 | Bus-factor definition: keep the shipped one; the raw fields already exist | Decision 7 (no code) |
| Incidental | `.git/info/exclude` not honoured by the walker | 29 |
| Docs / changelog / verification | | 30, 31, 32 |

## Decisions needed from owner

1. **Author identity rule.** Recommended: key every person by their name as recorded, after `.mailmap`, with exact case. Fall back to the lower-cased address only when no name was recorded.
   - This is already bus-factor's rule, so its verified numbers do not move.
   - Owners currently keys by email. Adopting this rule fixes the duplicate "Frank" rows in MCP output and the email-valued `identity` field.
   - Alternative: key by email in both. That splits one person who uses two addresses, and it needs the email internally in MCP.
2. **Owners skips merge commits too.** Recommended: yes, matching hotspots and `git log --name-only`.
   - A merge's paths repeat the commits it merged.
3. **Co-change windows.** Recommended: share the admission rule (Task 14) but keep the sizes.
   - Hotspots reads 500 commits: it ranks the repository.
   - Impact reads 200 under a 5 s budget: it sits on the review path.
   - "Same window rules" here means the same admission rule, the same 30-file cap and the same shallow handling.
4. **Renames.** Recommended: follow them.
   - Use one bounded `git log -n <window> -M --diff-filter=R --name-status` read, run concurrently with the co-change read and under the same budget. Keep only renames that lead to the files of interest.
   - Fallback in every case: exclude a file's own former paths, including in-range `OldPath`s, from its companions, and add a caveat when renames could not be read.
   - The cost is measured in Task 32.
5. **CODEOWNERS file precedence.** Recommended: the first existing file among `.github/CODEOWNERS`, `CODEOWNERS`, `docs/CODEOWNERS`, `.gitlab/CODEOWNERS`.
   - GitHub's order first, then GitLab's extra location.
   - GitLab section syntax is parsed in any of them.
6. **Emails.** Recommended:
   - `owners` prints no address by default; `--show-emails` (CLI only) prints them.
   - MCP never returns one.
   - CODEOWNERS email owners are stripped from MCP output only.
7. **Bus-factor fields.** Recommended: keep the shipped definition (the smallest set covering ≥50% over 12 months) and rename nothing.
   - The catalog's raw fields already exist: `primary_author_pct` is `top_share`, and `active_authors` is `contributors`.
   - The docs (Task 30) state the mapping.
8. **`.git/info/exclude`.** Recommended: honour it at the lowest precedence, as git does.
   - Do not honour `core.excludesFile`. It is per machine, and the same commit must index the same files on every machine.
9. **`hooks.auto_index_timeout`.** Recommended: user config only, default `10m`.
10. **Lefthook.** Recommended: print the snippet and never edit `lefthook.yml`. It is a committed file the team owns.

No migration. Co-change, ownership and CODEOWNERS are computed on demand per call. The catalog's `file_cochange` table is not built (brief: prefer computing on demand).

## Rebase risk

- `internal/cli/commands.go`: Lane B changes doctor exit codes and adds hotspots to `context`.
  - Task 8 adds `warn` checks only, and depends on Lane B's mapping of `warn` to exit 1.
  - Task 7 touches status rendering.
- `internal/config/config.go`: Lane B's policy precedence. Task 11 adds one user-only key.
- `internal/capability/hotspots/hotspots.go`: Lane B builds the per-(repo, head_sha) hotspots cache on `Rank`. Task 14 changes `Rank`'s internals only.
- `internal/capability/impact/fromdiff.go`, `internal/cli/impact_diff.go`: Lane E's `impact --enumerate`.
- `internal/verify/{ports,verify}.go`, `internal/cli/verify.go`: Lane E (checks A-E, escalation advisory).
  - Tasks 21 and 28 add options and kinds. Lane E's advisory reads `Finding.CodeOwners` from Task 28; that is the attach point for "escalation advisory".
- `internal/mcp/change.go`, `internal/mcp/owners.go`, `internal/mcp/tools.go`: Lane A's max_bytes caps and HMAC cursors change `paginate`. Tasks 17 and 27 only append items.
- `internal/pipeline/incremental.go`: Lane C's schema columns and generated-to-source redirects.
- `internal/acquire/fs/walk.go`: Lane C's `--workspace`.
- `cmd/graphlume/main.go`; `CHANGELOG.md`, `docs/reference/cli.md`, `docs/reference/mcp-tools.md`: every lane.

## File Structure

| File | Responsibility |
|---|---|
| `internal/cli/hooks.go` (modify) | Terminal-statement detection, hook managers (git/husky/lefthook), reachability, version probe, wired references |
| `internal/cli/hooks_git_test.go` (create) | Real-git hook tests: gitignored path, Husky v9 |
| `internal/cli/autoindex.go` (modify) | No-index no-op, pass deadline, single waiter for folded triggers |
| `internal/cli/index.go` (modify) | `index` consumes `reindex.pending` |
| `internal/autorun/autorun.go` (modify) | Records which graphlume version ran the pass |
| `internal/config/config.go` (modify) | `hooks.auto_index_timeout` |
| `internal/pipeline/incremental.go` (modify) | `reindexOne` never opens a non-regular file |
| `cmd/graphlume/main.go`, `main_test.go` (modify/create) | Signal grace exit |
| `internal/capability/cochange/cochange.go` (create) | Admission rule, rename lineage |
| `internal/capability/impact/fromdiff.go` (modify) | Shared rule, shallow, confidence, ratio, renames, `CoChangedWith` |
| `internal/capability/hotspots/hotspots.go` (modify) | Shared rule |
| `internal/acquire/git/renames.go` (create) | `Repo.RenamesWithin` |
| `internal/acquire/git/mailmap.go` (create) | `.mailmap` parser, `Repo.authorMap`, `MailmapDigest` |
| `internal/capability/authors/authors.go` (create) | `Key`, `Display` |
| `internal/capability/codeowners/codeowners.go` (create) | Parser, matcher, assignments |
| `internal/verify/{ports,verify}.go` (modify) | `CoChangeSource`, `CodeOwnersSource` |
| `internal/acquire/fs/{walk,ignore}.go` (modify) | `.git/info/exclude` |
| `internal/mcp/{change,owners,knowledge,tools}.go`, `internal/cli/{who,busfactor,agentserver,impact_diff,verify,commands}.go` (modify) | Surfaces |

---

## Task 1: Insert the block before a terminal `exec` as well as `exit` (D1)

**Files:**
- Modify: `internal/cli/hooks.go:314-344` (`hasTerminalExit`, `insertBeforeTerminalExit`)
- Test: `internal/cli/hooks_test.go`

- [ ] **Step 1: Write the failing test**

```go
// A hook that ends by exec-ing another program never returns to the shell, so a
// block after it is dead code. A redirect-only exec returns and is not terminal.
func TestBlockGoesBeforeATerminalExec(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ tail string; before bool }{
		{`exec "$HOME/bin/real-hook" "$@"`, true},
		{"exec node scripts/hook.js", true},
		{"exit 0", true},
		{"exec >>/tmp/hook.log 2>&1", false},
		{"exec > /tmp/hook.log", false},
	} {
		root := newRepo(t)
		path := filepath.Join(root, ".git", "hooks", "post-commit")
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho before\n"+tc.tail+"\n# trailing comment\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := InstallCommitHook(root, "graphlume"); err != nil {
			t.Fatal(err)
		}
		body := readHook(t, root)
		if got := strings.Index(body, hookBegin) < strings.Index(body, tc.tail); got != tc.before {
			t.Errorf("tail %q: block before it = %v, want %v:\n%s", tc.tail, got, tc.before, body)
		}
	}
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/cli -run TestBlockGoesBeforeATerminalExec -count=1`
Expected: FAIL. For both `exec` tails the message says `block before it = false, want true`.

- [ ] **Step 3: Implement**

Replace `hasTerminalExit` and `insertBeforeTerminalExit` (hooks.go:314-344) with:

```go
// terminalStatement reports whether a top-level line ends the script: exit, or
// exec with a command, which replaces the shell. An exec that only redirects
// (exec >log 2>&1) returns and is not terminal.
func terminalStatement(line string) bool {
	f := strings.Fields(line)
	if len(f) == 0 {
		return false
	}
	switch f[0] {
	case "exit":
		return true
	case "exec":
		for i := 1; i < len(f); i++ {
			t := strings.TrimLeft(f[i], "0123456789")
			if strings.HasPrefix(t, "<") || strings.HasPrefix(t, ">") || strings.HasPrefix(t, "&>") {
				if strings.Trim(t, "<>&|") == "" {
					i++ // a bare operator: its target is the next word
				}
				continue
			}
			return true
		}
	}
	return false
}

// lastEffectiveLine is the index of the last line that is neither blank nor a
// comment, or -1.
func lastEffectiveLine(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(lines[i]); t != "" && !strings.HasPrefix(t, "#") {
			return i
		}
	}
	return -1
}

// hasTerminalExit reports whether the script's last statement ends it.
func hasTerminalExit(text string) bool {
	lines := strings.Split(text, "\n")
	i := lastEffectiveLine(lines)
	return i >= 0 && terminalStatement(strings.TrimSpace(lines[i]))
}

// insertBeforeTerminalExit puts block before a terminal last statement, or at
// the end when there is none.
func insertBeforeTerminalExit(text, block string) string {
	lines := strings.Split(text, "\n")
	if i := lastEffectiveLine(lines); i >= 0 && terminalStatement(strings.TrimSpace(lines[i])) {
		return strings.Join(lines[:i], "\n") + "\n" + block + "\n" + strings.Join(lines[i:], "\n")
	}
	return ensureTrailingNewline(text) + block
}
```

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/cli -run 'TestBlockGoesBeforeATerminalExec|TestHookInstallationSafetyTerminalExit|TestInstallCommitHook' -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

`git commit -m "hooks: place the managed block before a terminal exec, not only exit"`

---

## Task 2: A gitignored hooks directory is this machine's, not committed (D2a)

**Files:**
- Modify: `internal/cli/hooks.go:70-83` (`hooksInWorkTree`), `:565-584` (`resolveOwnBinary`)
- Create: `internal/cli/hooks_git_test.go`

- [ ] **Step 1: Write the failing test**

```go
package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// gitRepo is a real repository; gitIn is in hooks_worktree_test.go.
func gitRepo(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "init", "-q", "-b", "main")
	return root
}

func hookWrite(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func hookRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAGitignoredHooksPathGetsTheAbsoluteBinary(t *testing.T) {
	root := gitRepo(t)
	gitIn(t, root, "config", "core.hooksPath", ".hooks-local")
	hookWrite(t, filepath.Join(root, ".gitignore"), ".hooks-local/\n", 0o644)
	if b := resolveOwnBinary(root); !filepath.IsAbs(b) {
		t.Errorf("binary %q: an ignored hooks directory is never shared, so it must name this machine's binary", b)
	}
}
```

Test files are already excluded from gosec in `.golangci.yml`, so no `//nolint` is needed.

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/cli -run TestAGitignoredHooksPathGetsTheAbsoluteBinary -count=1`
Expected: FAIL with `binary "graphlume": an ignored hooks directory ...`.

- [ ] **Step 3: Implement**

Replace `hooksInWorkTree` with:

```go
// inWorkTree reports whether dir lies in root's work tree, rather than inside
// .git or outside the repository.
func inWorkTree(root, dir string) bool {
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return strings.SplitN(filepath.ToSlash(rel), "/", 2)[0] != ".git"
}

// gitIgnored reports whether git's ignore rules exclude p (which need not
// exist). A directory a tool regenerates, husky's .husky/_ for one, ignores
// itself so it is never committed: it belongs to this machine. Without a git
// binary the answer is false, the old behaviour.
func gitIgnored(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "git", "-C", root, "check-ignore", "-q", filepath.ToSlash(rel)).Run() == nil
}

// hooksCommitted reports whether the hook files GraphLume edits are shared
// through the repository: in the work tree and not ignored.
func hooksCommitted(root string) bool {
	dir, err := hooksDir(root)
	if err != nil || !inWorkTree(root, dir) {
		return false
	}
	return !gitIgnored(root, filepath.Join(dir, postCommitName))
}
```

In `resolveOwnBinary`, replace `if hooksInWorkTree(root) {` with `if hooksCommitted(root) {`.

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/cli -run 'TestAGitignoredHooksPathGetsTheAbsoluteBinary|TestHookBinaryIsAbsoluteUnlessTheHooksAreCommitted' -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

`git commit -m "hooks: treat a gitignored hooks directory as machine-local, not committed"`

---

## Task 3: Husky v9 support and a status that checks the block is reachable (D2b/c)

**Files:**
- Modify: `internal/cli/hooks.go`:
  - `:188-213` (`formatHookState`, `HookState`)
  - `:348-434` (install, `writeHook`)
  - `:464-508` (uninstall)
  - `:524-554` (`checkHook`)
  - `hooksCommitted` from Task 2
- Test: `internal/cli/hooks_git_test.go`, `internal/cli/hooks_test.go`

- [ ] **Step 1: Write the failing tests**

In `hooks_git_test.go`:

```go
const huskyH = "#!/usr/bin/env sh\nn=$(basename \"$0\")\ns=$(dirname \"$(dirname \"$0\")\")/$n\n[ ! -f \"$s\" ] && exit 0\nsh -e \"$s\" \"$@\"\nc=$?\nexit $c\n"

// Husky v9 regenerates .husky/_ and runs the committed .husky/<hook> through it.
// The block belongs in the committed file, under the bare binary name.
func TestHuskyV9HooksGoInTheCommittedUserFile(t *testing.T) {
	root := gitRepo(t)
	husky := filepath.Join(root, ".husky")
	hookWrite(t, filepath.Join(husky, "_", "h"), huskyH, 0o755)
	hookWrite(t, filepath.Join(husky, "_", ".gitignore"), "*\n", 0o644)
	hookWrite(t, filepath.Join(husky, "_", "post-commit"), "#!/usr/bin/env sh\n. \"$(dirname \"$0\")/h\"\n", 0o755)
	hookWrite(t, filepath.Join(husky, "post-commit"), "echo user-hook\n", 0o644)
	gitIn(t, root, "config", "core.hooksPath", ".husky/_")
	before, err := os.Stat(filepath.Join(husky, "post-commit"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := InstallCommitHook(root, resolveOwnBinary(root)); err != nil {
		t.Fatal(err)
	}
	user := hookRead(t, filepath.Join(husky, "post-commit"))
	if !strings.Contains(user, hookBegin) || !strings.Contains(user, "command -v 'graphlume'") {
		t.Fatalf(".husky/post-commit lacks the block with the bare name:\n%s", user)
	}
	if strings.Contains(hookRead(t, filepath.Join(husky, "_", "post-commit")), hookBegin) {
		t.Error("wrote into .husky/_, which husky regenerates")
	}
	after, err := os.Stat(filepath.Join(husky, "post-commit"))
	if err != nil {
		t.Fatal(err)
	}
	if after.Mode() != before.Mode() {
		t.Errorf("mode of the committed husky file changed: %v -> %v", before.Mode(), after.Mode())
	}
	if st := AllHooksStatus(root); !st.PostCommit.Installed || st.PostCommit.Manager != "husky" {
		t.Errorf("status = %+v", st.PostCommit)
	}
}
```

In `hooks_test.go`:

```go
// A marker is not an installation: a block after a top-level exit never runs.
func TestStatusSaysABlockAfterExitIsNotActive(t *testing.T) {
	t.Parallel()
	root := newRepo(t)
	path := filepath.Join(root, ".git", "hooks", "post-commit")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"+hookBody("graphlume", "post-commit")), 0o755); err != nil {
		t.Fatal(err)
	}
	if st := CommitHookStatus(root); st.Installed {
		t.Fatalf("status = %+v; the block is unreachable", st)
	}
}

func TestSourcingAScriptThatExitsMakesTheBlockUnreachable(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "h"), []byte("sh -e x\nexit $c\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if why := unreachableReason(". \"$(dirname \"$0\")/h\"\n", dir); why == "" {
		t.Error("a sourced script that exits was not seen")
	}
	if why := unreachableReason("if true; then\n  exit 0\nfi\n", dir); why != "" {
		t.Errorf("an indented exit inside a block was read as top level: %s", why)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

`go test ./internal/cli -run 'TestHuskyV9HooksGoInTheCommittedUserFile|TestStatusSaysABlockAfterExitIsNotActive' -count=1`
Expected: FAIL.
- The Husky test fails with `.husky/post-commit lacks the block` (it fails to compile until `Manager` exists; after Step 3 it runs).
- The status test fails with `status = {... Installed:true}`.

- [ ] **Step 3: Implement**

Add to `HookState`:

```go
	// Manager is who owns the hook files: "" for git itself, "husky" or "lefthook".
	Manager string `json:"manager,omitempty"`
	// Unreachable says why a block that is present never runs.
	Unreachable string `json:"unreachable,omitempty"`
	// Regenerated: the block is in a git-ignored directory a tool rewrites.
	Regenerated bool `json:"regenerated,omitempty"`
	// Snippet is what to add by hand when a manager owns the hooks (Lefthook).
	Snippet string `json:"snippet,omitempty"`
```

Add the manager resolution and reachability helpers:

```go
type hookManager string

const (
	managerGit   hookManager = ""
	managerHusky hookManager = "husky"
)

const hookMarker = "# >>> graphlume"

// hookEditDir is where GraphLume writes its blocks. Husky v9 points
// core.hooksPath at .husky/_, which it regenerates and git-ignores, and runs
// the committed .husky/<hook> from there; that committed file is the one to edit.
func hookEditDir(root string) (string, hookManager, error) {
	dir, err := hooksDir(root)
	if err != nil {
		return "", managerGit, err
	}
	if filepath.Base(dir) == "_" && filepath.Base(filepath.Dir(dir)) == ".husky" {
		if fi, err := os.Stat(filepath.Join(dir, "h")); err == nil && fi.Mode().IsRegular() {
			return filepath.Dir(dir), managerHusky, nil
		}
	}
	return dir, managerGit, nil
}

// unreachableReason says why code after `before` never runs, or "". Only
// unindented lines are top level; an exit inside if/case/function is skipped.
func unreachableReason(before, dir string) string {
	for _, raw := range strings.Split(before, "\n") {
		if raw == "" || raw[0] == ' ' || raw[0] == '\t' {
			continue
		}
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "#") {
			continue
		}
		if terminalStatement(line) {
			return fmt.Sprintf("%q ends the hook before GraphLume's block", line)
		}
		if src, ok := sourcedFile(line, dir); ok {
			if data, err := os.ReadFile(filepath.Clean(src)); err == nil && hasTerminalExit(string(data)) {
				return fmt.Sprintf("%q runs %s, which exits, so GraphLume's block is never reached", line, filepath.Base(src))
			}
		}
	}
	return ""
}

// sourcedFile resolves `. file` or `source file` when the path can be known
// without running the shell.
func sourcedFile(line, dir string) (string, bool) {
	cmd, rest, ok := strings.Cut(line, " ")
	if !ok || (cmd != "." && cmd != "source") {
		return "", false
	}
	p := strings.Trim(strings.TrimSpace(rest), `"'`)
	p = strings.ReplaceAll(p, `$(dirname "$0")`, dir)
	p = strings.ReplaceAll(p, `$(dirname $0)`, dir)
	if strings.Contains(p, "$") || p == "" {
		return "", false
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	return p, true
}
```

Change `writeHook` to take whether to set the execute bit:

```go
func writeHook(path, content string, executable bool) error {
	mode := os.FileMode(0o644)
	if executable {
		mode = 0o755
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		return fmt.Errorf("hooks: write %s: %w", path, err)
	}
	if !executable {
		return nil // husky runs its committed files through sh; their mode is the team's
	}
	if err := os.Chmod(path, 0o755); err != nil {
		return fmt.Errorf("hooks: chmod %s: %w", path, err)
	}
	return nil
}
```

`InstallCommitHook` uses `hookEditDir` and passes `mgr != managerHusky` as `executable` into `installSingleHook(path, name, block string, executable bool)`. Inside `installSingleHook`:
- The new-file branch calls `writeHook(path, "#!/bin/sh\n"+block, executable)`.
- Every `writeHook(path, newContent)` becomes `writeHook(path, newContent, executable)`.
- The already-current test also requires the block to be reachable, so a stale unreachable block is moved:

```go
	if stripped, had := stripBlock(text); had {
		current := strings.Contains(text, block) &&
			unreachableReason(text[:strings.Index(text, hookMarker)], filepath.Dir(path)) == ""
		if current {
			return HookState{Path: path, Installed: true, AlreadyCurrent: true}, nil
		}
		newContent := insertBeforeTerminalExit(stripped, block)
		if err := writeHook(path, newContent, executable); err != nil {
			return HookState{}, err
		}
		return HookState{Path: path, Installed: true, Appended: true}, nil
	}
```

`UninstallCommitHook` strips from `hookEditDir` and also from `hooksDir` when the two differ. Installs made by 90d7c8f wrote into `.husky/_`. The loop body becomes:

```go
	edit, mgr, err := hookEditDir(root)
	if err != nil {
		return false, err
	}
	dirs := []string{edit}
	if raw, err := hooksDir(root); err == nil && raw != edit {
		dirs = append(dirs, raw)
	}
	for _, d := range dirs {
		for _, name := range managedHookNames {
			removed, err := uninstallSingleHook(filepath.Join(d, name), mgr != managerHusky || d != edit)
			...
		}
	}
```

`uninstallSingleHook(path string, executable bool)` passes `executable` to `writeHook`.

`checkHook` resolves `dir, mgr, err := hookEditDir(root)` and replaces the marker branch:

```go
	if i := strings.Index(str, hookMarker); i >= 0 {
		st := HookState{Path: path, Manager: string(mgr)}
		if why := unreachableReason(str[:i], filepath.Dir(path)); why != "" {
			st.Unreachable = why
			return st
		}
		if mgr == managerGit && inWorkTree(root, dir) && gitIgnored(root, path) {
			st.Regenerated = true
			return st
		}
		st.Installed = true
		return st
	}
```

`formatHookState` gets two cases ahead of `st.Installed`:

```go
	case st.Unreachable != "":
		return "not active: " + st.Unreachable + "; 'graphlume hooks install' moves the block before it"
	case st.Regenerated:
		return fmt.Sprintf("not active: %s is git-ignored, so the tool that generates it will drop the block", filepath.Dir(st.Path))
```

`hooksCommitted` (Task 2) uses `hookEditDir` instead of `hooksDir`.

- [ ] **Step 4: Run them and see them pass**

`go test ./internal/cli -run 'Hook|Husky|Unreachable|Sourcing' -count=1`
Expected: PASS, including the existing `TestHooksInstalledFromLinkedWorktreeRun` and `TestUninstallCommitHook`.

- [ ] **Step 5: Commit**

`git commit -m "hooks: write Husky v9 blocks into the committed .husky file and report unreachable blocks"`

---

## Task 4: Lefthook: print the snippet, never edit `.git/hooks` (D2)

**Files:**
- Modify: `internal/cli/hooks.go` (install command `:107-147`, `InstallCommitHook`, `checkHook`, `resolveOwnBinary`)
- Test: `internal/cli/hooks_test.go`

- [ ] **Step 1: Write the failing test**

```go
// `lefthook install` rewrites .git/hooks, so an edit there is lost; the
// config file is the team's. GraphLume prints what to add instead.
func TestLefthookRepositoriesGetASnippetNotAnEditedHook(t *testing.T) {
	t.Parallel()
	root := newRepo(t)
	if err := os.WriteFile(filepath.Join(root, "lefthook.yml"), []byte("pre-commit:\n  commands:\n    lint:\n      run: make lint\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := InstallCommitHook(root, "graphlume")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, ".git", "hooks", "post-commit")); err == nil {
		t.Fatal("edited .git/hooks, which `lefthook install` rewrites")
	}
	if st.Installed || st.Manager != "lefthook" || !strings.Contains(st.Snippet, "post-checkout:") {
		t.Fatalf("state = %+v", st)
	}
	wired := "post-commit:\n  commands:\n    graphlume:\n      run: graphlume auto-index\n"
	if !lefthookWired(wired, "post-commit") || lefthookWired(wired, "post-merge") {
		t.Error("lefthookWired misreads the config")
	}
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/cli -run TestLefthookRepositoriesGetASnippetNotAnEditedHook -count=1`
Expected: FAIL. It fails to compile on `lefthookWired`, and on 90d7c8f behaviour with "edited .git/hooks".

- [ ] **Step 3: Implement**

```go
const managerLefthook hookManager = "lefthook"

var lefthookConfigs = []string{"lefthook.yml", "lefthook.yaml", ".lefthook.yml", ".lefthook.yaml"}

func lefthookConfig(root string) string {
	for _, n := range lefthookConfigs {
		p := filepath.Join(root, n)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// lefthookWired reports whether the top-level `name:` section mentions auto-index.
func lefthookWired(text, name string) bool {
	in := false
	for _, line := range strings.Split(text, "\n") {
		if line != "" && line[0] != ' ' && line[0] != '\t' && !strings.HasPrefix(line, "#") {
			in = strings.TrimSpace(strings.SplitN(line, ":", 2)[0]) == name
			continue
		}
		if in && strings.Contains(line, "auto-index") {
			return true
		}
	}
	return false
}

func yamlQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func lefthookSnippet(binary string) string {
	run := shellQuote(binary) + ` --project "$(git rev-parse --show-toplevel)" auto-index >/dev/null 2>&1 &`
	return "post-commit:\n  commands:\n    graphlume:\n      run: " + yamlQuote(run) + "\n" +
		"post-merge:\n  commands:\n    graphlume:\n      run: " + yamlQuote(run) + "\n" +
		"post-checkout:\n  commands:\n    graphlume:\n      run: " + yamlQuote(`[ "{3}" != "1" ] || `+run) + "\n"
}

func lefthookState(cfg, name string) HookState {
	data, _ := os.ReadFile(filepath.Clean(cfg))
	wired := lefthookWired(string(data), name)
	return HookState{Path: cfg, Manager: string(managerLefthook), Installed: wired, NeedsWiring: !wired}
}
```

At the top of `InstallCommitHook`:

```go
	if cfg := lefthookConfig(root); cfg != "" {
		st := lefthookState(cfg, postCommitName)
		st.AlreadyCurrent = st.Installed
		st.Snippet = lefthookSnippet(binary)
		return st, nil
	}
```

At the top of `checkHook`: `if cfg := lefthookConfig(root); cfg != "" { return lefthookState(cfg, name) }`.

At the top of `resolveOwnBinary`: `if lefthookConfig(root) != "" { return "graphlume" }`. The config is committed.

In the install command, right after `InstallCommitHook`:

```go
			if st.Manager == string(managerLefthook) {
				if st.AlreadyCurrent {
					fmt.Fprintf(out, "Already wired in %s\n", st.Path)
					return nil
				}
				fmt.Fprintf(out, "This repository's hooks are managed by Lefthook (%s). `lefthook install` rewrites .git/hooks,\n"+
					"so GraphLume edited nothing. Add this to %s, then run `lefthook install`:\n\n%s",
					filepath.Base(st.Path), filepath.Base(st.Path), st.Snippet)
				return nil
			}
```

`formatHookState`, NeedsWiring case: when `st.Manager == "lefthook"`, it returns `"not wired: add the graphlume entries 'graphlume hooks install' prints to " + filepath.Base(st.Path)`.

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/cli -run 'Lefthook|Hook' -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

`git commit -m "hooks: detect Lefthook and print the config snippet instead of editing .git/hooks"`

---

## Task 5: `--json hooks status` emits JSON

**Files:**
- Modify: `internal/cli/hooks.go:168-186`
- Test: `internal/cli/hooks_test.go`

- [ ] **Step 1: Write the failing test**

```go
func TestHooksStatusJSON(t *testing.T) {
	root := isolate(t)
	if err := os.MkdirAll(filepath.Join(root, ".git", "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "--json", "hooks", "status")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var rep HooksReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if rep.PostCommit.Path == "" {
		t.Errorf("post_commit carries no path: %+v", rep)
	}
}
```

Add `"encoding/json"` to the imports of `hooks_test.go`.

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/cli -run TestHooksStatusJSON -count=1`
Expected: FAIL with `not JSON: invalid character 'p' looking for beginning of value`.

- [ ] **Step 3: Implement**

In the status `RunE`, after `rep := AllHooksStatus(...)`:

```go
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), rep)
			}
```

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/cli -run TestHooksStatusJSON -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "hooks: honour --json in hooks status"`

---

## Task 6: Uninstall names the user lines that still call the removed helper

**Files:**
- Modify: `internal/cli/hooks.go` (uninstall command `:149-166`; new `WiredReferences`)
- Test: `internal/cli/hooks_test.go`

- [ ] **Step 1: Write the failing test**

```go
func TestUninstallNamesTheLinesThatStillCallTheAuxiliaryScript(t *testing.T) {
	root := isolate(t)
	hook := filepath.Join(root, ".git", "hooks", "post-commit")
	py := "#!/usr/bin/env python3\nimport os, subprocess, sys\n" +
		"subprocess.run([os.path.join(os.path.dirname(__file__), \"post-commit-graphlume\")] + sys.argv[1:])\n"
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte(py), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "hooks", "install", "--binary", "/usr/local/bin/graphlume"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err := run(t, root, "hooks", "uninstall")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "post-commit:3") {
		t.Errorf("uninstall did not name the line that now fails on every commit:\n%s", out)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/cli -run TestUninstallNamesTheLinesThatStillCallTheAuxiliaryScript -count=1`
Expected: FAIL with `did not name the line`.

- [ ] **Step 3: Implement**

```go
// WiredReferences lists, as path:line, the lines in the user's own hooks that
// call GraphLume's auxiliary script. Uninstall removes that script, after which
// each such line fails on every commit until it is deleted.
func WiredReferences(root string) []string {
	dir, _, err := hookEditDir(root)
	if err != nil {
		return nil
	}
	var refs []string
	for _, name := range managedHookNames {
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			continue
		}
		text, _ := stripBlock(string(data))
		for i, line := range strings.Split(text, "\n") {
			if strings.Contains(line, name+"-graphlume") {
				refs = append(refs, fmt.Sprintf("%s:%d", path, i+1))
			}
		}
	}
	return refs
}
```

In the uninstall `RunE`, call `refs := WiredReferences(root)` before `UninstallCommitHook`. After the "Removed" line, add:

```go
			if len(refs) > 0 {
				fmt.Fprintln(out, "\nWARNING: these lines in your own hooks call GraphLume's auxiliary script, which is now gone;"+
					"\neach fails on every git operation until you delete it:")
				for _, r := range refs {
					fmt.Fprintf(out, "  %s\n", r)
				}
			}
```

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/cli -run TestUninstallNamesTheLinesThatStillCallTheAuxiliaryScript -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "hooks: warn on uninstall about user hook lines that still call the auxiliary script"`

---

## Task 7: Record and surface which graphlume ran the pass

**Files:**
- Modify:
  - `internal/autorun/autorun.go` (`Run`, `Write`, `Read`)
  - `internal/cli/autoindex.go:83-89`
  - `internal/cli/commands.go:479-485`
  - `internal/cli/hooks.go` (status command)
- Modify callers: `internal/cli/autoindex_test.go:73`, `internal/mcp/provenance_autorun_test.go:29`
- Test: `internal/autorun/autorun_test.go`, `internal/cli/hooks_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// autorun_test.go
func TestTheVersionThatRanThePassReadsBack(t *testing.T) {
	dir := t.TempDir()
	if err := Write(dir, time.Unix(0, 0), time.Second, nil, "1.1.0"); err != nil {
		t.Fatal(err)
	}
	if r := Read(dir); r == nil || r.Version != "1.1.0" {
		t.Fatalf("read %+v", r)
	}
}
```

```go
// hooks_test.go
func TestHookRunnerVersionMismatchIsExplained(t *testing.T) {
	if got := parseVersion("graphlume version 1.0.0\n"); got != "1.0.0" {
		t.Fatalf("parseVersion = %q", got)
	}
	if got := shellUnquote(`'/opt/it'\''s/graphlume'`); got != "/opt/it's/graphlume" {
		t.Fatalf("shellUnquote = %q", got)
	}
	msg := versionMismatch("/usr/local/bin/graphlume", "1.0.0", "1.1.0")
	for _, want := range []string{"1.0.0", "1.1.0", "/usr/local/bin/graphlume", "--binary"} {
		if !strings.Contains(msg, want) {
			t.Errorf("mismatch message lacks %q: %s", want, msg)
		}
	}
	if versionMismatch("/x", "1.1.0", "1.1.0") != "" {
		t.Error("equal versions reported as a mismatch")
	}
}
```

- [ ] **Step 2: Run them and see them fail**

`go test ./internal/autorun ./internal/cli -run 'TestTheVersionThatRanThePassReadsBack|TestHookRunnerVersionMismatchIsExplained' -count=1`
Expected: FAIL to compile with `too many arguments in call to Write` and `undefined: parseVersion`.

- [ ] **Step 3: Implement**

`autorun.go`:
- Add `Version string \`json:"version,omitempty"\`` to `Run`.
- `Write(metaDir string, started time.Time, took time.Duration, failure error, version string)` appends `"version=%s\n"`.
- `Read` gets `case "version": r.Version = v`.

Update the three callers. Production passes `Version`; the tests pass `"test"`.

In `hooks.go`:

```go
var hookBinaryRe = regexp.MustCompile(`command -v ('(?:[^']|'\\'')*'|\S+)`)

func shellUnquote(s string) string {
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], `'\''`, "'")
	}
	return s
}

func parseVersion(out string) string {
	if f := strings.Fields(out); len(f) >= 3 && f[0] == "graphlume" && f[1] == "version" {
		return f[2]
	}
	return ""
}

// hookRunner is the graphlume the post-commit block will run, resolved the way
// the hook's shell resolves it, and the version it reports.
func hookRunner(root string) (bin, version string) {
	st := CommitHookStatus(root)
	if st.Manager == string(managerLefthook) {
		return "", ""
	}
	data, err := os.ReadFile(filepath.Clean(st.Path))
	if err != nil {
		return "", ""
	}
	m := hookBinaryRe.FindStringSubmatch(string(data))
	if m == nil {
		return "", ""
	}
	bin = shellUnquote(m[1])
	if !filepath.IsAbs(bin) {
		p, err := exec.LookPath(bin)
		if err != nil {
			return bin + " (not found on PATH)", ""
		}
		bin = p
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err != nil {
		return bin, ""
	}
	return bin, parseVersion(string(out))
}

func versionMismatch(bin, hookVersion, own string) string {
	if hookVersion == "" || hookVersion == own {
		return ""
	}
	return fmt.Sprintf("the hook runs %s, which is graphlume %s; this is %s. A pass by an older build fails on an index a "+
		"newer build wrote (\"schema vN > vM\"). Install the same version on PATH, or run "+
		"'graphlume hooks install --binary <path to this graphlume>'.", bin, hookVersion, own)
}
```

In the status `RunE`, after the three state lines:
- `if bin, v := hookRunner(root); bin != "" { fmt.Fprintf(out, "Hook runs:     %s %s\n", bin, v) }`
- `if m := versionMismatch(bin, v, Version); m != "" { fmt.Fprintf(out, "WARNING: %s\n", m) }`

In `commands.go:479-485`, the failed-pass line appends:
- `(run by graphlume <a.Version>)` when `a.Version != "" && a.Version != Version`;
- otherwise, when `a.Version == ""`, `(run by a graphlume older than this one; 'graphlume hooks status' shows which binary the hook finds)`.

In `autoindex.go`, `pass()` calls `autorun.Write(metaDir, start, took, failure, Version)`. On failure, it also logs the hint when the cause is a newer schema:

```go
					var newer *store.ErrSchemaNewer
					if errors.As(failure, &newer) {
						exe, _ := os.Executable()
						logMsg("this graphlume (%s at %s) is older than the build that wrote the index; "+
							"'graphlume hooks status' shows which binary the hook resolves", Version, exe)
					}
```

- [ ] **Step 4: Run them and see them pass**

`go test ./internal/autorun ./internal/cli ./internal/mcp -run 'Version|AutoIndex|Autorun|Provenance' -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "auto-index: record the running version and explain a hook that runs another graphlume"`

---

## Task 8: Doctor reports hooks that look installed and are not

Depends on Lane B: `warn` maps to doctor exit 1 there.

**Files:**
- Modify: `internal/cli/commands.go:930` (after the repo config check)
- Test: `internal/cli/hooks_test.go`

- [ ] **Step 1: Write the failing test**

```go
func TestDoctorWarnsAboutAnUnreachableHookBlock(t *testing.T) {
	root := isolate(t)
	path := filepath.Join(root, ".git", "hooks", "post-commit")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexec true\n"+hookBody("graphlume", "post-commit")), 0o755); err != nil {
		t.Fatal(err)
	}
	out, _ := run(t, root, "--json", "doctor")
	var doc struct {
		Checks []check `json:"checks"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, c := range doc.Checks {
		if c.Name == "git hooks" && c.Status == "warn" && strings.Contains(c.Detail, "exec true") {
			return
		}
	}
	t.Fatalf("no git hooks warning:\n%s", out)
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/cli -run TestDoctorWarnsAboutAnUnreachableHookBlock -count=1`
Expected: FAIL with `no git hooks warning`.

- [ ] **Step 3: Implement**

In `hooks.go`:

```go
// hooksCheck reports, as doctor checks, managed hooks that look installed and
// are not. A repository without GraphLume hooks yields nothing.
func hooksCheck(root string) []check {
	rep := AllHooksStatus(root)
	var out []check
	for _, h := range []HookState{rep.PostCommit, rep.PostMerge, rep.PostCheckout} {
		name := filepath.Base(h.Path)
		switch {
		case h.Unreachable != "":
			out = append(out, check{Name: "git hooks", Status: "warn", Detail: name + ": " + h.Unreachable,
				Impact: "the index stops following commits", Remedy: "run 'graphlume hooks install'"})
		case h.Regenerated:
			out = append(out, check{Name: "git hooks", Status: "warn", Detail: name + ": in a git-ignored directory a tool regenerates",
				Impact: "the block disappears the next time that tool runs", Remedy: "run 'graphlume hooks install' (Husky v9 is handled)"})
		case h.NeedsWiring:
			out = append(out, check{Name: "git hooks", Status: "warn", Detail: name + ": " + formatHookState(h),
				Remedy: "see 'graphlume hooks install' output"})
		}
	}
	if bin, v := hookRunner(root); versionMismatch(bin, v, Version) != "" {
		out = append(out, check{Name: "git hooks", Status: "warn", Detail: versionMismatch(bin, v, Version)})
	}
	return out
}
```

In `commands.go`, after the `repo config` append: `checks = append(checks, hooksCheck(cfg.RepoRoot)...)`.

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/cli -run 'TestDoctor' -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "doctor: warn about hook blocks that git never runs"`

---

## Task 9: `auto-index` does nothing in a tree with no index (D3)

**Files:**
- Modify: `internal/cli/autoindex.go:27-31`
- Test: `internal/cli/autoindex_test.go`

- [ ] **Step 1: Write the failing test**

```go
// `git worktree add` fires post-checkout in a worktree that was never indexed.
// The hook must leave nothing behind there.
func TestAutoIndexWithoutAnIndexLeavesNothingBehind(t *testing.T) {
	root := isolate(t)
	if out, err := run(t, root, "auto-index"); err != nil {
		t.Fatalf("auto-index: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root, IndexDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("auto-index created %s in a tree with no index (err %v)", IndexDir, err)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/cli -run TestAutoIndexWithoutAnIndexLeavesNothingBehind -count=1`
Expected: FAIL with `auto-index created .graphlume`.

- [ ] **Step 3: Implement**

Insert right after `root := g.Config().RepoRoot`:

```go
			// A tree that was never indexed (a fresh linked worktree, where
			// `git worktree add` runs post-checkout) has nothing to keep
			// current. Checked before anything is created.
			if _, err := os.Stat(g.DBPath()); err != nil {
				return nil
			}
```

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/cli -run 'AutoIndex' -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "auto-index: do nothing in a tree that has no index"`

---

## Task 10: The incremental pass never opens a non-regular file (D4a)

While planning, `index` on a repository with `pkg/leak.go -> <outside>/secret.go` indexed `LeakedSecretFn` from outside the root.
- The full walk skips that link.
- But `Diff` hands its path to `reindexOne`, which `os.Stat`s and `os.ReadFile`s through it.

The same code path opens a FIFO and blocks forever. The walker itself already refuses both (`walk.go:543-550`); the bug is that `reindexOne` re-opens bare paths.

**Files:**
- Modify: `internal/pipeline/incremental.go:35-46` (`FileChange`), `:200-212` (`Diff`), `:346-347`, `:605-634` (`reindexOne`)
- Test: `internal/pipeline/incremental_test.go`

- [ ] **Step 1: Write the failing test**

```go
// The full walk records a symlink as skipped and never reads through it. The
// incremental path must not either: one escaping the root would put host data
// in the index, and a FIFO would block the pass forever.
func TestIncrementalNeverReadsThroughASymlink(t *testing.T) {
	h := newHarness(t, map[string]string{"pkg/a.go": "package pkg\n"})
	outside := filepath.Join(t.TempDir(), "secret.go")
	if err := os.WriteFile(outside, []byte("package leak\n\nfunc LeakedSecretFn() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(h.root, "pkg", "leak.go")); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if _, leaked := h.symbolNames()["LeakedSecretFn"]; leaked {
		t.Fatal("incremental re-index read a file outside the root through a symlink")
	}
	if !h.filePaths()["pkg/leak.go"] {
		t.Error("the link is not recorded as a skipped file, as the full walk records it")
	}
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/pipeline -run TestIncrementalNeverReadsThroughASymlink -count=1`
Expected: FAIL with `read a file outside the root through a symlink`.

- [ ] **Step 3: Implement**

Add `SkipReason string` to `FileChange` with this comment: "the walk's reason for not reading the file; such a file is recorded, never opened".

In `Diff`, for the `!existed` and `oldHash != d.ContentHash` cases, set `SkipReason: d.SkipReason` when `d.Skipped`.

At `:347`, call `reindexOne(ctx, walker, parsers, ch.Path, ch.SkipReason)`. Then:

```go
func reindexOne(ctx context.Context, walker *fs.Walker, parsers parse.Registry, relPath, skipReason string) (FileFacts, error) {
	abs := filepath.Join(walker.Root(), filepath.FromSlash(relPath))
	skipped := func(reason string, size, mod int64) FileFacts {
		det := walker.Detect(relPath, nil)
		return FileFacts{File: model.File{
			Path: relPath, Language: det.Language, SizeBytes: size, ModTimeUnix: mod,
			ParseStatus: string(parse.StatusSkipped), ParseError: reason,
		}}
	}
	switch skipReason {
	case fs.SkipSymlink, fs.SkipSymlinkEscape, fs.SkipIrregular, fs.SkipUnreadable:
		return skipped(skipReason, 0, 0), nil
	}
	// Lstat, not Stat: the file may have become a link or a FIFO since the walk.
	info, err := os.Lstat(abs)
	if err != nil {
		return FileFacts{}, err
	}
	switch {
	case info.Mode()&iofs.ModeSymlink != 0:
		return skipped(fs.SkipSymlink, 0, info.ModTime().Unix()), nil
	case !info.Mode().IsRegular():
		return skipped(fs.SkipIrregular, 0, info.ModTime().Unix()), nil
	}
	// ... the size check and read continue unchanged from here
```

Add `iofs "io/fs"` to the imports if it is absent. The rest of the function is unchanged. Confirm `det.Language` is the field name on `langdetect.Result` (it is used as `d.Language` in `walk.go`'s `setDetection`).

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/pipeline -run 'TestIncremental' -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "incremental: never open a symlink, FIFO or other non-regular file named by the diff"`

---

## Task 11: A deadline on every auto-index pass (D4b)

**Files:**
- Modify:
  - `internal/config/config.go` (`UserConfig` `:298-359`, `Config` `:481-567`, `Defaults` `:594`, `applyUser` `:874`)
  - `internal/cli/autoindex.go:53-90`
- Test: `internal/config/config_test.go`, `internal/cli/autoindex_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// config_test.go
func TestAutoIndexTimeoutComesFromUserConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	writeFile(t, filepath.Join(home, "config.yml"), "hooks:\n  auto_index_timeout: 90s\n")
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AutoIndexTimeout != 90*time.Second {
		t.Fatalf("AutoIndexTimeout = %v", cfg.AutoIndexTimeout)
	}
	if Defaults().AutoIndexTimeout != 10*time.Minute {
		t.Fatalf("default = %v", Defaults().AutoIndexTimeout)
	}
}
```

```go
// autoindex_test.go
func TestAutoIndexPassStopsAtItsDeadline(t *testing.T) {
	root := isolate(t)
	writeFiles(t, root, map[string]string{"go.mod": "module example.com/ai\n\ngo 1.22\n", "a.go": "package ai\n"})
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	writeFiles(t, os.Getenv("GRAPHLUME_CONFIG_HOME"), map[string]string{"config.yml": "hooks:\n  auto_index_timeout: 1ns\n"})
	if out, err := run(t, root, "auto-index"); err != nil {
		t.Fatalf("auto-index: %v\n%s", err, out)
	}
	if r := autorun.Read(filepath.Join(root, IndexDir)); r == nil || r.OK || !strings.Contains(r.Error, "auto_index_timeout") {
		t.Fatalf("pass = %+v, want a failure naming hooks.auto_index_timeout", r)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

`go test ./internal/config ./internal/cli -run 'AutoIndexTimeout|AutoIndexPassStopsAtItsDeadline' -count=1`
Expected: FAIL. `cfg.AutoIndexTimeout undefined` until it is added, then `pass = &{... OK:true}`.

- [ ] **Step 3: Implement**

`config.go`:

```go
// In UserConfig:
	// Hooks configures the background pass the managed git hooks start. USER CONFIG ONLY.
	Hooks struct {
		AutoIndexTimeout string `yaml:"auto_index_timeout"`
	} `yaml:"hooks,omitempty"`

// In Config:
	// AutoIndexTimeout bounds one auto-index pass (hooks.auto_index_timeout).
	AutoIndexTimeout time.Duration

// Beside DefaultMaxFileBytes:
// DefaultAutoIndexTimeout bounds a hook's background pass: long enough for a
// full rebuild of a large repository, short enough that a wedged pass cannot
// hold reindex.lock all day.
const DefaultAutoIndexTimeout = 10 * time.Minute
```

In `Defaults()`, add `AutoIndexTimeout: DefaultAutoIndexTimeout,`. In `applyUser`:

```go
	if raw := uc.Hooks.AutoIndexTimeout; raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			cfg.AutoIndexTimeout = d
		} else {
			cfg.Warnings = append(cfg.Warnings, fmt.Sprintf(
				"hooks.auto_index_timeout %q is not a positive duration such as 10m; using %s", raw, DefaultAutoIndexTimeout))
		}
	}
```

`autoindex.go`, in `pass()` after `ctx = withIndexLockHeld(ctx)`:

```go
				timeout := g.Config().AutoIndexTimeout
				ctx, cancel := context.WithTimeout(ctx, timeout)
				defer cancel()
```

Then, before `took := time.Since(start)`:

```go
				if failure != nil && errors.Is(failure, context.DeadlineExceeded) {
					failure = fmt.Errorf("pass exceeded hooks.auto_index_timeout (%s): %w", timeout, failure)
				}
```

- [ ] **Step 4: Run them and see them pass**

`go test ./internal/config ./internal/cli -run 'AutoIndex|UserConfig' -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "auto-index: bound each pass by hooks.auto_index_timeout (default 10m)"`

---

## Task 12: A signal ends the process even when a command is stuck in a syscall (D4c)

**Files:**
- Modify: `cmd/graphlume/main.go:13-18`
- Create: `cmd/graphlume/main_test.go`

- [ ] **Step 1: Write the failing test**

```go
package main

import (
	"context"
	"testing"
	"time"
)

// A command blocked where no context reaches (open(2) on a FIFO, a hung mount)
// made `index` ignore SIGTERM. The cancellation stands in for the signal.
func TestASignalEndsACommandStuckInASystemCall(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	block := make(chan struct{})
	defer close(block)
	stuck := func(context.Context) int { <-block; return 0 }
	got := make(chan int, 1)
	go func() { got <- run(ctx, cancel, stuck, 50*time.Millisecond) }()
	cancel()
	select {
	case code := <-got:
		if code != exitInterrupted {
			t.Fatalf("exit code %d, want %d", code, exitInterrupted)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after the signal and its grace period")
	}
}

func TestACommandThatFinishesKeepsItsExitCode(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	if code := run(ctx, cancel, func(context.Context) int { return 3 }, time.Second); code != 3 {
		t.Fatalf("exit code %d, want 3", code)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./cmd/graphlume -count=1`
Expected: FAIL to compile with `undefined: run` and `undefined: exitInterrupted`.

- [ ] **Step 3: Implement**

```go
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/cli"
)

// shutdownGrace is how long a cancelled command gets to wind down: enough to
// roll back a transaction and release reindex.lock, short enough that a
// supervisor's SIGTERM is not mistaken for a hang.
const shutdownGrace = 10 * time.Second

// exitInterrupted is the conventional status for a process ended by a signal.
const exitInterrupted = 130

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	os.Exit(run(ctx, stop, cli.Execute, shutdownGrace))
}

// run executes the CLI. Once a signal cancels ctx the command has grace to
// return; after that the process exits anyway, because a command blocked in a
// system call no context reaches would otherwise outlive every signal. A second
// signal takes the default action at once.
func run(ctx context.Context, stop context.CancelFunc, execute func(context.Context) int, grace time.Duration) int {
	defer stop()
	done := make(chan int, 1)
	go func() { done <- execute(ctx) }()
	select {
	case code := <-done:
		return code
	case <-ctx.Done():
	}
	stop()
	select {
	case code := <-done:
		return code
	case <-time.After(grace):
		return exitInterrupted
	}
}
```

- [ ] **Step 4: Run it and see it pass**

`go test -race ./cmd/graphlume -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "main: exit after a grace period once a signal cancels a stuck command"`

---

## Task 13: A trigger folded behind another writer is always run (GAP)

**Files:**
- Modify: `internal/cli/autoindex.go:92-124`, `internal/cli/index.go:92`
- Test: `internal/cli/autoindex_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// index, watch or serve holding reindex.lock is not an auto-index, so nobody
// read reindex.pending after it: the commit stayed unindexed.
func TestAFoldedTriggerRunsOnceTheOtherWriterFinishes(t *testing.T) {
	root := isolate(t)
	writeFiles(t, root, map[string]string{"go.mod": "module example.com/ai\n\ngo 1.22\n", "a.go": "package ai\n"})
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	meta := filepath.Join(root, IndexDir)
	held, err := fs.TryLock(filepath.Join(meta, "reindex.lock"))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := run(t, root, "auto-index"); done <- err }()
	pending := filepath.Join(meta, "reindex.pending")
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(pending); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("auto-index never recorded the trigger")
		}
	}
	if err := held.Unlock(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if r := autorun.Read(meta); r == nil || !r.OK {
		t.Fatalf("the folded trigger was never run: %+v", r)
	}
	if _, err := os.Stat(pending); !errors.Is(err, os.ErrNotExist) {
		t.Error("reindex.pending was left behind")
	}
}

func TestIndexConsumesAFoldedTrigger(t *testing.T) {
	root := isolate(t)
	writeFiles(t, root, map[string]string{"go.mod": "module example.com/ai\n\ngo 1.22\n", "a.go": "package ai\n"})
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	pending := filepath.Join(root, IndexDir, "reindex.pending")
	if err := os.WriteFile(pending, []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if _, err := os.Stat(pending); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("index read the whole tree and left the trigger it answered")
	}
}
```

Import `github.com/satyendrakumarsingh/graphlume/internal/acquire/fs` in the test file.

- [ ] **Step 2: Run them and see them fail**

`go test ./internal/cli -run 'TestAFoldedTriggerRunsOnceTheOtherWriterFinishes|TestIndexConsumesAFoldedTrigger' -count=1`
Expected: FAIL. The first fails after about 5 s with `the folded trigger was never run: <nil>`; the second with `left the trigger it answered`.

- [ ] **Step 3: Implement**

`autoindex.go`: replace the lock acquisition at the top of the `for` loop:

```go
				lock, err := fs.TryLock(lockPath)
				if errors.Is(err, fs.ErrLocked) {
					_ = os.WriteFile(pendingPath, []byte(fmt.Sprintf("%d\n", time.Now().Unix())), 0o600)
					// One process waits for the writer to finish and then takes the
					// trigger. A holder that is not auto-index (index, watch, serve)
					// never reads reindex.pending, so without a waiter the trigger
					// was lost. Every further trigger finds the waiter and leaves.
					waiter, werr := fs.TryLock(filepath.Join(metaDir, "reindex.wait"))
					if werr != nil {
						logMsg("another indexer holds the lock and a waiter is queued; folded into reindex.pending")
						return nil
					}
					lock, err = lockWithin(ctx, lockPath, g.Config().AutoIndexTimeout)
					_ = waiter.Unlock()
					if err != nil {
						logMsg("gave up waiting for the index lock: %v; reindex.pending stays for the next pass", err)
						return nil
					}
					if _, statErr := os.Stat(pendingPath); os.IsNotExist(statErr) {
						_ = lock.Unlock() // the writer that ran meanwhile answered it
						return nil
					}
				} else if err != nil {
					logMsg("failed to acquire lock: %v", err)
					return err
				}
```

`index.go:92`: after `unlock` is obtained and deferred, add:

```go
			// This pass reads the tree as it stands now, so it answers any
			// trigger a git hook folded while another writer held the lock.
			_ = os.Remove(filepath.Join(filepath.Dir(dbPath), "reindex.pending"))
```

- [ ] **Step 4: Run them and see them pass**

`go test -race ./internal/cli -run 'AutoIndex|FoldedTrigger|Index' -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "auto-index: queue one waiter so a trigger folded behind index or watch is run"`

---

## Task 14: One co-change admission rule for hotspots and impact (merges)

**Files:**
- Create: `internal/capability/cochange/cochange.go`, `cochange_test.go`
- Modify: `internal/capability/hotspots/hotspots.go:106-113, 215-234, 348-356, 468-482`; `internal/capability/impact/fromdiff.go:1150-1186`
- Test: `internal/capability/impact/fromdiff_test.go`

- [ ] **Step 1: Write the failing test**

```go
// A merge's paths repeat the commits it merged, which are in the window too.
// Counting it made one real co-change look like two (hotspots skips merges).
func TestCoChangeSkipsMergeCommits(t *testing.T) {
	deps, runID := captest.Build(t, []captest.Sym{captest.S(1, "HandlePayment", "svc/payment.go")}, nil, realisticRefs)
	commits := []git.Commit{
		{SHA: "m", Merge: true, Paths: []string{"svc/payment.go", "svc/ledger.go"}},
		{SHA: "f", Paths: []string{"svc/payment.go", "svc/ledger.go"}},
		{SHA: "c", Paths: []string{"svc/payment.go"}},
		{SHA: "d", Paths: []string{"svc/payment.go"}},
		{SHA: "e", Paths: []string{"svc/payment.go"}},
	}
	rep, err := AnalyzeDiff(context.Background(), deps, runID, DiffRequest{
		Changes: &fakeChanges{changes: modified("svc/payment.go"), commits: commits},
		BaseRev: "HEAD~1", HeadRev: "HEAD",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range rep.CoChangedFiles {
		if c.FilePath == "svc/ledger.go" {
			t.Fatalf("ledger.go admitted on one commit and its merge: %+v", c)
		}
	}
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/capability/impact -run TestCoChangeSkipsMergeCommits -count=1`
Expected: FAIL with `ledger.go admitted on one commit and its merge: {... Count:2 ...}`.

- [ ] **Step 3: Implement**

`internal/capability/cochange/cochange.go`:

```go
// Package cochange is the one rule for which commits count when two files are
// said to change together. hotspots (coupling) and impact (companions of a
// diff) both use it, so the two never disagree about the same history.
package cochange

// DefaultMaxCommitFiles: a commit touching more files than this (a formatter
// sweep, a vendored update, an initial import) says nothing about which belong
// together.
const DefaultMaxCommitFiles = 30

// Verdict is what the rule decided for one commit.
type Verdict int

const (
	Counted        Verdict = iota
	SkippedMerge           // its paths repeat commits already in the window
	SkippedLarge           // more than the file cap
	SkippedNoPaths         // a shallow boundary: what it changed is unknown
)

// Admit applies the rule and returns the commit's distinct paths. It returns
// them for SkippedLarge too, because a large commit still counts toward each
// file's own change total, just not toward coupling.
func Admit(merge bool, paths []string, maxFiles int) ([]string, Verdict) {
	if merge {
		return nil, SkippedMerge
	}
	u := Uniq(paths)
	switch {
	case len(u) == 0:
		return nil, SkippedNoPaths
	case maxFiles > 0 && len(u) > maxFiles:
		return u, SkippedLarge
	}
	return u, Counted
}

// Uniq drops repeated paths, keeping first-seen order.
func Uniq(paths []string) []string {
	if len(paths) < 2 {
		return paths
	}
	seen := make(map[string]struct{}, len(paths))
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}
```

`cochange_test.go`:

```go
func TestAdmit(t *testing.T) {
	if _, v := Admit(true, []string{"a"}, 30); v != SkippedMerge {
		t.Errorf("merge: %v", v)
	}
	if p, v := Admit(false, []string{"a", "a", "b"}, 30); v != Counted || len(p) != 2 {
		t.Errorf("dup: %v %v", p, v)
	}
	if _, v := Admit(false, []string{"a", "b", "c"}, 2); v != SkippedLarge {
		t.Errorf("large: %v", v)
	}
	if _, v := Admit(false, nil, 30); v != SkippedNoPaths {
		t.Errorf("boundary: %v", v)
	}
}
```

In `hotspots.go`:
- `DefaultMaxCommitFiles = cochange.DefaultMaxCommitFiles`.
- Delete `uniq`.
- Pass 1:

```go
	for _, c := range commits {
		paths, v := cochange.Admit(c.Merge, c.Paths, 0)
		if v == cochange.SkippedMerge {
			rep.MergesSkipped++
			continue
		}
		for _, p := range paths {
```

- In `coChanges`:

```go
		paths, v := cochange.Admit(c.Merge, c.Paths, maxFiles)
		switch v {
		case cochange.SkippedMerge, cochange.SkippedNoPaths:
			continue
		case cochange.SkippedLarge:
			skipped++
			continue
		}
```

In `fromdiff.go`:
- Delete `maxCoChangeCommitFiles`.
- In `computeCoChangedFiles`, replace the size check and the path loops:

```go
	for _, c := range commits {
		paths, v := cochange.Admit(c.Merge, c.Paths, cochange.DefaultMaxCommitFiles)
		if v != cochange.Counted {
			continue
		}
		touchesChanged := false
		for _, p := range paths {
			if changedSet[filepath.ToSlash(p)] {
				touchesChanged = true
				break
			}
		}
		if !touchesChanged {
			continue
		}
		touchedCommits++
		for _, p := range paths {
			if norm := filepath.ToSlash(p); !changedSet[norm] {
				coOccur[norm]++
			}
		}
	}
```

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/capability/cochange ./internal/capability/hotspots ./internal/capability/impact -count=1` → PASS, including `TestCoChangeIgnoresHugeCommits` and the hotspots merge tests.

- [ ] **Step 5: Commit**

`git commit -m "cochange: one admission rule for hotspots and impact, which now skips merges"`

---

## Task 15: A shallow window gets no low-history admission, and says so

**Files:**
- Modify: `internal/capability/impact/fromdiff.go:192-199, 362-368, 1154-1225`; `internal/cli/impact_diff.go:343-356`; `internal/mcp/change.go:223-227`
- Test: `internal/capability/impact/fromdiff_test.go` (and update the call at `:1337` to `got, _ := computeCoChangedFiles(...)`)

- [ ] **Step 1: Write the failing test**

```go
// In a `--depth 3` clone the window ends at the boundary. One shared commit
// out of two is not evidence of coupling there; it is the clone depth.
func TestShallowHistoryAdmitsNoLowHistoryCompanion(t *testing.T) {
	deps, runID := captest.Build(t, []captest.Sym{captest.S(1, "HandlePayment", "svc/payment.go")}, nil, realisticRefs)
	commits := []git.Commit{
		{SHA: "c12", Paths: []string{"svc/payment.go"}},
		{SHA: "c11", Paths: []string{"svc/payment.go", "svc/e.go"}},
		{SHA: "m", ShallowBoundary: true, Merge: true},
	}
	rep, err := AnalyzeDiff(context.Background(), deps, runID, DiffRequest{
		Changes: &fakeChanges{changes: modified("svc/payment.go"), commits: commits},
		BaseRev: "HEAD~1", HeadRev: "HEAD",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.CoChangedFiles) != 0 {
		t.Fatalf("companions from a clone-depth window: %+v", rep.CoChangedFiles)
	}
	if !rep.CoChangeShallow {
		t.Error("the report does not say the window was cut by a shallow clone")
	}
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/capability/impact -run TestShallowHistoryAdmitsNoLowHistoryCompanion -count=1`
Expected: FAIL. It reports `companions from a clone-depth window: [{svc/e.go 1 0.5}]` once `CoChangeShallow` exists; before that it fails to compile.

- [ ] **Step 3: Implement**

`DiffReport`:

```go
	// CoChangeShallow says the co-change window ended at a shallow clone's
	// boundary: companions come only from the commits the clone holds.
	CoChangeShallow bool `json:"co_change_shallow,omitempty"`
```

`computeCoChangedFiles` returns `([]CoChangedFile, bool)`:

```go
	shallow := git.ReachedShallowBoundary(commits)
	...
		lowHistory := !shallow && touchedCommits <= 3 && score >= 0.25
		if count >= 2 || lowHistory {
	...
	return result, shallow
```

Every early `return nil` becomes `return nil, shallow`. At `:366`: `rep.CoChangedFiles, rep.CoChangeShallow = computeCoChangedFiles(h.commits, rep.ChangedFiles)`.

Shared note text, in `fromdiff.go`:

```go
// ShallowCoChangeNote is printed wherever companions are, when CoChangeShallow.
const ShallowCoChangeNote = "Shallow clone: co-change companions come only from the commits this clone " +
	"holds, so files that changed together before the clone depth are not listed. " +
	"`git fetch --unshallow` brings in the rest."
```

In `impact_diff.go`, after the companions block: `if rep.CoChangeShallow { fmt.Fprintf(out, "\n%s\n", wrapText(impact.ShallowCoChangeNote, 100)) }`. In `change.go`, beside the partial note: `if rep.CoChangeShallow { resp.Notes = append(resp.Notes, impact.ShallowCoChangeNote) }`.

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/capability/impact ./internal/cli ./internal/mcp -run 'CoChange|Shallow|ImpactDiff' -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "impact: no low-history co-change admission on a shallow window, and say so"`

---

## Task 16: Companions carry confidence, source and the symmetric raw ratio

**Files:**
- Modify: `internal/capability/impact/fromdiff.go:156-160, 1154-1225`
- Test: `internal/capability/impact/fromdiff_test.go`

- [ ] **Step 1: Write the failing test**

```go
// A git fact is medium at best, and every factor is raw: no composite.
func TestCoChangedFileCarriesRawFactorsAndItsTier(t *testing.T) {
	commits := []git.Commit{
		{SHA: "1", Paths: []string{"a.go", "b.go"}}, {SHA: "2", Paths: []string{"a.go", "b.go"}},
		{SHA: "3", Paths: []string{"a.go"}}, {SHA: "4", Paths: []string{"a.go"}}, {SHA: "5", Paths: []string{"a.go"}},
	}
	got, _ := computeCoChangedFiles(commits, []string{"a.go"})
	if len(got) != 1 {
		t.Fatalf("got %+v", got)
	}
	c := got[0]
	if c.Count != 2 || c.ChangedCommits != 5 || c.CompanionCommits != 2 || c.SymmetricRatio != 1.0 || c.Score != 0.4 {
		t.Errorf("factors = %+v", c)
	}
	if c.Confidence != model.ConfidenceMedium || c.Source != model.SourceGit {
		t.Errorf("tier = %s/%s, want medium/git", c.Confidence, c.Source)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/capability/impact -run TestCoChangedFileCarriesRawFactorsAndItsTier -count=1`
Expected: FAIL to compile with `c.ChangedCommits undefined`.

- [ ] **Step 3: Implement**

```go
// CoChangedFile is a file historically committed together with the changed
// files. A git fact: confidence medium, source git, never exact.
type CoChangedFile struct {
	FilePath string `json:"file_path"`
	// Count is the commits touching both this file and a changed file.
	Count int `json:"count"`
	// Score is Count over ChangedCommits: of the times the change's files
	// changed, how often this one changed with them.
	Score float64 `json:"score"`
	// ChangedCommits and CompanionCommits are each side's own commit count in
	// the window, so every ratio here can be recomputed.
	ChangedCommits   int `json:"changed_commits"`
	CompanionCommits int `json:"companion_commits"`
	// SymmetricRatio is Count over the smaller of the two: a raw factor that
	// does not penalise the rarer file. Not a composite score.
	SymmetricRatio float64          `json:"symmetric_ratio"`
	Confidence     model.Confidence `json:"confidence"`
	Source         model.SourceType `json:"source"`
}
```

In `computeCoChangedFiles`:
- Count each path's own commits over every Counted commit: `seen := map[string]int{}`, then `for _, p := range paths { seen[filepath.ToSlash(p)]++ }` before the `touchesChanged` test.
- Populate the new fields: `ChangedCommits: touchedCommits, CompanionCommits: seen[f], SymmetricRatio: float64(count) / float64(min(touchedCommits, seen[f])), Confidence: model.ConfidenceMedium, Source: model.SourceGit`.
- `fromdiff.go` already imports `pkg/model`.

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/capability/impact -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "impact: co-changed files carry confidence medium, source git and raw ratio factors"`

---

## Task 17: MCP `changes` lists the companions

**Files:**
- Modify: `internal/mcp/change.go:42, 47-48, 197-203`
- Test: `internal/cli/impact_diff_test.go`

- [ ] **Step 1: Write the failing test**

```go
func TestChangesToolListsCoChangedCompanions(t *testing.T) {
	r := newImpactRepo(t)
	r.write(t, "svc/repo.go", repoGo)
	r.write(t, "svc/payment.go", paymentGo)
	r.commit(t, "add", "svc/repo.go", "svc/payment.go")
	for i, note := range []string{"one\n", "two\n"} {
		r.write(t, "svc/repo.go", repoGo+fmt.Sprintf("\n// rev %d\n", i))
		r.write(t, "svc/NOTES.txt", note)
		r.commit(t, "repo and notes", "svc/repo.go", "svc/NOTES.txt")
	}
	r.index(t)
	r.write(t, "svc/repo.go", repoGo+"\nfunc (r *Repo) Delete(id string) error { return nil }\n")
	r.commit(t, "add Delete", "svc/repo.go")

	out, err := run(t, r.root, "--json", "tool", "call", "changes", "base=HEAD~1")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var doc struct {
		Result struct {
			Items []struct{ Kind, Path, Confidence, Source string } `json:"items"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, it := range doc.Result.Items {
		if it.Kind == "co_changed" && it.Path == "svc/NOTES.txt" && it.Confidence == "medium" && it.Source == "git" {
			return
		}
	}
	t.Fatalf("no co_changed item for svc/NOTES.txt:\n%s", out)
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/cli -run TestChangesToolListsCoChangedCompanions -count=1`
Expected: FAIL with `no co_changed item`.

- [ ] **Step 3: Implement**

`change.go`:
- `changeKinds` gains `"co_changed": true`.
- The `Kind` jsonschema text lists `co_changed (files history says change with these)`.
- After the reached/test loop:

```go
	if want("co_changed") {
		for _, c := range rep.CoChangedFiles {
			items = append(items, Item{
				Kind: "co_changed", Name: path.Base(c.FilePath), Path: c.FilePath,
				Confidence: string(c.Confidence), Source: string(c.Source),
				Why: fmt.Sprintf("committed with the changed files in %d of their %d commit(s); %d commit(s) touch it (ratio %.2f of the rarer side)",
					c.Count, c.ChangedCommits, c.CompanionCommits, c.SymmetricRatio),
			})
		}
	}
```

- The invalid-kind message lists `co_changed`.

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/cli ./internal/mcp -run 'Changes|CoChanged' -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "mcp: list co-changed companions in the changes tool"`

---

## Task 18: `git.Repo.RenamesWithin`: bounded rename read

**Files:**
- Create: `internal/acquire/git/renames.go`, `renames_test.go`

- [ ] **Step 1: Write the failing test**

```go
func TestRenamesWithinFollowsAMove(t *testing.T) {
	for _, walk := range []string{"", "go-git"} {
		t.Run("walk="+walk, func(t *testing.T) {
			t.Setenv(historyWalkEnv, walk)
			f := newFixture(t)
			f.write("pkg/a.go", filler(1))
			f.commit("add a")
			f.rename("pkg/a.go", "pkg/a2.go")
			f.commit("move a")
			rs, err := f.open().RenamesWithin(context.Background(), 50, 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			if len(rs) != 1 || rs[0].From != "pkg/a.go" || rs[0].To != "pkg/a2.go" || rs[0].SHA == "" {
				t.Fatalf("renames = %+v", rs)
			}
		})
	}
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/acquire/git -run TestRenamesWithinFollowsAMove -count=1`
Expected: FAIL to compile with `RenamesWithin undefined`.

- [ ] **Step 3: Implement**

`renames.go`:

```go
package git

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing/object"
)

// Rename is one path a commit moved, as git's rename detection pairs it.
type Rename struct {
	SHA  string `json:"sha"`
	From string `json:"from"`
	To   string `json:"to"`
}

// RenamesWithin lists the renames in the newest limit commits, newest first.
//
// History walks run with rename detection off (see commitPaths), which is right
// for "which paths changed" and wrong for "what was this file called before".
// This is the second question, answered once per window: rename detection only
// pairs files within one commit's adds and deletes, so it costs little beside
// the walk. budget bounds it; past it the error is the context's.
func (r *Repo) RenamesWithin(ctx context.Context, limit int, budget time.Duration) ([]Rename, error) {
	if !r.isRepo {
		return nil, ErrNotRepository
	}
	if limit <= 0 {
		return nil, ErrUnboundedWalk
	}
	limit = min(limit, MaxRecentCommits)
	if budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}
	if r.walkViaBinary() {
		return r.renamesCLI(ctx, limit)
	}
	return r.renamesGoGit(ctx, limit)
}

func (r *Repo) renamesCLI(ctx context.Context, limit int) ([]Rename, error) {
	if _, err := r.gitReadOnly(ctx, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, nil
	}
	out, err := r.gitReadOnly(ctx, "-c", "core.quotePath=false", "log", "-n", strconv.Itoa(limit),
		"--no-show-signature", "--no-ext-diff", "--no-textconv", "-M", "--diff-filter=R",
		"--name-status", "--format="+recordSep+"%H", "HEAD", "--")
	if err != nil {
		return nil, err
	}
	var rs []Rename
	for _, rec := range strings.Split(string(out), recordSep) {
		lines := strings.Split(strings.TrimSpace(rec), "\n")
		if len(lines) == 0 || lines[0] == "" {
			continue
		}
		for _, l := range lines[1:] {
			if f := strings.Split(l, "\t"); len(f) == 3 && strings.HasPrefix(f[0], "R") {
				rs = append(rs, Rename{SHA: lines[0], From: f[1], To: f[2]})
			}
		}
	}
	return rs, nil
}

func (r *Repo) renamesGoGit(ctx context.Context, limit int) (out []Rename, err error) {
	view, err := r.objectView()
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := view.close(); cerr != nil && err == nil {
			out, err = nil, cerr
		}
	}()
	iter, cut, err := view.walk()
	if err != nil || iter == nil {
		return nil, err
	}
	defer iter.Close()
	opts := &object.DiffTreeOptions{DetectRenames: true, RenameScore: 50, RenameLimit: 1000}
	for n := 0; n < limit; n++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c, err := iter.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("git: walk commits: %w", err)
		}
		if c.NumParents() != 1 || cut.firstParentMissing(c) {
			continue // merges and boundary commits: as git log -M shows them
		}
		parent, err := c.Parent(0)
		if err != nil {
			return nil, fmt.Errorf("git: read parent of %s: %w", c.Hash, err)
		}
		pt, err := parent.Tree()
		if err != nil {
			return nil, fmt.Errorf("git: read tree of %s: %w", parent.Hash, err)
		}
		t, err := c.Tree()
		if err != nil {
			return nil, fmt.Errorf("git: read tree of %s: %w", c.Hash, err)
		}
		changes, err := object.DiffTreeWithOptions(ctx, pt, t, opts)
		if err != nil {
			return nil, wrapCanceled(ctx, fmt.Errorf("git: diff commit %s: %w", c.Hash, err))
		}
		for _, ch := range changes {
			if from, to := normPath(ch.From.Name), normPath(ch.To.Name); from != "" && to != "" && from != to {
				out = append(out, Rename{SHA: c.Hash.String(), From: from, To: to})
			}
		}
	}
	return out, nil
}
```

RenameScore 50 is git's default similarity; RenameLimit 1000 is git's default `diff.renameLimit`.

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/acquire/git -run 'Renames' -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "git: read renames in a bounded window, through the git binary or go-git"`

---

## Task 19: Impact follows renames, and a file is never its own companion

**Files:**
- Modify: `internal/capability/cochange/cochange.go` (add lineage); `internal/capability/impact/fromdiff.go:70-95, 310-323, 362-368, 1127-1225`
- Test: `internal/cli/impact_diff_test.go`, `internal/capability/cochange/cochange_test.go`

- [ ] **Step 1: Write the failing test**

```go
// After `git mv a a2`, impact's only "companion" of a2 was a: its own old name.
func TestCoChangeFollowsARenameAndNeverListsTheFilesOwnOldName(t *testing.T) {
	r := newImpactRepo(t)
	r.write(t, "svc/repo.go", repoGo)
	r.write(t, "svc/payment.go", paymentGo)
	r.commit(t, "add", "svc/repo.go", "svc/payment.go")
	for i := 0; i < 2; i++ {
		r.write(t, "svc/repo.go", repoGo+fmt.Sprintf("\n// rev %d\n", i))
		r.write(t, "svc/payment.go", paymentGo+fmt.Sprintf("\n// rev %d\n", i))
		r.commit(t, "both", "svc/repo.go", "svc/payment.go")
	}
	if _, err := r.wt.Move("svc/repo.go", "svc/store.go"); err != nil {
		t.Fatal(err)
	}
	r.commit(t, "rename")
	r.index(t)
	r.write(t, "svc/store.go", repoGo+"\nfunc (r *Repo) Delete(id string) error { return nil }\n")
	r.commit(t, "add Delete", "svc/store.go")

	out, err := execImpact(t, r.root, true, "--base", "HEAD~1")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var rep impact.DiffReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range rep.CoChangedFiles {
		if c.FilePath == "svc/repo.go" {
			t.Fatalf("store.go's own former name listed as its companion: %+v", rep.CoChangedFiles)
		}
		found = found || c.FilePath == "svc/payment.go"
	}
	if !found {
		t.Errorf("history from before the rename was lost: %+v", rep.CoChangedFiles)
	}
}
```

`cochange_test.go`:

```go
func TestLineageFollowsAChainOfRenames(t *testing.T) {
	rs := []Rename{{From: "b.go", To: "c.go"}, {From: "a.go", To: "b.go"}} // newest first
	got := FormerPaths(rs, []string{"c.go"})
	if got["a.go"] != "c.go" || got["b.go"] != "c.go" || len(got) != 2 {
		t.Fatalf("FormerPaths = %v", got)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/cli -run TestCoChangeFollowsARenameAndNeverListsTheFilesOwnOldName -count=1`
Expected: FAIL with `own former name listed as its companion`.

- [ ] **Step 3: Implement**

`cochange.go`:

```go
// Rename is one move, From to To.
type Rename struct{ From, To string }

// FormerPaths maps every earlier name of each current file to that file,
// following chains. renames are newest first, as a history walk returns them.
func FormerPaths(renames []Rename, current []string) map[string]string {
	out := map[string]string{}
	for _, c := range current {
		name := c
		for _, r := range renames {
			if r.To == name && r.From != c {
				out[r.From] = c
				name = r.From
			}
		}
	}
	return out
}

// Canonical maps every earlier name in renames to its newest name.
func Canonical(renames []Rename) map[string]string {
	out := map[string]string{}
	for _, r := range renames {
		to := r.To
		if newer, ok := out[r.To]; ok {
			to = newer
		}
		if r.From != to {
			out[r.From] = to
		}
	}
	return out
}
```

`fromdiff.go`:

```go
// RenameSource lists renames in recent history; *git.Repo is one.
type RenameSource interface {
	RenamesWithin(ctx context.Context, limit int, budget time.Duration) ([]git.Rename, error)
}

var _ RenameSource = (*git.Repo)(nil)
```

The co-change goroutine at `:314-322` also reads renames when available. `coChangeResult` gains `renames []git.Rename` and `renamesRead bool`:

```go
		go func() {
			commits, complete := coChangeHistory(hctx, hs)
			res := coChangeResult{commits: commits, complete: complete}
			if rs, ok := hs.(RenameSource); ok {
				renames, err := rs.RenamesWithin(hctx, coChangeWindow, coChangeBudget)
				res.renames, res.renamesRead = renames, err == nil
			}
			ch <- res
		}()
```

The former-path map also takes the in-range renames from `changes`:

```go
func formerPaths(renames []git.Rename, changes []git.Change, current []string) map[string]string {
	rs := make([]cochange.Rename, 0, len(renames)+len(changes))
	for _, c := range changes {
		if c.OldPath != "" {
			rs = append(rs, cochange.Rename{From: c.OldPath, To: c.Path})
		}
	}
	for _, r := range renames {
		rs = append(rs, cochange.Rename{From: r.From, To: r.To})
	}
	return cochange.FormerPaths(rs, current)
}
```

`computeCoChangedFiles(commits []git.Commit, changedFiles []string, former map[string]string)` canonicalises each admitted path before anything else:

```go
		set := make([]string, 0, len(paths))
		for _, p := range paths {
			p = filepath.ToSlash(p)
			if cur, ok := former[p]; ok {
				p = cur // an earlier name of a changed file is that file
			}
			set = append(set, p)
		}
		set = cochange.Uniq(set)
		// ... the rest of the loop runs over set instead of paths
```

At `:366`, pass `formerPaths(h.renames, changes, rep.ChangedFiles)`.

When `!h.renamesRead` and a source exists, append this Unknown:

```go
rep.Unknown = append(rep.Unknown, Unknown{Kind: "renames", Detail: "renames in recent history could not be read in time; a companion may be a changed file's former name, and history from before a rename is not counted"})
```

Confirm the `Unknown` struct field names in `impact.go` before writing this.

Update the existing test call at `:1337` to `computeCoChangedFiles(..., []string{"a.go"}, nil)`, and Task 16's test likewise.

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/capability/cochange ./internal/capability/impact ./internal/cli -run 'CoChange|Lineage|ImpactDiff' -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "impact: follow renames in co-change history and never list a file's own former name"`

---

## Task 20: Hotspots keeps a file's history across a rename

**Files:**
- Modify: `internal/cli/agentserver.go:243-257` (`hotspotHistory`)
- Test: `internal/cli/history_walk_test.go`

- [ ] **Step 1: Write the failing test**

```go
func TestHotspotsCountsCommitsFromBeforeARename(t *testing.T) {
	r := newImpactRepo(t)
	r.write(t, "svc/repo.go", repoGo)
	r.commit(t, "add", "svc/repo.go")
	for i := 0; i < 3; i++ {
		r.write(t, "svc/repo.go", repoGo+fmt.Sprintf("\n// rev %d\n", i))
		r.commit(t, "edit", "svc/repo.go")
	}
	if _, err := r.wt.Move("svc/repo.go", "svc/store.go"); err != nil {
		t.Fatal(err)
	}
	r.commit(t, "rename")
	r.index(t)
	out, err := run(t, r.root, "--json", "hotspots")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var rep struct {
		Hotspots []struct {
			Path    string `json:"path"`
			Commits int    `json:"commits"`
		} `json:"hotspots"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, h := range rep.Hotspots {
		if h.Path == "svc/store.go" && h.Commits == 5 {
			return
		}
	}
	t.Fatalf("store.go should carry repo.go's 4 commits plus the rename:\n%s", out)
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/cli -run TestHotspotsCountsCommitsFromBeforeARename -count=1`
Expected: FAIL. `store.go` shows `commits: 1`.

- [ ] **Step 3: Implement**

```go
func (a hotspotHistory) Commits(ctx context.Context, limit int) ([]hotspots.Commit, error) {
	cs, err := a.h.Commits(ctx, limit)
	if err != nil {
		return nil, err
	}
	canon := a.canonical(ctx, limit)
	out := make([]hotspots.Commit, 0, len(cs))
	for _, c := range cs {
		paths := make([]string, 0, len(c.Paths))
		for _, p := range c.Paths {
			if to, ok := canon[p]; ok {
				p = to // counted under the name the index holds now
			}
			paths = append(paths, p)
		}
		out = append(out, hotspots.Commit{
			SHA: c.SHA, When: c.When, Paths: cochange.Uniq(paths), ShallowBoundary: c.ShallowBoundary,
			Truncated: c.Truncated, Merge: c.Merge,
		})
	}
	return out, nil
}

// canonical maps earlier names to current ones, in the project's path space.
// A failure (no history, budget spent) yields none: the ranking stands.
func (a hotspotHistory) canonical(ctx context.Context, limit int) map[string]string {
	if a.h.repo == nil {
		return nil
	}
	rs, err := a.h.repo.RenamesWithin(ctx, limit, 2*time.Second)
	if err != nil {
		return nil
	}
	pairs := make([]cochange.Rename, 0, len(rs))
	for _, r := range rs {
		from, okF := rebaseOne(r.From, a.h.prefix)
		to, okT := rebaseOne(r.To, a.h.prefix)
		if okF && okT {
			pairs = append(pairs, cochange.Rename{From: from, To: to})
		}
	}
	return cochange.Canonical(pairs)
}

// rebaseOne is rebasePaths for one path.
func rebaseOne(p, prefix string) (string, bool) {
	if prefix == "" {
		return p, true
	}
	rest, ok := strings.CutPrefix(p, prefix+"/")
	return rest, ok && rest != ""
}
```

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/cli -run 'Hotspots' -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "hotspots: count a file's commits from before it was renamed"`

---

## Task 21: verify reports a co-change companion left out of the change (port)

Depends on Lane E: its checks A-E reorganise `Verify`. This adds one option and one kind.

**Files:**
- Modify: `internal/verify/ports.go`, `internal/verify/verify.go:136-160, 350-400, 403-445`; `internal/capability/impact/fromdiff.go` (exported `CoChangedWith`); `internal/cli/verify.go:103-114`
- Test: `internal/verify/verify_test.go`

- [ ] **Step 1: Write the failing test**

```go
type fakeCoChange []Companion

func (f fakeCoChange) Companions(context.Context, []string) ([]Companion, error) { return f, nil }

func TestACoChangeCompanionOutsideTheChangeIsALead(t *testing.T) {
	c := seededContract(t)
	v := New(WithCoChange(fakeCoChange{
		{Path: "svc/NOTES.txt", Count: 4, ChangedCommits: 5, CompanionCommits: 4, Confidence: model.ConfidenceMedium},
		{Path: controllerPath, Count: 5, ChangedCommits: 5, CompanionCommits: 5, Confidence: model.ConfidenceMedium},
	}))
	rep := verifyOrFail(t, v, c, []string{controllerPath})
	var got []Finding
	for _, f := range rep.Findings {
		if f.Kind == KindCoChangeCompanion {
			got = append(got, f)
		}
	}
	if len(got) != 1 || got[0].Path != "svc/NOTES.txt" || got[0].Standing != StandingLead || got[0].Confidence == model.ConfidenceExact {
		t.Fatalf("co-change findings = %+v", got)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/verify -run TestACoChangeCompanionOutsideTheChangeIsALead -count=1`
Expected: FAIL to compile with `undefined: WithCoChange`.

- [ ] **Step 3: Implement**

`ports.go`:

```go
// CoChangeSource names files that history says change together with a set of
// changed files. verify does not run git (see the package doc); the history
// arrives through this port. Git facts are never exact, so what it yields is
// only ever a lead.
type CoChangeSource interface {
	Companions(ctx context.Context, changed []string) ([]Companion, error)
}

// Companion is one such file with its raw factors.
type Companion struct {
	Path             string
	Count            int
	ChangedCommits   int
	CompanionCommits int
	Confidence       model.Confidence
}
```

`verify.go`:
- `KindCoChangeCompanion Kind = "co_change_companion"`; `kindRank` gets `case KindCoChangeCompanion: return 4`.
- `Verifier` gets a `cochange CoChangeSource` field.
- Add:

```go
// WithCoChange supplies co-change history. Without it the check is not made.
func WithCoChange(src CoChangeSource) Option { return func(v *Verifier) { v.cochange = src } }

func (v *Verifier) checkCoChange(ctx context.Context, files []string, changed map[string]struct{}) ([]Finding, error) {
	if v.cochange == nil {
		return nil, nil
	}
	comps, err := v.cochange.Companions(ctx, files)
	if err != nil {
		return nil, fmt.Errorf("verify: co-change history: %w", err)
	}
	var out []Finding
	for _, c := range comps {
		if _, in := changed[c.Path]; in || c.Confidence == model.ConfidenceExact {
			continue
		}
		out = append(out, Finding{
			Kind: KindCoChangeCompanion, Path: c.Path, Standing: StandingLead,
			Confidence: c.Confidence, Severity: "low",
			Summary: fmt.Sprintf("%s usually changes with these files and is not part of this change.", c.Path),
			Evidence: fmt.Sprintf("git history: committed with the changed files in %d of their %d commits; %d commits touch %s",
				c.Count, c.ChangedCommits, c.CompanionCommits, c.Path),
		})
	}
	return out, nil
}
```

- In `Verify`, after `checkTests`:

```go
	coFindings, err := v.checkCoChange(ctx, files, changedSet)
	if err != nil {
		return Report{}, err
	}
	findings = append(findings, coFindings...)
```

`fromdiff.go`:

```go
// CoChangedWith computes the companions of changed from hs, as AnalyzeDiff
// does, for callers with no diff range (verify).
func CoChangedWith(ctx context.Context, hs HistorySource, changed []string) ([]CoChangedFile, bool) {
	commits, _ := coChangeHistory(ctx, hs)
	var renames []git.Rename
	if rs, ok := hs.(RenameSource); ok {
		renames, _ = rs.RenamesWithin(ctx, coChangeWindow, coChangeBudget)
	}
	return computeCoChangedFiles(commits, changed, formerPaths(renames, nil, changed))
}
```

`cli/verify.go`, beside `WithArchitecture`. Changed paths are project-relative and history is repo-relative, so it is wired only when they coincide:

```go
	if repo, err := acquiregit.Open(g.Config().RepoRoot); err == nil && repo.IsRepo() {
		if prefix, err := pathPrefix(repo.Root(), g.Config().RepoRoot); err == nil && prefix == "" {
			opts = append(opts, verify.WithCoChange(coChangeSource{repo}))
		}
	}
```

```go
type coChangeSource struct{ repo *acquiregit.Repo }

func (c coChangeSource) Companions(ctx stdctx.Context, changed []string) ([]verify.Companion, error) {
	files, _ := impact.CoChangedWith(ctx, c.repo, changed)
	out := make([]verify.Companion, 0, len(files))
	for _, f := range files {
		out = append(out, verify.Companion{Path: f.FilePath, Count: f.Count, ChangedCommits: f.ChangedCommits,
			CompanionCommits: f.CompanionCommits, Confidence: f.Confidence})
	}
	return out, nil
}
```

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/verify ./internal/cli -run 'Verify|CoChange' -count=1` → PASS. `TestReportIsByteIdenticalAcrossRunsAndInputOrder` still passes because the order is a total sort.

- [ ] **Step 5: Commit**

`git commit -m "verify: report a co-change companion left out of the change as a lead"`

---

## Task 22: One author-identity rule for owners and bus-factor

**Files:**
- Create: `internal/capability/authors/authors.go`, `authors_test.go`
- Modify: `internal/capability/ownership/ownership.go:228-237, 556-560, 573-590, 640-664`; `internal/capability/knowledge/knowledge.go:370-412, 446-455, 547-561`; `internal/cli/who_test.go:213` (expected `Identity` becomes `"Robin Vega"`)
- Test: `internal/capability/ownership/ownership_test.go`

- [ ] **Step 1: Write the failing test**

```go
// Owners keyed by email while bus-factor keyed by name: one person with two
// addresses was two rows here, shown in MCP as two identical "Frank" rows.
func TestOnePersonWithTwoAddressesIsOneRow(t *testing.T) {
	h := &fakeHistory{commits: []Commit{
		{SHA: "f2", AuthorName: "Frank", AuthorEmail: "frank@work.example", When: 200, Paths: []string{"internal/api/handler.go"}},
		{SHA: "f1", AuthorName: "Frank", AuthorEmail: "frank@home.example", When: 100, Paths: []string{"internal/api/handler.go"}},
	}}
	rep := analyze(t, h, blastRadius())
	if rep.PeopleFound != 1 || rep.People[0].CommitCount != 2 {
		t.Fatalf("people = %+v", rep.People)
	}
	if strings.Contains(rep.People[0].Identity, "@") {
		t.Errorf("identity %q is an address", rep.People[0].Identity)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/capability/ownership -run TestOnePersonWithTwoAddressesIsOneRow -count=1`
Expected: FAIL with `people = [{Name:Frank ...} {Name:Frank ...}]`.

- [ ] **Step 3: Implement**

`authors.go`:

```go
// Package authors is the one rule for who a commit's author is. owners and
// bus-factor group by it, so they count the same people.
//
// The key is the author name as recorded, after .mailmap, case kept. One
// person with two addresses is one person; two spellings of one name are two
// until a .mailmap joins them. The address is used only when no name was
// recorded, and is never displayed.
package authors

import "strings"

// Key is the grouping key. It is internal: Display is what a report prints.
func Key(name, email string) string {
	if n := strings.TrimSpace(name); n != "" {
		return "name:" + n
	}
	if e := strings.ToLower(strings.TrimSpace(email)); e != "" {
		return "address:" + e
	}
	return "unknown"
}

// Display is the printable name: never an address. A name that holds one (a
// git name set to an email) is cut at the @.
func Display(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "(no name recorded)"
	}
	if at := strings.IndexByte(name, '@'); at >= 0 {
		if local := strings.TrimSpace(name[:at]); local != "" {
			return local
		}
		return "(name withheld: recorded as an address)"
	}
	return name
}
```

`authors_test.go` table-tests `Key`:
- `("Frank","a@x")` == `("Frank","b@y")`
- `("","A@X")` == `("","a@x")`
- `("Henry H","h@x")` != `("Henry Hill","h@x")`

It also tests `Display("jane@corp.com") == "jane"`.

`ownership.go`:
- `identityOf` returns `authors.Key(c.AuthorName, c.AuthorEmail), authors.Display(c.AuthorName)`.
- `Person.Identity`'s comment says it is the display name of the grouping key.
- In `rank`, `Identity: t.name`.
- `Person` gets an unexported `key string` field (not serialised), set from `t.key`. The sort's final tiebreak becomes `return x.key < y.key`, replacing `x.Identity < y.Identity`. It stays total, since two address-keyed people with no name share a display name but never a key.
- The caveat at `:770-773` becomes: "%s appear in this report, grouped by the name git recorded (after .mailmap). Two people who share a name appear as one; one person under two spellings appears twice unless .mailmap joins them."

`knowledge.go`:
- `ledger.add(authors.Key(c.Author, c.AuthorEmail), authors.Display(c.Author), c.When)`; `tally` carries `display`.
- `measure` uses `Name: t.display`.
- `displayName` is deleted and its callers in `sharedAddresses` use `authors.Display`.
- `asAddress` stays as is.

`who_test.go:213`: `first.Identity != "Robin Vega"`. This is the deliberate behaviour change, since an address must not be the identity. Do not weaken the merge assertion: `CommitCount == 2` stays.

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/capability/authors ./internal/capability/ownership ./internal/capability/knowledge ./internal/cli -run 'Owner|Who|Bus|Knowledge|Authors|Person' -count=1` → PASS. The bus-factor verified figures are unchanged, because `name:`+exact name is the same partition it already used.

- [ ] **Step 5: Commit**

`git commit -m "authors: one identity rule, by recorded name, for owners and bus-factor"`

---

## Task 23: Merge authors are not counted in bus-factor or owners

**Files:**
- Modify: `internal/capability/knowledge/knowledge.go:69-84, 199-254, 365-372`; `internal/cli/busfactor.go:116-121`; `internal/mcp/knowledge.go:66-69`; `internal/capability/ownership/ownership.go:536-540`
- Test: `internal/cli/busfactor_test.go`, `internal/capability/ownership/ownership_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// busfactor_test.go: `git log -- w/` lists Bob's two commits and Alice's one;
// the merge that brought Bob's in is not a change and Merger is not a person here.
func TestBusFactorDoesNotCountAMergeAsAChange(t *testing.T) {
	root := isolate(t)
	dir, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	as := func(name string, args ...string) {
		gitIn(t, dir, append([]string{"-c", "user.name=" + name, "-c", "user.email=" + strings.ToLower(name) + "@example.com"}, args...)...)
	}
	gitIn(t, dir, "init", "-q", "-b", "main")
	writeFiles(t, dir, map[string]string{"go.mod": "module example.com/bf\n\ngo 1.22\n", "w/w.go": "package w\n\nfunc W() {}\n", "q/q.go": "package q\n\nfunc Q() {}\n"})
	as("Alice", "add", ".")
	as("Alice", "commit", "-q", "-m", "init")
	as("Bob", "checkout", "-q", "-b", "side")
	for i := 0; i < 2; i++ {
		writeFiles(t, dir, map[string]string{"w/w.go": fmt.Sprintf("package w\n\nfunc W() {}\n\n// %d\n", i)})
		as("Bob", "commit", "-q", "-am", "bob")
	}
	as("Alice", "checkout", "-q", "main")
	writeFiles(t, dir, map[string]string{"q/q.go": "package q\n\nfunc Q() {}\n\n// main\n"})
	as("Alice", "commit", "-q", "-am", "main side")
	as("Merger", "merge", "-q", "--no-ff", "-m", "merge", "side")
	for _, c := range []string{"init", "index"} {
		if out, err := run(t, root, c); err != nil {
			t.Fatalf("%s: %v\n%s", c, err, out)
		}
	}
	out, err := run(t, root, "--json", "bus-factor", "--path", "w/", "--min-commits", "1")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var rep struct {
		Overall struct {
			Commits      int `json:"commits"`
			Contributors int `json:"contributors"`
		} `json:"overall"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if rep.Overall.Commits != 3 || rep.Overall.Contributors != 2 {
		t.Fatalf("overall = %+v, want 3 commits by 2 people (Alice, Bob)", rep.Overall)
	}
}
```

```go
// ownership_test.go
func TestOwnersSkipsMergeCommits(t *testing.T) {
	h := history()
	h.commits = append(h.commits, Commit{SHA: "m", AuthorName: "Merger", AuthorEmail: "m@example.com", When: 600, Merge: true,
		Paths: []string{"internal/api/handler.go", "internal/worker/run.go"}})
	for _, p := range analyze(t, h, blastRadius()).People {
		if p.Name == "Merger" {
			t.Fatal("a merge author is credited with the changes the merge brought in")
		}
	}
}
```

- [ ] **Step 2: Run them and see them fail**

`go test ./internal/cli ./internal/capability/ownership -run 'TestBusFactorDoesNotCountAMergeAsAChange|TestOwnersSkipsMergeCommits' -count=1`
Expected: FAIL with `overall = {Commits:4 Contributors:3}` and `a merge author is credited`.

- [ ] **Step 3: Implement**

`knowledge.Commit` gains:

```go
	// Merge marks a commit with more than one parent; see ownership.Commit.Merge.
	Merge bool
```

`Report` gains `MergesSkipped int \`json:"merges_skipped"\``. In `Analyze`'s loop, first:

```go
		if c.Merge {
			rep.MergesSkipped++
			continue // its paths repeat the merged commits, which are counted
		}
```

Both adapters, `internal/cli/busfactor.go:117` and `internal/mcp/knowledge.go:66`, add `Merge: c.Merge`.

`ownership.rank`: at the top of the commit loop, `if c.Merge { continue }`.

- [ ] **Step 4: Run them and see them pass**

`go test ./internal/cli ./internal/mcp ./internal/capability/knowledge ./internal/capability/ownership -run 'Bus|Owner|Who|Knowledge' -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "bus-factor, owners: skip merge commits, whose paths repeat the merged work"`

---

## Task 24: `owners` prints no email unless asked

**Files:**
- Modify: `internal/cli/who.go:27-61` (flags, help), `:135-142` (JSON), `:247-252` (`personLabel`); `internal/capability/ownership/ownership.go:231-232` (comment)
- Test: `internal/cli/who_test.go`

- [ ] **Step 1: Write the failing test**

```go
// bus-factor never prints an address; owners printed "Name <email>" and an
// email field. Both are pasted into tickets and chat.
func TestOwnersPrintsAddressesOnlyWhenAsked(t *testing.T) {
	root := whoFixture(t)
	for _, args := range [][]string{{"owners", "Save"}, {"--json", "owners", "Save"}} {
		out, err := run(t, root, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		if strings.Contains(out, "@example.com") {
			t.Errorf("%v: an address reached the output:\n%s", args, out)
		}
	}
	out, err := run(t, root, "owners", "Save", "--show-emails")
	if err != nil || !strings.Contains(out, "robin@example.com") {
		t.Errorf("--show-emails: %v\n%s", err, out)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/cli -run TestOwnersPrintsAddressesOnlyWhenAsked -count=1`
Expected: FAIL with `an address reached the output`.

- [ ] **Step 3: Implement**

- `cmd.Flags().Bool("show-emails", false, "print each person's git address (never in --json without this flag, never over MCP)")`.
- In `runWho`, `show, _ := cmd.Flags().GetBool("show-emails")`; when `!show`, `for i := range rep.People { rep.People[i].Email = "" }` before both the JSON and the text output.
- `personLabel` is unchanged; it already prints only the name when `Email == ""`.
- The Long help adds a line: "Addresses are not printed; --show-emails prints them for local use."

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/cli -run 'Who|Owners' -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "owners: print git addresses only with --show-emails"`

---

## Task 25: `.mailmap` is honoured

**Files:**
- Create: `internal/acquire/git/mailmap.go`, `mailmap_test.go`
- Modify: `internal/acquire/git/git.go:162-180` (`Repo` fields), `history.go:263-267` (go-git author), `gitcli.go:231` (`%aN`/`%aE`); `internal/cli/who.go:326-337, 470-490` (cache version and digest)

- [ ] **Step 1: Write the failing tests**

```go
func TestMailmapJoinsAnAuthorsSpellings(t *testing.T) {
	for _, walk := range []string{"", "go-git"} {
		t.Run("walk="+walk, func(t *testing.T) {
			t.Setenv(historyWalkEnv, walk)
			f := newFixture(t)
			f.write(".mailmap", "Canonical Name <canonical@example.com> <author@example.com>\n")
			f.write("a.go", filler(1))
			f.commit("one")
			cs, err := f.open().RecentCommits(context.Background(), 10)
			if err != nil {
				t.Fatal(err)
			}
			if cs[0].AuthorName != "Canonical Name" || cs[0].AuthorEmail != "canonical@example.com" {
				t.Fatalf("author = %q <%q>", cs[0].AuthorName, cs[0].AuthorEmail)
			}
		})
	}
}

func TestParseMailmapForms(t *testing.T) {
	m := ParseMailmap([]byte("# c\nProper <p@x>\n<new@x> <old@x>\nJoe Real <joe@x> Joe Typo <joe@typo>\n"))
	for _, tc := range []struct{ inN, inE, wantN, wantE string }{
		{"Whoever", "P@X", "Proper", "P@X"},
		{"Old", "old@x", "Old", "new@x"},
		{"joe typo", "JOE@typo", "Joe Real", "joe@x"},
		{"Joe Other", "joe@typo", "Joe Other", "joe@typo"},
		{"Nobody", "n@x", "Nobody", "n@x"},
	} {
		if n, e := m.Map(tc.inN, tc.inE); n != tc.wantN || e != tc.wantE {
			t.Errorf("Map(%q,%q) = %q,%q", tc.inN, tc.inE, n, e)
		}
	}
}

func FuzzParseMailmap(f *testing.F) {
	f.Add([]byte("A <a@x> B <b@x>\n"), "B", "b@x")
	f.Add([]byte("<<<>>>\n< >\n"), "", "")
	f.Fuzz(func(t *testing.T, data []byte, name, email string) {
		n, e := ParseMailmap(data).Map(name, email)
		if strings.Contains(n+e, "\n") && !strings.Contains(name+email, "\n") {
			t.Fatalf("mapped identity spans lines: %q %q", n, e)
		}
	})
}
```

- [ ] **Step 2: Run them and see them fail**

`go test ./internal/acquire/git -run 'Mailmap' -count=1`
Expected: FAIL to compile with `undefined: ParseMailmap`. Once that exists, `author = "Test Author" <"author@example.com">`.

- [ ] **Step 3: Implement**

`mailmap.go`:

```go
package git

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

// maxMailmapBytes bounds .mailmap, which arrives with the repository.
const maxMailmapBytes = 1 << 20

// Mailmap is a parsed .mailmap: how git canonicalises author identities.
// Only the go-git walk needs it; the git binary applies it through %aN/%aE.
type Mailmap struct {
	byEmail     map[string]mailIdentity
	byNameEmail map[string]mailIdentity
}

type mailIdentity struct{ name, email string }

// ParseMailmap reads git's four forms:
//
//	Proper Name <commit@email>
//	<proper@email> <commit@email>
//	Proper Name <proper@email> <commit@email>
//	Proper Name <proper@email> Commit Name <commit@email>
func ParseMailmap(data []byte) *Mailmap {
	m := &Mailmap{byEmail: map[string]mailIdentity{}, byNameEmail: map[string]mailIdentity{}}
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || line[0] == '#' {
			continue
		}
		name1, email1, rest, ok := mailmapPart(line)
		if !ok {
			continue
		}
		name2, email2, _, ok2 := mailmapPart(rest)
		switch {
		case !ok2:
			if name1 != "" {
				m.byEmail[strings.ToLower(email1)] = mailIdentity{name: name1}
			}
		case name2 != "":
			m.byNameEmail[strings.ToLower(name2)+"\x00"+strings.ToLower(email2)] = mailIdentity{name1, email1}
		default:
			m.byEmail[strings.ToLower(email2)] = mailIdentity{name1, email1}
		}
	}
	return m
}

func mailmapPart(s string) (name, email, rest string, ok bool) {
	open := strings.IndexByte(s, '<')
	if open < 0 {
		return "", "", "", false
	}
	end := strings.IndexByte(s[open:], '>')
	if end < 0 {
		return "", "", "", false
	}
	end += open
	return strings.TrimSpace(s[:open]), strings.TrimSpace(s[open+1 : end]), s[end+1:], true
}

// Map returns the canonical name and email. A nil Mailmap maps nothing.
func (m *Mailmap) Map(name, email string) (string, string) {
	if m == nil {
		return name, email
	}
	id, ok := m.byNameEmail[strings.ToLower(name)+"\x00"+strings.ToLower(email)]
	if !ok {
		id, ok = m.byEmail[strings.ToLower(email)]
	}
	if !ok {
		return name, email
	}
	if id.name != "" {
		name = id.name
	}
	if id.email != "" {
		email = id.email
	}
	return name, email
}

func (r *Repo) readMailmap() []byte {
	full := filepath.Clean(filepath.Join(r.root, ".mailmap"))
	fi, err := os.Lstat(full)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxMailmapBytes {
		return nil
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return nil
	}
	return data
}

// authorMap is the repository's .mailmap, read once.
func (r *Repo) authorMap() *Mailmap {
	r.mailmapOnce.Do(func() {
		if data := r.readMailmap(); data != nil {
			r.mailmap = ParseMailmap(data)
		}
	})
	return r.mailmap
}

// MailmapDigest names the .mailmap in force, so a cache of author names can
// tell it is stale. "" when there is none.
func (r *Repo) MailmapDigest() string {
	data := r.readMailmap()
	if data == nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}
```

In the `Repo` struct, add `mailmapOnce sync.Once` and `mailmap *Mailmap`, and import `sync` in `git.go`.

In `history.go`, after `commit := Commit{...}`: `commit.AuthorName, commit.AuthorEmail = r.authorMap().Map(c.Author.Name, c.Author.Email)`.

In `gitcli.go:231`, change `"%an"` to `"%aN"` and `"%ae"` to `"%aE"`. The git binary applies `.mailmap` and `mailmap.file`.

In `who.go`:
- `historyCacheVersion = 3`, with the comment "3 records the .mailmap digest".
- `historyCache` gets `Mailmap string \`json:"mailmap,omitempty"\``.
- `loadCache` also returns nil when `h.memo.Mailmap != h.repo.MailmapDigest()`.
- `Commits` stores `Mailmap: h.repo.MailmapDigest()`.

- [ ] **Step 4: Run them and see them pass**

`go test ./internal/acquire/git ./internal/cli -run 'Mailmap|Who|Bus|History' -count=1` → PASS. Then `go test ./internal/acquire/git -run='^$' -fuzz=FuzzParseMailmap -fuzztime=30s` → no failure.

- [ ] **Step 5: Commit**

`git commit -m "git: honour .mailmap in both history walks"`

---

## Task 26: CODEOWNERS parser

**Files:**
- Create: `internal/capability/codeowners/codeowners.go`, `codeowners_test.go`, `fuzz_test.go`

- [ ] **Step 1: Write the failing tests**

```go
package codeowners

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func owners(f *File, p string) string {
	var out []string
	for _, a := range f.Owners(p) {
		out = append(out, a.Section+"="+strings.Join(a.Owners, ","))
	}
	return strings.Join(out, ";")
}

func TestLastMatchWins(t *testing.T) {
	f := Parse("CODEOWNERS", []byte("*       @global\n*.go    @gophers\n/cmd/   @cli-team\n"))
	for p, want := range map[string]string{"README.md": "=@global", "pkg/a.go": "=@gophers", "cmd/main.go": "=@cli-team"} {
		if got := owners(f, p); got != want {
			t.Errorf("%s: %q, want %q", p, got, want)
		}
	}
}

func TestStarMatchesOneLevelAndDoubleStarAny(t *testing.T) {
	f := Parse("CODEOWNERS", []byte("docs/*    @docs\n**/logs   @ops\napps/     @apps\n"))
	for p, want := range map[string]string{
		"docs/a.md": "=@docs", "docs/build/x.md": "", "a/b/logs/x.log": "=@ops",
		"logs/y": "=@ops", "apps/x/y.go": "=@apps", "src/apps/z.go": "=@apps",
	} {
		if got := owners(f, p); got != want {
			t.Errorf("%s: %q, want %q", p, got, want)
		}
	}
}

func TestAnEntryWithNoOwnersUnassigns(t *testing.T) {
	f := Parse("CODEOWNERS", []byte("/svc/ @svc\n/svc/generated/\n"))
	if a := f.Owners("svc/generated/x.go"); len(a) != 1 || len(a[0].Owners) != 0 {
		t.Fatalf("got %+v", a)
	}
}

// GitHub does not support `!`. The line is skipped with a diagnostic, so the
// path keeps the owners an earlier rule gave it.
func TestNegationIsNotSupported(t *testing.T) {
	f := Parse("CODEOWNERS", []byte("*.go @gophers\n!vendor/*.go\n"))
	if got := owners(f, "vendor/x.go"); got != "=@gophers" {
		t.Errorf("negation took effect: %q", got)
	}
	if len(f.Diagnostics) != 1 || f.Diagnostics[0].Line != 2 {
		t.Errorf("diagnostics = %+v", f.Diagnostics)
	}
}

func TestEachMalformedLineHasItsOwnDiagnostic(t *testing.T) {
	f := Parse("CODEOWNERS", []byte("a/ @ok\nb/ not-an-owner\nc/[ab] @x\nd// @y\n"))
	if len(f.Rules) != 1 || len(f.Diagnostics) != 3 {
		t.Fatalf("rules %d, diagnostics %+v", len(f.Rules), f.Diagnostics)
	}
}

func TestGitLabSections(t *testing.T) {
	f := Parse(".gitlab/CODEOWNERS", []byte("* @all\n[Backend] @be-default\n/svc/\n/svc/api/ @api\n^[Docs]\n*.md @writers\n"))
	if got := owners(f, "svc/api/README.md"); got != "=@all;Backend=@api;Docs=@writers" {
		t.Errorf("got %q", got)
	}
	if got := owners(f, "svc/x.go"); got != "=@all;Backend=@be-default" {
		t.Errorf("section default owners: %q", got)
	}
	for _, a := range f.Owners("svc/api/README.md") {
		if a.Section == "Docs" && !a.Optional {
			t.Error("^[Docs] is optional")
		}
		if a.Confidence != model.ConfidenceHigh || a.Source != model.SourceConfig {
			t.Errorf("tier %s/%s", a.Confidence, a.Source)
		}
	}
}

func TestLoadPrefersGitHubOrderAndCapsSize(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("CODEOWNERS", "* @root\n")
	write(".github/CODEOWNERS", "* @github\n")
	f, err := Load(root)
	if err != nil || f.Path != ".github/CODEOWNERS" {
		t.Fatalf("%v %+v", err, f)
	}
	write(".github/CODEOWNERS", strings.Repeat("#", MaxFileBytes+1))
	if f, _ := Load(root); len(f.Rules) != 0 || len(f.Diagnostics) != 1 {
		t.Fatalf("oversized file was read: %+v", f.Diagnostics)
	}
}

func TestStripEmailsKeepsHandles(t *testing.T) {
	in := []Assignment{{Owners: []string{"@team", "ops@example.com"}}}
	if out := StripEmails(in); len(out[0].Owners) != 1 || out[0].Owners[0] != "@team" || len(in[0].Owners) != 2 {
		t.Fatalf("StripEmails = %+v (input %+v)", out, in)
	}
}
```

`fuzz_test.go`:

```go
func FuzzParse(f *testing.F) {
	f.Add([]byte("* @a\n/docs/** @b\n[S][2] @c\n^[T]\n!x\n"), "docs/a/b.md")
	f.Add([]byte("**/**/**/**/** @a\n"), "a/b/c/d/e/f/g/h")
	f.Fuzz(func(t *testing.T, data []byte, p string) {
		file := Parse("CODEOWNERS", data)
		lines := strings.Count(string(data), "\n") + 1
		for _, r := range file.Rules {
			if r.Line < 1 || r.Line > lines {
				t.Fatalf("rule line %d of %d", r.Line, lines)
			}
		}
		_ = file.Owners(p)
	})
}
```

- [ ] **Step 2: Run them and see them fail**

`go test ./internal/capability/codeowners -count=1`
Expected: FAIL. The package has no non-test Go files yet: `undefined: Parse`.

- [ ] **Step 3: Implement**

`codeowners.go`:

```go
// Package codeowners reads a repository's CODEOWNERS: who the repository
// DECLARES reviews a path. Declared, so its facts carry confidence high and
// source config, never exact. The file arrives with the repository: it is
// size-capped, never read through a symlink, and every malformed line is
// skipped with its own diagnostic, as GitHub skips it.
//
// GitHub semantics: gitignore-style patterns, last matching line wins, no `!`
// negation and no [ ] ranges. GitLab's [Section] and ^[Optional] headers are
// parsed in any file: the last match wins within each section, and every
// section that matches contributes.
package codeowners

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// MaxFileBytes is GitHub's own limit; a larger file is ignored there too.
const MaxFileBytes = 3 << 20

// maxDoubleStars bounds backtracking in one pattern.
const maxDoubleStars = 4

// Locations are searched in this order; the first that exists is used.
var Locations = []string{".github/CODEOWNERS", "CODEOWNERS", "docs/CODEOWNERS", ".gitlab/CODEOWNERS"}

type Rule struct {
	Line     int
	Pattern  string
	Owners   []string
	Section  string
	Optional bool
	segs     []string
	dirOnly  bool
	starLast bool
}

type Diagnostic struct {
	Line    int    `json:"line"`
	Message string `json:"message"`
}

type File struct {
	Path        string       `json:"path"`
	Rules       []Rule       `json:"-"`
	Diagnostics []Diagnostic `json:"diagnostics,omitempty"`
}

// Assignment is the owners one matching line gives one path. Owners empty
// means the file explicitly leaves the path unowned.
type Assignment struct {
	Path       string           `json:"path"`
	Owners     []string         `json:"owners"`
	Section    string           `json:"section,omitempty"`
	Optional   bool             `json:"optional,omitempty"`
	Rule       string           `json:"rule"`
	Confidence model.Confidence `json:"confidence"`
	Source     model.SourceType `json:"source"`
}

// Load reads the first CODEOWNERS in Locations under root, or returns nil, nil.
func Load(root string) (*File, error) {
	for _, loc := range Locations {
		full := filepath.Join(root, filepath.FromSlash(loc))
		fi, err := os.Lstat(full)
		if err != nil {
			continue
		}
		if !fi.Mode().IsRegular() {
			return &File{Path: loc, Diagnostics: []Diagnostic{{0, "not a regular file (a symlink or device); not read"}}}, nil
		}
		if fi.Size() > MaxFileBytes {
			return &File{Path: loc, Diagnostics: []Diagnostic{{0, fmt.Sprintf(
				"%d bytes, over the %d-byte limit GitHub also enforces; not read", fi.Size(), MaxFileBytes)}}}, nil
		}
		data, err := os.ReadFile(filepath.Clean(full))
		if err != nil {
			return nil, fmt.Errorf("codeowners: read %s: %w", loc, err)
		}
		return Parse(loc, data), nil
	}
	return nil, nil
}

// Parse compiles a CODEOWNERS file named name.
func Parse(name string, data []byte) *File {
	f := &File{Path: name}
	section, optional := "", false
	var defaults []string
	for i, raw := range strings.Split(string(data), "\n") {
		n := i + 1
		line := stripComment(strings.TrimSpace(strings.TrimSuffix(raw, "\r")))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") || strings.HasPrefix(line, "^[") {
			s, opt, def, err := parseSection(line)
			if err != nil {
				f.diag(n, err.Error())
				continue
			}
			section, optional, defaults = s, opt, def
			continue
		}
		fields := strings.Fields(line)
		r, err := compile(fields[0])
		if err != nil {
			f.diag(n, err.Error())
			continue
		}
		own, bad := validOwners(fields[1:])
		if bad != "" {
			f.diag(n, fmt.Sprintf("owner %q is not @user, @org/team or an email address; the line is skipped", bad))
			continue
		}
		if len(own) == 0 && section != "" {
			own = defaults
		}
		r.Line, r.Pattern, r.Owners, r.Section, r.Optional = n, fields[0], own, section, optional
		f.Rules = append(f.Rules, r)
	}
	return f
}

func (f *File) diag(line int, msg string) { f.Diagnostics = append(f.Diagnostics, Diagnostic{line, msg}) }

func stripComment(s string) string {
	if strings.HasPrefix(s, "#") {
		return ""
	}
	for i := 1; i < len(s); i++ {
		if s[i] == '#' && (s[i-1] == ' ' || s[i-1] == '\t') {
			return strings.TrimSpace(s[:i])
		}
	}
	return s
}

func parseSection(line string) (string, bool, []string, error) {
	optional := strings.HasPrefix(line, "^")
	s := strings.TrimPrefix(line, "^")
	end := strings.IndexByte(s, ']')
	if end < 0 {
		return "", false, nil, errors.New("section header has no closing ]")
	}
	name := strings.TrimSpace(s[1:end])
	if name == "" {
		return "", false, nil, errors.New("section header has an empty name")
	}
	rest := strings.TrimSpace(s[end+1:])
	if strings.HasPrefix(rest, "[") {
		e := strings.IndexByte(rest, ']')
		if e < 0 {
			return "", false, nil, errors.New("section approval count has no closing ]")
		}
		if _, err := strconv.Atoi(rest[1:e]); err != nil {
			return "", false, nil, fmt.Errorf("section approval count %q is not a number", rest[1:e])
		}
		rest = strings.TrimSpace(rest[e+1:])
	}
	own, bad := validOwners(strings.Fields(rest))
	if bad != "" {
		return "", false, nil, fmt.Errorf("default owner %q is not @user, @org/team or an email address", bad)
	}
	return name, optional, own, nil
}

func validOwners(fields []string) ([]string, string) {
	out := make([]string, 0, len(fields))
	for _, o := range fields {
		at := strings.IndexByte(o, '@')
		switch {
		case at == 0 && len(o) > 1 && !strings.ContainsRune(o[1:], '@'):
			out = append(out, o)
		case at > 0 && strings.Count(o, "@") == 1 && strings.Contains(o[at:], "."):
			out = append(out, o)
		default:
			return nil, o
		}
	}
	return out, ""
}

func compile(pat string) (Rule, error) {
	if strings.HasPrefix(pat, "!") {
		return Rule{}, errors.New("negation (!) is not supported in CODEOWNERS; GitHub skips the line, so the path keeps its earlier owners")
	}
	if strings.ContainsAny(pat, "[]") {
		return Rule{}, errors.New("character ranges ([...]) are not supported in CODEOWNERS")
	}
	var r Rule
	p := strings.TrimSuffix(pat, "/")
	r.dirOnly = p != pat
	anchored := strings.Contains(p, "/")
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		r.segs, r.dirOnly = []string{"**"}, false // "/": the whole repository
		return r, nil
	}
	stars := 0
	for _, s := range strings.Split(p, "/") {
		switch {
		case s == "":
			return Rule{}, errors.New("empty path segment (//)")
		case s == "**":
			stars++
			if len(r.segs) > 0 && r.segs[len(r.segs)-1] == "**" {
				continue
			}
		default:
			if _, err := path.Match(s, ""); err != nil {
				return Rule{}, fmt.Errorf("pattern segment %q is malformed: %w", s, err)
			}
		}
		r.segs = append(r.segs, s)
	}
	if stars > maxDoubleStars {
		return Rule{}, fmt.Errorf("more than %d ** segments", maxDoubleStars)
	}
	if !anchored {
		r.segs = append([]string{"**"}, r.segs...)
	}
	r.starLast = r.segs[len(r.segs)-1] == "*"
	return r, nil
}

func matchSegs(segs, parts []string) bool {
	for len(segs) > 0 {
		if segs[0] == "**" {
			for i := 0; i <= len(parts); i++ {
				if matchSegs(segs[1:], parts[i:]) {
					return true
				}
			}
			return false
		}
		if len(parts) == 0 {
			return false
		}
		if ok, _ := path.Match(segs[0], parts[0]); !ok {
			return false
		}
		segs, parts = segs[1:], parts[1:]
	}
	return len(parts) == 0
}

// matches: the pattern names the file itself, or a directory above it. A
// trailing lone `*` names only direct children (docs/* is not docs/a/b.md).
func (r *Rule) matches(p string) bool {
	parts := strings.Split(p, "/")
	for k := 1; k <= len(parts); k++ {
		if !matchSegs(r.segs, parts[:k]) {
			continue
		}
		if k == len(parts) {
			return !r.dirOnly
		}
		if !r.starLast {
			return true
		}
	}
	return false
}

// Owners returns, for each section that matches p, its last matching line.
func (f *File) Owners(p string) []Assignment {
	if f == nil {
		return nil
	}
	p = strings.TrimPrefix(filepath.ToSlash(p), "/")
	last := map[string]int{}
	var order []string
	for i := range f.Rules {
		if !f.Rules[i].matches(p) {
			continue
		}
		key := strings.ToLower(f.Rules[i].Section)
		if _, seen := last[key]; !seen {
			order = append(order, key)
		}
		last[key] = i
	}
	out := make([]Assignment, 0, len(order))
	for _, k := range order {
		r := f.Rules[last[k]]
		out = append(out, Assignment{
			Path: p, Owners: append([]string{}, r.Owners...), Section: r.Section, Optional: r.Optional,
			Rule: fmt.Sprintf("%s:%d %s", f.Path, r.Line, r.Pattern),
			Confidence: model.ConfidenceHigh, Source: model.SourceConfig,
		})
	}
	return out
}

// ForPaths returns the assignments of every distinct path, in path order.
func (f *File) ForPaths(paths []string) []Assignment {
	uniq := map[string]bool{}
	for _, p := range paths {
		uniq[p] = true
	}
	sorted := make([]string, 0, len(uniq))
	for p := range uniq {
		sorted = append(sorted, p)
	}
	sort.Strings(sorted)
	var out []Assignment
	for _, p := range sorted {
		out = append(out, f.Owners(p)...)
	}
	return out
}

// OwnersOf flattens Owners(p) into distinct owners, in first-seen order.
func (f *File) OwnersOf(p string) []string {
	seen := map[string]bool{}
	var out []string
	for _, a := range f.Owners(p) {
		for _, o := range a.Owners {
			if !seen[o] {
				seen[o] = true
				out = append(out, o)
			}
		}
	}
	return out
}

// StripEmails copies in, keeping only @user and @org/team owners. An address
// is personal data with no use to an agent.
func StripEmails(in []Assignment) []Assignment {
	out := make([]Assignment, len(in))
	for i, a := range in {
		a.Owners = nil
		for _, o := range in[i].Owners {
			if strings.HasPrefix(o, "@") {
				a.Owners = append(a.Owners, o)
			}
		}
		out[i] = a
	}
	return out
}
```

- [ ] **Step 4: Run them and see them pass**

`go test ./internal/capability/codeowners -count=1` → PASS. Then `go test ./internal/capability/codeowners -run='^$' -fuzz=FuzzParse -fuzztime=60s` → no failure.

- [ ] **Step 5: Commit**

`git commit -m "codeowners: parse CODEOWNERS with GitHub semantics and GitLab sections"`

---

## Task 27: CODEOWNERS on impact, MCP changes and owners

**Files:**
- Modify:
  - `internal/capability/impact/fromdiff.go:192-199` (fields)
  - `internal/cli/impact_diff.go:135-156, 343-356`
  - `internal/mcp/change.go:197-227`
  - `internal/cli/who.go:113-145`, `:196-245` (`writeWho`), Long help `:31-48`
  - `internal/mcp/owners.go:113-131`
  - `internal/mcp/tools.go:533-539`
- Test: `internal/cli/who_test.go`

- [ ] **Step 1: Write the failing test**

```go
func TestOwnersAndChangesCarryDeclaredCodeOwners(t *testing.T) {
	root := whoFixture(t)
	dir, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, map[string]string{".github/CODEOWNERS": "/svc/ @acme/payments ops@example.com\n"})

	out, err := run(t, root, "owners", "Save")
	if err != nil || !strings.Contains(out, "@acme/payments") || !strings.Contains(out, ".github/CODEOWNERS:1") {
		t.Fatalf("owners text: %v\n%s", err, out)
	}
	out, err = run(t, root, "--json", "tool", "call", "owners", "symbol=Save")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, `"kind": "codeowner"`) || !strings.Contains(out, "@acme/payments") {
		t.Errorf("MCP owners lacks the declared owner:\n%s", out)
	}
	if strings.Contains(out, "ops@example.com") {
		t.Errorf("an email owner reached MCP:\n%s", out)
	}
	out, err = run(t, root, "--json", "tool", "call", "changes", "base=HEAD~1")
	if err != nil || !strings.Contains(out, `"source": "config"`) {
		t.Errorf("MCP changes lacks codeowner items: %v\n%s", err, out)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/cli -run TestOwnersAndChangesCarryDeclaredCodeOwners -count=1`
Expected: FAIL with `owners text`.

- [ ] **Step 3: Implement**

`DiffReport`:

```go
	// CodeOwners are the owners the repository's CODEOWNERS declares for
	// ChangedFiles: declared data, confidence high, source config.
	CodeOwners            []codeowners.Assignment `json:"codeowners,omitempty"`
	CodeOwnersFile        string                  `json:"codeowners_file,omitempty"`
	CodeOwnersDiagnostics []codeowners.Diagnostic `json:"codeowners_diagnostics,omitempty"`
```

`impact_diff.go`, after `AnalyzeDiff` and before the JSON branch:

```go
	if co, err := codeowners.Load(repo.Root()); err == nil && co != nil {
		rep.CodeOwners, rep.CodeOwnersFile, rep.CodeOwnersDiagnostics = co.ForPaths(rep.ChangedFiles), co.Path, co.Diagnostics
	}
```

Text, after the companions block:

```go
	if len(rep.CodeOwners) > 0 {
		fmt.Fprintf(out, "\nDECLARED OWNERS (%s)\n\n", rep.CodeOwnersFile)
		for _, a := range rep.CodeOwners {
			who := strings.Join(a.Owners, " ")
			if who == "" {
				who = "(explicitly unowned)"
			}
			fmt.Fprintf(out, "  %s  %s  [%s]\n", a.Path, who, a.Rule)
		}
	}
```

`mcp/change.go`:
- `changeKinds` gains `"codeowner": true`.
- After the co_changed items:

```go
	if want("codeowner") {
		if co, err := codeowners.Load(s.headRepo.Root()); err == nil && co != nil {
			for _, a := range codeowners.StripEmails(co.ForPaths(rep.ChangedFiles)) {
				items = append(items, codeownerItem(a))
			}
		}
	}
```

`mcp/owners.go`:

```go
// codeownerItem renders one declared assignment. Names only: StripEmails ran.
func codeownerItem(a codeowners.Assignment) Item {
	who := strings.Join(a.Owners, " ")
	if who == "" {
		who = "(explicitly unowned)"
	}
	return Item{Kind: "codeowner", Name: who, Path: a.Path, Confidence: string(a.Confidence),
		Source: string(a.Source), Why: "declared by " + a.Rule}
}

// repoPrefix is the project root relative to the git root, "" when equal.
func repoPrefix(gitRoot, projectRoot string) string {
	rel, err := filepath.Rel(resolvedRoot(gitRoot), resolvedRoot(projectRoot))
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return ""
	}
	return filepath.ToSlash(rel)
}

// reachedFiles is the target's file and every file the blast radius lands in.
func reachedFiles(blast impact.Report) []string {
	files := []string{blast.Target.FilePath}
	for _, im := range append(append([]impact.Impacted(nil), blast.Direct...), blast.Indirect...) {
		files = append(files, im.FilePath)
	}
	for _, d := range blast.Dispatch {
		files = append(files, d.FilePath)
	}
	return files
}
```

In `findOwners`, after the people loop:

```go
	if s.headRepo != nil && s.headRepo.IsRepo() {
		if co, err := codeowners.Load(s.headRepo.Root()); err == nil && co != nil {
			prefix := repoPrefix(s.headRepo.Root(), s.deps.Config.RepoRoot)
			var paths []string
			for _, f := range reachedFiles(blast) {
				if f != "" {
					paths = append(paths, path.Join(prefix, f))
				}
			}
			for _, a := range codeowners.StripEmails(co.ForPaths(paths)) {
				resp.Items = append(resp.Items, codeownerItem(a))
			}
		}
	}
```

The note at `:127-130` becomes: "People are who recently CHANGED the code, read from git; codeowner items are who CODEOWNERS declares. Email addresses are left out of both."

`who.go`:
- `runWho`, after `rep`: `assigns := whoCodeOwners(hist, blast)`, where

```go
func whoCodeOwners(hist *gitHistory, blast impact.Report) []codeowners.Assignment {
	if hist.repo == nil {
		return nil
	}
	co, err := codeowners.Load(hist.repo.Root())
	if err != nil || co == nil {
		return nil
	}
	var paths []string
	for _, f := range reachedFilesCLI(blast) {
		paths = append(paths, path.Join(hist.prefix, f))
	}
	return co.ForPaths(paths)
}
```

  `reachedFilesCLI` is the same body as the MCP `reachedFiles`.
- JSON adds `"codeowners": assigns`, with emails kept, as CLI declared data. Text: `writeWho(out, rep, hist.note, assigns)` prints a `DECLARED IN CODEOWNERS` section in the same shape as impact's.
- The Long help paragraph "This is not CODEOWNERS..." becomes: "CODEOWNERS routes by directory and is printed separately, as declared data; the ranking above it is who has CHANGED the code a change reaches."
- `tools.go` "owners": replace "someone in CODEOWNERS may be absent" with "codeowner items list who CODEOWNERS declares for the reached files (handles only)".

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/cli ./internal/mcp -run 'Owners|Who|Changes|ImpactDiff' -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "owners, impact, changes: attach CODEOWNERS as declared data"`

---

## Task 28: CODEOWNERS on verify findings (port)

Depends on Lane E: its escalation advisory reads `Finding.CodeOwners`.

**Files:**
- Modify: `internal/verify/ports.go`, `internal/verify/verify.go:165-200, 403-430`; `internal/cli/verify.go:103-114`
- Test: `internal/verify/verify_test.go`

- [ ] **Step 1: Write the failing test**

```go
type fakeOwners map[string][]string

func (f fakeOwners) OwnersOf(p string) []string { return f[p] }

func TestFindingsCarryTheDeclaredOwnersOfTheirPath(t *testing.T) {
	c := seededContract(t)
	rep := verifyOrFail(t, New(WithCodeOwners(fakeOwners{controllerPath: {"@api-team"}})), c, []string{controllerPath})
	if len(rep.Findings) == 0 {
		t.Fatal("fixture produced no finding to annotate")
	}
	for _, f := range rep.Findings {
		if f.Path == controllerPath && (len(f.CodeOwners) != 1 || f.CodeOwners[0] != "@api-team") {
			t.Errorf("finding %s: codeowners %v", f.Kind, f.CodeOwners)
		}
	}
}
```

If `seededContract` yields no finding on `controllerPath`, use the change set from `TestBrokenRuleAndMissedCallerBothFailWithEvidence`. It produces a missed-caller finding with a path.

- [ ] **Step 2: Run it and see it fail**

`go test ./internal/verify -run TestFindingsCarryTheDeclaredOwnersOfTheirPath -count=1`
Expected: FAIL to compile with `undefined: WithCodeOwners`.

- [ ] **Step 3: Implement**

`ports.go`:

```go
// CodeOwnersSource answers who the repository declares owns a path.
// *codeowners.File satisfies it.
type CodeOwnersSource interface {
	OwnersOf(path string) []string
}
```

`verify.go`:
- `Finding` gets:

```go
	// CodeOwners are the owners CODEOWNERS declares for Path: who must review
	// it, as the repository states it. Declared data; it does not change Standing.
	CodeOwners []string `json:"codeowners,omitempty"`
```

- `Verifier` gets an `owners CodeOwnersSource` field, plus `func WithCodeOwners(src CodeOwnersSource) Option { return func(v *Verifier) { v.owners = src } }`.
- After `rep.Findings = filterAndSort(findings)`:

```go
	if v.owners != nil {
		for i := range rep.Findings {
			if p := rep.Findings[i].Path; p != "" {
				rep.Findings[i].CodeOwners = v.owners.OwnersOf(p)
			}
		}
	}
```

`cli/verify.go`: `if co, err := codeowners.Load(g.Config().RepoRoot); err == nil && co != nil { opts = append(opts, verify.WithCodeOwners(co)) }`.

- [ ] **Step 4: Run it and see it pass**

`go test ./internal/verify ./internal/cli -run Verify -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "verify: annotate findings with the owners CODEOWNERS declares for their path"`

---

## Task 29: The walker honours `.git/info/exclude`

**Files:**
- Modify: `internal/acquire/fs/walk.go:150-165` (`Walker.base`), `:166-262` (`NewWalker`), `:344`, `:371`; `internal/acquire/fs/ignore.go` (new helpers)
- Test: `internal/acquire/fs/ignore_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// Files a developer lists in .git/info/exclude are as private as a .gitignore
// entry: git never shows them, and the index must not hold them.
func TestWalkHonoursGitInfoExclude(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"main.go": "package main\n", "scratch/notes.go": "package scratch\n",
		".git/info/exclude": "# local\nscratch/\n",
	})
	for _, d := range walkTree(t, root, minimalCfg()) {
		if strings.HasPrefix(d.Path, "scratch/") {
			t.Fatalf("%s is in .git/info/exclude and was walked", d.Path)
		}
	}
}

func TestInfoExcludeIsRebasedForASubdirectoryRoot(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"svc/a.go": "package svc\n", "svc/gen/x.go": "package gen\n", "svc/b.tmp": "x",
		"other/gen/y.go": "package gen\n", ".git/info/exclude": "/svc/gen/\n*.tmp\n/other/\n",
	})
	got := map[string]bool{}
	for _, d := range walkTree(t, filepath.Join(root, "svc"), minimalCfg()) {
		got[d.Path] = true
	}
	if !got["a.go"] || got["gen/x.go"] || got["b.tmp"] {
		t.Fatalf("walked %v", got)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

`go test ./internal/acquire/fs -run 'InfoExclude' -count=1`
Expected: FAIL with `scratch/notes.go is in .git/info/exclude and was walked`.

- [ ] **Step 3: Implement**

`ignore.go`:

```go
// repoExcludeRules reads $GIT_COMMON_DIR/info/exclude for the repository root
// lies in, rebased onto root. Git applies it below every .gitignore, so it is
// the first layer of the rule set. core.excludesFile is not read: it is per
// machine, and the same commit must index the same files everywhere.
func repoExcludeRules(root string) ruleSet {
	top, gitDir := findGitDir(root)
	if gitDir == "" {
		return ruleSet{}
	}
	data, err := readCapped(filepath.Join(commonGitDir(gitDir), "info", "exclude"), maxIgnoreFileBytes)
	if err != nil {
		return ruleSet{}
	}
	prefix, err := filepath.Rel(top, root)
	if err != nil {
		return ruleSet{}
	}
	prefix = filepath.ToSlash(prefix)
	if prefix == "." {
		prefix = ""
	}
	var pats []pattern
	for _, line := range strings.Split(string(data), "\n") {
		if l, ok := rebaseExcludeLine(line, prefix); ok {
			if p, ok := compilePattern(l, ""); ok {
				pats = append(pats, p)
			}
		}
	}
	return ruleSet{}.extend(pats)
}

// findGitDir walks up from root to the work tree holding it.
func findGitDir(root string) (top, gitDir string) {
	for dir := root; ; {
		g := filepath.Join(dir, ".git")
		if fi, err := os.Lstat(g); err == nil {
			switch {
			case fi.IsDir():
				return dir, g
			case fi.Mode().IsRegular():
				data, err := readCapped(g, 4096)
				if err != nil {
					return "", ""
				}
				p := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(data)), "gitdir:"))
				if p == "" {
					return "", ""
				}
				if !filepath.IsAbs(p) {
					p = filepath.Join(dir, p)
				}
				return dir, filepath.Clean(p)
			}
			return "", ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", ""
		}
		dir = parent
	}
}

func commonGitDir(gitDir string) string {
	data, err := readCapped(filepath.Join(gitDir, "commondir"), 4096)
	if err != nil {
		return gitDir
	}
	c := strings.TrimSpace(string(data))
	if !filepath.IsAbs(c) {
		c = filepath.Join(gitDir, c)
	}
	return filepath.Clean(c)
}

// rebaseExcludeLine rewrites a rule written against the repository top for a
// walk rooted prefix below it. A rule with no inner slash applies at every
// depth and is kept. An anchored rule is kept only if it lies under prefix.
func rebaseExcludeLine(line, prefix string) (string, bool) {
	if prefix == "" {
		return line, true
	}
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "#") {
		return "", false
	}
	neg := strings.HasPrefix(t, "!")
	body := strings.TrimPrefix(t, "!")
	if !strings.Contains(strings.TrimSuffix(body, "/"), "/") {
		return line, true
	}
	b := strings.TrimPrefix(body, "/")
	if strings.HasPrefix(b, "**/") {
		return line, true
	}
	rest, ok := strings.CutPrefix(b, prefix+"/")
	if !ok || rest == "" {
		return "", false
	}
	if neg {
		return "!/" + rest, true
	}
	return "/" + rest, true
}
```

`walk.go`:
- The `Walker` struct gets `base ruleSet // .git/info/exclude, beneath every .gitignore`.
- `NewWalker` sets `w.base = repoExcludeRules(w.root)` after `w.root` is set.
- Both `st.walkDir(w.root, "", ruleSet{})` calls become `st.walkDir(w.root, "", w.base)`.

- [ ] **Step 4: Run them and see them pass**

`go test ./internal/acquire/fs -count=1` → PASS. Then `go test ./internal/acquire/fs -run='^$' -bench=Walk -benchtime=5x -count=3`, and compare with the 90d7c8f numbers (budget: ≤ +2%).

- [ ] **Step 5: Commit**

`git commit -m "walker: honour .git/info/exclude beneath the repository's .gitignore files"`

---

## Task 30: User-facing docs and help

**Files:**
- Modify: `docs/reference/cli.md:971-997` (hooks), `:2603-2660` (owners), `:3165-3200` (bus-factor); `docs/reference/mcp-tools.md` (changes, owners); `docs/USER_GUIDE.md` (user config keys); `docs/troubleshooting.md` (hooks); `README.md` (hooks one-liner if it says "post-commit hook"); `internal/cli/hooks.go:96-101` (Long help); `internal/cli/busfactor.go:58-64` (Long help); `internal/mcp/tools.go:524-531` ("changes")

- [ ] **Step 1: Write the failing check**

`grep -n "post-commit: not installed\|names are never merged\|This is not CODEOWNERS" docs/reference/cli.md internal/cli/busfactor.go internal/cli/who.go`
Expected: matches. Each one is now inaccurate.

- [ ] **Step 2: Run it and see it fail**

Run the grep above. It prints at least three lines.

- [ ] **Step 3: Implement**

Write these edits. Each is a paragraph, written in the docs' existing voice.

`cli.md` hooks section:
- `install` writes `post-commit`, `post-merge` and `post-checkout` blocks before a terminal `exit`/`exec`.
- Under Husky v9 it writes into `.husky/<hook>`; under Lefthook it prints the snippet and edits nothing.
- `status` reports a block that git never reaches (an earlier `exit`, a sourced script that exits) or one in a regenerated directory as **not active**. It prints the binary the hook runs and warns on a version mismatch. `--json` is supported.
- `uninstall` lists the user lines still calling the auxiliary script.
- `hooks.auto_index_timeout` (user config, default `10m`) bounds each pass.
- A trigger arriving while `index` or `watch` holds the lock is run after it. A worktree with no index is left alone.
- Replace the stale example output with the three-hook format.

`cli.md` owners:
- Addresses are printed only with `--show-emails`.
- People are grouped by recorded name after `.mailmap`.
- Merge commits are not counted.
- CODEOWNERS is printed separately as declared data (`DECLARED IN CODEOWNERS`).

`cli.md` bus-factor:
- Names are grouped as recorded after `.mailmap`, so `.mailmap` joins spellings.
- Merges are not counted (`merges_skipped`).
- The mapping `top_share` = primary author share, `contributors` = active authors in the window.

`cli.md` impact `--base`:
- Companions carry `confidence: medium`, `source: git`, `changed_commits`, `companion_commits` and `symmetric_ratio`.
- Merges are not counted, renames are followed, and there is a shallow-clone note.
- `codeowners[]` for changed files.

`mcp-tools.md`:
- `changes` gains `co_changed` and `codeowner` kinds.
- `owners` gains `codeowner` items (handles only).

`USER_GUIDE.md` user-config table: `hooks.auto_index_timeout`.

`troubleshooting.md`: "Hooks say installed but the index does not move": run `hooks status` / `doctor`; Husky v9 and Lefthook notes; the "schema vN > vM" version-mismatch note.

Help text, `hooks.go` Long: add the Husky/Lefthook and reachability sentences. `busfactor.go` Long: replace "names are never merged" with "names are grouped as recorded, after the repository's .mailmap; merge commits are not counted".

- [ ] **Step 4: Run it and see it pass**

Run the Step 1 grep again → no matches. Then `go test ./internal/cli -run 'Docs|Help|Surface' -count=1` → PASS.

- [ ] **Step 5: Commit**

`git commit -m "docs: hooks managers and reachability, co-change factors, ownership identity and CODEOWNERS"`

---

## Task 31: CHANGELOG

**Files:**
- Modify: `CHANGELOG.md`, under `## [Unreleased]` (line 8)

- [ ] **Step 1: Write the failing check**

`grep -n "### Git history" CHANGELOG.md` → no match.

- [ ] **Step 2: Run it and see it fail**

Run it: exit status 1.

- [ ] **Step 3: Implement**

Insert after the `### Semantic search (opt-in)` block:

```markdown
### Git history: hooks, co-change and ownership
- `hooks install` places its block before a terminal `exec` as well as `exit`; writes Husky v9 blocks into the committed `.husky/<hook>` (never the regenerated `.husky/_`); and under Lefthook prints the `lefthook.yml` snippet instead of editing `.git/hooks`. A git-ignored `core.hooksPath` gets this machine's absolute binary.
- `hooks status` reports a block git never reaches, or one in a regenerated directory, as not active; prints which graphlume the hook runs and warns when it is another version; supports `--json`. `doctor` reports the same. `hooks uninstall` lists user hook lines that still call the removed auxiliary script.
- `auto-index` does nothing in a tree with no index (a new linked worktree), bounds each pass by `hooks.auto_index_timeout` (user config, default 10m), records the version that ran it, and runs a trigger that arrived while `index` or `watch` held the lock; `index` consumes such a trigger.
- The incremental re-index no longer opens a symlink, FIFO or device named by the diff: a link out of the repository was read and indexed, and a FIFO blocked the pass. A signal now ends any command after a 10-second grace period.
- Co-change companions (`impact --base`, MCP `changes`) skip merge commits by the same rule as `hotspots`, admit nothing on the strength of a shallow clone's truncated window, follow renames, never list a file's own former name, and carry `confidence: medium`, `source: git`, `changed_commits`, `companion_commits` and `symmetric_ratio`. MCP `changes` lists them as `co_changed` items. `hotspots` keeps a file's commits across a rename. `verify` reports a companion left out of a change as a lead.
- `owners` and `bus-factor` group people by recorded name after `.mailmap`, and neither counts merge commits. `owners` prints addresses only with `--show-emails`; its JSON `identity` is a name.
- CODEOWNERS (`.github/`, root, `docs/`, `.gitlab/`; GitLab sections) is read as declared data (`confidence: high`, `source: config`) and attached to `impact --base`, `owners`, MCP `changes`/`owners` (handles only) and `verify` findings. Malformed lines are reported one by one; `!` negation is not supported, as on GitHub.
- The walker honours `.git/info/exclude`.
```

- [ ] **Step 4: Run it and see it pass**

`grep -n "### Git history" CHANGELOG.md` → one match.

- [ ] **Step 5: Commit**

`git commit -m "changelog: git history hooks, co-change and ownership changes"`

---

## Task 32: Verification

**Files:** none modified. Throwaway fixtures go under `.../scratchpad/verify/plan-ws7/`.

- [ ] **Step 1: Tests with race on every touched package**

```
GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -race -count=1 -p 2 \
  ./cmd/graphlume ./internal/cli ./internal/autorun ./internal/config ./internal/pipeline \
  ./internal/acquire/fs ./internal/acquire/git ./internal/capability/cochange \
  ./internal/capability/impact ./internal/capability/hotspots ./internal/capability/authors \
  ./internal/capability/ownership ./internal/capability/knowledge ./internal/capability/codeowners \
  ./internal/verify ./internal/mcp
```

Expected: `ok` for every package.

- [ ] **Step 2: Windows**

```
for p in ./cmd/graphlume ./internal/cli ./internal/autorun ./internal/config ./internal/pipeline ./internal/acquire/fs \
  ./internal/acquire/git ./internal/capability/cochange ./internal/capability/impact ./internal/capability/hotspots \
  ./internal/capability/authors ./internal/capability/ownership ./internal/capability/knowledge \
  ./internal/capability/codeowners ./internal/verify ./internal/mcp; do
  GOOS=windows go vet "$p" && GOOS=windows go test -c -o /dev/null "$p" || echo "FAIL $p"; done
```

Expected: no `FAIL`.

- [ ] **Step 3: Format, vet, lint**

`gofmt -l ./cmd ./internal` → empty. `go vet ./...` → clean. `golangci-lint run ./...` (`.golangci.yml` is v2) → `0 issues`. There are no new `//nolint` directives: `git diff 90d7c8f -- '*.go' | grep '^+.*nolint'` prints nothing.

- [ ] **Step 4: Fuzz the new parsers**

```
go test ./internal/capability/codeowners -run='^$' -fuzz=FuzzParse -fuzztime=60s
go test ./internal/acquire/git -run='^$' -fuzz=FuzzParseMailmap -fuzztime=30s
```

Expected: `PASS`, no new corpus failures.

- [ ] **Step 5: End-to-end with the built binary, re-running the original failing cases**

Build with `go build -o $SCRATCH/bin/graphlume-ws7 ./cmd/graphlume`, then use `GRAPHLUME_CONFIG_HOME=$SCRATCH/verify/plan-ws7/home`. Copy each verify fixture (`cp -R`) before mutating it:
- **D1:** h1 copy. Make `.git/hooks/post-commit` end with `exec true`, then run `hooks install`. The block is above `exec`. Commit, then check that `.graphlume/reindex.status` updates.
- **D2:** h3 copy (husky, `core.hooksPath=.husky/_`).
  - `hooks install` writes into `.husky/post-commit` with `command -v 'graphlume'`; `.husky/_/post-commit` has no block.
  - Delete and regenerate `.husky/_`, as husky does. The block survives.
  - `hooks status --json` gives `"manager": "husky"` and `installed: true`.
  - Copy 90d7c8f's `_/post-commit` with the block after `. h`. Status says not active and names `h`.
- **Lefthook:** a fresh repo with `lefthook.yml`. `hooks install` prints the snippet; `.git/hooks/post-commit` is absent.
- **D3:** h4 plus `git worktree add ../h4-wt3`. No `.graphlume` in `h4-wt3`, and `git -C h4-wt3 status --porcelain` is empty.
- **D4:** fifo repo (`mkfifo pkg/hang.go`).
  - `index` completes within 5 s and records `pkg/hang.go` as skipped `irregular`.
  - With a symlink `pkg/leak.go -> outside/secret.go`, `symbol LeakedSecretFn` returns nothing.
  - `index` in a repo whose `.graphlume.yml` is a FIFO, then `kill -TERM`: the process exits within 11 s with status 130.
- **Pending:** run `watch` (it holds the lock), commit, then stop `watch`. `reindex.status` shows a pass after the commit, and `reindex.pending` is absent.
- **E1:**
  - cc1: `impact --base HEAD~1 --json` has no companion counted from merge `6aa1ab2`.
  - cc3 (shallow): `co_change_shallow: true` and no low-history companion.
  - cc2 (rename a→a2): `pkg/a.go` is not a companion of `pkg/a2.go`.
  - `tool call changes base=HEAD~1 --json` lists `co_changed` items with `confidence: medium`.
- **E4:**
  - bf2: `bus-factor --path w/ --min-commits 1 --json` gives `overall.commits == 7` with no "Merger".
  - With `.mailmap` (`Henry Hill <henry@example.com> Henry H <henry@example.com>`), Henry is one name.
  - bf2 `tool call owners`: one "Frank" row, no `@`.
  - `owners <sym>` has no `@` without `--show-emails`.
  - Add `.github/CODEOWNERS`: `owners` and `impact --base` show declared owners; MCP shows handles only.
- **info/exclude:** add `secret/` to `.git/info/exclude` in any fixture, then `index`. `search` finds nothing under `secret/`.

- [ ] **Step 6: Perf**

These are hot paths, each with a stated budget:
- **Walker:** `go test ./internal/acquire/fs -run='^$' -bench=Walk -count=5` against 90d7c8f via `benchstat`. Budget: ≤ +2% time per op. One extra small file read per walk.
- **Co-change with renames:** on this repository, `for i in 1 2 3 4 5; do /usr/bin/time -p graphlume impact --base HEAD~1 --json >/dev/null; done`, before and after. Budget: median wall time ≤ +10%, and `git log -n 200 -M --diff-filter=R --name-status HEAD` alone ≤ 300 ms. The read runs concurrently with the co-change walk, under the same 5 s budget.
- **Hotspots:** `graphlume hotspots --json` median of 5. Budget: ≤ +10%. The rename read is capped at 2 s.
- **Hook path:** a `git commit` with hooks installed must return in ≤ 50 ms more than without them. The block backgrounds the pass, so this is unchanged from 90d7c8f.

- [ ] **Step 7: Commit**

Nothing to commit. If any step fails, fix the root cause in the task that owns it and re-run this task from Step 1.

---

## Self-review (writing-plans checklist)

- **Spec coverage:** every verified defect and gap in the prompt maps to a task in the Scope table.
  - D1–D4, the pending-trigger gap and the three minor issues.
  - E1: merges, shallow, MCP surfacing, ratio, renames, verify lead.
  - E4: merges, privacy, duplicate identities, `.mailmap`, CODEOWNERS (parser, attach to impact, verify, owners, advisory via `Finding.CodeOwners`), bus-factor definition (Decision 7).
  - The incidental `info/exclude`.
  - Verified-passing behaviour is not re-planned. It is protected by re-running existing tests (`TestHooksInstalledFromLinkedWorktreeRun`, `TestPostCheckoutBranchGuard`, `TestHookInstallationSafetyNonShell`, the hotspots merge tests, `TestBusFactorNeverPrintsAnAddress`, the shallow-history tests).
- **Placeholders:** none.
  - Every step has real code, an exact command and an expected failure.
  - Three helpers are new and defined in their tasks: `gitRepo`/`hookWrite`/`hookRead` in Task 2, `rebaseOne` in Task 20, `reachedFiles` in Task 27.
- **Type consistency:**
  - `HookState.Manager/Unreachable/Regenerated/Snippet` (Task 3) are used by Tasks 4, 6, 7 and 8.
  - `computeCoChangedFiles` changes signature in Tasks 15 (return pair) and 19 (`former` argument), and Tasks 16 and 21 call it in its final form.
  - `CoChangedFile` fields from Task 16 are used in Tasks 17 and 21.
  - `cochange.Rename/FormerPaths/Canonical` (Task 19) are used in Task 20.
  - `authors.Key/Display` (Task 22) are used before the Merge work in Task 23.
  - `codeowners.File.OwnersOf` satisfies `verify.CodeOwnersSource` (Task 28).
- **Reproduction first:**
  - Each task's first test fails on 90d7c8f at runtime, except where the gap is a missing capability. Those fail to compile on the new symbol: Tasks 7, 12, 16, 18, 21, 25, 26, 28.
  - The FIFO hang is reproduced end-to-end in Task 32 Step 5. A portable unit test cannot make a FIFO without a build tag. Task 10's symlink test reproduces the same code path portably; symlinks are already used untagged in `internal/acquire/fs` tests.
- **Rules:** no `t.Skip`, build tags, retries, `//nolint`, longer timeouts or weakened assertions.
  - The one changed expectation, `who_test.go` identity from an email to the name, is a deliberate privacy change.
  - Its merge assertion stays.
- **Confidence tiers:** co-change is medium/git, CODEOWNERS is high/config, verify leads are never exact. No composite score is added; `symmetric_ratio` is a raw factor beside its numerator and denominators.
- **Migrations:** none. Everything is computed on demand.
- **Commits:** one logical change each, plain messages, no AI attribution.
