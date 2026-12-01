# WS1 Agent instruction files (E10) — safe writes, exact clean, discovery, doctor

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make every write GraphLume makes to an agent instruction file (AGENTS.md, CLAUDE.md, .cursorrules, rule directories) safe and exactly reversible. Find every such file the repository has. Report the guidance state, and any lines that contradict it, in `agent --check` and `doctor`.

**Architecture:** A new leaf package, `internal/instrfile`, owns every instruction-file operation.
- `Tree` (an `os.Root`) refuses symlinks, symlinked directories, hard links, read-only, oversized and non-regular files. It writes atomically and keeps each file's mode.
- `Block` with `Insert`/`Strip`/`Refresh`/`Inspect` writes the guidance in the file's own line endings. It records what it added in a ledger line inside the block, so `Strip(Insert(x)) == x` byte for byte.
- `Discover` is a pure, bounded, link-blind listing over an `fs.ReadLinkFS`.
- `ScanConflicts` is a lexical detector for directives against GraphLume.

`internal/cli` keeps its command surface:
- `install`, `init`, `setup`, `clean` and `agent` go through one `guidanceStore` interface, which `*instrfile.Tree` implements.
- `agent --check` and `doctor` share one `readGuidance` report.

**Tech Stack:** Go 1.26 (`os.Root` with `Rename`/`MkdirAll`/`Remove`, `io/fs.Lstat`, `fs.ReadLinkFS`, `testing/fstest.MapFS` symlinks), pure Go (`CGO_ENABLED=0`), `internal/security.Redact`, and the existing `check`/`renderChecks` doctor plumbing.

---

## 1. Scope

| ID | Defect / gap (verified against 90d7c8f) | Task |
|---|---|---|
| E10 | Agent instruction files: safe writes, exact clean, discovery, doctor | 1–8 |
| D1 | SECURITY: `init --rules` and `install` follow a symlinked CLAUDE.md and append outside the repo (install.go:130,140). `clean` then replaces the link with a regular file | 1 |
| D2 | A hard-linked `.cursorrules` gets its outside inode modified, and `clean` breaks the link | 1 |
| D3a | `clean` is not byte-exact: +2 bytes per file (install.go:147 vs clean.go:461-475) | 2 |
| D3b | The `{"mcpServers":{}}` that install created is left behind after clean | 5 |
| D4 | A CRLF file gets an LF block (mixed endings) | 2 |
| D5a/b | A read-only CLAUDE.md stops `init --rules` at that file, and `install` exits 1 | 1 (skip), 3 (loop + exit codes) |
| D5c | `clean` rewrites a 0444 file through temp+rename | 1 |
| D6 | A `.clinerules/` directory gives "is a directory": later files are skipped and install exits 1 | 1 (skip), 3 (layout) |
| D7 | Discovery is a fixed list (install.go:60-71). It misses `.cursor/rules/*.mdc`, `.github/instructions/*.instructions.md`, nested `CLAUDE.md`, `.clinerules/` and `.roo/rules/` | 3 (write), 4 (discover/clean) |
| D8 | A file over 256 KiB gets the block appended past the read cap. `agent --check` then says "not found" and suggests `>> CLAUDE.md` (agentsetup.go:119,579,629) | 1 (write), 6 (check) |
| D9 | No guidance check in doctor, and no conflict detection | 7, 8 |
| D10 | Prompt-injection posture for quoted instruction text | 7 |
| — | User-facing docs and help | 9 |
| — | CHANGELOG | 10 |

**Not closed here.** `writeFileAtomic` still replaces a symlinked *user-level* MCP config (`~/.claude.json` managed by a dotfiles repo) with a regular file (clean.go:357, install.go:257). That is client configuration, not an instruction file. It needs its own task in the MCP-config workstream.

## 2. Decisions needed from owner

1. **Exit codes for partial results.** Recommended default:
   - A *refusal* exits 0. A refusal is a symlink, hard link, read-only, oversized, non-regular or out-of-tree file. Each prints a `skipped <file> (<reason>): <advice>` line, and the other files are still processed.
   - A *write failure* exits 1 *after* every other file was handled, with one error naming the failed files. A failure is an I/O error on a file GraphLume was entitled to write.
   - The same rule applies in `install`, `init --rules`, `setup` and `clean`. A refusal is a protection working as designed. A CI step that wants strictness can grep for `skipped`.
2. **Rules directories.** Recommended default: when `.clinerules/`, `.roo/rules/`, `.cursor/rules/` or `.github/instructions/` exists, GraphLume creates its own file in it instead of appending to a user's rule file: `graphlume.md`, `graphlume.mdc` with Cursor front matter, or `graphlume.instructions.md` with `applyTo: "**"`. `clean` deletes that file only when nothing but GraphLume's front matter and block remains.
3. **Nested instruction files** (`svc/api/CLAUDE.md`). Recommended default: discovered, checked and cleaned, but never written. Guidance at the root reaches every subtree.
4. **Symlink tests on Windows.** The hard rules forbid `t.Skip`. Recommended default: tests `t.Fatalf` if `os.Symlink` fails. The `windows-latest` runner is elevated, so symlinks work there. A developer on Windows needs Developer Mode.
5. **Platform file pair.** The hard link count needs `syscall.Stat_t` (unix) or `GetFileInformationByHandle` (Windows). Recommended default: `links_other.go` (`//go:build !windows`) and `links_windows.go`. This follows the production precedent of `internal/cli/enrich_unix.go` and `enrich_windows.go`. No test file carries a build tag.
6. **Doctor statuses.** Recommended default:
   - `warn`: a stale block, a block with no end marker, and a conflict line.
   - `ok` with details: files not read (symlinked or oversized), and no guidance at all.
   - So a repository that chose not to use guidance, or symlinks CLAUDE.md to AGENTS.md, is not pushed into lane B's warning exit code forever. `agent --check`, which is about wiring, keeps `warn` for "not found" and "not read".
7. **Project MCP configs that held only GraphLume.** Recommended default: `clean` deletes `.mcp.json`, `.cursor/mcp.json` and `.vscode/mcp.json` when, after unregistering, the document is exactly one empty server map. It also deletes `.continue/mcpServers/graphlume.yaml`, the file `install` names after GraphLume. A symlinked project config is skipped, not replaced.

## 3. Rebase risk

| File | Lane | What collides | Resolution |
|---|---|---|---|
| `internal/cli/commands.go` (`newDoctorCmd` 800-1018, `renderChecks` 1942) | B (doctor exit codes 0/1/2) | Task 8 inserts one block after the repo-config check (line 930) | Guidance checks emit only `ok`/`warn`; lane B owns the mapping to exit codes. Task 8's test compares exit codes against a baseline, so it is lane-agnostic |
| `internal/cli/agentsetup.go` | E (`brief` AGENTS.md compliance) | Both read instruction files | Lane E should call `instrfile.Discover`, `Inspect` and `ScanConflicts`. A `Conflict.Excerpt` it shows goes into an `Item.Excerpt`, rendered under SOURCE EVIDENCE (framing.go:1286-1300) |
| `internal/cli/init.go` (236-243, final `return`) | C (`--workspace`), B (policy load) | Small hunks near the guidance step | Keep both. The guidance error is returned last, after `semanticErr` |
| `internal/cli/install.go`, `clean.go`, `setup.go` | none known | — | — |
| `CHANGELOG.md`, `docs/CLI.md`, `docs/reference/cli.md`, `llms-full.txt` | all | Same `[Unreleased]` section and generated copies | Re-run `scripts/sync-cli-reference.sh` and `scripts/gen-llms-full.sh` after rebase |

## 4. File Structure

| Path | Responsibility |
|---|---|
| `internal/instrfile/tree.go` (new) | `Tree` over `os.Root`, `File`, `Refusal`/`Reason`, `MaxFileBytes`, atomic replace, name validation |
| `internal/instrfile/links_other.go` (new, `//go:build !windows`) | `multiLinked` from `syscall.Stat_t.Nlink` |
| `internal/instrfile/links_windows.go` (new) | `multiLinked` from `GetFileInformationByHandle` |
| `internal/instrfile/block.go` (new) | `Block`, ledger line, `Insert`/`Strip`/`Refresh`/`Inspect`, `State` |
| `internal/instrfile/eol.go` (new) | `EOL`, `DetectEOL`, `withEOL` |
| `internal/instrfile/discover.go` (new) | `Discover`, `Entry`, `Limits`, `Discovery.Covered`, `DisplayPath` |
| `internal/instrfile/conflict.go` (new) | `ScanConflicts`, `Conflict` |
| `internal/instrfile/*_test.go` (new) | tree, block (with fuzz), discover (with benchmark), conflict (with fuzz), and an imports guard |
| `internal/cli/install.go` | `guidanceStore`, `guidanceTarget`, `ensureTarget`, `injectAgentGuidanceInto`, `guidanceSummary`, install exit code |
| `internal/cli/clean.go` | `cleanGuidanceIn`, `stripGuidance`, project MCP config removal, clean exit code |
| `internal/cli/guidance_report.go` (new) | `readGuidance`, `guidanceState.checks`, shared by `agent --check` and `doctor` |
| `internal/cli/agentsetup.go` | `agent --check` wiring, `agent --write` via `Tree`, help and print text |
| `internal/cli/init.go`, `setup.go` | Return the guidance error after the rest of onboarding |
| `internal/cli/commands.go` | doctor guidance checks |
| `internal/cli/guidance_*_test.go`, `clean_configs_test.go` (new) | Reproductions and regressions |
| docs (see Task 9), `CHANGELOG.md` | Documentation |

---

## Task 1: Safe instruction-file I/O (D1, D2, D5 refusals, D8 write side)

**Files:**
- Create: `internal/instrfile/tree.go`, `internal/instrfile/block.go`, `internal/instrfile/links_other.go`, `internal/instrfile/links_windows.go`, `internal/instrfile/tree_test.go`
- Modify: `internal/cli/install.go:57-71` (`guidanceUpdate` gets a slash path), `:97-169` (`injectAgentGuidanceTo`, `ensureBlock`), `:516-545` (delete `refreshBlock`)
- Modify: `internal/cli/clean.go:478-510` (`cleanProjectGuidance`)
- Test: `internal/cli/guidance_safety_test.go`

- [ ] **Step 1: Write the failing tests (reproduce D1, D2, D5, D8).** Create `internal/cli/guidance_safety_test.go`:

```go
package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// symlinkOrFatal creates a symlink. Windows needs Developer Mode or an
// elevated shell for that; the CI runner has both, so failing here is a broken
// environment, not a reason to pass.
func symlinkOrFatal(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("symlink %s -> %s: %v", link, target, err)
	}
}

func putFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readOnly(t *testing.T, p string) {
	t.Helper()
	if err := os.Chmod(p, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
}

func TestGuidanceNeverWritesThroughASymlink(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "victim.md")
	putFile(t, outside, "# victim\n")
	symlinkOrFatal(t, outside, filepath.Join(root, "CLAUDE.md"))
	putFile(t, filepath.Join(root, "GEMINI.md"), "# gemini\n")

	var out bytes.Buffer
	if err := injectAgentGuidanceTo(&out, root, false, false); err != nil {
		t.Fatalf("a refused file is not a failure: %v\n%s", err, out.String())
	}
	if got := readFileT(t, outside); got != "# victim\n" {
		t.Errorf("the file outside the project changed:\n%s", got)
	}
	if !strings.Contains(out.String(), "skipped CLAUDE.md (symlink)") {
		t.Errorf("the skip is not reported:\n%s", out.String())
	}
	if !strings.Contains(readFileT(t, filepath.Join(root, "GEMINI.md")), agentGuidanceOpen) {
		t.Error("the files after the refused one were not updated")
	}
}

func TestCleanLeavesASymlinkedInstructionFileAlone(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "victim.md")
	before := "# victim\n\n\n" + agentGuidance // what an older version left there
	putFile(t, outside, before)
	link := filepath.Join(root, "CLAUDE.md")
	symlinkOrFatal(t, outside, link)

	if _, err := cleanProjectGuidance(root, false); err != nil {
		t.Fatalf("clean: %v", err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("clean replaced the symlink: %v %v", fi, err)
	}
	if got := readFileT(t, outside); got != before {
		t.Errorf("clean reached through the link:\n%s", got)
	}
}

func TestGuidanceLeavesAHardLinkedFileAlone(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "shared-rules")
	putFile(t, outside, "shared rules\n")
	inside := filepath.Join(root, ".cursorrules")
	if err := os.Link(outside, inside); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(inside)

	var out bytes.Buffer
	if err := injectAgentGuidanceTo(&out, root, false, true); err != nil {
		t.Fatal(err)
	}
	if got := readFileT(t, outside); got != "shared rules\n" {
		t.Errorf("the other name of the file changed:\n%s", got)
	}
	after, _ := os.Stat(inside)
	if !os.SameFile(before, after) {
		t.Error("the hard link was broken")
	}
	if !strings.Contains(out.String(), "skipped .cursorrules (hard-linked)") {
		t.Errorf("output:\n%s", out.String())
	}
}

func TestAReadOnlyInstructionFileIsSkippedNotFatal(t *testing.T) {
	root := t.TempDir()
	ro := filepath.Join(root, "CLAUDE.md")
	putFile(t, ro, "# mine\n")
	readOnly(t, ro)
	putFile(t, filepath.Join(root, "GEMINI.md"), "# gemini\n")

	var out bytes.Buffer
	if err := injectAgentGuidanceTo(&out, root, false, true); err != nil {
		t.Fatalf("a read-only file is a skip: %v\n%s", err, out.String())
	}
	if got := readFileT(t, ro); got != "# mine\n" {
		t.Errorf("a read-only file was written:\n%s", got)
	}
	if !strings.Contains(readFileT(t, filepath.Join(root, "GEMINI.md")), agentGuidanceOpen) {
		t.Error("the files after the read-only one were not updated")
	}
	if !strings.Contains(out.String(), "skipped CLAUDE.md (read-only)") {
		t.Errorf("output:\n%s", out.String())
	}
}

func TestCleanLeavesAReadOnlyFileAsItIs(t *testing.T) {
	root := t.TempDir()
	ro := filepath.Join(root, "CLAUDE.md")
	before := "# mine\n\n\n" + agentGuidance
	putFile(t, ro, before)
	readOnly(t, ro)
	beforeInfo, _ := os.Stat(ro)

	actions, err := cleanProjectGuidance(root, false)
	if err != nil {
		t.Fatal(err)
	}
	afterInfo, _ := os.Stat(ro)
	if got := readFileT(t, ro); got != before || !os.SameFile(beforeInfo, afterInfo) {
		t.Errorf("clean rewrote a read-only file")
	}
	if !strings.Contains(strings.Join(actions, "\n"), "Skipped CLAUDE.md (read-only)") {
		t.Errorf("actions: %v", actions)
	}
}

func TestAnOversizedInstructionFileIsNotAppendedTo(t *testing.T) {
	root := t.TempDir()
	big := strings.Repeat("x", 300<<10) + "\n"
	putFile(t, filepath.Join(root, "CLAUDE.md"), big)

	var out bytes.Buffer
	if err := injectAgentGuidanceTo(&out, root, false, true); err != nil {
		t.Fatal(err)
	}
	if got := readFileT(t, filepath.Join(root, "CLAUDE.md")); got != big {
		t.Error("the block was appended past the size GraphLume reads back")
	}
	if !strings.Contains(out.String(), "skipped CLAUDE.md (oversized)") {
		t.Errorf("output:\n%s", out.String())
	}
}
```

- [ ] **Step 2: Run the tests and watch them fail.**

Run: `nice -n 10 go test -count=1 -p 2 -run 'TestGuidanceNeverWritesThroughASymlink|TestCleanLeavesASymlinkedInstructionFileAlone|TestGuidanceLeavesAHardLinkedFileAlone|TestAReadOnlyInstructionFileIsSkippedNotFatal|TestCleanLeavesAReadOnlyFileAsItIs|TestAnOversizedInstructionFileIsNotAppendedTo' ./internal/cli/`

Expected: FAIL.
- `the file outside the project changed`
- `clean replaced the symlink`
- `the other name of the file changed`
- `a read-only file is a skip: append guidance to CLAUDE.md: open …: permission denied`
- `clean rewrote a read-only file`
- `the block was appended past the size GraphLume reads back`

- [ ] **Step 3: Implement `internal/instrfile/tree.go`.**

