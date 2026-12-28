# Troubleshooting

Symptom, cause, fix. Every message quoted here is either a literal from the
source or a transcript of an actual run; the CLI prints all command errors to
stderr prefixed with `error: ` and exits with one of the
[exit codes](CLI.md#exit-codes). Every entry describes current
behaviour.

---

## Install

Each entry gives the symptom, the cause, and the fix. Where `doctor` can
confirm the problem, its check is named; the full list is at the end of this
page.

### The installer stops with "could not unpack ... this machine's tar cannot read .tar.xz archives"

**Cause.** Release archives are `.tar.xz` from v1.1.0. The installer needs a
`tar` that can read xz, and this machine's does not.

**Fix.** Install xz (`xz-utils` on Debian and Ubuntu, `xz` on Alpine, Fedora
and Homebrew) and run the installer again. To avoid xz altogether, install an
older tag, which was published as `.tar.gz`: `install.sh --version v1.0.0`.

### macOS blocks the binary the first time it runs

**Cause.** macOS Gatekeeper quarantines a file that a browser or another
downloader wrote. `install.sh` clears the quarantine on the binary it installs
with `curl`, so this happens only to a binary you copied or downloaded by hand.

**Fix.** Clear the quarantine attribute on that file:

```
xattr -d com.apple.quarantine /path/to/graphlume
```

Then run it again. Verify the checksum first, as in
[Verifying a release](operations/verifying-a-release.md).

### The shell cannot find `graphlume` after install

**Cause.** The install directory (`~/.local/bin` unless you passed `--dir`) is
not on `PATH`. The installer prints the line to add, and it does not change
your shell configuration unless you answer its prompt on a terminal.

**Fix.** Add the install directory to `PATH` in your shell's startup file, for
example `export PATH="$HOME/.local/bin:$PATH"`, then open a new terminal.

### `gl` runs something else, or nothing (`short name gl`)

**Cause.** `gl` is the short name the installers add beside `graphlume`, and
`doctor`'s `short name gl` check says what it runs. Your shell's own `gl` alias
or function wins over any file on `PATH` (oh-my-zsh's git plugin defines
`gl='git pull'`; PowerShell's `gl` is `Get-Location`), another program named
`gl` may come first on `PATH`, or the installer skipped `gl` because one was
already there. A package manager (Homebrew, apt, dnf, npm) refuses to install
over a `gl` another package owns.

**Fix.** Keep typing `graphlume`, which always works. To use `gl`, remove the
alias in your shell's start-up file (`unalias gl` after oh-my-zsh loads;
`Remove-Item Alias:gl -Force` in your PowerShell profile), or remove the other
`gl`. On Windows, `install.ps1 -ShortName` adds `gl.exe`.

### The installer cannot replace `graphlume.exe` (file in use, Windows)

**Cause.** A `graphlume` process is running from that file, usually a `serve`
started by an MCP client or a `watch` in a terminal. Windows does not let a
running executable be overwritten.

**Fix.** Stop that process (close the terminal running `watch`, or restart the
editor or agent that started `serve`), then run the installer again.

### Windows SmartScreen warns that the app is not commonly downloaded

**Cause.** SmartScreen warns about a program it has not seen before. It is not
a sign that the file is damaged.

**Fix.** Verify the checksum and provenance first
([Verifying a release](operations/verifying-a-release.md)). Then choose
**More info**, and **Run anyway**.

### The installer fails with HTTP 403 while finding the latest version

**Cause.** `install.sh` and `install.ps1` ask the GitHub API for the latest
release tag. Unauthenticated requests share a limit of 60 per hour per IP
address, so a shared network or a CI runner can exhaust it.

**Fix.** Pin the release instead of asking for "latest": `install.sh --version v1.1.0`.
Wait for the limit to reset, or run the installer from a network that is not
shared.

### Downloads fail with a certificate error behind a proxy

**Cause.** A proxy or firewall that re-signs TLS traffic presents a certificate
that GraphLume's trust roots do not include.

**Fix.** Point `GRAPHLUME_CA_FILE` at a PEM file of the certificate authorities
your network uses. Then run `graphlume doctor`: the `network trust` check
reports the proxy in use and the trusted roots, and `GRAPHLUME_CA_FILE` is
named in its remedy if the file is missing or unreadable.

### The container cannot write `.graphlume` in the project (Docker)

**Cause.** The image runs as a fixed user, and the files it writes into the
bind-mounted project are owned by that user, not by you.

**Fix.** Run the container as your own uid and gid, so the files it writes are
yours:

```
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/workspace" graphlume index
```

---

## Agents and MCP

Symptoms here come from the agent's side. Start with `graphlume doctor`, which
checks the registration, the tool list, the hooks and the index.

### The agent has no GraphLume tools

**Cause.** This project is not registered with the agent, the agent was not
restarted after registration, or the agent's `.mcp.json` cannot be read.

**Doctor.** `MCP registration` reports a missing or unreadable `.mcp.json`;
`mcp tools` reports how many tools the profile exposes.

**Fix.** From the project, run `graphlume init --all`, which registers the
agents and refreshes their entries. Then restart the agent.

### The client reports the GraphLume server as failed to start (binary not found)

**Cause.** The registration names a binary that has moved or was uninstalled,
for example after an install into a different directory.

**Doctor.** `stale MCP entries` lists the entries that point at a missing
binary.

**Fix.** Run `graphlume init --all` from the project with the binary you want
on `PATH`. It rewrites the entries to the current binary.

### The agent's answers describe another repository, or `serve` says there is no index

**Cause.** `serve` answers from the project it was started in. The agent
started it from a different directory, or the registration names a different
`--project`.

**Doctor.** `index` and `index location` show the index that this project
resolves to.

**Fix.** Start from the right directory, or pass `--project /path/to/repo` in
the registration. Run `graphlume status` in that directory to confirm which
index answers.

### The client shows only some GraphLume tools (tool cap)

**Cause.** Some clients load only a limited number of tools from all their
servers. The tools GraphLume exposes depend on its profile: `minimal`,
`standard`, `full`, `compact` or `frontdoor`.

**Doctor.** `mcp tools` reports the profile and the number of tools it exposes.
`tool list` warns when that list changes between runs, which makes the
agent's prompt cache miss.

**Fix.** Choose a smaller profile in `~/.config/graphlume/config.yml`, for
example `mcp.profile: compact`. The profile is read there and rejected with a
clear message if it is not one of the five names.

### Two `serve` or `watch` processes on one index: only one writes (writer lease)

**Cause.** Several processes serve the same index. Exactly one of them holds the
writer lease (`writer.lease` beside the index) and writes. The others answer
reads and take over the lease within one poll period after the leader exits,
however it exits.

**Doctor.** `index location` warns when the index is on a network file system.
The lease is not reliable there, so two machines may both believe they lead.

**Fix.** Nothing is needed on a local disk. On a network file system, move the
index to local storage, or run one `serve` per index.

### The hook never fires, or every command passes through unchanged

**Cause.** The agent's hook is missing, its configuration cannot be read, or
another hook rewrites the same commands. A hook whose configuration cannot be
read passes every call through.

**Doctor.** `Claude hook` and `Claude session hook` check the agent's hook
entries; `hook configuration` checks GraphLume's own hook file; `hook
permissions` warns about an allow rule that covers every command; `other Bash
hooks` lists another hook that rewrites commands; `hook ledger` checks the
record the hook writes.

**Fix.** Run `graphlume init --claude` to write the hook entries again. For
the repository's git hooks, run `graphlume hooks install`. If another hook
rewrites Bash commands, keep one of the two: `graphlume clean --agents` takes
GraphLume's hooks out.

---

## Getting started

### `error: no index at /path/.graphlume/index.db — run 'graphlume init --index' first`

**Cause.** `resolve` and `watch` require the database file to exist. `index`
creates it when it is missing; `init --index` creates it with its configuration
and fills it. (`init --all` does the same and connects every coding agent it finds.)
`serve` reports the same condition with a slightly longer message,
`no index at ... — run 'graphlume init --index' first`, when it
is run from a terminal or with `--http`.

A `serve` that an MCP client launched (its standard input is a pipe) does not
exit: the client could only show that as "server disconnected". It starts,
lists its tools, and answers every call with "UNKNOWN — GraphLume is running,
but this project has no index yet", the directory, and the three commands to run there.
The answer's `index_status` is `absent`, the server's instructions say so at
connect time, and the same line is written to its log. Once the index exists
the running server answers from it; there is nothing to restart. It never
indexes on its own.

If the index is there but will not open, the server starts all the same and
every answer says why, with
`index_status` `newer` (made by a newer GraphLume: upgrade the binary the
answer names, then restart the agent's server; do not rebuild the index),
`outdated` (run `graphlume migrate`) or `unreadable`. The server
tries the index again on later calls. From a terminal or with `--http`,
`serve` exits with that reason.

**Fix.** `graphlume init --index`. If you expected an index to be there, check the path in
the message — you are probably in a subdirectory, or the wrong repository. Use
`--project /path/to/repo` to be explicit.

### `GraphLume is already set up for "<project>"`

**Cause.** `init` ran on a project that already has an index. It keeps the
index: running `init` again is safe.

**Fix.** Nothing. `graphlume index` updates the index, `graphlume init --all`
updates it and refreshes the agent registrations, and `graphlume init --force`
deletes it and starts over.

### `error: <path> is your home directory, not a project`

**Cause.** `init`, `setup`, `install`, `index`, `resolve` and `watch` refuse a
home directory, the folder that holds home directories, and a filesystem root.
Run there, they would read every folder in it (on macOS, that asks for access to
Music, Photos and the rest) and register the whole home directory with every agent.

**Fix.** `cd` into a project and run the command there, or pass `--project <path>`.

### `error: no committed index — run 'graphlume index' first`

Also seen as `no committed index revision — run 'graphlume index' first` (watch)
and `no committed index for this project — run 'graphlume index' first` (MCP).

**Cause.** The database exists and is migrated, but no index run has ever been
committed. `graphlume status` shows `Index: EMPTY`.

**Fix.** `graphlume index`.

If the underlying SQLite database cannot be opened or read (locked, corrupt,
or permissions), `index`, `resolve`, and `watch` surface the database error
instead of reporting `no committed index`.

### `error: project root "/some/path" is not a directory`

**Cause.** `--project` points at a file, or at nothing.

**Fix.** Point it at a directory. Three distinct messages come from the same
check in `internal/cli/root.go`, and they mean different things:

| Message | Means |
|---|---|
| `project root "/x" is not a directory` | The path exists and is a file |
| `project root "/x": stat /x: no such file or directory` | The path does not exist |
| `resolve project root "x": ...` | The path could not be made absolute — usually `os.Getwd()` failing under a deleted working directory |

---

## Configuration

### `error: repo config: parse .graphlume.yml: yaml: unmarshal errors: line N: field X not found in type config.RepoConfig`

**Cause.** An unrecognised key in `.graphlume.yml`. Repository config is decoded
with `KnownFields(true)`, so an unknown key is a parse error rather than a silent
no-op.

This is intentional and it is a security control. If the key you tried is
`accuracy`, `indexers`, `provision` or `runner`, you have hit the trust boundary:
repository config structurally cannot express execution settings. See
[security.md](security.md#repository-config-cannot-grant-execution).

**Fix.** For a typo, correct it against the reference in
[the user guide](USER_GUIDE.md#graphlumeyml--every-key-that-exists). For an
execution setting, move it to `~/.config/graphlume/config.yml`, which is yours.

### `error: user config /path/config.yml: parse: yaml: ...`

**Cause.** Malformed YAML in the user config. Unlike repository config, unknown
keys here are ignored — only syntax errors surface.

**Fix.** Fix the YAML.

### `error: accuracy.mode "x": want fast, auto or exact`

Plus the sibling validation errors:

```
accuracy.indexers.provision "x": want never, prompt or auto
accuracy.indexers.runner "x": want native or docker
mcp.profile "x": want minimal, standard, full, compact or frontdoor
context.max_graph_depth 50: want 1..10 (unbounded traversal is a DoS on large repos)
context.max_files 0: must be >= 1
```

**Cause.** A resolved-config value outside its permitted set. These run after
both files are merged, so the message does not say which file it came from.

**Fix.** `graphlume doctor` reports which config files were found, including the
user config path. Check the trusted one first — it is applied before the
repository's.

### My `.graphlume.yml` exclusion did not remove `.git` / `node_modules`

**Cause.** Working as designed. Repository excludes are **appended** to the
defaults, never substituted, and negated patterns (`!...`) in an exclude list are
discarded outright.

**Fix.** None available, and that is the point — a hostile repository must not be
able to make GraphLume index the object store.

### `field security not found in type config.RepoConfig`

**Cause.** There is no `security:` key, in either configuration file, so writing
it is a parse error rather than a setting that is silently discarded.

That is deliberate, and the absence is the control. Redaction runs
unconditionally in `pipeline.RegistrySink` before any file text reaches the
search index. A repository you cloned cannot express an opinion about redacting
its own secrets in either direction, which is stronger than a rule that lets it
turn redaction on but never off: there is no field to argue with.

**Fix.** Delete the `security:` block. If you need a secrets-bearing file kept
out of the index entirely rather than redacted, exclude it in `index.exclude` —
an excluded file is never read.

Verified: a repository containing `AKIAIOSFODNN7EXAMPLE` in a `.go` file and a
`.env` holding credentials indexes with no configuration set, and neither value
is findable:

```
$ graphlume search AKIAIOSFODNN7EXAMPLE
No files match "AKIAIOSFODNN7EXAMPLE".
```

(A control search for an ordinary identifier in the same file does match, so the
empty result is redaction rather than a broken index.)

---

## Indexing

### `error: indexing cancelled; previous revision left in place`

**Cause.** You interrupted `graphlume index --full`. The staging run is discarded
rather than published; a partial index that looks complete is worse than no new
index.

**Fix.** Re-run. The previous revision is untouched and still queryable. The
abandoned run's rows are cleaned up automatically at the start of the next
`graphlume index` (`ReclaimAbandoned`), and you will see
`level=WARN msg="reclaimed abandoned index runs" runs=[2]`.

### `--workers` or `--accuracy` seems to be ignored

**Cause.** Both flags take effect only on the **full** index path. Without
`--full`, `graphlume index` takes the incremental path and neither is applied.

They *are* validated on both paths, so a typo fails rather than being silently
discarded:

```
$ graphlume index --accuracy nonsense
error: --accuracy "nonsense": want fast, auto or exact          # exit 2

$ graphlume index --workers -1
error: --workers -1: must be zero (use the default) or positive
```

**Fix.** Add `--full` if you need the flag to do something. On an incremental
run without `--full`, `graphlume index` emits a warning on stderr unless
`--quiet` is set.

Two related behaviours:

- `graphlume index --accuracy nonsense` fails on every path, including an
  up-to-date index: validation runs before the path is chosen, because a typo in
  CI must not look like success.
- `--workers` defaults to half the CPUs, at least 4 (or every CPU on a smaller
  machine) and at most 8, and fewer when the soft memory limit cannot hold that
  many ([performance.md](performance.md#parallelism-and-peak-memory)).

### Files are missing from the index

`graphlume status` says how many files were parsed, how many are text only, how
many were over the size limit (naming the largest) and how many were skipped for
each other reason. For every path, query the `files` table:

```bash
graphlume query "SELECT path, size_bytes, parse_status, parse_error FROM files WHERE index_run_id = :run AND parse_status <> 'ok' ORDER BY size_bytes DESC"
```

The skip reasons and what each means:

| `parse_error` starts with | Cause | Fix |
|---|---|---|
| `too_large` | Over the size limit (2 MiB unless `index.max_file_bytes` sets another), or grew past it during hashing | Raise the limit, exclude the file, or accept the gap; see below |
| `binary` | NUL byte in the first 8000 bytes (git's own heuristic) | Expected |
| `symlink` | Symlinks are never followed, even inside the root | Expected; index the target directly |
| `symlink_escapes_root` | The link resolves outside the repository | Expected, and deliberate — see [security.md](security.md#symlinks-are-never-followed) |
| `irregular` | Socket, device or FIFO | Expected. Opening a FIFO would hang the indexer |
| `unreadable` | Permission denied, broken link, unreadable directory | Fix permissions |
| `control_char_in_path` | The path holds a control character (newline, tab, escape, DEL or a C1 control) | Expected, and deliberate — see [security.md](security.md#repository-text-cannot-forge-graphlumes-own-lines). Rename the file to index it |

A hidden file or directory that is absent has usually been left out by rule
and has no row at all: hidden directories are not indexed unless they are one of
a short list (`.github`, `.gitlab`, `.circleci`, `.devcontainer`, `.husky` and
the like), and hidden data and temporary files (`.report.json`, `.x.swp`,
`.DS_Store`) are not indexed. To index one, name it in `index.include` with its
dot, keeping `**` in the list: `include: ["**", ".tooling/**"]`. The rule is in
the user guide under "Hidden files and directories".

Two more:

- `no grammar for this file type` — neither the name nor the content is
  recognised, and the file is not small plain text: it is over 64 KiB, holds
  data, is a lock file or a log, or is named like a credential. The file is
  recorded and not indexed. `status` counts it under `Skipped` as `no_grammar`.
  To search one, map it to `text` in `index.language_overrides`.
- `text_only: plain text; …` — a small text file of no known language. Its text
  is indexed for `search`.
- `text_only: no definition query for "dockerfile"; …` — the grammar exists but
  ships no definition query, so no symbols can be extracted. The file's **text is
  indexed**: `graphlume search` finds a name that appears in it, `graphlume
  symbol` does not. 87 of the 202 grammars are in this group, mostly data and
  configuration formats; `graphlume languages --verbose` lists them.

### `graphlume index` says "up to date" after an edit

**Cause.** An incremental run reads a file only when it might have changed: a
file whose size and modification time match the index, and are more than two
seconds older than the previous run, is taken as unchanged without being opened
(on Linux and macOS its inode change time must be that old too). An ordinary
save always fails that test and is hashed. What can slip through is a same-size
edit whose modification time was deliberately restored on Windows, or one made
across a clock that stepped backwards or a network filesystem whose clock is
more than two seconds behind.

**Fix.** `graphlume index --rehash` reads and hashes every file. If that finds
the edit, the timestamps on that filesystem are not trustworthy; use `--rehash`
there. `graphlume index --full` rebuilds from scratch and is not needed for
this.

### `too_large: 6902462 bytes, over the 2097152 byte limit (index.max_file_bytes)`

**Cause.** The file is over the size limit. It is recorded with its size and is
neither parsed nor text-indexed. `graphlume index` and `graphlume status` count
these files and name the ten largest.

The limit is 2 MiB. Parsing costs memory in proportion to the source: a 2 MiB C
file takes about 0.9 s and 300 MB of process memory while it is parsed (the
measurements are in [performance.md](performance.md#the-size-limit)).

**Fix.** If the file is source you want indexed, raise the limit for the
repository, up to 8 MiB:

```yaml
# .graphlume.yml
index:
  max_file_bytes: 4194304
```

If it is generated or vendored, exclude it instead. An excluded file is never
read and is not reported.

### `budget_exceeded: parser stopped at byte N of M (line L) on …`

**Cause.** The parse was stopped before the end of the file. What was read is
indexed (`parse_status = 'partial'`); definitions after line L are missing, and
the index is `DEGRADED`. The text names the limit:

- `its iteration limit`, `its node limit`, `its stack depth limit`, `its memory
  budget`: the parser's own work limits, which are derived from the file's length
  and counted by the parser. The same file gets the same verdict on every machine.
- `the 1m0s wall-clock ceiling`: a last-resort safety net, for a file that stays
  inside every work limit and still does not finish. This one depends on machine
  speed, and the text says so.

`stopped_early: …` is the same outcome when the parser gave up for a reason of
its own. Before a file is recorded either way, it is parsed a second time by the
parser's other error-recovery route, and the attempt that read further is kept.

**Fix.** Nothing is required: the rest of the index is unaffected. If the file is
generated, exclude it. If it is ordinary source, it is worth reporting with the
file attached.

### `error: grammar "x" failed to load` / `tags query for "x" rejected: ...`

**Cause.** A grammar failed to initialise, or its tags query would not compile
against it. Recorded per language rather than failing the run, so one broken
grammar degrades that language only.

**Fix.** Not user-actionable. Report it with the language name.

### `parser panicked: ...`

**Cause.** A pathological file. It is contained to the file: the panic is
recovered and the run continues with `parse_status = 'failed'`.

**Fix.** Nothing required — the index is still published, as `degraded` rather
than `ready`. If the file is legitimate source you need indexed, it is worth
reporting with the file attached.

`parse exceeded 5s: context deadline exceeded` is what an older version recorded
for a file that did not parse within five seconds of wall-clock time. That limit
is gone: it made the result depend on how busy the machine was, and the parse it
gave up on kept running. See `budget_exceeded` above for what replaced it.

### `syntax_errors: N error nodes and M missing tokens, first at line L`

**Cause.** Not a failure. The parser read the file to its end and recovered from
input the grammar does not accept: `parse_status = 'partial'`, and the index is
not degraded by it. An error node is text the parser could not fit into the
grammar; a missing token is one it had to assume in order to continue.
When it recovered without leaving either, the text says `the parser recovered
from an error near line L that it left no error node for`.

This is common in valid code. Grammars do not run the C preprocessor, so a macro
call at file scope, a `#if` between the cases of a `switch` or a `#define` inside
an initialiser all produce error nodes. In redis, 408 of 1,025 C files have at
least one.

**Fix.** Usually nothing. If a definition near line L cannot be found, this is
why.

### `error: parse: CGO backend not compiled in; rebuild with -tags cgo_parser`

**Cause.** Something requested the CGO parsing backend in a default build.
GraphLume ships CGO-free.

**Fix.** Do not request it, or rebuild with `-tags cgo_parser` and accept that
you now need a C toolchain.

---

## Database and schema

### `error: apply schema: migration 0001_schema was modified after being applied (recorded ..., embedded ...); shipped migrations are immutable — add a new migration instead`

**Cause.** The sha256 recorded in `schema_migrations` does not match the migration
embedded in the binary. Either you edited a shipped migration, or you are running
a binary whose migrations diverge from the one that created this index.

Silently proceeding would mean two installs of the same version have different
schemas, and every bug report from that point on becomes unreproducible.

**Fix.** As a user: `graphlume init --force` to rebuild from scratch, or go back
to the binary that created the index. As a developer: never edit a shipped
migration — add `NNNN_name.sql` with the next version. See
[git-workflow.md](git-workflow.md#shipped-migrations-are-immutable).

### `error: SQLite build lacks FTS5 (ENABLE_FTS5 absent); search is unavailable — this indicates an unexpected modernc.org/sqlite build`

**Cause.** `modernc.org/sqlite` enables FTS5 through a codegen flag it does not
document, so GraphLume checks at startup rather than discovering it as a mangled
search result later. Seeing this means a replace directive, a vendored fork, or a
platform the codegen has not covered.

**Fix.** Check `go.mod` for a `replace` on `modernc.org/sqlite`. `graphlume doctor`
reports it as `[FAIL] fts5`; `init` refuses to proceed at all.

### `error: foreign_keys is off on N of 32 sampled connections; ON DELETE CASCADE would silently not fire and the graph would accumulate dangling rows`

**Cause.** The DSN pragmas did not take effect on pooled connections. This is the
check that catches the exact bug it was written for — pragmas are per-connection,
and configuring one connection out of eight leaves cascades silently broken.

**Fix.** Not user-actionable; it indicates a driver or DSN regression. Report it
with the Go and `modernc.org/sqlite` versions from `graphlume doctor`.

### `database is locked` / `database is busy`

**Cause.** Two processes writing at once — most often a `graphlume watch` running
alongside a manual `graphlume index`. SQLite is a single-writer store. The busy
timeout is 5 seconds by default.

There is **no bespoke GraphLume message for this**; the raw driver text arrives
wrapped by whichever call site hit it, typically
`registry: begin batch: database is locked` or
`read schema_migrations: database is locked`.

**Fix.** Stop the watcher, or wait. A hung query is worse than a clear error,
which is why the timeout is bounded rather than infinite.

### `database disk image is malformed` / `file is not a database`

**Cause.** The index file is corrupt or is not a SQLite database. As above, this
is raw driver text, not a GraphLume message.

**Fix.** `graphlume init`, then `graphlume index`. `init` finds the damage, moves
the damaged file aside as `index.db.damaged-<time>`, and creates a new index;
`index` fills it. The index is a derived artefact: everything in it is rebuilt
from the repository, except the notes agents stored with `annotate`, which stay
in the set-aside copy. (`init --all` works too, but it is the
onboarding wizard and also registers agents and writes rules.)

`graphlume doctor` finds this damage too, including pages corrupted in the
middle of the file while the header and schema still read: it runs SQLite's
`quick_check` over every page, reports the `index` check as failed with
`... is corrupt: ...` and the same fix, and exits 3. On a large index the
check stops after three seconds without failing; `doctor --verify-index` is
the complete check.

An MCP server checks the index as it starts. An index up to 64 MiB, or one
whose SQLite header or length looks wrong, is checked in full before the
server opens it; a larger one whose header reads is checked in the background,
so a session does not wait on it. Damage found either way is set aside and
rebuilt, and the answers say so until the rebuild finishes.

### `error: create index directory: permission denied`

**Cause.** `.graphlume/` cannot be created — read-only filesystem, or no write
permission on the repository root.

**Fix.** Fix permissions, or use `--project` against a writable copy.

---

## Graph integrity

### `graphlume doctor --verify-index` reports failures

```
[FAIL]  dangling edges  12 found — edges pointing at symbols that do not exist
error: 1 check(s) failed
```

| Check | Means |
|---|---|
| `dangling edges` | Edges point at symbols that do not exist |
| `orphaned symbols` | Symbols whose file row is gone |
| `unproven exact edges` | Edges claim compiler certainty without compiler evidence |
| `cross-run edges` | Edges join symbols from different index runs |
| `uncommitted visible runs` | More than one run is marked committed |

**Cause.** Any of these means the index is structurally corrupt. Historically the
first two were produced by foreign keys being off on most pooled connections; a
30-second soak generated 1,010 dangling symbols that way.

**Fix.** `graphlume index --full` rebuilds. If the failure recurs on a fresh index,
it is a bug worth reporting with the repository that triggers it — that is a
reproducer for a class of defect that is otherwise very hard to attribute.

### `error: registry: run 5 has 3 edge(s) with confidence=exact but source<>compiler`

**Cause.** A writer tried to publish an edge claiming compiler certainty without
compiler evidence. `CommitRun` re-validates the whole staging run before
publishing, so **the run is not published** — the previous revision stays.

**Fix.** Not user-actionable; it is a writer bug. The sibling messages are
`... edge(s) whose src symbol belongs to another run`, `... whose dst symbol
belongs to another run`, and `... symbol(s) whose file belongs to another run`.

### `error: registry: ReplaceFile "x.go": run 3 is committed and is not writable (pass registry.AllowCommittedRun() for incremental updates)`

**Cause.** Programmer error — an in-place write against a published run without
the explicit opt-in. Incremental indexing passes it deliberately; anything else
must not.

**Fix.** Not user-actionable. Report it with the command you ran.

---

## Watching

### `error: start watcher: watch: watched directory limit exceeded: 8192 directories, at "some/dir"`

**Cause.** The repository needs more than `DefaultMaxWatchDirs` (8192) watched
directories. The cap is set to be hit *before* Linux's historical
`fs.inotify.max_user_watches` default, so you get a clear GraphLume error instead
of an opaque kernel one.

The watcher refuses to start rather than covering part of the tree: a watcher that
quietly covers 60% of a repository is worse than one that refuses.

**Fix.** Exclude large trees in `.graphlume.yml`. Excluding removes them from the
walk *and* from the watcher's ignore predicate, so it fixes both problems at
once. `.git`, `node_modules` and `.graphlume` are already refused unconditionally,
so look for build output, caches and vendored SDKs.

### `watch "some/dir": no space left on device`

**Cause.** The kernel refused the watch. On Linux this is
`fs.inotify.max_user_watches` (or `max_user_instances`) exhausted. On macOS it is
the open-file limit, and the message is `out of file descriptors after N watched
directories`: GraphLume holds one descriptor per watched directory there and
none per file. On the BSDs, where fsnotify's kqueue backend is used, it is a
descriptor per directory and per file.

This arrives on the `Errors()` channel as a warning and degrades coverage rather
than ending the session.

**Fix.** Exclude large trees first. If the repository genuinely is that large,
raise the OS limit: `sudo sysctl fs.inotify.max_user_watches=524288` on Linux, or
`ulimit -n` on macOS.

### `level=WARN msg="watcher error" error="watch: backend: ..."`

**Cause.** A backend error while running — commonly
`fsnotify: queue or buffer overflow` during a large checkout. Events were dropped.

**Fix.** Usually self-correcting: the watcher re-diffs the working tree by content
hash on every batch rather than trusting the event stream, so a dropped event for
a file that is later touched is caught. If you suspect the index is stale after a
storm of changes, `graphlume index` reconciles everything.

### `watch` takes a long time to print "Watching", or an edit takes seconds to be noticed

**Start-up.** `watch` prints `watching N directories...` to standard error every
two seconds while it registers the tree, then reconciles, then prints
`Watching <project>: N directories (revision R), ready in T`. Ctrl-C works
throughout, and edits saved while it runs are picked up.

**An edit that takes a couple of seconds on macOS.** A file rewritten in place
(an append, some editors' default save) is found by a sweep of file sizes and
times that runs every two seconds, or less often on a tree that takes long to
sweep. A save made by writing a temporary file and renaming it, which is what
most editors do, is reported by the kernel at once. Linux and Windows report
both at once. See `watch` in the CLI reference for why.

### Edits are not picked up

Check in order:

1. Is the file excluded? Config exclusions are applied before anything else.
2. Is it in `.git`, `node_modules` or `.graphlume`? Those are refused
   unconditionally, whatever the configuration says.
3. Did the content actually change? The watcher re-diffs by hash, so a
   touched-but-identical file produces no update and is logged at **debug** only:
   `filesystem events produced no content change`. Run with `-v` to see it.
4. Was the file created inside a directory created moments earlier? That race is
   handled twice over: entries already inside a new directory are replayed as
   synthetic creates, and the watch on the directory is re-asserted one debounce
   later. The re-assertion is not belt-and-braces — on macOS/BSD, fsnotify
   v1.10.1 can register a watch on a newly created directory and then strip its
   write notifications while registering its own, leaving a directory that is
   watched, reports no error, and never fires again. See "A whole subdirectory
   goes quiet" below. If you can still reproduce a loss here, it is a bug worth
   reporting.

### A whole subdirectory goes quiet (BSD)

This is a fault in fsnotify's kqueue backend, which is why it can only occur on
BSD. GraphLume does not use that backend on macOS.

**Symptom.** Edits anywhere else in the repository are picked up, but nothing
inside one directory is ever reported. No error is logged, `Add` succeeded, and
the directory is in the watch list.

**Cause.** A race inside fsnotify v1.10.1's kqueue backend. When a directory is
created in a watched tree, fsnotify emits the create event and only afterwards
registers its own watch on it, sampling the current notification flags *before*
that event is delivered. GraphLume reacts to the event by adding its own watch —
and if that lands in the window between the sample and the write, fsnotify
re-registers the descriptor with the stale flags. kqueue's `EV_ADD` replaces
filter flags rather than merging them, so the write notification is dropped. The
window is microseconds wide and whether it is hit is decided by the scheduler.

**Fix.** Handled automatically by a re-assertion pass: every
directory registered while watching is re-watched, and rescanned, one debounce
period later, which is long after the window has closed. Nothing to configure.

If you still see this, restarting `graphlume watch` clears it, and
`graphlume index` reconciles whatever was missed.

### `level=WARN msg="watcher error" error="watch: N filesystem event(s) dropped because the queue was full"`

**Cause.** GraphLume buffers backend events so that registering watches for a new
subtree cannot stall the backend — a stalled backend is how inotify queues
overflow. The buffer holds 4096 events; a change storm larger than the consumer
can absorb overflows it.

**Fix.** The message is the recovery instruction: do not trust the last batch as
a complete picture. `graphlume index` reconciles the tree. Dropping here rather
than blocking is deliberate — it keeps every *later* event flowing, and it is
reported rather than silent, unlike a kernel-side overflow.

### `error: initial reconcile: ...`

**Cause.** The start-up reconcile pass failed. Files change while the watcher is
not running and while it is starting, so `watch` registers its watches and then
diffs the tree against the index before it reports ready; a failure here is
usually the same underlying problem `graphlume index` would report.

**Fix.** Run `graphlume index` and read its error, which is not wrapped.

---

## Resolution

### `error: --min-confidence "bogus": want exact, high, medium or low`

**Cause.** Invalid flag value.

**Fix.** Use `high`, `medium` or `low`. `exact` is accepted and is meaningful,
but not for `graphlume resolve`: the heuristic resolver never emits `exact`, so
`resolve --min-confidence exact` records nothing. On a *query* —
`graphlume references X --min-confidence exact` — it filters to compiler-proven
facts only, which is exactly what you want after `graphlume scip import`.

### Resolution rate looks low

```
  References:  55
  Resolved:    16 (29.1%)
  Ambiguous:   10
  Unresolved:  29  (no definition of that name is indexed: code outside this
               repository, or code in it that the index did not extract)
```

**Cause.** Usually correct, not broken.

- **Unresolved** means no definition with that name is in the index. Usually
  that is a standard-library or third-party call; on a Spring/JDBC codebase it
  is a large share of every file and there is nothing to fix. It is also what a
  call to code in this repository looks like when the index holds no definition
  for it: a language whose definitions are not extracted, a macro, a file that
  failed to parse. `graphlume languages` and the parse failures in
  `graphlume status` say which applies.
- **Ambiguous** means the resolver refused to guess. A name matching more than 8
  symbols produces no edge at all, by design.

**Fix.** If unresolved is high, check whether the dependency's source is actually
in the repository and not excluded. If ambiguous is high, the code uses very
common method names (`get`, `save`, `handle`) and there is genuinely no evidence
to disambiguate on. Compiler-backed SCIP resolution is the answer to that, and it
is built: `graphlume indexers list` reports whether an indexer for your language is
on `PATH`, `graphlume indexers install` provisions one, and `graphlume scip import`
ingests an index you already have.

### `graphlume resolve` reports nothing but references are clearly bound

Not a fault. `resolve` is idempotent, and `AddResolvedEdges` is `INSERT OR
IGNORE`, so a second run over an unchanged index reports the same reference and
resolution counts with `Edges: 0` — the edges already exist. Only a full re-index
or new references make it write again.

### `graphlume status` shows `Relationships: 0` after a successful resolve

It does not: `status` counts live rows — `SELECT count(*) FROM edges WHERE
index_run_id = ?` — along with files, symbols, parse failures and partial
parses, so it agrees with the database rather than with
`index_runs.edges_found`, a snapshot `CommitRun` writes once and `resolve` never
updates.

Verified on the payment fixture:

```
$ graphlume status | grep Relationships
Relationships:  1                 # after index, before resolve

$ graphlume resolve
  Edges:       16
  Data access: 7 statement(s), 7 bound to a declared table, 7 edges

$ graphlume status | grep Relationships
Relationships:  24
```

**`Relationships` is every edge in the run, not only `CALLS`,** which is why the
three numbers above reconcile as 1 + 16 + 7 rather than matching the `Edges:`
line. The 1 is the endpoint-to-handler edge indexing wrote on its own — both ends
are in the same file, so it needs no resolution pass. `graphlume scip import` adds
`REFERENCES` edges on top of all of it.

### Resolved edges disappeared

**Cause.** You ran `graphlume index --full`. A full rebuild creates a new revision
and retires the old one, including its edges. References are re-extracted but
start unbound.

**Fix.** Run `graphlume resolve` again after every `--full` rebuild.

---

## The analysis and capability commands

These share a property worth stating once: **an empty result is a result, not an
error, and each one prints its own coverage limits alongside it.** Exit code 0
with "nothing found" means the analysis ran and found nothing; it does not mean
the analysis was skipped. If you want a non-zero exit for CI, `graphlume arch` has
`--fail-on`, and `graphlume bench` has `--fail-on-regression`. The others do not.

### `graphlume arch` says "No architecture declared" and exits 0

**Cause.** No `architecture:` block in `.graphlume.yml`. This is not an error, and
it deliberately is not reported as zero violations either:

```
$ graphlume arch
No architecture declared.

Add an `architecture:` block to .graphlume.yml with the components of your system
and the rules between them. See 'graphlume arch --help'.
```

Reporting "0 violations" here would be a pass mark nobody earned. Components are
declared rather than inferred because checking code against a description
GraphLume generated from that same code finds nothing by construction.

**Fix.** Declare components and rules. Note that `--json` emits JSON on this path
too, with an `architecture_declared` field, so a script can branch on a field
rather than parse English.

### `graphlume config` or `graphlume deps` finds nothing

**Cause.** Usually coverage, and both commands say which:

```
$ graphlume config
No configuration keys found.

Declarations are read from .env, YAML, JSON, TOML and .properties files,
container environments, Terraform variables and Helm values; usage from
environment and config lookups in source and from Terraform and Helm
references. A key assembled at run time is not seen — that is a coverage limit,
not a finding about your code.
```

```
$ graphlume deps
No dependency manifest found.

Read: go.mod, package.json, pom.xml, build.gradle, requirements.txt,
pyproject.toml, Cargo.toml.
```

**Fix.** Check your manifest is one of the listed formats and is not excluded. A
service configured entirely through Kubernetes manifests reports nothing from
`graphlume config`, and that is the tool's limit rather than a fact about the
service.

### `error: parse "x.json": trace: unrecognised export format: expected OTLP/JSON (resourceSpans) or Jaeger UI JSON (data/traceID)`

**Cause.** `graphlume trace` reads an exported file in one of exactly two shapes.
A collector's native format, a protobuf export, or a zipped bundle is not one of
them.

**Fix.** Re-export as OTLP/JSON or Jaeger UI JSON. There is no live-collector
mode: the input is always a file the caller already holds, which is what keeps
the correlation reproducible and stops trace data leaving the machine.

### `error: parse "cases.yml": bench: case file contains no cases`

**Cause.** The YAML parsed but yielded no case list. `graphlume bench` expects a
top-level sequence, not a mapping — see `fixtures/bench/payment.yml`.

### `error: scip: index.scip: scip: parse index after 0 byte(s): ... proto: invalid field number`

**Cause.** The file is not a SCIP protobuf index. Truncated downloads and
HTML error pages saved under a `.scip` name both land here.

### `graphlume scip import` matched nothing, or matched a low fraction

**Cause.** Path reconciliation. An index built in a container or by a tool that
records absolute paths does not line up with GraphLume's repository-relative file
list. The command reports the fraction and prints examples:

```
37 of 276 document(s) matched no indexed file (87% matched).
  e.g. ../../../../../../../Users/you/Library/Caches/go-build/f8/...
```

**Fix.** If the unmatched paths share a leading directory the repository does not
have, re-run with `--path-prefix`. Paths under a build cache, as above, are
normal and need nothing — they are generated files the index never saw. An index
matching *nothing* is a hard error rather than an empty result, because zero
edges and no error is indistinguishable from a repository with no relationships.

### `scip import` reports `0 upgraded from heuristic`

**Not a failure**, and the command says so itself. SCIP records that one symbol
references another; it does not record that the reference is a *call*, and
GraphLume will not stamp a guess about that with `exact`. Compiler facts therefore
arrive as `REFERENCES` edges alongside the resolver's `CALLS` edges rather than
replacing them. An upgrade happens only where both agree on the relationship kind
*and* the evidence line.

Measured on GraphLume's own source with a `scip-go` index: 14,532 new edges, 905
already known, 0 upgraded. `graphlume doctor --verify-index` reported `unproven
exact edges  none` afterwards, which is the check that matters.

## Git metadata

### `git: path is not a repository`

**Cause.** A history operation was attempted against a plain directory. Note that
this is **not** an error for indexing: `graphlume index` treats a missing
repository as metadata that is simply absent, records an empty git revision, and
proceeds. GraphLume indexes extracted tarballs and vendored trees.

### `error: git: read HEAD: reference not found`

**Cause.** A repository with no commits yet.

**Fix.** Nothing required for indexing — the revision is recorded as empty.

### `Shallow clone: N commit(s) available`

**Cause.** The repository was cloned with `--depth`, which is the default for
most CI checkouts. `hotspots`, `bus-factor`, `owners` and their agent tools read
the commits the clone holds and stop at its boundary. The oldest commit is
counted but contributes no changed files, because the parent it would be
compared with was never fetched. Everyone and everything older than the depth is
absent, and the output says so instead of "the whole history was read".

**Fix.** `git fetch --unshallow`, or in GitHub Actions `fetch-depth: 0` on
`actions/checkout`. Nothing is needed if the recent commits are all you meant to
rank.

### `git: this is a shallow clone and the commit needed is older than the history that was fetched`

**Cause.** A revision such as `HEAD~20` or a base branch passed to
`impact --base` / `changes` names a commit beyond a shallow clone's
depth.

**Fix.** `git fetch --unshallow`, or fetch with a `--depth` that reaches the
base revision.

### `level=WARN msg="working tree has uncommitted changes; the index describes files on disk, not the commit"`

**Cause.** Informational. The index run is stamped with the HEAD SHA, but the
files indexed were the ones on disk.

**Fix.** None needed; be aware that the recorded revision is not a complete
description of what was indexed.

---

## Telemetry

### `unknown telemetry exporter "x" (want none, stdout or otlp)`

**Cause.** An invalid exporter name passed to `observe.ParseExporter`.

### `telemetry exporter is otlp but no endpoint is configured`

**Cause.** OTLP selected without an endpoint. There is deliberately no default
collector address, so a misconfiguration cannot send data somewhere by accident.

### `this graphlume build has no OTLP exporter; build with -tags otel to include it, or use the stdout exporter`

**Cause.** OTLP was requested from a build without the `otel` tag. Release
binaries leave the exporter out: nothing in them can turn telemetry on, and
the exporter linked about 10 MB of gRPC. Build with
`go build -tags otel ./cmd/graphlume` to include it.

### A test panics with `unsafe telemetry attribute "file.path": key contains "path", which names data GraphLume does not export`

**Cause.** Working as intended. The attribute validator panics inside a test
binary and scrubs in a release build, so a call site that attaches a path fails
the suite. The offending value is deliberately not included in the message.

**Fix.** Use the typed constructors in `internal/observe/redact.go` —
`observe.Language`, `observe.SizeBucket`, `observe.Confidence`, and so on.

---

## Doctor check reference

`graphlume doctor` prints one line per check, with a status of `ok`, `warn` or
`fail`. A `warn` does not change its exit status unless you pass `--strict`; a
`fail` does. The table names each check, when it reports a problem, and where
the fix is described. A check that is `ok` needs nothing.

| Check | Reports a problem when | Fix |
|---|---|---|
| `go runtime` | The Go runtime or platform the binary was built for is unusual | Informational; no action |
| `configuration` | A config file does not parse | Fix the file `doctor` names; see [Configuration](#configuration) |
| `user config` | `~/.config/graphlume/config.yml` is malformed | Fix the YAML |
| `repo config` | `.graphlume.yml` has an unknown or invalid key | See [Configuration](#configuration) |
| `restrictions` | The OS policy restricts a setting | Informational; the policy owner sets it |
| `rejected overrides` | A weaker layer tried to relax a policy setting | Remove the override; the policy applies |
| `os policy` | `/etc/graphlume/policy.json` is present but not accepted | Fix the policy file |
| `index` | No index exists, or it is unreadable | `graphlume init`, then `graphlume index` |
| `index location` | The index is on a network file system | Move it to local storage |
| `set-aside index` | Copies of an older index set aside during a rebuild remain beside it | Informational; they are deleted after 7 days, or delete them sooner if not needed |
| `sqlite` | The bundled SQLite cannot be opened | Reinstall the binary |
| `fts5` | The SQLite build lacks full-text search | Reinstall the binary |
| `schema objects` | Expected tables or indexes are missing | `graphlume index --full` |
| `storage` | Free pages take a large share of the database | `graphlume doctor --vacuum` |
| `disk` | The volume holding the index has less free space than the index's own size (warn), or too little for writers to continue (fail) | Free space on that volume; a paused watcher resumes by itself |
| `vacuum` | Reclaiming free space failed | Check disk space and permissions, then run `graphlume doctor --vacuum` again |
| `fts optimize` | Optimizing the search index failed | Run `graphlume index --full` |
| `size limit` | Files over `index.max_file_bytes` are not in the index | See [Files are missing from the index](#files-are-missing-from-the-index) |
| `parse status` | The index recorded parse failures | See [Indexing](#indexing) |
| `parse status age` | Parse statuses were written by an older version | `graphlume index --full` |
| `parser resilience` | Parser panics were recovered while building the index | See [`parser panicked`](#indexing) |
| `graph` | The graph could not be read | `graphlume doctor --verify-index` |
| `resolution` | No references were recorded | `graphlume index && graphlume resolve` |
| `deps.db` | The dependency database is missing or unreadable | Run the command that builds it again |
| `staged files` | Files an interrupted compiler pass wrote are still in the repository | Remove the files it names, then run `graphlume index` |
| `shipped toolchains` | A toolchain file in the full edition is missing or the wrong size | Reinstall the full edition |
| `offline proof` | This machine cannot index with full compiler proof offline | Install the missing indexer or pack; `doctor` lists them |
| `compiler proof` | GraphLume has no pinned compiler indexer to download for a language on this platform | Informational; install that indexer yourself for compiler proof |
| `network trust` | A proxy or certificate blocks downloads | See [Downloads fail with a certificate error](#downloads-fail-with-a-certificate-error-behind-a-proxy) |
| `audit redaction` | The audit log's redaction did not run as expected | Report it with `graphlume doctor --bundle` |
| `audit export` | An audit export (`audit.export_file`, `audit.syslog` or OTLP) has an address or file a server would refuse, or offline mode blocks a network export | Fix the path or address it names (syslog takes `udp://`, `tcp://` or `unix:///abs/path`; `unix://` is not supported on Windows; the export file cannot be the audit log itself), or unset `GRAPHLUME_OFFLINE` for a network export. Exports are off unless configured |
| `cache plugins` | Cache-warming plugins are enabled and send requests | Disable them if you do not want the requests |
| `semantic model` | The cached semantic model does not match its pin | Remove the cached model and let it download again |
| `tee ignore rules` | Logs of commands under `.graphlume/tee` are not excluded from git | Add the file `doctor` names to the ignore list it names |
| `guidance` | The agent's memory file has no rule for GraphLume | `graphlume init --all` writes the rule |
| `tool list` | The MCP tool list changes between runs | See [The client shows only some GraphLume tools](#the-client-shows-only-some-graphlume-tools-tool-cap) |
| `mcp tools` | The profile exposes more tools than the client loads | See the tool cap entry in [Agents and MCP](#agents-and-mcp) |
| `tool limit` | The profile exposes more tools than an installed client accepts | Set `mcp.profile: standard` in `.graphlume.yml`, or run `graphlume install --profile standard` |
| `MCP registration` | `.mcp.json` is missing or unreadable | See [The agent has no GraphLume tools](#the-agent-has-no-graphlume-tools) |
| `stale MCP entries` | A registration names a missing binary | See [binary not found](#the-client-reports-the-graphlume-server-as-failed-to-start-binary-not-found) |
| `mcp registration` | The agent's MCP entry is missing or unreadable | `graphlume init --all` |
| `Claude hook` | The Claude Code permission rules cannot be read | Fix that file |
| `Claude session hook` | The session-start hook is missing or duplicated | `graphlume init --claude` |
| `hook configuration` | GraphLume's hook file cannot be read | Fix the file `doctor` names, or delete it and run `graphlume init --claude` |
| `hook permissions` | An allow rule covers every `graphlume hook wrap` command | Narrow the rule |
| `hook ledger` | The hook's record cannot be written or read | Check the permissions of the `.graphlume` directory |
| `other Bash hooks` | Another hook rewrites the same Bash commands | See [the hooks entry](#the-hook-never-fires-or-every-command-passes-through-unchanged) |
| `Claude helper agents` | The hooks were written by an earlier version, so GraphLume cannot tell a helper agent's calls from its parent's | `graphlume init --claude` |
| `instruction file` | `CLAUDE.md` (with its imports) or `AGENTS.md` is over 16 KB, and an agent is sent all of it with every request | Keep what every task needs and move the rest to files the agent opens when it needs them |
| `git hooks` | The repository's git hooks are missing or out of date | `graphlume hooks install` |
| `repo build consent` | Repository build consent was withdrawn or is stale | Run `graphlume init` at a terminal to answer again |
| `status line` | The status line is not set up | `graphlume statusline install` |
| `plugin manifest` | The repository's plugin manifest is absent | Informational; the one-line registration still works |