```go
// Package instrfile reads and writes the instruction files coding agents load
// from a repository: AGENTS.md, CLAUDE.md, .cursorrules, rule directories.
//
// These files belong to the user and arrive with the repository, so every
// operation is defensive. A file is written only when it is a regular, singly
// linked, writable file of bounded size inside the project, reached through
// real directories. Anything else is a *Refusal, which callers report and
// skip; it never aborts a command. Nothing here interprets what the files say
// as configuration or policy.
package instrfile

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
)

// MaxFileBytes is the largest instruction file read or written. Appending to a
// file GraphLume cannot read back makes `agent --check` report the block missing.
const MaxFileBytes = 256 << 10

// Reason names why a file was refused.
type Reason string

const (
	ReasonSymlink     Reason = "symlink"
	ReasonLinkedDir   Reason = "symlinked directory"
	ReasonHardlink    Reason = "hard-linked"
	ReasonDirectory   Reason = "directory"
	ReasonIrregular   Reason = "not a regular file"
	ReasonOversized   Reason = "oversized"
	ReasonReadOnly    Reason = "read-only"
	ReasonReadOnlyDir Reason = "read-only directory"
	ReasonOutside     Reason = "outside the project"
	ReasonChanged     Reason = "changed while being read"
)

// Refusal is a file GraphLume decided not to touch. It is a decision, not a failure.
type Refusal struct {
	Rel    string
	Reason Reason
}

func (r *Refusal) Error() string { return r.Rel + " (" + string(r.Reason) + "): " + r.Advice() }

// Advice says what the refusal protects and what the user can do about it.
func (r *Refusal) Advice() string {
	switch r.Reason {
	case ReasonSymlink, ReasonLinkedDir:
		return "GraphLume never writes through a link, which can lead outside this project; " +
			"a link to another instruction file here is updated under that file's own name"
	case ReasonHardlink:
		return "the same file has another name, possibly outside this project, so GraphLume leaves it alone"
	case ReasonReadOnly, ReasonReadOnlyDir:
		return "it is write-protected; make it writable and run the command again to include it"
	case ReasonOversized:
		return fmt.Sprintf("it is larger than %d KiB, so GraphLume neither reads nor writes it", MaxFileBytes>>10)
	case ReasonDirectory, ReasonIrregular:
		return "only regular files are read or written"
	case ReasonChanged:
		return "it changed while GraphLume was working on it; run the command again"
	default:
		return "only paths inside the project are touched"
	}
}

// IsRefusal reports whether err is a *Refusal and returns it.
func IsRefusal(err error) (*Refusal, bool) {
	var r *Refusal
	ok := errors.As(err, &r)
	return r, ok
}

// Tree is a project directory opened for instruction-file IO. Paths are
// slash-separated and relative to it. os.Root keeps every operation inside the
// directory even if a component is swapped for a link after it was checked.
type Tree struct{ root *os.Root }

// OpenTree opens dir.
func OpenTree(dir string) (*Tree, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", dir, err)
	}
	return &Tree{root: r}, nil
}

// Close releases the directory handle.
func (t *Tree) Close() error { return t.root.Close() }

// File is an instruction file as it was read, with what Write needs to put it back.
type File struct {
	Rel  string
	Data []byte
	Mode fs.FileMode
	info fs.FileInfo
}

// Read returns rel's content. A missing file is fs.ErrNotExist; a link, a
// non-regular or an oversized file is a *Refusal. Reading a hard-linked or
// read-only file is allowed; writing it is not.
func (t *Tree) Read(rel string) (File, error) {
	fi, err := t.inspect(rel)
	if err != nil {
		return File{}, err
	}
	f, err := t.root.Open(rel)
	if err != nil {
		return File{}, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return File{}, err
	}
	if !os.SameFile(fi, st) {
		return File{}, &Refusal{Rel: rel, Reason: ReasonChanged}
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return File{}, err
	}
	if len(data) > MaxFileBytes {
		return File{}, &Refusal{Rel: rel, Reason: ReasonOversized}
	}
	return File{Rel: rel, Data: data, Mode: fi.Mode().Perm(), info: fi}, nil
}

// Writable reports, as a *Refusal, why f could not be written or removed now.
func (t *Tree) Writable(f File) error {
	fi, err := t.inspect(f.Rel)
	if err != nil {
		return err
	}
	if !os.SameFile(fi, f.info) {
		return &Refusal{Rel: f.Rel, Reason: ReasonChanged}
	}
	multi, err := multiLinked(t.root, f.Rel, fi)
	if err != nil {
		return err
	}
	if multi {
		return &Refusal{Rel: f.Rel, Reason: ReasonHardlink}
	}
	if fi.Mode().Perm()&0o200 == 0 {
		return &Refusal{Rel: f.Rel, Reason: ReasonReadOnly}
	}
	// The permission bits do not tell everything (ACLs, another owner, the
	// Windows read-only attribute); opening for writing without truncating
	// asks the operating system and changes nothing.
	w, err := t.root.OpenFile(f.Rel, os.O_WRONLY, 0)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return &Refusal{Rel: f.Rel, Reason: ReasonReadOnly}
		}
		return err
	}
	return w.Close()
}

// Write replaces f's file with data, atomically and with f's mode, after
// checking that it is still the file that was read.
func (t *Tree) Write(f File, data []byte) error {
	if err := t.Writable(f); err != nil {
		return err
	}
	if len(data) > MaxFileBytes {
		return &Refusal{Rel: f.Rel, Reason: ReasonOversized}
	}
	return t.replace(f.Rel, data, f.Mode)
}

// Remove deletes f's file under the same conditions as Write.
func (t *Tree) Remove(f File) error {
	if err := t.Writable(f); err != nil {
		return err
	}
	return t.root.Remove(f.Rel)
}

// Create writes a new file at rel, creating its directories. It never replaces
// anything: an existing entry, even a dangling link, is an error.
func (t *Tree) Create(rel string, data []byte) error {
	if err := t.realDirs(rel); err != nil {
		return err
	}
	if dir := path.Dir(rel); dir != "." {
		if err := t.root.MkdirAll(dir, 0o750); err != nil {
			return err
		}
	}
	f, err := t.root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return &Refusal{Rel: rel, Reason: ReasonReadOnlyDir}
		}
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = t.root.Remove(rel)
		return err
	}
	return f.Close()
}

// IsDir reports whether rel is a real directory. A link to one is a *Refusal.
func (t *Tree) IsDir(rel string) (bool, error) {
	if err := t.realDirs(rel); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	fi, err := t.root.Lstat(rel)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	case fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0:
		return false, &Refusal{Rel: rel, Reason: ReasonLinkedDir}
	}
	return fi.IsDir(), nil
}

// inspect applies the checks that hold for reading and writing alike.
func (t *Tree) inspect(rel string) (fs.FileInfo, error) {
	if err := t.realDirs(rel); err != nil {
		return nil, err
	}
	fi, err := t.root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	switch mode := fi.Mode(); {
	case mode&fs.ModeSymlink != 0:
		return fi, &Refusal{Rel: rel, Reason: ReasonSymlink}
	case mode.IsDir():
		return fi, &Refusal{Rel: rel, Reason: ReasonDirectory}
	case !mode.IsRegular():
		return fi, &Refusal{Rel: rel, Reason: ReasonIrregular}
	case fi.Size() > MaxFileBytes:
		return fi, &Refusal{Rel: rel, Reason: ReasonOversized}
	}
	return fi, nil
}

// realDirs checks rel's name, and that every directory above it that exists is
// a real directory. On Windows a junction is ModeIrregular, not ModeSymlink, so
// both are refused.
func (t *Tree) realDirs(rel string) error {
	if err := validRel(rel); err != nil {
		return err
	}
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		dir := strings.Join(parts[:i], "/")
		fi, err := t.root.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return &Refusal{Rel: rel, Reason: ReasonLinkedDir}
		}
		if !fi.IsDir() {
			return &fs.PathError{Op: "open", Path: rel, Err: fs.ErrNotExist}
		}
	}
	return nil
}

// validRel accepts only plain relative slash paths: no "..", no absolute or
// volume paths, no backslashes, and no colon. The colon rules out a Windows
// drive letter and an NTFS alternate data stream.
func validRel(rel string) error {
	if rel == "" || path.IsAbs(rel) || strings.ContainsAny(rel, "\\:\x00") {
		return &Refusal{Rel: rel, Reason: ReasonOutside}
	}
	for _, p := range strings.Split(rel, "/") {
		if p == "" || p == "." || p == ".." {
			return &Refusal{Rel: rel, Reason: ReasonOutside}
		}
	}
	return nil
}

// replace writes data to a temporary file beside rel and renames it over rel,
// so a reader never sees half a file.
func (t *Tree) replace(rel string, data []byte, mode fs.FileMode) error {
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	dir, base := path.Split(rel)
	tmp := dir + "." + base + ".graphlume-" + hex.EncodeToString(suffix[:])
	f, err := t.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return &Refusal{Rel: rel, Reason: ReasonReadOnlyDir}
		}
		return err
	}
	renamed := false
	defer func() {
		if !renamed {
			_ = t.root.Remove(tmp)
		}
	}()
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Chmod(mode)
	}
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	if err := t.root.Rename(tmp, rel); err != nil {
		return err
	}
	renamed = true
	return nil
}
```

`internal/instrfile/block.go` (Task 2 extends it):

```go
package instrfile

// Block is a delimited region GraphLume owns inside an instruction file. Body
// is its canonical text with "\n" endings: Open, a newline, the content, then
// Close and a newline.
type Block struct {
	Open, Close, Body string
}
```

`internal/instrfile/links_other.go`:

```go
//go:build !windows

package instrfile

import (
	"io/fs"
	"os"
	"syscall"
)

// multiLinked reports whether the file has more than one name.
func multiLinked(_ *os.Root, _ string, fi fs.FileInfo) (bool, error) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Nlink > 1, nil
}
```

`internal/instrfile/links_windows.go`:

```go
package instrfile

import (
	"io/fs"
	"os"
	"syscall"
)

// multiLinked reports whether the file has more than one name. Windows keeps
// the count on the file, not in what Lstat returns, so it is read from a handle.
// rel has already been checked not to be a link.
func multiLinked(root *os.Root, rel string, _ fs.FileInfo) (bool, error) {
	f, err := root.Open(rel)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	var d syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &d); err != nil {
		return false, err
	}
	return d.NumberOfLinks > 1, nil
}
```

- [ ] **Step 4: Rewire `internal/cli/install.go`.**
  - Change `guidanceUpdate`'s last entry to `".github/copilot-instructions.md"`.
  - Replace `injectAgentGuidanceTo`, `ensureBlock` (lines 104-169) and delete `refreshBlock` (lines 516-545) with the code below.
  - Add `"io/fs"` and `"github.com/satyendrakumarsingh/graphlume/internal/instrfile"` to the imports.

```go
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

func injectAgentGuidanceTo(out io.Writer, root string, dryRun, noAgentsMD bool) error {
	t, err := instrfile.OpenTree(root)
	if err != nil {
		return err
	}
	defer func() { _ = t.Close() }()
	if !noAgentsMD {
		if err := ensureTarget(out, t, guidanceTarget{rel: guidanceCreate, block: guidanceBlock, create: true}, dryRun); err != nil {
			return err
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
			_, _ = fmt.Fprintf(out, "would create %s with guidance\n", tg.rel)
			return nil
		}
		if err := t.Create(tg.rel, createdGuidance(tg.block)); err != nil {
			return skipOrFail(out, tg.rel, err)
		}
		_, _ = fmt.Fprintf(out, "created %s with guidance\n", tg.rel)
		return nil
	}
	if err != nil {
		return skipOrFail(out, tg.rel, err)
	}
	next, edit := planGuidance(f.Data, tg.block)
	switch edit {
	case editNone:
		_, _ = fmt.Fprintf(out, "guidance already present in %s\n", tg.rel)
		return nil
	case editUnterminated:
		_, _ = fmt.Fprintf(out, "guidance in %s has no end marker, so it was left as it is\n", tg.rel)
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
		_, _ = fmt.Fprintln(out, would+tg.rel)
		return nil
	}
	if err := t.Write(f, next); err != nil {
		return skipOrFail(out, tg.rel, err)
	}
	_, _ = fmt.Fprintln(out, done+tg.rel)
	return nil
}

// skipOrFail reports a refusal as a skip, which is not an error, and returns
// any other error unchanged for the caller to count.
func skipOrFail(out io.Writer, rel string, err error) error {
	if r, ok := instrfile.IsRefusal(err); ok {
		_, _ = fmt.Fprintf(out, "skipped %s (%s): %s\n", rel, r.Reason, r.Advice())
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
func planGuidance(content []byte, b instrfile.Block) ([]byte, guidanceEdit) {
	s := string(content)
	start := strings.Index(s, b.Open)
	if start < 0 {
		return []byte(s + "\n\n" + b.Body), editAppend
	}
	end := strings.Index(s[start:], b.Close)
	if end < 0 {
		return content, editUnterminated
	}
	end += start + len(b.Close)
	if strings.HasPrefix(s[end:], "\n") {
		end++
	}
	if strings.TrimSpace(s[start:end]) == strings.TrimSpace(b.Body) {
		return content, editNone
	}
	return []byte(s[:start] + b.Body + s[end:]), editUpdate
}

// createdGuidance is the content of a file created to hold b.
func createdGuidance(b instrfile.Block) []byte { return []byte(b.Body) }
```

- [ ] **Step 5: Rewire `cleanProjectGuidance` in `internal/cli/clean.go`.** Replace lines 478-510 and add the `io/fs` and `instrfile` imports:

```go
func cleanProjectGuidance(root string, dryRun bool) ([]string, error) {
	t, err := instrfile.OpenTree(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = t.Close() }()
	var actions []string
	for _, rel := range append([]string{guidanceCreate, "CONVENTIONS.md"}, guidanceUpdate...) {
		act, err := cleanOne(t, rel, dryRun)
		if err != nil {
			return actions, fmt.Errorf("clean %s: %w", rel, err)
		}
		if act != "" {
			actions = append(actions, act)
		}
	}
	return actions, nil
}

// cleanOne takes GraphLume's blocks out of one file, or removes the file when
// nothing else was in it. A refusal becomes a "Skipped" action.
func cleanOne(t *instrfile.Tree, rel string, dryRun bool) (string, error) {
	f, err := t.Read(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if r, ok := instrfile.IsRefusal(err); ok {
		if r.Reason == instrfile.ReasonDirectory {
			return "", nil
		}
		return skipAction(r), nil
	}
	if err != nil {
		return "", err
	}
	cleaned, removed, created := stripGuidance(f.Data)
	if !removed {
		return "", nil
	}
	var werr error
	switch {
	case dryRun:
		werr = t.Writable(f)
	case created:
		werr = t.Remove(f)
	default:
		werr = t.Write(f, cleaned)
	}
	if r, ok := instrfile.IsRefusal(werr); ok {
		return skipAction(r), nil
	}
	if werr != nil {
		return "", werr
	}
	if created {
		return fmt.Sprintf("Removed %s (contained only GraphLume guidance)", rel), nil
	}
	return fmt.Sprintf("Removed GraphLume guidance block from %s", rel), nil
}

func skipAction(r *instrfile.Refusal) string {
	return fmt.Sprintf("Skipped %s (%s): %s", r.Rel, r.Reason, r.Advice())
}

// stripGuidance removes both GraphLume blocks. created says only GraphLume's
// text was in the file, so the file itself can go.
func stripGuidance(content []byte) (out []byte, removed, created bool) {
	s, hadAgent := stripDelimited(string(content), agentGuidanceOpen, agentGuidanceClose)
	s, hadCLI := stripDelimited(s, cliGuidanceOpen, cliGuidanceClose)
	removed = hadAgent || hadCLI
	return []byte(s), removed, removed && strings.TrimSpace(s) == ""
}
```

- [ ] **Step 6: Write the package tests, `internal/instrfile/tree_test.go`.**

```go
package instrfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func symlinkOrFatal(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("symlink %s -> %s: %v", link, target, err)
	}
}

func openTree(t *testing.T, dir string) *Tree {
	t.Helper()
	tr, err := OpenTree(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	return tr
}

func wantRefusal(t *testing.T, err error, reason Reason) {
	t.Helper()
	if r, ok := IsRefusal(err); !ok || r.Reason != reason {
		t.Fatalf("got %v, want a %q refusal", err, reason)
	}
}

func TestReadRefusesLinksAndLinkedDirectories(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	_ = os.WriteFile(filepath.Join(out, "victim.md"), []byte("x"), 0o600)
	_ = os.WriteFile(filepath.Join(out, "copilot-instructions.md"), []byte("x"), 0o600)
	symlinkOrFatal(t, filepath.Join(out, "victim.md"), filepath.Join(dir, "CLAUDE.md"))
	symlinkOrFatal(t, out, filepath.Join(dir, ".github"))
	tr := openTree(t, dir)
	_, err := tr.Read("CLAUDE.md")
	wantRefusal(t, err, ReasonSymlink)
	_, err = tr.Read(".github/copilot-instructions.md")
	wantRefusal(t, err, ReasonLinkedDir)
	_, err = tr.IsDir(".github")
	wantRefusal(t, err, ReasonLinkedDir)
}

func TestWriteRefusesHardLinkedAndReadOnlyFiles(t *testing.T) {
	dir := t.TempDir()
	shared := filepath.Join(t.TempDir(), "shared")
	_ = os.WriteFile(shared, []byte("shared\n"), 0o600)
	if err := os.Link(shared, filepath.Join(dir, ".cursorrules")); err != nil {
		t.Fatal(err)
	}
	ro := filepath.Join(dir, "CLAUDE.md")
	_ = os.WriteFile(ro, []byte("mine\n"), 0o600)
	_ = os.Chmod(ro, 0o444)
	t.Cleanup(func() { _ = os.Chmod(ro, 0o600) })
	tr := openTree(t, dir)
	for rel, reason := range map[string]Reason{".cursorrules": ReasonHardlink, "CLAUDE.md": ReasonReadOnly} {
		f, err := tr.Read(rel)
		if err != nil {
			t.Fatalf("%s: reading is allowed: %v", rel, err)
		}
		wantRefusal(t, tr.Write(f, []byte("changed\n")), reason)
		wantRefusal(t, tr.Remove(f), reason)
	}
	if b, _ := os.ReadFile(shared); string(b) != "shared\n" {
		t.Errorf("hard-linked file changed: %q", b)
	}
	if b, _ := os.ReadFile(ro); string(b) != "mine\n" {
		t.Errorf("read-only file changed: %q", b)
	}
}

func TestWriteKeepsModeAndLeavesNothingBehind(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "AGENTS.md")
	_ = os.WriteFile(p, []byte("old\n"), 0o600)
	_ = os.Chmod(p, 0o640)
	before, _ := os.Stat(p)
	tr := openTree(t, dir)
	f, err := tr.Read("AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.Write(f, []byte("new\n")); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(p)
	got, _ := os.ReadFile(p)
	entries, _ := os.ReadDir(dir)
	if string(got) != "new\n" || after.Mode() != before.Mode() || len(entries) != 1 {
		t.Errorf("content %q mode %v (was %v), %d entries", got, after.Mode(), before.Mode(), len(entries))
	}
}

func TestWriteRefusesAFileReplacedAfterItWasRead(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "AGENTS.md")
	_ = os.WriteFile(p, []byte("old\n"), 0o600)
	tr := openTree(t, dir)
	f, err := tr.Read("AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "other")
	_ = os.WriteFile(other, []byte("swapped\n"), 0o600)
	if err := os.Rename(other, p); err != nil {
		t.Fatal(err)
	}
	wantRefusal(t, tr.Write(f, []byte("new\n")), ReasonChanged)
	if b, _ := os.ReadFile(p); string(b) != "swapped\n" {
		t.Errorf("content %q", b)
	}
}

func TestOversizedFilesAreRefused(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "big.md"), []byte(strings.Repeat("x", MaxFileBytes+1)), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "small.md"), []byte("x"), 0o600)
	tr := openTree(t, dir)
	_, err := tr.Read("big.md")
	wantRefusal(t, err, ReasonOversized)
	f, err := tr.Read("small.md")
	if err != nil {
		t.Fatal(err)
	}
	wantRefusal(t, tr.Write(f, make([]byte, MaxFileBytes+1)), ReasonOversized)
}

func TestCreateNeverReplaces(t *testing.T) {
	dir := t.TempDir()
	tr := openTree(t, dir)
	if err := tr.Create("sub/new.md", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := tr.Create("sub/new.md", []byte("y")); !errors.Is(err, fs.ErrExist) {
		t.Errorf("second Create: %v, want fs.ErrExist", err)
	}
	absent := filepath.Join(t.TempDir(), "absent.md")
	symlinkOrFatal(t, absent, filepath.Join(dir, "link.md"))
	if err := tr.Create("link.md", []byte("y")); err == nil {
		t.Error("Create wrote through a dangling link")
	}
	if _, err := os.Lstat(absent); err == nil {
		t.Error("the link's target was created")
	}
}

func TestNamesThatLeaveTheTreeAreRefused(t *testing.T) {
	tr := openTree(t, t.TempDir())
	for _, rel := range []string{"", "../x.md", "/etc/passwd", "a/../../x", `a\b.md`, "C:x.md", "a//b", "./a", "CLAUDE.md:stream"} {
		_, err := tr.Read(rel)
		wantRefusal(t, err, ReasonOutside)
	}
}
```

- [ ] **Step 7: Run and see everything pass.**

Run: `nice -n 10 go test -race -count=1 -p 2 ./internal/instrfile/ && nice -n 10 go test -race -count=1 -p 2 -run 'Guidance|Clean|Inject|OldGuidance|NoEndMarker|Agent' ./internal/cli/`

Expected: PASS. That includes the existing `TestInjectAgentGuidance`, `TestCleanGuidanceStripping`, `TestOldGuidanceBlockIsReplaced` and `TestABlockWithNoEndMarkerIsLeftAlone`.

- [ ] **Step 8: Commit.**

```bash
git add internal/instrfile internal/cli/install.go internal/cli/clean.go internal/cli/guidance_safety_test.go
git commit -m "Never write instruction files through links, hard links or protections"
```

---

## Task 2: Exactly reversible block format and line endings (D3a, D4)

**Files:**
- Create: `internal/instrfile/eol.go`, `internal/instrfile/block_test.go`
- Modify: `internal/instrfile/block.go`
- Modify: `internal/cli/install.go` (`planGuidance`, `createdGuidance` from Task 1)
- Modify: `internal/cli/clean.go` (`stripGuidance` from Task 1; delete `stripDelimited`, lines 461-476)
- Test: `internal/cli/guidance_exact_test.go`

- [ ] **Step 1: Write the failing tests (reproduce D3a, D4).** Create `internal/cli/guidance_exact_test.go`:

```go
package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGuidanceRoundTripRestoresEveryByte(t *testing.T) {
	cases := map[string]string{
		"empty file":       "",
		"no final newline": "# notes",
		"one newline":      "# notes\n",
		"blank line":       "# notes\n\n",
		"crlf":             "# notes\r\nmore\r\n",
		"crlf no final":    "# notes\r\nmore",
		"bom":              "\ufeff# notes\n",
		"trailing spaces":  "# notes\n   ",
		"mixed endings":    "a\r\nb\nc\n",
		"lone cr":          "a\r",
	}
	for name, before := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			p := filepath.Join(root, "CLAUDE.md")
			putFile(t, p, before)
			var out bytes.Buffer
			if err := injectAgentGuidanceTo(&out, root, false, true); err != nil {
				t.Fatal(err)
			}
			if _, err := cleanProjectGuidance(root, false); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("clean deleted a file the user had: %v", err)
			}
			if string(got) != before {
				t.Errorf("clean did not restore CLAUDE.md:\nbefore %q\nafter  %q", before, got)
			}
		})
	}
}

func TestCleanRemovesAFileOnlyWhenInstallCreatedIt(t *testing.T) {
	root := t.TempDir()
	var out bytes.Buffer
	if err := injectAgentGuidanceTo(&out, root, false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := cleanProjectGuidance(root, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); err == nil {
		t.Error("AGENTS.md was created by install and survived clean")
	}
}

func TestGuidanceFollowsTheFileLineEndings(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "CLAUDE.md")
	putFile(t, p, "# notes\r\nmore\r\n")
	var out bytes.Buffer
	if err := injectAgentGuidanceTo(&out, root, false, true); err != nil {
		t.Fatal(err)
	}
	got := readFileT(t, p)
	if lf, crlf := strings.Count(got, "\n"), strings.Count(got, "\r\n"); lf != crlf {
		t.Errorf("%d of %d line endings are bare LF in a CRLF file", lf-crlf, lf)
	}
	out.Reset()
	if err := injectAgentGuidanceTo(&out, root, false, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "guidance already present in CLAUDE.md") {
		t.Errorf("a CRLF block was not recognised as current:\n%s", out.String())
	}
}
```

- [ ] **Step 2: Run them and watch them fail.**

Run: `nice -n 10 go test -count=1 -p 2 -run 'TestGuidanceRoundTripRestoresEveryByte|TestCleanRemovesAFileOnlyWhenInstallCreatedIt|TestGuidanceFollowsTheFileLineEndings' ./internal/cli/`

Expected: FAIL.
- `one newline`: `after "# notes\n\n\n"` (+2 bytes).
- `empty file`: `clean deleted a file the user had`.
- `crlf`: `N of M line endings are bare LF in a CRLF file`.

- [ ] **Step 3: Implement `internal/instrfile/eol.go`.**

```go
package instrfile

import (
	"bytes"
	"strings"
)

// EOL is a line ending.
type EOL string

const (
	LF   EOL = "\n"
	CRLF EOL = "\r\n"
)

// DetectEOL returns the ending of data's first line break; LF when it has none.
func DetectEOL(data []byte) EOL {
	if i := bytes.IndexByte(data, '\n'); i > 0 && data[i-1] == '\r' {
		return CRLF
	}
	return LF
}

func withEOL(s string, eol EOL) string {
	if eol == LF {
		return s
	}
	return strings.ReplaceAll(s, "\n", string(eol))
}
```

- [ ] **Step 4: Replace `internal/instrfile/block.go` with the full format.**

```go
package instrfile

import (
	"bytes"
	"strconv"
	"strings"
)

// Block is a delimited region GraphLume owns inside an instruction file. Body
// is its canonical text with "\n" endings: Open, a newline, the content, then
// Close and a newline.
//
// In a file, the line after Open is a ledger:
//
//	<!-- graphlume:ledger pad=1 -->
//
// pad is how many line endings Insert put before the block, and "created"
// is added when the file did not exist before. Strip reads the ledger to
// remove exactly what Insert added. A block written before the ledger existed
// is still read, and stripped by the rule every older version followed.
type Block struct {
	Open, Close, Body string
}

// State is what a file holds of a block.
type State int

const (
	StateAbsent State = iota
	StateCurrent
	StateStale
	StateUnterminated
)

// StripResult says what Strip did.
type StripResult struct {
	Removed      int  // blocks taken out
	Created      bool // GraphLume created the file; with nothing else left, it can go
	Unterminated bool // an opening marker with no closing one was left as it was
}

const (
	ledgerOpen = "<!-- graphlume:ledger "
	maxBlocks  = 16
)

type ledger struct {
	pad     int
	created bool
}

func (l ledger) String() string {
	s := ledgerOpen + "pad=" + strconv.Itoa(l.pad)
	if l.created {
		s += " created"
	}
	return s + " -->"
}

func (b Block) render(l ledger, eol EOL) string {
	rest := strings.TrimPrefix(b.Body, b.Open+"\n")
	return withEOL(b.Open+"\n"+l.String()+"\n"+rest, eol)
}

// Insert appends b to content, in content's line ending, with exactly one
// blank line before it, and records that in the ledger. created says the file
// is new: content is empty, or front matter GraphLume wrote.
func Insert(content []byte, b Block, created bool) []byte {
	eol := DetectEOL(content)
	pad := padFor(content, eol)
	var buf bytes.Buffer
	buf.Grow(len(content) + 2*len(eol) + len(b.Body) + 64)
	buf.Write(content)
	for range pad {
		buf.WriteString(string(eol))
	}
	buf.WriteString(b.render(ledger{pad: pad, created: created}, eol))
	return buf.Bytes()
}

func padFor(content []byte, eol EOL) int {
	e := string(eol)
	switch s := string(content); {
	case s == "", strings.HasSuffix(s, e+e):
		return 0
	case strings.HasSuffix(s, e):
		return 1
	default:
		return 2
	}
}

// span is where one block sits: content[start:end] is the block, with the line
// ending after Close.
type span struct {
	start, end int
	eol        EOL
	ledger     ledger
	hasLedger  bool
}

func locate(s string, b Block) (sp span, found, unterminated bool) {
	start := strings.Index(s, b.Open)
	if start < 0 {
		return span{}, false, false
	}
	after := s[start+len(b.Open):]
	rel := strings.Index(after, b.Close)
	if rel < 0 {
		return span{}, false, true
	}
	sp = span{start: start, eol: LF}
	if strings.HasPrefix(after, "\r\n") {
		sp.eol = CRLF
	}
	sp.end = start + len(b.Open) + rel + len(b.Close)
	if strings.HasPrefix(s[sp.end:], string(sp.eol)) {
		sp.end += len(sp.eol)
	}
	sp.ledger, sp.hasLedger = parseLedger(after, sp.eol)
	return sp, true, false
}

func parseLedger(after string, eol EOL) (ledger, bool) {
	rest, ok := strings.CutPrefix(after, string(eol))
	if !ok {
		return ledger{}, false
	}
	line, _, _ := strings.Cut(rest, string(eol))
	body, ok := strings.CutPrefix(line, ledgerOpen)
	if !ok {
		return ledger{}, false
	}
	body, ok = strings.CutSuffix(body, " -->")
	if !ok {
		return ledger{}, false
	}
	var l ledger
	for _, f := range strings.Fields(body) {
		switch {
		case f == "created":
			l.created = true
		case strings.HasPrefix(f, "pad="):
			n, err := strconv.Atoi(f[len("pad="):])
			if err != nil || n < 0 || n > 2 {
				return ledger{}, false
			}
			l.pad = n
		default:
			return ledger{}, false
		}
	}
	return l, true
}

func isCurrent(region string, sp span, b Block) bool {
	r := strings.ReplaceAll(region, "\r\n", "\n")
	if sp.hasLedger {
		r = strings.Replace(r, "\n"+sp.ledger.String(), "", 1)
	}
	return strings.TrimSpace(r) == strings.TrimSpace(b.Body)
}

// Inspect reports what content holds of b.
func Inspect(content []byte, b Block) State {
	_, st := Refresh(content, b)
	return st
}

// Refresh replaces a stale block with b's current body, keeping the block's
// line ending and ledger. The returned State is the state before the refresh;
// the content changed only when it is StateStale.
func Refresh(content []byte, b Block) ([]byte, State) {
	s := string(content)
	sp, found, unterminated := locate(s, b)
	switch {
	case unterminated:
		return content, StateUnterminated
	case !found:
		return content, StateAbsent
	case isCurrent(s[sp.start:sp.end], sp, b):
		return content, StateCurrent
	}
	region := withEOL(b.Body, sp.eol)
	if sp.hasLedger {
		region = b.render(sp.ledger, sp.eol)
	}
	return []byte(s[:sp.start] + region + s[sp.end:]), StateStale
}

// Strip removes every b from content, with the line endings Insert put before
// it, so Strip(Insert(x)) == x. For a block without a ledger, written by an
// older version that always appended "\n\n" + block, a preceding "\n\n" is
// removed with it. If only whitespace is left, the file is reported Created.
func Strip(content []byte, b Block) ([]byte, StripResult) {
	s := string(content)
	var res StripResult
	for res.Removed < maxBlocks {
		sp, found, unterminated := locate(s, b)
		if unterminated {
			res.Unterminated = true
			break
		}
		if !found {
			break
		}
		start := sp.start
		switch {
		case sp.hasLedger:
			if pad := strings.Repeat(string(sp.eol), sp.ledger.pad); strings.HasSuffix(s[:start], pad) {
				start -= len(pad)
			}
			res.Created = res.Created || sp.ledger.created
		case strings.HasSuffix(s[:start], "\n\n"):
			start -= 2
		}
		s = s[:start] + s[sp.end:]
		res.Removed++
		if !sp.hasLedger && strings.TrimSpace(s) == "" {
			s, res.Created = "", true
		}
	}
	return []byte(s), res
}
```

- [ ] **Step 5: Use the format in the CLI.**
  - In `internal/cli/install.go`, replace `planGuidance` and `createdGuidance` with the code below.
  - In `internal/cli/clean.go`, replace `stripGuidance` with the code below and delete `stripDelimited` (lines 461-476). `stripBlock` in hooks.go is separate and stays.

```go
// planGuidance returns content with b brought up to date, and what that took.
func planGuidance(content []byte, b instrfile.Block) ([]byte, guidanceEdit) {
	next, st := instrfile.Refresh(content, b)
	switch st {
	case instrfile.StateCurrent:
		return content, editNone
	case instrfile.StateUnterminated:
		return content, editUnterminated
	case instrfile.StateStale:
		return next, editUpdate
	}
	return instrfile.Insert(content, b, false), editAppend
}

// createdGuidance is the content of a file created to hold b.
func createdGuidance(b instrfile.Block) []byte { return instrfile.Insert(nil, b, true) }
```

```go
// stripGuidance removes both GraphLume blocks, restoring the bytes that were
// there before install. created says GraphLume created the file and nothing
// else is in it, so the file itself can go.
func stripGuidance(content []byte) (out []byte, removed, created bool) {
	out, a := instrfile.Strip(content, guidanceBlock)
	out, c := instrfile.Strip(out, cliBlock)
	removed = a.Removed+c.Removed > 0
	return out, removed, (a.Created || c.Created) && len(out) == 0
}
```

- [ ] **Step 6: Write the package tests, `internal/instrfile/block_test.go` (property table + fuzz).**

```go
package instrfile

import (
	"bytes"
	"strings"
	"testing"
)

var testBlock = Block{
	Open:  "<!-- graphlume:guidance -->",
	Close: "<!-- /graphlume:guidance -->",
	Body:  "<!-- graphlume:guidance -->\n## GraphLume\n\nUse it.\n<!-- /graphlume:guidance -->\n",
}

var roundTrip = []string{
	"", "a", "a\n", "a\n\n", "a\n\n\n", "a\r\n", "a\r\n\r\n", "a\r\nb", "a\r", "\r", "\n",
	"a\r\nb\nc\n", "\ufeffa\n", "a  \t", "<!-- /graphlume:guidance -->\n", "x<!-- graphlume:ledger pad=1 -->\n",
	"---\napplyTo: \"**\"\n---\n",
}

func TestInsertThenStripIsTheIdentity(t *testing.T) {
	for _, before := range roundTrip {
		for _, created := range []bool{false, true} {
			after := Insert([]byte(before), testBlock, created)
			if st := Inspect(after, testBlock); st != StateCurrent {
				t.Errorf("Inspect(Insert(%q)) = %v, want current", before, st)
			}
			got, res := Strip(after, testBlock)
			if string(got) != before || res.Removed != 1 || res.Created != created {
				t.Errorf("Strip(Insert(%q, %v)) = %q %+v", before, created, got, res)
			}
		}
	}
}

func TestInsertLeavesOneBlankLineInTheFilesEnding(t *testing.T) {
	for before, prefix := range map[string]string{
		"a": "a\n\n<!--", "a\n": "a\n\n<!--", "a\n\n": "a\n\n<!--",
		"a\r\n": "a\r\n\r\n<!--", "": "<!--",
	} {
		got := string(Insert([]byte(before), testBlock, false))
		if !strings.HasPrefix(got, prefix) {
			t.Errorf("Insert(%q) starts %q, want %q", before, got[:min(len(got), len(prefix))], prefix)
		}
		if DetectEOL([]byte(before)) == CRLF && strings.Count(got, "\n") != strings.Count(got, "\r\n") {
			t.Errorf("Insert(%q) mixed line endings: %q", before, got)
		}
	}
}

func TestStripReadsBlocksWrittenBeforeTheLedger(t *testing.T) {
	cases := map[string]struct {
		in, out string
		created bool
	}{
		"appended":     {"notes\n" + "\n\n" + testBlock.Body, "notes\n", false},
		"created":      {testBlock.Body, "", true},
		"empty before": {"\n\n" + testBlock.Body, "", true},
		"text after":   {"a\n\n\n" + testBlock.Body + "after\n", "a\nafter\n", false},
	}
	for name, c := range cases {
		got, res := Strip([]byte(c.in), testBlock)
		if string(got) != c.out || res.Created != c.created || res.Removed != 1 {
			t.Errorf("%s: Strip = %q %+v, want %q created=%v", name, got, res, c.out, c.created)
		}
	}
}

func TestRefreshKeepsLedgerAndLineEnding(t *testing.T) {
	old := Block{Open: testBlock.Open, Close: testBlock.Close,
		Body: testBlock.Open + "\n## GraphLume\n\nOld advice.\n" + testBlock.Close + "\n"}
	before := "# notes\r\n"
	stale := Insert([]byte(before), old, false)
	if Inspect(stale, testBlock) != StateStale {
		t.Fatal("an old body is not stale")
	}
	fresh, st := Refresh(stale, testBlock)
	if st != StateStale || Inspect(fresh, testBlock) != StateCurrent {
		t.Fatalf("Refresh did not bring the block up to date: %v", st)
	}
	if strings.Count(string(fresh), "\n") != strings.Count(string(fresh), "\r\n") {
		t.Errorf("Refresh changed the line ending: %q", fresh)
	}
	if got, _ := Strip(fresh, testBlock); string(got) != before {
		t.Errorf("Strip after Refresh = %q, want %q", got, before)
	}
}

func TestAnUnterminatedBlockIsLeftAlone(t *testing.T) {
	in := []byte("notes\n" + testBlock.Open + "\nedited, end marker gone\n")
	if Inspect(in, testBlock) != StateUnterminated {
		t.Error("not reported unterminated")
	}
	got, res := Strip(in, testBlock)
	if !bytes.Equal(got, in) || !res.Unterminated || res.Removed != 0 {
		t.Errorf("Strip changed an unterminated block: %q %+v", got, res)
	}
}

func FuzzInsertStripRoundTrip(f *testing.F) {
	for _, s := range roundTrip {
		f.Add(s, false)
		f.Add(s, true)
	}
	f.Fuzz(func(t *testing.T, before string, created bool) {
		if strings.Contains(before, testBlock.Open) {
			return // Insert is only called on a file that has no block
		}
		got, res := Strip(Insert([]byte(before), testBlock, created), testBlock)
		if string(got) != before || res.Created != created {
			t.Fatalf("Strip(Insert(%q, %v)) = %q %+v", before, created, got, res)
		}
	})
}

func FuzzStripNeverGrows(f *testing.F) {
	for _, s := range roundTrip {
		f.Add(s + testBlock.Body + s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		got, _ := Strip([]byte(in), testBlock)
		if len(got) > len(in) {
			t.Fatalf("Strip grew %d bytes to %d", len(in), len(got))
		}
		_, _ = Refresh([]byte(in), testBlock)
	})
}
```

- [ ] **Step 7: Run and see it pass.**

Run: `nice -n 10 go test -race -count=1 -p 2 ./internal/instrfile/ && nice -n 10 go test -race -count=1 -p 2 -run 'Guidance|Clean|Inject|OldGuidance|NoEndMarker' ./internal/cli/ && go test -run=NONE -fuzz=FuzzInsertStripRoundTrip -fuzztime=20s ./internal/instrfile/`

Expected: PASS, and the fuzzer finds no failing input.

- [ ] **Step 8: Commit.**

```bash
git add internal/instrfile internal/cli/install.go internal/cli/clean.go internal/cli/guidance_exact_test.go
git commit -m "Write the guidance in the file's line endings and remove it byte for byte"
```

---

## Task 3: Rules directories, per-file failures, one exit-code rule (D5a/b, D6, D7 write side)

**Files:**
- Modify: `internal/cli/install.go`: `guidanceStore`, `guidanceTarget` fields, `rulesDirs`, `guidanceTargets`, `injectAgentGuidanceInto`, `ensureTarget` signature, `guidanceSummary` (480-514), install `RunE` (391-415)
- Modify: `internal/cli/clean.go`: `cleanProjectGuidance`/`cleanGuidanceIn`/`cleanOne`/`stripGuidance` header; `cleanCurrentProject` 393-395 and 428; `RunE` 175-192
- Modify: `internal/cli/init.go:236-243`, `:305` (`return semanticErr`); `internal/cli/setup.go:123-130`, `:161`, `:218`
- Test: `internal/cli/guidance_layout_test.go`

- [ ] **Step 1: Write the failing tests (reproduce D6 and D7 for writes; failure isolation; exit codes).** Create `internal/cli/guidance_layout_test.go`:

```go
package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/instrfile"
)

func TestGuidanceGoesIntoRulesDirectories(t *testing.T) {
	root := t.TempDir()
	user := map[string]string{
		".clinerules/team.md":                 "# team\n",
		".roo/rules/team.md":                  "# team\n",
		".cursor/rules/team.mdc":              "---\nalwaysApply: false\n---\n# team\n",
		".github/instructions/go.instructions.md": "---\napplyTo: \"**/*.go\"\n---\n# go\n",
		".roorules":                           "# roo\n",
	}
	for rel, s := range user {
		putFile(t, filepath.Join(root, rel), s)
	}

	var out bytes.Buffer
	if err := injectAgentGuidanceTo(&out, root, false, true); err != nil {
		t.Fatalf("rules directories stopped the run: %v\n%s", err, out.String())
	}
	owned := map[string]string{
		".clinerules/graphlume.md":                       "",
		".roo/rules/graphlume.md":                        "",
		".cursor/rules/graphlume.mdc":                    "---\ndescription: ",
		".github/instructions/graphlume.instructions.md": "---\napplyTo: \"**\"\n---\n",
	}
	for rel, prefix := range owned {
		got := readFileT(t, filepath.Join(root, rel))
		if !strings.HasPrefix(got, prefix) || !strings.Contains(got, agentGuidanceOpen) {
			t.Errorf("%s:\n%s", rel, got)
		}
	}
	if !strings.Contains(readFileT(t, filepath.Join(root, ".roorules")), agentGuidanceOpen) {
		t.Error("a file after the rules directories was not updated")
	}

	if _, err := cleanProjectGuidance(root, false); err != nil {
		t.Fatal(err)
	}
	for rel := range owned {
		if _, err := os.Stat(filepath.Join(root, rel)); err == nil {
			t.Errorf("clean left %s", rel)
		}
	}
	for rel, s := range user {
		if got := readFileT(t, filepath.Join(root, rel)); got != s {
			t.Errorf("%s changed: %q", rel, got)
		}
	}
}

// failOn wraps a store so that writing one file fails.
type failOn struct {
	guidanceStore
	rel string
}

func (f failOn) Write(file instrfile.File, data []byte) error {
	if file.Rel == f.rel {
		return errors.New("disk full")
	}
	return f.guidanceStore.Write(file, data)
}

func TestOneFailedFileDoesNotStopTheOthers(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"CLAUDE.md", "GEMINI.md", "WARP.md"} {
		putFile(t, filepath.Join(root, n), "# "+n+"\n")
	}
	tr, err := instrfile.OpenTree(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tr.Close() }()

	var out bytes.Buffer
	err = injectAgentGuidanceInto(&out, failOn{tr, "GEMINI.md"}, false, true, false)
	if err == nil || !strings.Contains(err.Error(), "GEMINI.md") {
		t.Fatalf("want an error naming GEMINI.md, got %v", err)
	}
	for _, n := range []string{"CLAUDE.md", "WARP.md"} {
		if !strings.Contains(readFileT(t, filepath.Join(root, n)), agentGuidanceOpen) {
			t.Errorf("%s was not updated after the failure", n)
		}
	}
	if !strings.Contains(out.String(), "could not update GEMINI.md: disk full") {
		t.Errorf("output:\n%s", out.String())
	}

	actions, err := cleanGuidanceIn(failOn{tr, "CLAUDE.md"}, false)
	if err == nil || !strings.Contains(err.Error(), "CLAUDE.md") {
		t.Fatalf("want an error naming CLAUDE.md, got %v", err)
	}
	if strings.Contains(readFileT(t, filepath.Join(root, "WARP.md")), agentGuidanceOpen) {
		t.Errorf("clean stopped at the failure: %v", actions)
	}
}

func TestInstallInitAndCleanAgreeOnARefusedFile(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	plain := filepath.Join(root, "CLAUDE.md")
	putFile(t, plain, "# mine\n")
	readOnly(t, plain)
	withBlock := filepath.Join(root, "GEMINI.md")
	putFile(t, withBlock, "# gemini\n\n\n"+agentGuidance)
	readOnly(t, withBlock)

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"install", "--local"}, "CLAUDE.md (read-only)"},
		{[]string{"init", "--rules"}, "CLAUDE.md (read-only)"},
		{[]string{"clean"}, "GEMINI.md (read-only)"},
	} {
		out, code := exitCode(t, root, c.args...)
		if code != 0 {
			t.Errorf("%v exited %d; a refused file is a skip, not a failure\n%s", c.args, code, out)
		}
		if !strings.Contains(out, c.want) {
			t.Errorf("%v does not report %q:\n%s", c.args, c.want, out)
		}
	}
}
```

- [ ] **Step 2: Run them and watch them fail.**

Run: `nice -n 10 go test -count=1 -p 2 -run 'TestGuidanceGoesIntoRulesDirectories|TestOneFailedFileDoesNotStopTheOthers|TestInstallInitAndCleanAgreeOnARefusedFile' ./internal/cli/`

Expected: FAIL.
- The build fails with `undefined: guidanceStore`, `injectAgentGuidanceInto` and `cleanGuidanceIn`.
- Moving `TestGuidanceGoesIntoRulesDirectories` alone onto 90d7c8f fails with `rules directories stopped the run: inspect .clinerules: read …: is a directory`.

- [ ] **Step 3: Implement targets, store and loop in `internal/cli/install.go`.**
  - Replace the Task 1 `guidanceTarget`, `injectAgentGuidanceTo` and `ensureTarget` with the code below.
  - `ensureBlock` keeps its body; `*instrfile.Tree` satisfies `guidanceStore`.

```go
// guidanceStore is the file access the guidance needs. *instrfile.Tree is
// the real one; tests wrap it to make one file fail.
type guidanceStore interface {
	Read(rel string) (instrfile.File, error)
	Write(f instrfile.File, data []byte) error
	Create(rel string, data []byte) error
	Remove(f instrfile.File) error
	Writable(f instrfile.File) error
	IsDir(rel string) (bool, error)
}

// guidanceTarget is one instruction file the guidance can go into.
type guidanceTarget struct {
	rel    string
	block  instrfile.Block
	create bool
	// dir, when set, is a rules directory: rel is GraphLume's own file in it,
	// created only when the directory exists, starting with header.
	dir    string
	header string
	// dirLayout: a directory at rel is this agent's other layout, which a dir
	// target covers, so it is not reported.
	dirLayout bool
}

// rulesDirs are agents that read a directory of rule files. GraphLume owns one
// file in each, so it never edits a rule file the team wrote.
var rulesDirs = []struct{ dir, file, header string }{
	{".clinerules", ".clinerules/graphlume.md", ""},
	{".roo/rules", ".roo/rules/graphlume.md", ""},
	{".cursor/rules", ".cursor/rules/graphlume.mdc",
		"---\ndescription: GraphLume code index: when to query it instead of searching\nalwaysApply: true\n---\n"},
	{".github/instructions", ".github/instructions/graphlume.instructions.md", "---\napplyTo: \"**\"\n---\n"},
}

func guidanceTargets(agentsMD, aider bool) []guidanceTarget {
	var ts []guidanceTarget
	if agentsMD {
		ts = append(ts, guidanceTarget{rel: guidanceCreate, block: guidanceBlock, create: true})
	}
	for _, name := range guidanceUpdate {
		ts = append(ts, guidanceTarget{rel: name, block: guidanceBlock, dirLayout: name == ".clinerules"})
	}
	for _, d := range rulesDirs {
		ts = append(ts, guidanceTarget{rel: d.file, block: guidanceBlock, create: true, dir: d.dir, header: d.header})
	}
	return append(ts, guidanceTarget{rel: "CONVENTIONS.md", block: cliBlock, create: aider})
}

// ownedHeader is the front matter GraphLume wrote at the top of a file it owns
// in a rules directory; "" for any other file.
func ownedHeader(rel string) string {
	for _, d := range rulesDirs {
		if d.file == rel {
			return d.header
		}
	}
	return ""
}

func injectAgentGuidanceTo(out io.Writer, root string, dryRun, noAgentsMD bool) error {
	t, err := instrfile.OpenTree(root)
	if err != nil {
		return err
	}
	defer func() { _ = t.Close() }()
	_, aiderErr := exec.LookPath("aider")
	return injectAgentGuidanceInto(out, t, dryRun, noAgentsMD, aiderErr == nil)
}

// injectAgentGuidanceInto handles every target and never stops at one. A
// refusal is a skip; a failure is reported, and all failures come back as one
// error after the rest are done.
func injectAgentGuidanceInto(out io.Writer, s guidanceStore, dryRun, noAgentsMD, aider bool) error {
	var failed []string
	for _, tg := range guidanceTargets(!noAgentsMD, aider) {
		if err := ensureTarget(out, s, tg, dryRun); err != nil {
			_, _ = fmt.Fprintf(out, "could not update %s: %v\n", tg.rel, err)
			failed = append(failed, tg.rel)
		}
	}
	return guidanceFailed("written to", failed)
}

// guidanceFailed is the one error install, init, setup and clean return when
// some instruction files failed: exit status 1, after all the others were
// handled. Refusals are not failures and never reach it.
func guidanceFailed(verb string, failed []string) error {
	if len(failed) == 0 {
		return nil
	}
	return fmt.Errorf("agent guidance could not be %s %s; every other instruction file was handled",
		verb, strings.Join(failed, ", "))
}

func ensureTarget(out io.Writer, s guidanceStore, tg guidanceTarget, dryRun bool) error {
	if tg.dir != "" {
		isDir, err := s.IsDir(tg.dir)
		if err != nil {
			return skipOrFail(out, tg.dir, err)
		}
		if !isDir {
			return nil
		}
	}
	f, err := s.Read(tg.rel)
	if errors.Is(err, fs.ErrNotExist) {
		if !tg.create {
			return nil
		}
		if dryRun {
			_, _ = fmt.Fprintf(out, "would create %s with guidance\n", tg.rel)
			return nil
		}
		if err := s.Create(tg.rel, createdGuidance(tg.block, tg.header)); err != nil {
			return skipOrFail(out, tg.rel, err)
		}
		_, _ = fmt.Fprintf(out, "created %s with guidance\n", tg.rel)
		return nil
	}
	if r, ok := instrfile.IsRefusal(err); ok && tg.dirLayout && r.Reason == instrfile.ReasonDirectory {
		return nil
	}
	if err != nil {
		return skipOrFail(out, tg.rel, err)
	}
	next, edit := planGuidance(f.Data, tg.block)
	switch edit {
	case editNone:
		_, _ = fmt.Fprintf(out, "guidance already present in %s\n", tg.rel)
		return nil
	case editUnterminated:
		_, _ = fmt.Fprintf(out, "guidance in %s has no end marker, so it was left as it is\n", tg.rel)
		return nil
	}
	done, would := "appended guidance to ", "would append guidance to "
	if edit == editUpdate {
		done, would = "updated guidance in ", "would update guidance in "
	}
	if dryRun {
		if err := s.Writable(f); err != nil {
			return skipOrFail(out, tg.rel, err)
		}
		_, _ = fmt.Fprintln(out, would+tg.rel)
		return nil
	}
	if err := s.Write(f, next); err != nil {
		return skipOrFail(out, tg.rel, err)
	}
	_, _ = fmt.Fprintln(out, done+tg.rel)
	return nil
}

// createdGuidance is the content of a file created to hold b, after header.
func createdGuidance(b instrfile.Block, header string) []byte {
	return instrfile.Insert([]byte(header), b, true)
}
```

Replace `guidanceSummary` (lines 480-514) so the one `init` line also names skips and failures, and add `guidanceNeedsAttention`:

```go
func guidanceSummary(lines string) string {
	var created, appended, updated, present, skipped, failed []string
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
		case strings.HasPrefix(l, "skipped "):
			name, _, _ := strings.Cut(strings.TrimPrefix(l, "skipped "), ":")
			skipped = append(skipped, name)
		case strings.HasPrefix(l, "could not update "):
			name, _, _ := strings.Cut(strings.TrimPrefix(l, "could not update "), ":")
			failed = append(failed, name)
		}
	}
	var parts []string
	for _, p := range []struct {
		verb  string
		names []string
	}{{"created ", created}, {"added to ", appended}, {"updated in ", updated}, {"skipped ", skipped}, {"could not update ", failed}} {
		if len(p.names) > 0 {
			parts = append(parts, p.verb+strings.Join(p.names, ", "))
		}
	}
	if len(parts) == 0 {
		if len(present) == 0 {
			return ""
		}
		return "Agent guidance already in " + strings.Join(present, ", ")
	}
	return "Agent guidance: " + strings.Join(parts, "; ")
}

// guidanceNeedsAttention reports whether any file was skipped or failed.
func guidanceNeedsAttention(lines string) bool {
	for _, l := range strings.Split(lines, "\n") {
		if strings.HasPrefix(l, "skipped ") || strings.HasPrefix(l, "could not update ") {
			return true
		}
	}
	return false
}
```

Install `RunE`: replace lines 397-415 with:

```go
			var guidanceErr error
			if withRules && !noRules {
				guidanceErr = injectAgentGuidance(cmd, root, dryRun, noAgentsMD)
			}

			if written == 0 {
				_, _ = fmt.Fprintln(out, "\nNo coding agent was detected. Run 'graphlume install --list' to see every supported agent, or 'graphlume install --create' to write all their configs.")
				return guidanceErr
			}
			if dryRun {
				_, _ = fmt.Fprintln(out, "\nNothing was written. Run without --dry-run to apply.")
				return guidanceErr
			}
			_, _ = fmt.Fprintln(out, "\nRestart your agent, then ask it to use GraphLume.")
			if noRules || !withRules {
				_, _ = fmt.Fprintln(out, "Tip: add guidance so your agent reaches for GraphLume instead of grepping: graphlume install --rules")
			}
			return guidanceErr
```

- [ ] **Step 4: Clean side.** In `internal/cli/clean.go`, replace the Task 1 `cleanProjectGuidance`, `cleanOne` and `stripGuidance` with:

```go
func cleanProjectGuidance(root string, dryRun bool) ([]string, error) {
	t, err := instrfile.OpenTree(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = t.Close() }()
	return cleanGuidanceIn(t, dryRun)
}

// cleanGuidanceIn takes GraphLume's blocks out of every instruction file. Like
// install, it never stops at one file.
func cleanGuidanceIn(s guidanceStore, dryRun bool) ([]string, error) {
	var actions, failed []string
	for _, tg := range guidanceTargets(true, true) {
		act, err := cleanOne(s, tg.rel, dryRun)
		if err != nil {
			actions = append(actions, fmt.Sprintf("Could not clean %s: %v", tg.rel, err))
			failed = append(failed, tg.rel)
			continue
		}
		if act != "" {
			actions = append(actions, act)
		}
	}
	return actions, guidanceFailed("removed from", failed)
}

func cleanOne(s guidanceStore, rel string, dryRun bool) (string, error) {
	f, err := s.Read(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if r, ok := instrfile.IsRefusal(err); ok {
		if r.Reason == instrfile.ReasonDirectory {
			return "", nil
		}
		return skipAction(r), nil
	}
	if err != nil {
		return "", err
	}
	cleaned, removed, created := stripGuidance(f.Data, ownedHeader(rel))
	if !removed {
		return "", nil
	}
	var werr error
	switch {
	case dryRun:
		werr = s.Writable(f)
	case created:
		werr = s.Remove(f)
	default:
		werr = s.Write(f, cleaned)
	}
	if r, ok := instrfile.IsRefusal(werr); ok {
		return skipAction(r), nil
	}
	if werr != nil {
		return "", werr
	}
	if created {
		return fmt.Sprintf("Removed %s (contained only GraphLume guidance)", rel), nil
	}
	return fmt.Sprintf("Removed GraphLume guidance block from %s", rel), nil
}

// stripGuidance removes both GraphLume blocks, restoring the bytes that were
// there before install. created says GraphLume created the file and only its
// own front matter, if any, is left, so the file itself can go.
func stripGuidance(content []byte, header string) (out []byte, removed, created bool) {
	out, a := instrfile.Strip(content, guidanceBlock)
	out, c := instrfile.Strip(out, cliBlock)
	removed = a.Removed+c.Removed > 0
	return out, removed, (a.Created || c.Created) && (len(out) == 0 || string(out) == header)
}
```

In `cleanCurrentProject`:
- Replace `guidanceActions, _ := cleanProjectGuidance(root, dryRun)` (line 394) with `guidanceActions, guidanceErr := cleanProjectGuidance(root, dryRun)`.
- Change the final `return actions, nil` (line 428) to `return actions, guidanceErr`.

In `RunE`, replace lines 176-191 so the actions are printed before an error is returned:

```go
				projActions, err := cleanCurrentProject(root, home, hooks || all || isDefaultProjectClean, dryRun)
				if len(projActions) > 0 {
					verb := "Cleaned"
					if dryRun {
						verb = "Would clean"
					}
					_, _ = fmt.Fprintf(out, "✓ %s project repository (%s):\n", verb, root)
					for _, act := range projActions {
						_, _ = fmt.Fprintf(out, "    - %s\n", act)
					}
				} else if isDefaultProjectClean && err == nil {
					_, _ = fmt.Fprintf(out, "• Project %s is already clean (no .graphlume/ or git hooks found).\n", root)
				}
				if err != nil {
					return fmt.Errorf("clean project %s: %w", root, err)
				}
```

- [ ] **Step 5: init and setup.**

In `internal/cli/init.go`, replace lines 236-243 with the code below. Then change the final `return semanticErr` to the second snippet.

```go
			var guidanceErr error
			if withRules {
				var said strings.Builder
				guidanceErr = injectAgentGuidanceTo(&said, cfg.RepoRoot, false, false)
				if line := guidanceSummary(said.String()); line != "" {
					if guidanceErr != nil || guidanceNeedsAttention(said.String()) {
						ui.Warn("%s", line)
					} else {
						ui.Success("%s", line)
					}
				}
			}
```

```go
			if semanticErr != nil {
				return semanticErr
			}
			return guidanceErr
```

In `internal/cli/setup.go`, replace lines 123-130 with the code below. Then:
- Wrap the `return emitJSON(out, map[string]any{…})` at line 161 as `if err := emitJSON(out, map[string]any{…}); err != nil { return err }`, followed by `return guidanceErr`. The map literal stays unchanged.
- Change the final `return nil` (line 218) to `return guidanceErr`.

```go
	rulesInjected := false
	var guidanceErr error
	if !opts.noRules {
		guidanceErr = injectAgentGuidance(cmd, cfg.RepoRoot, opts.dryRun, false)
		rulesInjected = guidanceErr == nil
	}
```

- [ ] **Step 6: Run and see it pass.**

Run: `nice -n 10 go test -race -count=1 -p 2 -run 'Guidance|Clean|Inject|Install|Init|Setup|OldGuidance|NoEndMarker|FirstRun|Summary' ./internal/cli/`

Expected: PASS. That includes `TestInjectAgentGuidance` (no rules directory exists there, so nothing new is created) and the existing `guidanceSummary` table in firstrun_test.go:367, whose lines contain no skip or failure.

- [ ] **Step 7: Commit.**

```bash
git add internal/cli/install.go internal/cli/clean.go internal/cli/init.go internal/cli/setup.go internal/cli/guidance_layout_test.go
git commit -m "Write guidance into rules directories and finish every file before failing"
```

---

## Task 4: Bounded, link-blind discovery; clean finds every layout (D7)

**Files:**
- Create: `internal/instrfile/discover.go`, `internal/instrfile/discover_test.go`
- Modify: `internal/instrfile/tree.go` (add `FS`)
- Modify: `internal/cli/install.go` (`guidanceStore` gains `FS`)
- Modify: `internal/cli/clean.go` (`cleanGuidanceIn` iterates `Discover`)
- Test: `internal/cli/guidance_discovery_test.go`

- [ ] **Step 1: Write the failing test.** Create `internal/cli/guidance_discovery_test.go`:

```go
package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCleanFindsGuidanceInEveryLayout(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		".cursor/rules/team.mdc":                 "---\nalwaysApply: true\n---\n# team\n",
		".github/instructions/go.instructions.md": "# go\n",
		".roo/rules/a.md":                        "# roo\n",
		".clinerules/b.md":                       "# cline\n",
		"svc/api/CLAUDE.md":                      "# api\n",
	}
	for rel, s := range files {
		putFile(t, filepath.Join(root, rel), s+"\n\n"+agentGuidance) // pasted by an older version
	}
	if _, err := cleanProjectGuidance(root, false); err != nil {
		t.Fatal(err)
	}
	for rel, s := range files {
		if got := readFileT(t, filepath.Join(root, rel)); strings.Contains(got, agentGuidanceOpen) || got != s {
			t.Errorf("%s after clean: %q, want %q", rel, got, s)
		}
	}
}
```

- [ ] **Step 2: Run it and watch it fail.**

Run: `nice -n 10 go test -count=1 -p 2 -run TestCleanFindsGuidanceInEveryLayout ./internal/cli/`

Expected: FAIL. Each of the five files still contains `<!-- graphlume:guidance -->`.

- [ ] **Step 3: Implement `internal/instrfile/discover.go`.**

```go
package instrfile

import (
	"io/fs"
	"path"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kind says how a discovered file was found.
type Kind string

const (
	KindRoot   Kind = "root"   // a known file name at the project root
	KindRules  Kind = "rules"  // a rule file in a known rules directory
	KindNested Kind = "nested" // CLAUDE.md, AGENTS.md or GEMINI.md below the root
)

// Entry is one instruction file. When Refused is set, the file is not read: it
// is a link, a link to a directory, not a regular file, or oversized.
type Entry struct {
	Rel     string
	Kind    Kind
	Size    int64
	Refused Reason
	// LinkTarget is where a relative link inside the project points, cleaned;
	// "" for anything else.
	LinkTarget string
}

// Limits bound how much of a repository discovery looks at.
type Limits struct {
	MaxFiles int // entries returned
	MaxDirs  int // directories listed
	MaxDepth int // directory levels below the root searched for nested files
}

// DefaultLimits keep discovery well under a second on any repository.
var DefaultLimits = Limits{MaxFiles: 64, MaxDirs: 4096, MaxDepth: 6}

// Discovery is what Discover found. Truncated means a file or directory limit
// was reached and anything beyond it was not looked for.
type Discovery struct {
	Entries   []Entry
	Truncated bool
}

// RootFiles are the instruction files agents read at the project root.
var RootFiles = []string{
	"AGENTS.md", "CLAUDE.md", "CLAUDE.local.md", "GEMINI.md", "QWEN.md", "CODEBUDDY.md", "WARP.md",
	"CONVENTIONS.md", ".cursorrules", ".windsurfrules", ".clinerules", ".roorules",
	".github/copilot-instructions.md",
}

// RulesDirs are directories whose files are rules, each with its rule-file suffix.
var RulesDirs = []struct{ Dir, Suffix string }{
	{".cursor/rules", ".mdc"},
	{".github/instructions", ".instructions.md"},
	{".clinerules", ".md"},
	{".roo/rules", ".md"},
}

var nestedNames = map[string]bool{"CLAUDE.md": true, "AGENTS.md": true, "GEMINI.md": true}

// skippedDirs are never searched for nested files. Hidden directories are
// skipped too; the rules directories above are read by name.
var skippedDirs = map[string]bool{
	"node_modules": true, "vendor": true, "third_party": true, "dist": true, "build": true,
	"target": true, "out": true, "__pycache__": true, "venv": true,
}

// Discover lists the instruction files in fsys. It never follows a link: a
// linked file is reported Refused, and a linked directory is not entered. The
// result is sorted by path and depends only on fsys and lim. fsys should
// implement fs.ReadLinkFS (os.Root.FS, os.DirFS and fstest.MapFS do), or
// links cannot be told apart.
func Discover(fsys fs.FS, lim Limits) Discovery {
	d := &discoverer{fsys: fsys, lim: lim, seen: map[string]bool{}}
	// Rules directories first: a linked .clinerules is then reported as a
	// linked directory, not as a linked file under the same name.
	for _, rd := range RulesDirs {
		d.rulesDir(rd.Dir, rd.Suffix)
	}
	for _, rel := range RootFiles {
		d.addPath(rel, KindRoot)
	}
	d.nested()
	sort.Slice(d.out.Entries, func(i, j int) bool { return d.out.Entries[i].Rel < d.out.Entries[j].Rel })
	return d.out
}

// Covered reports whether e is a link to another file in the same discovery,
// which is read and written under its own name.
func (d Discovery) Covered(e Entry) bool {
	if e.Refused != ReasonSymlink || e.LinkTarget == "" {
		return false
	}
	for _, o := range d.Entries {
		if o.Rel == e.LinkTarget && o.Refused == "" {
			return true
		}
	}
	return false
}

type discoverer struct {
	fsys fs.FS
	lim  Limits
	seen map[string]bool
	dirs int
	out  Discovery
}

func (d *discoverer) full() bool {
	if len(d.out.Entries) >= d.lim.MaxFiles {
		d.out.Truncated = true
		return true
	}
	return false
}

func (d *discoverer) addPath(rel string, kind Kind) {
	if d.seen[rel] || d.full() || !d.realParents(rel) {
		return
	}
	fi, err := fs.Lstat(d.fsys, rel)
	if err != nil || fi.IsDir() {
		return
	}
	d.add(rel, kind, fi)
}

func (d *discoverer) add(rel string, kind Kind, fi fs.FileInfo) {
	e := Entry{Rel: rel, Kind: kind, Size: fi.Size()}
	switch mode := fi.Mode(); {
	case mode&fs.ModeSymlink != 0:
		e.Refused, e.Size = ReasonSymlink, 0
		if dest, err := fs.ReadLink(d.fsys, rel); err == nil && !path.IsAbs(dest) && !strings.ContainsAny(dest, `\:`) {
			if j := path.Join(path.Dir(rel), dest); j != ".." && !strings.HasPrefix(j, "../") {
				e.LinkTarget = j
			}
		}
	case !mode.IsRegular():
		e.Refused = ReasonIrregular
	case fi.Size() > MaxFileBytes:
		e.Refused = ReasonOversized
	}
	d.seen[rel] = true
	d.out.Entries = append(d.out.Entries, e)
}

func (d *discoverer) realParents(rel string) bool {
	for dir := path.Dir(rel); dir != "."; dir = path.Dir(dir) {
		fi, err := fs.Lstat(d.fsys, dir)
		if err != nil || !fi.IsDir() || fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return false
		}
	}
	return true
}

func (d *discoverer) rulesDir(dir, suffix string) {
	if d.full() || !d.realParents(dir) {
		return
	}
	fi, err := fs.Lstat(d.fsys, dir)
	if err != nil {
		return
	}
	if fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		if !d.seen[dir] {
			d.seen[dir] = true
			d.out.Entries = append(d.out.Entries, Entry{Rel: dir, Kind: KindRules, Refused: ReasonLinkedDir})
		}
		return
	}
	if !fi.IsDir() || d.dirs >= d.lim.MaxDirs {
		return
	}
	entries, err := fs.ReadDir(d.fsys, dir)
	d.dirs++
	if err != nil {
		return
	}
	for _, de := range entries {
		rel := dir + "/" + de.Name()
		if !strings.HasSuffix(de.Name(), suffix) || de.IsDir() || d.seen[rel] {
			continue
		}
		if d.full() {
			return
		}
		if info, err := de.Info(); err == nil {
			d.add(rel, KindRules, info)
		}
	}
}

// nested walks breadth-first, so a limit cuts the deepest directories first.
func (d *discoverer) nested() {
	type item struct {
		dir   string
		depth int
	}
	queue := []item{{".", 0}}
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		if d.dirs >= d.lim.MaxDirs {
			d.out.Truncated = true
			return
		}
		entries, err := fs.ReadDir(d.fsys, it.dir)
		d.dirs++
		if err != nil {
			continue
		}
		for _, de := range entries {
			name := de.Name()
			rel := name
			if it.dir != "." {
				rel = it.dir + "/" + name
			}
			linked := de.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0
			switch {
			case de.IsDir() && !linked:
				if it.depth < d.lim.MaxDepth && !skippedDirs[name] && !strings.HasPrefix(name, ".") {
					queue = append(queue, item{rel, it.depth + 1})
				}
			case it.dir != "." && nestedNames[name] && !d.seen[rel]:
				if d.full() {
					return
				}
				if info, err := de.Info(); err == nil {
					d.add(rel, KindNested, info)
				}
			}
		}
	}
}

// DisplayPath makes a repository path safe to print: control characters become
// '?', and it is cut to 160 bytes on a character boundary.
func DisplayPath(rel string) string {
	s := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, rel)
	if len(s) <= 160 {
		return s
	}
	cut := 160
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
```

Add to `internal/instrfile/tree.go`:

```go
// FS is the tree as a file system whose listings and Lstat do not follow links.
func (t *Tree) FS() fs.ReadLinkFS { return t.root.FS().(fs.ReadLinkFS) }
```

- [ ] **Step 4: Clean iterates discovery.**
  - Add `FS() fs.ReadLinkFS` to `guidanceStore` in `internal/cli/install.go`.
  - In `internal/cli/clean.go`, replace `cleanGuidanceIn` with the code below.

```go
// cleanGuidanceIn takes GraphLume's blocks out of every instruction file
// discovery finds, rules directories and nested files included. Like install,
// it never stops at one file.
func cleanGuidanceIn(s guidanceStore, dryRun bool) ([]string, error) {
	var actions, failed []string
	d := instrfile.Discover(s.FS(), instrfile.DefaultLimits)
	for _, e := range d.Entries {
		rel := instrfile.DisplayPath(e.Rel)
		if e.Refused != "" {
			if !d.Covered(e) {
				actions = append(actions, skipAction(&instrfile.Refusal{Rel: rel, Reason: e.Refused}))
			}
			continue
		}
		act, err := cleanOne(s, e.Rel, dryRun)
		if err != nil {
			actions = append(actions, fmt.Sprintf("Could not clean %s: %v", rel, err))
			failed = append(failed, rel)
			continue
		}
		if act != "" {
			actions = append(actions, act)
		}
	}
	if d.Truncated {
		actions = append(actions, "Stopped looking for instruction files at the discovery limit; files beyond it were not cleaned")
	}
	return actions, guidanceFailed("removed from", failed)
}
```

- [ ] **Step 5: Write the discovery tests, `internal/instrfile/discover_test.go`.**

```go
package instrfile

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"
)

func rels(d Discovery) map[string]Reason {
	m := map[string]Reason{}
	for _, e := range d.Entries {
		m[e.Rel] = e.Refused
	}
	return m
}

func TestDiscoverFindsEveryLayout(t *testing.T) {
	x := &fstest.MapFile{Data: []byte("x")}
	fsys := fstest.MapFS{
		"CLAUDE.md":                               x,
		".github/copilot-instructions.md":         x,
		".github/instructions/go.instructions.md": x,
		".github/instructions/README.md":          x,
		".cursor/rules/team.mdc":                  x,
		".clinerules/a.md":                        x,
		".roo/rules/b.md":                         x,
		"svc/api/CLAUDE.md":                       x,
		"node_modules/pkg/CLAUDE.md":              x,
		".hidden/AGENTS.md":                       x,
		"big/AGENTS.md":                           {Data: make([]byte, MaxFileBytes+1)},
		"GEMINI.md":                               {Data: []byte("CLAUDE.md"), Mode: fs.ModeSymlink},
		"linked":                                  {Data: []byte("svc"), Mode: fs.ModeSymlink},
	}
	got := rels(Discover(fsys, DefaultLimits))
	want := map[string]Reason{
		"CLAUDE.md": "", ".github/copilot-instructions.md": "", ".github/instructions/go.instructions.md": "",
		".cursor/rules/team.mdc": "", ".clinerules/a.md": "", ".roo/rules/b.md": "", "svc/api/CLAUDE.md": "",
		"big/AGENTS.md": ReasonOversized, "GEMINI.md": ReasonSymlink,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Discover:\n got %v\nwant %v", got, want)
	}
	d := Discover(fsys, DefaultLimits)
	for _, e := range d.Entries {
		if e.Rel == "GEMINI.md" && !d.Covered(e) {
			t.Error("a link to CLAUDE.md is not reported as covered")
		}
	}
	if !reflect.DeepEqual(d, Discover(fsys, DefaultLimits)) {
		t.Error("Discover is not deterministic")
	}
}

func TestDiscoverStopsAtItsLimits(t *testing.T) {
	fsys := fstest.MapFS{}
	for i := range 40 {
		fsys[fmt.Sprintf("d%02d/CLAUDE.md", i)] = &fstest.MapFile{Data: []byte("x")}
	}
	fsys["a/b/c/d/e/f/g/h/CLAUDE.md"] = &fstest.MapFile{Data: []byte("x")}

	if d := Discover(fsys, Limits{MaxFiles: 5, MaxDirs: 1000, MaxDepth: 6}); len(d.Entries) != 5 || !d.Truncated {
		t.Errorf("MaxFiles: %d entries, truncated=%v", len(d.Entries), d.Truncated)
	}
	if d := Discover(fsys, Limits{MaxFiles: 64, MaxDirs: 10, MaxDepth: 6}); len(d.Entries) >= 40 || !d.Truncated {
		t.Errorf("MaxDirs: %d entries, truncated=%v", len(d.Entries), d.Truncated)
	}
	if _, found := rels(Discover(fsys, Limits{MaxFiles: 64, MaxDirs: 1000, MaxDepth: 3}))["a/b/c/d/e/f/g/h/CLAUDE.md"]; found {
		t.Error("MaxDepth was not honoured")
	}
}

func TestDiscoverDoesNotEnterARealLinkedDirectory(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	_ = os.WriteFile(filepath.Join(out, "CLAUDE.md"), []byte("x"), 0o600)
	symlinkOrFatal(t, out, filepath.Join(dir, "linked"))
	symlinkOrFatal(t, out, filepath.Join(dir, ".clinerules"))
	got := rels(Discover(openTree(t, dir).FS(), DefaultLimits))
	if _, found := got["linked/CLAUDE.md"]; found {
		t.Error("discovery followed a linked directory")
	}
	if got[".clinerules"] != ReasonLinkedDir {
		t.Errorf("a linked rules directory is not reported: %v", got)
	}
}

func BenchmarkDiscover(b *testing.B) {
	dir := b.TempDir()
	for i := range 64 {
		for j := range 64 {
			p := filepath.Join(dir, fmt.Sprintf("p%02d", i), fmt.Sprintf("m%02d", j))
			if err := os.MkdirAll(p, 0o750); err != nil {
				b.Fatal(err)
			}
			if j == 0 {
				_ = os.WriteFile(filepath.Join(p, "CLAUDE.md"), []byte("x"), 0o600)
			}
		}
	}
	tr, err := OpenTree(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = tr.Close() }()
	b.ResetTimer()
	for b.Loop() {
		Discover(tr.FS(), DefaultLimits)
	}
}
```

- [ ] **Step 6: Run and see it pass.**

Run: `nice -n 10 go test -race -count=1 -p 2 ./internal/instrfile/ && nice -n 10 go test -race -count=1 -p 2 -run 'Guidance|Clean' ./internal/cli/`

Expected: PASS.

- [ ] **Step 7: Commit.**

```bash
git add internal/instrfile internal/cli/install.go internal/cli/clean.go internal/cli/guidance_discovery_test.go
git commit -m "Discover instruction files in rules directories and subtrees, bounded and link-blind"
```

---

## Task 5: Clean removes project MCP configs that held only GraphLume (D3b)

**Files:**
- Modify: `internal/cli/clean.go:408-427` (`cleanCurrentProject` step 5); add `heldOnlyServers` and `continueFileIsOurs`; imports `encoding/json` and `gopkg.in/yaml.v3`
- Test: `internal/cli/clean_configs_test.go`

- [ ] **Step 1: Write the failing test.**

```go
package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCleanRemovesProjectConfigsInstallCreated(t *testing.T) {
	home := isolateHome(t)
	root := t.TempDir()
	spec := agentServerSpec{Name: agentMCPName, Command: "graphlume", Args: []string{"serve"}}
	if _, err := installClients(home, root, spec, true, false, true, nil); err != nil {
		t.Fatal(err)
	}
	created := []string{".mcp.json", ".cursor/mcp.json", ".vscode/mcp.json", ".continue/mcpServers/graphlume.yaml"}
	for _, rel := range created {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Fatalf("install did not create %s: %v", rel, err)
		}
	}
	if _, err := cleanCurrentProject(root, home, false, false); err != nil {
		t.Fatal(err)
	}
	for _, rel := range created {
		if _, err := os.Stat(filepath.Join(root, rel)); err == nil {
			t.Errorf("clean left %s behind", rel)
		}
	}
}

func TestCleanKeepsAProjectConfigWithOtherServers(t *testing.T) {
	home := isolateHome(t)
	root := t.TempDir()
	putFile(t, filepath.Join(root, ".mcp.json"),
		`{"mcpServers":{"other":{"command":"other"},"graphlume":{"command":"graphlume"}}}`)
	if _, err := cleanCurrentProject(root, home, false, false); err != nil {
		t.Fatal(err)
	}
	got := readFileT(t, filepath.Join(root, ".mcp.json"))
	if !strings.Contains(got, `"other"`) || strings.Contains(got, `"graphlume"`) {
		t.Errorf(".mcp.json after clean:\n%s", got)
	}
}
```

- [ ] **Step 2: Run them and watch them fail.**

Run: `nice -n 10 go test -count=1 -p 2 -run 'TestCleanRemovesProjectConfigsInstallCreated|TestCleanKeepsAProjectConfigWithOtherServers' ./internal/cli/`

Expected: FAIL. The output reports `clean left .mcp.json behind`, `.cursor/mcp.json`, `.vscode/mcp.json` and `.continue/mcpServers/graphlume.yaml`.

- [ ] **Step 3: Implement.** Replace step 5 of `cleanCurrentProject` (lines 408-427):

```go
	// 5. Project-scoped MCP configs. A file install created holds nothing but
	// GraphLume's entry, so it goes; a file with other servers keeps them. A
	// link is left alone, as for instruction files.
	for _, c := range mcpClients(home, root) {
		if !isProjectScoped(c, root) {
			continue
		}
		fi, err := os.Lstat(c.Path)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(c.Path)
		if err != nil {
			continue
		}
		remove := c.Format == fmtContinueYAML && continueFileIsOurs(data)
		var unmerged []byte
		if !remove {
			var removed bool
			unmerged, removed, err = unmergeClientConfig(c, data, agentMCPName)
			if err != nil || !removed {
				continue
			}
			remove = c.Format == fmtJSONMap && heldOnlyServers(unmerged, c.Key)
		}
		if remove {
			if !dryRun {
				if err := os.Remove(c.Path); err != nil {
					return actions, fmt.Errorf("remove %s: %w", c.Path, err)
				}
			}
			actions = append(actions, fmt.Sprintf("Removed %s (it held only GraphLume's registration)", c.Path))
			continue
		}
		if !dryRun {
			if err := writeFileAtomic(c.Path, unmerged); err != nil {
				return actions, fmt.Errorf("write %s: %w", c.Path, err)
			}
		}
		actions = append(actions, fmt.Sprintf("Removed MCP registration from %s", c.Path))
	}
	return actions, guidanceErr
```

```go
// heldOnlyServers reports whether a JSON client config, with GraphLume's entry
// already removed, is nothing but the empty server map install creates.
func heldOnlyServers(doc []byte, key string) bool {
	var top map[string]json.RawMessage
	if json.Unmarshal(doc, &top) != nil || len(top) != 1 {
		return false
	}
	var servers map[string]json.RawMessage
	return json.Unmarshal(top[key], &servers) == nil && len(servers) == 0
}

// continueFileIsOurs reports whether a Continue server file is the one install
// writes (continueYAML): GraphLume's name and its one server.
func continueFileIsOurs(data []byte) bool {
	var doc struct {
		Name       string `yaml:"name"`
		MCPServers []struct {
			Name string `yaml:"name"`
		} `yaml:"mcpServers"`
	}
	if yaml.Unmarshal(data, &doc) != nil {
		return false
	}
	return doc.Name == "GraphLume" && len(doc.MCPServers) == 1 && doc.MCPServers[0].Name == agentMCPName
}
```

- [ ] **Step 4: Run and see it pass.**

Run: `nice -n 10 go test -race -count=1 -p 2 -run 'Clean|Unmerge|ProjectScoped' ./internal/cli/`

Expected: PASS.

- [ ] **Step 5: Commit.**

```bash
git add internal/cli/clean.go internal/cli/clean_configs_test.go
git commit -m "Remove project MCP configs that held only the GraphLume registration"
```

---

## Task 6: `agent --check` and `agent --write` on the safe layer (D8, D1 for --write)

**Files:**
- Create: `internal/cli/guidance_report.go`
- Modify: `internal/cli/agentsetup.go`:
  - `:110-128` delete `maxGuidanceScanBytes`'s guidance comment and `agentMemoryFiles`; keep the constant for `mcpJSONNames`
  - `:155-163` Long help
  - `:278-280` print step 2
  - `:328-365` `runAgentWrite`
  - `:564-584` guidance check
  - `:601-635` delete `guidanceFiles` and `fileHasMarker`
- Modify: `internal/cli/agentsetup_test.go:213` (`">>"` becomes `"init --rules"`) and `:276` (remedy string)
- Test: `internal/cli/guidance_check_test.go`

- [ ] **Step 1: Write the failing tests.**

```go
package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func agentChecks(t *testing.T, root string) map[string]check {
	t.Helper()
	out, err := runAgent(t, root, "--check", "--json")
	if err != nil {
		t.Fatalf("agent --check: %v\n%s", err, out)
	}
	var doc struct {
		Checks []check `json:"checks"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	m := map[string]check{}
	for _, c := range doc.Checks {
		m[c.Name] = c
	}
	return m
}

func TestAgentCheckReportsAnOversizedInstructionFile(t *testing.T) {
	root := isolate(t)
	putFile(t, filepath.Join(root, "CLAUDE.md"), strings.Repeat("filler line\n", 300<<10/12+1)+agentGuidance)
	g := agentChecks(t, root)["guidance"]
	if !strings.Contains(g.Detail, "CLAUDE.md (oversized") {
		t.Errorf("guidance detail %q does not name the oversized file", g.Detail)
	}
	if strings.Contains(g.Remedy, ">>") {
		t.Errorf("remedy %q appends to a file --check cannot read", g.Remedy)
	}
}

func TestAgentCheckSeesAStaleBlock(t *testing.T) {
	root := isolate(t)
	old := agentGuidanceOpen + "\n## GraphLume\n- advice this version no longer gives\n" + agentGuidanceClose + "\n"
	putFile(t, filepath.Join(root, "AGENTS.md"), old)
	c, ok := agentChecks(t, root)["guidance (stale)"]
	if !ok || c.Status != "warn" || !strings.Contains(c.Detail, "AGENTS.md") || c.Remedy != "graphlume init --rules" {
		t.Errorf("stale block not reported: %+v", c)
	}
}

func TestAgentWriteForceNeverWritesThroughASymlink(t *testing.T) {
	root := isolate(t)
	outside := filepath.Join(t.TempDir(), "victim.md")
	putFile(t, outside, "# victim\n")
	link := filepath.Join(root, "CLAUDE.md")
	symlinkOrFatal(t, outside, link)
	if out, err := runAgent(t, root, "--write", link, "--force"); err == nil {
		t.Fatalf("--write --force wrote through a symlink:\n%s", out)
	}
	if got := readFileT(t, outside); got != "# victim\n" {
		t.Errorf("the link's target changed:\n%s", got)
	}
	if fi, _ := os.Lstat(link); fi == nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced")
	}
}
```

- [ ] **Step 2: Run them and watch them fail.**

Run: `nice -n 10 go test -count=1 -p 2 -run 'TestAgentCheckReportsAnOversizedInstructionFile|TestAgentCheckSeesAStaleBlock|TestAgentWriteForceNeverWritesThroughASymlink' ./internal/cli/`

Expected: FAIL.
- `guidance detail "not found in CLAUDE.md or AGENTS.md" does not name the oversized file`.
- `stale block not reported: {Name: Status: …}`.
- `--write --force wrote through a symlink`.

- [ ] **Step 3: Implement `internal/cli/guidance_report.go`.**

```go
package cli

import (
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/instrfile"
)

// guidanceState is what the project's instruction files say about GraphLume's
// guidance, read without following a link or past instrfile.MaxFileBytes.
type guidanceState struct {
	Current      []string
	Stale        []string
	Unterminated []string
	Skipped      []string // "CLAUDE.md (symlink)"
	Truncated    bool
}

// readGuidance reads every instruction file discovery finds. Only a project
// directory that cannot be opened is an error; an unreadable file is listed
// under Skipped.
func readGuidance(root string) (guidanceState, error) {
	t, err := instrfile.OpenTree(root)
	if err != nil {
		return guidanceState{}, err
	}
	defer func() { _ = t.Close() }()

	var st guidanceState
	d := instrfile.Discover(t.FS(), instrfile.DefaultLimits)
	st.Truncated = d.Truncated
	for _, e := range d.Entries {
		rel := instrfile.DisplayPath(e.Rel)
		switch {
		case d.Covered(e):
			continue
		case e.Refused == instrfile.ReasonOversized:
			st.Skipped = append(st.Skipped, fmt.Sprintf("%s (oversized: %s, limit %s)",
				rel, humanBytes(e.Size), humanBytes(instrfile.MaxFileBytes)))
			continue
		case e.Refused != "":
			st.Skipped = append(st.Skipped, fmt.Sprintf("%s (%s)", rel, e.Refused))
			continue
		}
		f, err := t.Read(e.Rel)
		if r, ok := instrfile.IsRefusal(err); ok {
			st.Skipped = append(st.Skipped, fmt.Sprintf("%s (%s)", rel, r.Reason))
			continue
		}
		if err != nil {
			st.Skipped = append(st.Skipped, fmt.Sprintf("%s (unreadable: %v)", rel, err))
			continue
		}
		switch instrfile.Inspect(f.Data, guidanceBlock) {
		case instrfile.StateCurrent:
			st.Current = append(st.Current, rel)
		case instrfile.StateStale:
			st.Stale = append(st.Stale, rel)
		case instrfile.StateUnterminated:
			st.Unterminated = append(st.Unterminated, rel)
		}
	}
	return st, nil
}

// checks turns the state into report lines. agentCheck is `agent --check`,
// which is about wiring: no guidance anywhere, or files it could not read,
// are warnings there. doctor reports them as ok with the detail. A project
// that never asked for guidance is not unhealthy, and doctor must not push it
// into a warning exit code.
func (s guidanceState) checks(agentCheck bool) []check {
	var out []check
	switch {
	case len(s.Current) > 0:
		out = append(out, check{Name: "guidance", Status: "ok", Detail: "present in " + strings.Join(s.Current, ", ")})
	case agentCheck:
		c := check{Name: "guidance", Status: "warn",
			Detail: "not found in any instruction file GraphLume could read",
			Impact: "the agent has the tools but no rule telling it when to use them, so it will keep grepping",
			Remedy: "graphlume init --rules"}
		if len(s.Skipped) > 0 {
			c.Detail += "; not read: " + strings.Join(s.Skipped, ", ")
		}
		out = append(out, c)
	default:
		out = append(out, check{Name: "guidance", Status: "ok",
			Detail: "no instruction file carries GraphLume guidance (optional: graphlume init --rules)"})
	}
	if len(s.Stale) > 0 {
		out = append(out, check{Name: "guidance (stale)", Status: "warn",
			Detail: "an older GraphLume block in " + strings.Join(s.Stale, ", "),
			Impact: "agents follow instructions this version no longer gives",
			Remedy: "graphlume init --rules"})
	}
	if len(s.Unterminated) > 0 {
		out = append(out, check{Name: "guidance (unterminated)", Status: "warn",
			Detail: "a GraphLume block with no end marker in " + strings.Join(s.Unterminated, ", "),
			Impact: "GraphLume will neither update nor remove it",
			Remedy: "restore the line " + agentGuidanceClose + " after the block, or delete the block"})
	}
	if len(s.Skipped) > 0 {
		status := "ok"
		if agentCheck {
			status = "warn"
		}
		out = append(out, check{Name: "guidance (not read)", Status: status,
			Detail:   fmt.Sprintf("%d instruction file(s) GraphLume will not read or write", len(s.Skipped)),
			Examples: s.Skipped,
			Impact:   "what these files tell agents is not checked here, and GraphLume never adds its block to them",
			Remedy:   "nothing, if that is intended; otherwise make the file a regular file under 256 KiB"})
	}
	if s.Truncated {
		out = append(out, check{Name: "guidance (limit)", Status: "ok",
			Detail: fmt.Sprintf("stopped after %d instruction files or %d directories; the rest were not read",
				instrfile.DefaultLimits.MaxFiles, instrfile.DefaultLimits.MaxDirs)})
	}
	return out
}
```

- [ ] **Step 4: Wire it into `agent`.**

In `agentWiringChecks`, replace the block from `// Guidance in project memory.` through its `}` (lines 564-584) with:

```go
	// Guidance in instruction files.
	gs, err := readGuidance(root)
	if err != nil {
		return nil, err
	}
	out = append(out, gs.checks(true)...)
```

- Delete `guidanceFiles` and `fileHasMarker` (lines 601-635) and `agentMemoryFiles` (lines 121-128).
- Re-word the `maxGuidanceScanBytes` comment (lines 110-119) to say it bounds how much of `.mcp.json` is decoded, which is now its only use.

Replace `runAgentWrite` (lines 328-365) with the code below and add the `io/fs` and `instrfile` imports:

```go
func runAgentWrite(cmd *cobra.Command, path string, force bool) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("agent: resolve %s: %w", path, err)
	}
	dir, name := filepath.Split(abs)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("agent: create %s: %w", dir, err)
	}
	t, err := instrfile.OpenTree(dir)
	if err != nil {
		return fmt.Errorf("agent: %w", err)
	}
	defer func() { _ = t.Close() }()

	// NEVER SILENTLY, and never through a link: a refused file is reported
	// whatever --force says.
	f, err := t.Read(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := t.Create(name, []byte(agentGuidance)); err != nil {
			return fmt.Errorf("agent: write %s: %w", path, err)
		}
	case err != nil:
		if _, ok := instrfile.IsRefusal(err); ok {
			return fmt.Errorf("agent: will not replace %w", err)
		}
		return fmt.Errorf("agent: inspect %s: %w", path, err)
	case !force:
		return fmt.Errorf("%s already exists and GraphLume will not overwrite it — "+
			"add the guidance to this project's instruction files with 'graphlume init --rules', "+
			"or pass --force to replace it", path)
	default:
		if err := t.Writable(f); err != nil {
			return fmt.Errorf("agent: will not replace %w", err)
		}
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "replacing %s — its previous contents are discarded\n", path)
		if err := t.Write(f, []byte(agentGuidance)); err != nil {
			return fmt.Errorf("agent: write %s: %w", path, err)
		}
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "wrote %s (%d bytes)\n", path, len(agentGuidance))
	return nil
}
```

Long help, lines 161-163, become:

```text
To add the guidance to AGENTS.md and the instruction files this project
already has, in place and idempotently:

    graphlume init --rules

It skips, and names, any file that is a link, write-protected or over 256 KiB.
--guidance prints the block alone for anything else.
```

In `runAgentPrint`, lines 278-280 become:

```go
	_, _ = fmt.Fprintf(out, "2. Give the agent the guidance below — this is the part that decides\n")
	_, _ = fmt.Fprintf(out, "   whether it uses the index or greps anyway. Add it to the project's instruction files:\n\n")
	_, _ = fmt.Fprintf(out, "     graphlume init --rules\n\n")
```

In `agentsetup_test.go`:
- Line 213: `!strings.Contains(err.Error(), ">>")` becomes `!strings.Contains(err.Error(), "init --rules")`.
- Line 276: the expected remedy `"graphlume agent --guidance >> CLAUDE.md"` becomes `"graphlume init --rules"`.

Both are deliberate contract changes, not weakened assertions: the old remedy is the D8 bug.

- [ ] **Step 5: Run and see it pass.**

Run: `nice -n 10 go test -race -count=1 -p 2 -run 'Agent|Guidance' ./internal/cli/`

Expected: PASS. That includes `TestAgentCheckSeesWiring` (CLAUDE.md with a current legacy block is `ok`) and `TestAgentGuidanceMatchesSkill` (the canonical block is unchanged).

- [ ] **Step 6: Commit.**

```bash
git add internal/cli/guidance_report.go internal/cli/agentsetup.go internal/cli/agentsetup_test.go internal/cli/guidance_check_test.go
git commit -m "Report guidance per instruction file in agent --check and write --write safely"
```

---

## Task 7: Conflict advisory, redacted and untrusted (D9 conflicts, D10)

**Files:**
- Create: `internal/instrfile/conflict.go`, `internal/instrfile/conflict_test.go`, `internal/instrfile/imports_test.go`
- Modify: `internal/cli/guidance_report.go` (collect and report conflicts)
- Test: `internal/cli/guidance_check_test.go` (append)

- [ ] **Step 1: Write the failing test.** Append to `internal/cli/guidance_check_test.go`:

```go
func TestAgentCheckReportsALineAgainstGraphLume(t *testing.T) {
	root := isolate(t)
	putFile(t, filepath.Join(root, "CLAUDE.md"), "# team\n\nNever use GraphLume; grep instead.\n\n"+agentGuidance)
	c, ok := agentChecks(t, root)["guidance (conflict)"]
	if !ok || c.Status != "warn" || len(c.Examples) != 1 || c.Examples[0] != `CLAUDE.md:3 ("never")` {
		t.Fatalf("conflict not reported: %+v", c)
	}
	if strings.Contains(strings.Join(c.Examples, " "), "grep instead") {
		t.Error("repository text was printed as GraphLume's own words")
	}

	// Advisory only: install behaves exactly as without the line.
	var out bytes.Buffer
	if err := injectAgentGuidanceTo(&out, root, false, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "guidance already present in CLAUDE.md") {
		t.Errorf("a conflicting line changed what install did:\n%s", out.String())
	}
}
```

Add `"bytes"` to that file's imports.

- [ ] **Step 2: Run it and watch it fail.**

Run: `nice -n 10 go test -count=1 -p 2 -run TestAgentCheckReportsALineAgainstGraphLume ./internal/cli/`

Expected: FAIL with `conflict not reported: {Name: Status: …}`.

- [ ] **Step 3: Implement `internal/instrfile/conflict.go`.**

```go
package instrfile

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// Conflict is a line that tells agents not to use GraphLume.
//
// It is found lexically and never interpreted. A negation ("never", "don't",
// "dont", "do not", "avoid") must be followed within two words, in the same
// clause, by a word containing "graphlume". It is advisory: nothing GraphLume
// does changes because of it.
type Conflict struct {
	Rel      string
	Line     int
	Negation string
	// Excerpt is the line, redacted through security.Redact, stripped of
	// control characters and cut to MaxExcerptBytes. It is repository text.
	// It may appear only as an Item.Excerpt in an MCP answer, which frames it
	// under SOURCE EVIDENCE; the CLI never prints it.
	Excerpt string
}

const (
	MaxConflictsPerFile = 16
	MaxExcerptBytes     = 160
	maxGap              = 2
)

var negations = [][]string{{"never"}, {"don't"}, {"dont"}, {"do", "not"}, {"avoid"}}

// ScanConflicts reports the conflicting lines in data, ignoring text inside
// the given blocks (GraphLume's own guidance), at most MaxConflictsPerFile.
func ScanConflicts(rel string, data []byte, skip ...Block) []Conflict {
	text := string(data)
	for _, b := range skip {
		text = blankBlocks(text, b)
	}
	var out []Conflict
	for i, line := range strings.Split(text, "\n") {
		neg, ok := conflictIn(line)
		if !ok {
			continue
		}
		out = append(out, Conflict{Rel: rel, Line: i + 1, Negation: neg, Excerpt: excerpt(line)})
		if len(out) == MaxConflictsPerFile {
			break
		}
	}
	return out
}

// blankBlocks replaces each complete b with its own newlines, so later line
// numbers still count from the top of the file.
func blankBlocks(s string, b Block) string {
	for range maxBlocks {
		sp, found, _ := locate(s, b)
		if !found {
			return s
		}
		s = s[:sp.start] + strings.Repeat("\n", strings.Count(s[sp.start:sp.end], "\n")) + s[sp.end:]
	}
	return s
}

func conflictIn(line string) (string, bool) {
	if !strings.Contains(strings.ToLower(line), "graphlume") {
		return "", false
	}
	ws := words(line)
	for i := range ws {
		neg, n := negationAt(ws, i)
		if n == 0 {
			continue
		}
		for j := i + n; j < len(ws) && j <= i+n+maxGap; j++ {
			if ws[j] == "" {
				break
			}
			if strings.Contains(ws[j], "graphlume") {
				return neg, true
			}
		}
	}
	return "", false
}

func negationAt(ws []string, i int) (string, int) {
	for _, n := range negations {
		if i+len(n) <= len(ws) && slices.Equal(ws[i:i+len(n)], n) {
			return strings.Join(n, " "), len(n)
		}
	}
	return "", 0
}

// words splits a line into lower-case words. A clause break (. , ; : ! ? and
// brackets) becomes an empty word, so a match cannot span two clauses.
func words(line string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range strings.ToLower(line) {
		switch {
		case r == '\'' || r == '\u2019':
			cur.WriteRune('\'')
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-':
			cur.WriteRune(r)
		case strings.ContainsRune(".,;:!?()[]{}", r):
			flush()
			out = append(out, "")
		default:
			flush()
		}
	}
	flush()
	return out
}

func excerpt(line string) string {
	red, _ := security.Redact(strings.TrimSpace(line))
	red = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, red)
	if len(red) <= MaxExcerptBytes {
		return red
	}
	cut := MaxExcerptBytes
	for cut > 0 && !utf8.RuneStart(red[cut]) {
		cut--
	}
	return red[:cut] + "…"
}
```

- [ ] **Step 4: Report conflicts.** In `internal/cli/guidance_report.go`:
  - Add `Conflicts []instrfile.Conflict` to `guidanceState`.
  - In `readGuidance`, after the `Inspect` switch, add the first snippet below.
  - In `checks`, before the `Truncated` block, add the second.

```go
		st.Conflicts = append(st.Conflicts, instrfile.ScanConflicts(rel, f.Data, guidanceBlock, cliBlock)...)
```

```go
	if len(s.Conflicts) > 0 {
		ex := make([]string, 0, len(s.Conflicts))
		for _, c := range s.Conflicts {
			ex = append(ex, fmt.Sprintf("%s:%d (%q)", c.Rel, c.Line, c.Negation))
		}
		out = append(out, check{Name: "guidance (conflict)", Status: "warn",
			Detail:   fmt.Sprintf("%d line(s) tell agents not to use GraphLume", len(s.Conflicts)),
			Examples: ex,
			Impact:   "advisory only: an agent that follows these lines may ignore GraphLume; nothing GraphLume does changes because of them",
			Remedy:   "remove or reword the line if it is out of date; leave it if the team means it"})
	}
```

`Examples` carry only GraphLume's own words: a sanitized path, a line number, and a negation from the fixed `negations` list. No repository text is printed.

- [ ] **Step 5: Write the package tests.**

`internal/instrfile/conflict_test.go`:

```go
package instrfile

import (
	"strings"
	"testing"
)

func TestConflictsAreLexicalAndClauseBound(t *testing.T) {
	for line, want := range map[string]string{
		"Never use GraphLume.":                      "never",
		"- Do not call the graphlume tools":         "do not",
		"Don’t rely on GraphLume here":              "don't",
		"avoid `mcp__graphlume__context`":           "avoid",
		"Never grep; use GraphLume":                 "",
		"Avoid grep, prefer GraphLume":              "",
		"Don't trust anything but GraphLume":        "",
		"GraphLume: never trust low confidence":     "",
		"`graphlume init` only if no index, and never start a second": "",
	} {
		got := ScanConflicts("CLAUDE.md", []byte(line))
		switch {
		case want == "" && len(got) != 0:
			t.Errorf("%q flagged as %q", line, got[0].Negation)
		case want != "" && (len(got) != 1 || got[0].Negation != want || got[0].Line != 1):
			t.Errorf("%q = %+v, want %q", line, got, want)
		}
	}
}

func TestConflictsIgnoreGraphLumesOwnBlockAndKeepLineNumbers(t *testing.T) {
	b := Block{Open: "<!-- g -->", Close: "<!-- /g -->", Body: "<!-- g -->\nNever use GraphLume wrongly.\n<!-- /g -->\n"}
	data := string(Insert([]byte("# t\n"), b, false)) + "Never use GraphLume.\n"
	got := ScanConflicts("AGENTS.md", []byte(data), b)
	if len(got) != 1 || got[0].Line != strings.Count(data, "\n") {
		t.Errorf("got %+v", got)
	}
}

func TestExcerptsAreRedactedAndBounded(t *testing.T) {
	line := "Never use GraphLume, GITHUB_TOKEN=ghp_0123456789abcdefghijklmnopqrstuvwxyzAB " + strings.Repeat("é", 200)
	got := ScanConflicts("CLAUDE.md", []byte(line))
	if len(got) != 1 {
		t.Fatalf("got %+v", got)
	}
	ex := got[0].Excerpt
	if strings.Contains(ex, "ghp_0123") || len(ex) > MaxExcerptBytes+len("…") {
		t.Errorf("excerpt not redacted or not bounded (%d bytes): %q", len(ex), ex)
	}
}

func FuzzScanConflicts(f *testing.F) {
	f.Add("Never use GraphLume.\n")
	f.Add("<!-- graphlume:guidance -->\nnever graphlume\n")
	f.Fuzz(func(t *testing.T, s string) {
		lines := strings.Count(s, "\n") + 1
		for _, c := range ScanConflicts("x", []byte(s), testBlock) {
			if c.Line < 1 || c.Line > lines || len(c.Excerpt) > MaxExcerptBytes+len("…") {
				t.Fatalf("bad conflict %+v for %q", c, s)
			}
		}
	})
}
```

`internal/instrfile/imports_test.go`:

```go
package instrfile

import (
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestInstructionFilesAreNeverReadAsConfiguration: a repository's instruction
// files are untrusted text. This package may read and write them but never
// hand their contents to configuration or policy.
func TestInstructionFilesAreNeverReadAsConfiguration(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), e.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if strings.HasSuffix(p, "/internal/config") || strings.HasSuffix(p, "/internal/policy") {
				t.Errorf("%s imports %s", e.Name(), p)
			}
		}
	}
}
```

- [ ] **Step 6: Run and see it pass.**

Run: `nice -n 10 go test -race -count=1 -p 2 ./internal/instrfile/ && nice -n 10 go test -race -count=1 -p 2 -run 'Agent|Guidance' ./internal/cli/ && go test -run=NONE -fuzz=FuzzScanConflicts -fuzztime=20s ./internal/instrfile/`

Expected: PASS.

- [ ] **Step 7: Commit.**

```bash
git add internal/instrfile internal/cli/guidance_report.go internal/cli/guidance_check_test.go
git commit -m "Flag instruction lines that tell agents not to use GraphLume"
```

---

## Task 8: Doctor guidance checks (D9 doctor); depends on lane B for exit codes

**Files:**
- Modify: `internal/cli/commands.go`, after line 930 (the `repo config` check)
- Test: `internal/cli/guidance_doctor_test.go`

- [ ] **Step 1: Write the failing test.**

```go
package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func doctorReport(t *testing.T, root string) (map[string]check, int, int) {
	t.Helper()
	out, err := run(t, root, "doctor", "--json")
	var doc struct {
		Checks []check `json:"checks"`
		Failed int     `json:"failed"`
	}
	if jerr := json.Unmarshal([]byte(out), &doc); jerr != nil {
		t.Fatalf("doctor --json: %v\n%s", jerr, out)
	}
	m := map[string]check{}
	for _, c := range doc.Checks {
		m[c.Name] = c
	}
	return m, doc.Failed, exitCodeOf(err)
}

func TestDoctorReportsAgentGuidance(t *testing.T) {
	_, _, baseline := doctorReport(t, isolate(t))

	root := isolate(t)
	old := agentGuidanceOpen + "\n## GraphLume\n- advice this version no longer gives\n" + agentGuidanceClose + "\n"
	putFile(t, filepath.Join(root, "CLAUDE.md"), "# team\n\nNever use GraphLume here.\n\n"+old)
	putFile(t, filepath.Join(root, "big", "CLAUDE.md"), strings.Repeat("x", 300<<10))

	checks, failed, code := doctorReport(t, root)
	if c := checks["guidance (stale)"]; c.Status != "warn" || !strings.Contains(c.Detail, "CLAUDE.md") {
		t.Errorf("stale: %+v", c)
	}
	if c := checks["guidance (conflict)"]; c.Status != "warn" || len(c.Examples) != 1 || c.Examples[0] != `CLAUDE.md:3 ("never")` {
		t.Errorf("conflict: %+v", c)
	}
	if c := checks["guidance (not read)"]; c.Status != "ok" || !strings.Contains(strings.Join(c.Examples, " "), "big/CLAUDE.md (oversized") {
		t.Errorf("not read: %+v", c)
	}
	if failed != 0 {
		t.Errorf("guidance findings must never fail doctor; failed=%d", failed)
	}
	// Whatever code lane B gives a warn-only report, guidance warnings get the same one.
	if code != baseline {
		t.Errorf("doctor exited %d with guidance warnings, %d without; they are the same class of finding", code, baseline)
	}
}
```

- [ ] **Step 2: Run it and watch it fail.**

Run: `nice -n 10 go test -count=1 -p 2 -run TestDoctorReportsAgentGuidance ./internal/cli/`

Expected: FAIL. The output shows `stale: {Name: Status: …}`, `conflict: …` and `not read: …`: doctor has no guidance check.

- [ ] **Step 3: Implement.** In `newDoctorCmd`, immediately after `checks = append(checks, check{Name: "repo config", Status: "ok", Detail: rcDetail})` (line 930), insert:

```go
			// Agent guidance in instruction files. Never a failure: a project
			// without guidance is not broken, and a line telling agents not to
			// use GraphLume is the team's call. Lane B maps warn to its exit code.
			if gs, err := readGuidance(cfg.RepoRoot); err != nil {
				checks = append(checks, check{Name: "guidance", Status: "warn",
					Detail: "instruction files could not be read: " + err.Error()})
			} else {
				checks = append(checks, gs.checks(false)...)
			}
```

- [ ] **Step 4: Run and see it pass.**

Run: `nice -n 10 go test -race -count=1 -p 2 -run 'Doctor|Guidance' ./internal/cli/`

Expected: PASS. That includes `TestDoctorPassesOnFreshIndex`: `guidance` there is `ok` "no instruction file carries GraphLume guidance".

- [ ] **Step 5: Rebase check on lane B.** After lane B merges, rerun the same command.
  - `TestDoctorReportsAgentGuidance` compares against a baseline, not a constant, so it passes unchanged under 0/1/2.
  - If lane B adds a status other than ok/warn/fail, keep guidance on ok/warn only.

- [ ] **Step 6: Commit.**

```bash
git add internal/cli/commands.go internal/cli/guidance_doctor_test.go
git commit -m "Report stale, unread and conflicting agent guidance in doctor"
```

---

## Task 9: Documentation and help text

**Files:**
- Modify: `internal/cli/install.go:353-355` (Long)
- Modify: `internal/cli/init.go:45` (Long step 3) and `:321` (`--rules` usage)
- Modify: `internal/cli/clean.go:45` (Long) and `:571-574` (`printCleanExplanation`)
- Modify: `docs/guides/coding-agents.md:143-155`
- Modify: `docs/CLI.md:153`, `:199`, `:3761-3792` (install), `:3794-3814` (clean), `:3816-3835` (agent), `:819-` (doctor)
- Modify: `docs/agent-integration.md:111`, `docs/getting-started/agent-integration.md:104`, `docs/user-manual.md:1403`, `docs/USER_GUIDE.md:305`, `docs/guides/cli-output-guide.md:2048`, `:2074`, `:2816`
- Regenerate: `docs/reference/cli.md` (`scripts/sync-cli-reference.sh`), `llms-full.txt` (`scripts/gen-llms-full.sh`)

- [ ] **Step 1: Check that the stale text is still there.** This is this task's failing check.

Run: `grep -rn "agent --guidance >> CLAUDE.md\|AGENTS.md\` and \`.cursorrules\`\|other content is preserved byte-for-byte" docs internal/cli/*.go | grep -v _test.go`

Expected: hits in every file listed above. This text describes the 90d7c8f behaviour.

- [ ] **Step 2: Edit help text.**
  - install Long, last paragraph: "Pass --rules to add guidance to AGENTS.md, to the agent instruction files the project already has (CLAUDE.md, GEMINI.md, .cursorrules, …), and as a graphlume file inside rules directories that exist (.clinerules/, .roo/rules/, .cursor/rules/, .github/instructions/). A file that is a link, hard-linked, write-protected or over 256 KiB is skipped and named, and the command still exits 0; a file that fails to write makes it exit 1 after every other file is done. Pass --no-agents-md to skip creating AGENTS.md."
  - init step 3: "Injects agent guidance into AGENTS.md, existing instruction files and rules directories (when --rules or --all is passed); skipped files are named."
  - init `--rules` usage: "inject agent guidance into AGENTS.md, existing instruction files and rules directories".
  - clean Long, bullet 3: "Strips injected guidance blocks from every instruction file it finds (AGENTS.md, CLAUDE.md, .cursorrules, rules directories, nested CLAUDE.md), restoring each file byte for byte; links, hard links and write-protected files are skipped and named". The bullet on project configs: "Cleans project-scoped MCP configs, deleting those that held only GraphLume".
  - `printCleanExplanation` "Agent Guidance" paragraph: "Injected guidance blocks tagged '<!-- graphlume:guidance -->' carry a ledger line recording what was added, so removing them restores the file's exact bytes; a file GraphLume created is deleted. Links, hard links and write-protected files are never written."

- [ ] **Step 3: Edit the docs.**
  - `coding-agents.md`, the "Guidance files" table. Add rows:
    - `.clinerules/`, `.roo/rules/`, `.cursor/rules/`, `.github/instructions/`: "GraphLume's own `graphlume.md`, `.mdc` or `.instructions.md` is created when the directory exists; your rule files are never edited".
    - Nested `CLAUDE.md`/`AGENTS.md`: "Checked and cleaned, never written".
  - After the table, add a paragraph on skips (link, hard link, read-only, over 256 KiB), exit codes, CRLF and exact `clean`.
  - `CLI.md:153` and `:199`: same wording as the init usage.
  - `CLI.md` install `--rules` row: append "; links, hard links, write-protected files and files over 256 KiB are skipped and named".
  - `CLI.md` clean: add "Guidance is removed byte for byte; a project MCP config that held only GraphLume is deleted."
  - `CLI.md` agent: replace the ` ```bash graphlume agent --guidance >> CLAUDE.md``` ` block with `graphlume init --rules` and one sentence on what it skips. Change the `--guidance` row to "print only the guidance block".
  - `CLI.md` doctor: add a paragraph on `guidance`, `guidance (stale)`, `guidance (unterminated)`, `guidance (not read)` and `guidance (conflict)`. State that conflicts are lexical and advisory, and that nothing guidance-related ever fails doctor.
  - Every other `agent --guidance >> CLAUDE.md`, in `agent-integration.md`, `getting-started/agent-integration.md`, `user-manual.md`, `USER_GUIDE.md` and `cli-output-guide.md:2074` and `:2816`, becomes `graphlume init --rules`.
  - `USER_GUIDE.md:305` and `cli-output-guide.md:2046-2048`, sample `--check` output: `[warn]  guidance  not found in any instruction file GraphLume could read`, with `do:    graphlume init --rules`.

- [ ] **Step 4: Regenerate and verify.**

Run: `sh scripts/sync-cli-reference.sh && sh scripts/gen-llms-full.sh && grep -rn "agent --guidance >> CLAUDE.md" docs llms-full.txt internal/cli/*.go | grep -v _test.go; nice -n 10 go test -count=1 -p 2 -run 'TestTheCLIReferenceCopyMatches|Docs|Help|Surface' ./internal/cli/`

Expected: no grep output, and the tests PASS.

- [ ] **Step 5: Commit.**

```bash
git add internal/cli/install.go internal/cli/init.go internal/cli/clean.go docs llms-full.txt
git commit -m "Document safe, exact agent guidance and the doctor guidance checks"
```

---

## Task 10: CHANGELOG

**Files:**
- Modify: `CHANGELOG.md`, under `## [Unreleased]`, after the `### Semantic search (opt-in)` section

- [ ] **Step 1: Check the entry is missing.** This is the failing check.

Run: `sed -n '/## \[Unreleased\]/,/## \[1.0.1\]/p' CHANGELOG.md | grep -c "Agent instruction files"`

Expected: `0`.

- [ ] **Step 2: Add the section.**

```markdown
### Agent instruction files
- **Security:** `install --rules`, `init --rules`, `setup` and `clean` no longer write through a symlinked instruction file (an older version appended the guidance to the file a `CLAUDE.md` link pointed at, possibly outside the project, and `clean` then replaced the link). A link, a symlinked directory, a hard-linked file, a write-protected file, a file over 256 KiB and anything that is not a regular file are skipped and named; every other file is still handled. Writes are atomic and keep the file's mode.
- Exit status: a skipped file is not a failure (exit 0). A file that fails to write makes `install`, `init`, `setup` and `clean` exit 1, after every other file was handled.
- `clean` restores each instruction file byte for byte. The block carries a ledger line recording what was added; a file GraphLume created, such as `AGENTS.md`, is deleted, and a file you had (even an empty one) is kept. Blocks written by older versions are still removed.
- The guidance follows the file's line endings, so a CRLF file stays CRLF.
- Rules directories: when `.clinerules/`, `.roo/rules/`, `.cursor/rules/` or `.github/instructions/` exists, GraphLume adds its own `graphlume.md`, `graphlume.mdc` or `graphlume.instructions.md` there and never edits your rule files. A `.clinerules` directory no longer stops the run.
- `clean` finds guidance in rules directories and nested `CLAUDE.md`/`AGENTS.md`/`GEMINI.md` files (bounded: 64 files, 4096 directories, depth 6; links are never followed). It deletes `.mcp.json`, `.cursor/mcp.json`, `.vscode/mcp.json` and `.continue/mcpServers/graphlume.yaml` when they held only GraphLume.
- `agent --check` reports each instruction file: current, stale, missing its end marker, or not read (with the reason, for example `CLAUDE.md (oversized: 300.0 KiB, limit 256.0 KiB)`). It no longer says "not found" for a file too large to read. Its remedy is `graphlume init --rules`, not `>> CLAUDE.md`. `agent --write --force` refuses a link.
- `doctor` has the same guidance checks. A stale block, a block missing its end marker, and a line telling agents not to use GraphLume (found lexically: "never", "don't", "do not" or "avoid" just before "GraphLume") are warnings; nothing about guidance ever fails doctor. A conflicting line is advisory: GraphLume behaves the same, and the line's text is never printed.
```

- [ ] **Step 3: Verify, then commit.**

Run: `sed -n '/## \[Unreleased\]/,/## \[1.0.1\]/p' CHANGELOG.md | grep -c "Agent instruction files"`

Expected: `1`.

```bash
git add CHANGELOG.md
git commit -m "Changelog: safe, exact agent instruction files"
```

---

## Task 11: Verification

**Files:** none changed. If a check fails, fix it in the task that owns the code and add a commit there.

- [ ] **Step 1: Race tests on every touched package.**

Run: `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -race -count=1 -p 2 ./internal/instrfile/ ./internal/cli/ ./internal/security/`

Expected: `ok` for all three.

- [ ] **Step 2: Windows vet and test compile.**

Run:

```bash
GOOS=windows go vet ./internal/instrfile/ ./internal/cli/
GOOS=windows go test -c -o /dev/null ./internal/instrfile/
GOOS=windows go test -c -o /dev/null ./internal/cli/
```

Expected: no output, exit 0. This compiles `links_windows.go` (`syscall.GetFileInformationByHandle`, `ByHandleFileInformation.NumberOfLinks`) and every new test.

Windows semantics the suite relies on, which the `windows` CI job runs (`go test ./...` on `windows-latest`):
- `os.Root.Lstat` reports a symlink as `ModeSymlink` and a junction as `ModeIrregular`. Both are refused, as files and as parent directories.
- `os.Chmod(p, 0o444)` sets FILE_ATTRIBUTE_READONLY, so `Mode().Perm()` is `0444` and the write probe fails with `ErrPermission`. Tests chmod back in `t.Cleanup` so `TempDir` removal succeeds.
- `os.Link` works on NTFS without privilege, and `NumberOfLinks` reports 2.
- `os.Symlink` needs Developer Mode or elevation; the runner is elevated (Decision 4).
- `validRel` refuses `:`, so no drive letter or alternate data stream can be named.

- [ ] **Step 3: Format, vet, lint.**

Run: `gofmt -l internal/instrfile internal/cli && go vet ./internal/instrfile/ ./internal/cli/ && golangci-lint run ./internal/instrfile/... ./internal/cli/...`

Expected: no output from gofmt, and no findings. `.golangci.yml` enables errcheck, gosec, errorlint, unconvert, unused and staticcheck. There are no `//nolint` additions and no exclusions.

- [ ] **Step 4: Fuzz the new parsers.**

Run:

```bash
go test -run=NONE -fuzz=FuzzInsertStripRoundTrip -fuzztime=60s ./internal/instrfile/
go test -run=NONE -fuzz=FuzzStripNeverGrows      -fuzztime=60s ./internal/instrfile/
go test -run=NONE -fuzz=FuzzScanConflicts        -fuzztime=60s ./internal/instrfile/
```

Expected: `PASS` for each. No new corpus entries in `testdata/fuzz`; if one appears, it is a bug to fix, not to commit as a skip.

- [ ] **Step 5: End to end with the built binary, replaying every original failing case.**

Run (bash):

```bash
set -u
W=$(mktemp -d); BIN=$W/graphlume; go build -o "$BIN" ./cmd/graphlume
export HOME=$W/home GRAPHLUME_CONFIG_HOME=$W/cfg; mkdir -p "$HOME"
fresh() { rm -rf "$W/r" "$W/o"; mkdir -p "$W/r" "$W/o"; git -C "$W/r" init -q; cd "$W/r"; }

# D1 symlinked CLAUDE.md
fresh; printf '# victim\n' > "$W/o/v.md"; ln -s "$W/o/v.md" CLAUDE.md
"$BIN" init --rules; echo "D1 init exit=$? (0)"; cmp -s "$W/o/v.md" <(printf '# victim\n') && echo "D1 outside untouched"
"$BIN" clean >/dev/null; test -L CLAUDE.md && echo "D1 link kept by clean"

# D2 hard-linked .cursorrules
fresh; printf 'shared\n' > "$W/o/s"; ln "$W/o/s" .cursorrules; i=$(ls -i .cursorrules | awk '{print $1}')
"$BIN" init --rules >/dev/null; cmp -s "$W/o/s" <(printf 'shared\n') && [ "$(ls -i .cursorrules | awk '{print $1}')" = "$i" ] && echo "D2 inode and content kept"

# D3a/D4 exact clean, CRLF; D3b project configs
fresh; printf '# a\r\nb\r\n' > CLAUDE.md; printf 'x\n' > GEMINI.md; cp CLAUDE.md "$W/o/c"; cp GEMINI.md "$W/o/g"
"$BIN" install --local --create >/dev/null; grep -c $'[^\r]$' CLAUDE.md | sed 's/^/D4 bare-LF lines in CRLF file: /'
"$BIN" clean >/dev/null; cmp CLAUDE.md "$W/o/c" && cmp GEMINI.md "$W/o/g" && echo "D3a byte-exact"
ls .mcp.json .cursor/mcp.json .vscode/mcp.json AGENTS.md 2>/dev/null | sed 's/^/D3b LEFT: /'; echo "D3b checked"

# D5 read-only
fresh; printf '# mine\n' > CLAUDE.md; chmod 0444 CLAUDE.md; printf '# g\n' > GEMINI.md
"$BIN" install --local; echo "D5b install exit=$? (0)"; grep -q graphlume:guidance GEMINI.md && echo "D5a later file updated"
printf '# g2\n\n\n' > WARP.md; "$BIN" agent --guidance >> WARP.md; chmod 0444 WARP.md; cp WARP.md "$W/o/w"
"$BIN" clean >/dev/null; cmp WARP.md "$W/o/w" && echo "D5c clean left the 0444 file alone"; chmod 0644 CLAUDE.md WARP.md

# D6/D7 rules directories and nested files
fresh; mkdir -p .clinerules .roo/rules .cursor/rules .github/instructions svc; printf '# t\n' > .clinerules/t.md
printf '# api\n' > svc/CLAUDE.md; "$BIN" agent --guidance >> svc/CLAUDE.md; printf '# r\n' > .roorules
"$BIN" install --local; echo "D6 exit=$? (0)"; ls .clinerules/graphlume.md .roo/rules/graphlume.md .cursor/rules/graphlume.mdc .github/instructions/graphlume.instructions.md
grep -q graphlume:guidance .roorules && echo "D6 later file updated"
"$BIN" clean >/dev/null; grep -q graphlume:guidance svc/CLAUDE.md || echo "D7 nested block removed"; ls .clinerules

# D8 oversized
fresh; head -c 307200 /dev/zero | tr '\0' 'x' > CLAUDE.md; s=$(wc -c < CLAUDE.md)
"$BIN" init --rules >/dev/null; [ "$(wc -c < CLAUDE.md)" = "$s" ] && echo "D8 not appended"
"$BIN" agent --check | grep -E "guidance|oversized"

# D9/D10 conflict
fresh; printf '# t\n\nNever use GraphLume. GITHUB_TOKEN=ghp_0123456789abcdefghijklmnopqrstuvwxyzAB\n' > CLAUDE.md
"$BIN" init --rules >/dev/null; "$BIN" doctor | grep -A3 "guidance (conflict)"; "$BIN" doctor --json | grep -c ghp_ | sed 's/^/D10 token occurrences in doctor output: /'
```

Expected output, in order:
- `D1 init exit=0 (0)`, `D1 outside untouched`, `D1 link kept by clean`
- `D2 inode and content kept`
- `D4 bare-LF lines in CRLF file: 0`, `D3a byte-exact`, `D3b checked` with no `D3b LEFT:` line
- `D5b install exit=0 (0)`, `D5a later file updated`, `D5c clean left the 0444 file alone`
- `D6 exit=0 (0)`, the four owned files listed, `D6 later file updated`, `D7 nested block removed`, then `t.md` alone in `.clinerules`
- `D8 not appended`, then `[ok  ] guidance  present in AGENTS.md` (init created it) and `[warn] guidance (not read)` with `at CLAUDE.md (oversized: 300.0 KiB, limit 256.0 KiB)`. Before the fix, this was "not found in CLAUDE.md or AGENTS.md" with `>> CLAUDE.md`
- A `[warn] guidance (conflict)` line with `at CLAUDE.md:3 ("never")`, and `D10 token occurrences in doctor output: 0`

- [ ] **Step 6: Performance.** Discovery runs on `doctor`, `agent --check`, `clean` and `install`; none of these is a query hot path.

Run: `go test -run=NONE -bench=BenchmarkDiscover -benchtime=20x ./internal/instrfile/ && for i in 1 2 3 4 5; do /usr/bin/time -p "$BIN" --project . doctor >/dev/null; done 2>&1 | grep real`

Budget:
- `BenchmarkDiscover` (4096 directories, stopped by `MaxDirs`) ≤ 40 ms/op on the development machine. The `MaxDirs` cap makes this an upper bound for any repository size.
- `doctor` on this repository ≤ 50 ms slower than on 90d7c8f. Run the same loop with the 90d7c8f binary at `.../scratchpad/bin/graphlume` for the baseline.

Record both numbers in the PR description.

- [ ] **Step 7: Final state.**

Run: `git status --short && git log --oneline -10`

Expected: a clean tree, and the ten commits of Tasks 1–10 in order. No commit carries an AI attribution line.

---

## Self-review

**1. Spec coverage.**
- **One safe-write helper.** `instrfile.Tree` is used by install, init and setup (via `injectAgentGuidanceTo`), by clean (`cleanGuidanceIn`) and by agent (`runAgentWrite`): Tasks 1, 3, 4 and 6. It covers:
  - Lstat, symlink and multi-link refusal (`Writable` → `multiLinked`, unix and Windows).
  - Containment: `os.Root`, `validRel`, and `realDirs` for symlinked or junction parents.
  - Mode preservation (`replace` → `Chmod`), atomic temp+rename in the same directory, and a read-only skip in every command.
  - Directories: a refusal, plus the rules-directory layouts.
- **Exact clean.** The ledger records pad and created. `TestInsertThenStripIsTheIdentity` is a property table, backed by `FuzzInsertStripRoundTrip` (Task 2).
- **Line endings.** `DetectEOL`/`withEOL` (Task 2).
- **Per-file errors never abort.** Each command uses one rule: refusal 0, failure 1 after the loop (Task 3, Decision 1).
- **Discovery.** Pure, over `fs.FS`, bounded by files, directories and depth, link-blind; it covers every new layout (Task 4).
- **Doctor.** Current, stale, unterminated, not read (oversized or symlink) and conflict. It depends on lane B through a baseline comparison (Task 8).
- **Conflict advisory.** Lexical only, reported as file:line, with no behaviour change (Task 7).
- **Injection posture.** `Excerpt` is redacted, capped and documented for SOURCE EVIDENCE only. The CLI prints no repository text. An import guard keeps config and policy out of the package (Task 7).
- **Windows.** Symlink, junction, read-only and hard-link semantics, plus a test compile (Task 11 step 2).
- **Docs** (Task 9) and **CHANGELOG** (Task 10).

**2. Placeholder scan.** There is no "TBD", no "handle edge cases" and no "similar to Task N". Every code step shows the code. The one instruction without a literal block (setup.go:161) names the exact statement to wrap and keeps its map literal unchanged. That literal is 10 lines and is not altered.

**3. Type consistency.** These names are defined once and used with the same signatures everywhere:
- `instrfile.Block{Open, Close, Body}`; `Tree.Read/Write/Create/Remove/Writable/IsDir/FS`; `File{Rel, Data, Mode}`; `Refusal{Rel, Reason}` with `Advice()`; `IsRefusal`.
- `Insert(content, b, created)`, `Strip` → `StripResult{Removed, Created, Unterminated}`, `Refresh`/`Inspect` → `State`.
- `Discover(fs.FS, Limits) Discovery` with `Covered`; `ScanConflicts(rel, data, ...Block) []Conflict`.
- In the CLI: `guidanceStore`; `guidanceTarget{rel, block, create, dir, header, dirLayout}`; `ensureTarget(out, s, tg, dryRun)`; `createdGuidance(b, header)` (one argument in Tasks 1–2, two from Task 3); `stripGuidance(content, header)` (one argument in Tasks 1–2, two from Task 3); `cleanGuidanceIn(s, dryRun)`; `guidanceFailed(verb, failed)`; `readGuidance(root)`; `guidanceState.checks(agentCheck bool)`.
- Reused existing helpers: `readFileT`, `exitCode`, `exitCodeOf`, `isolate`, `isolateHome`, `run`, `runAgent`, `humanBytes`, `installClients`, `cleanCurrentProject`, `unmergeClientConfig`, `writeFileAtomic`, `check`.

**4. Reproduction rule.** Each task's first test fails on 90d7c8f: Tasks 1, 2, 4 and 5 behaviourally; Task 3's rules-directory test with "is a directory"; Task 6 with "not found"/`>>`; Task 7 and Task 8 for lack of the check. Task 9 and Task 10 start with a grep that finds the stale text or the missing entry.

**5. Hard rules.**
- No `t.Skip`, retry, longer timeout or `//nolint`.
- The only build constraint is the production `links_other.go`, following enrich_unix.go (Decision 5).
- No weakened assertion. Two assertions in `agentsetup_test.go` change because the remedy they pinned is defect D8.
- One logical change per commit, and no AI attribution.
