# User manual

This manual is organised by what you are trying to do. Every command shown here
has been run; every output block is real output, not an illustration.

> **What works today.** Indexing and incremental re-indexing, watching and a
> commit hook, heuristic reference resolution, graph traversal, the context
> engine, an MCP server (`serve`) with client registration (`install`, `agent`),
> compiler-backed `exact` confidence via `scip import` and its measurement
> (`accuracy`), the API and database surface (`api`, `db`), configuration,
> dependency and deployment analysis (`config`, `deps`, `infra`), architecture
> governance (`arch`), change safety (`impact`, `who`, `compile`, `verify`,
> `diff`), a local portal (`ui`), a federated view across repositories
> (`system`), runtime trace correlation (`trace`), graph export (`export`),
> generated documentation (`docs`) and the retrieval benchmark (`bench`).
>
> What is NOT built is stated per command rather than here, because a global
> "not yet built" list is the first thing to go stale — this one claimed four
> capabilities were missing while the same document went on to describe all
> four. Each command's section says what it does not cover, and
> [architecture.md](architecture.md) carries the whole picture.

## Contents

- **Getting the index:** [Installing](#installing) · [Initialising a project](#initialising-a-project) · [Indexing](#indexing) · [Watching](#watching) · [Re-indexing on every commit](#re-indexing-on-every-commit)
- **Making it accurate:** [Resolving references](#resolving-references) · [Importing a compiler-backed index](#importing-a-compiler-backed-index)
- **Asking questions:** [Querying the index](#querying-the-index)
- **Change safety:** [`impact`, `who`, `compile`, `verify`, `diff`](#change-safety)
- **Structural surfaces:** [API and database](#api-and-database-surface) · [Configuration and dependencies](#configuration-and-dependencies) · [Deployment manifests](#deployment-manifests) · [Architecture governance](#architecture-governance)
- **Working with agents:** [Serving the index to an agent](#serving-the-index-to-an-agent)
- **Seeing it:** [The portal](#the-portal) · [Across repositories](#across-repositories)
- **Runtime and measurement:** [Runtime correlation](#runtime-correlation) · [Documentation, export and the benchmark](#documentation-export-and-the-benchmark)
- **Health and configuration:** [Checking status](#checking-status) · [Diagnosing with `doctor`](#diagnosing-with-doctor) · [Configuration reference](#configuration-reference) · [Troubleshooting](#troubleshooting)

Per-command flags are in [CLI.md](CLI.md); task-shaped walkthroughs are in
[GUIDE.md](USER_GUIDE.md).

---

## Installing

Go 1.26+. Nothing else — no C compiler, no CGO.

```bash
go install github.com/satyendrakumarsingh/graphlume/cmd/graphlume@latest
```

Or from source:

```bash
git clone https://github.com/sutrakam/graphlume.git && cd graphlume
go build -o graphlume ./cmd/graphlume
```

Verify it:

```
$ graphlume version
graphlume dev (commit none, built unknown, darwin/amd64)
```

`version`, `commit` and `build_time` are injected with `-ldflags` at release
time. A source build reports `dev`/`none`/`unknown`, which is correct rather than
broken.

---

## Initialising a project

```
$ graphlume init
Initialized GraphLume for "payment-platform"
  Index:          /path/to/repo/.graphlume/index.db
  Schema version: 1 (1 migration(s) applied)
  Accuracy mode:  auto

Next: graphlume index
```

This creates `.graphlume/`, writes a `.gitignore` containing `*` inside it, and
applies the schema. It does **not** index anything.

The `.gitignore` is not a nicety. The registry contains a structural map of the
codebase — every symbol name, signature and doc comment — and must never be
committed.

`init` also verifies FTS5 is present in this SQLite build before migrating, so a
broken build is reported here rather than as mangled search results later.

Re-running `init` on an existing index keeps it:

```
$ graphlume init
GraphLume is already set up for "repo" (index at /path/to/repo/.graphlume/index.db).
  Update the index:   graphlume index
  Connect agents:     graphlume init --all
  Start over:         graphlume init --force
```

`init --all` on an existing index updates it instead of starting again, and a
damaged index is moved aside as a backup and rebuilt. `--force` deletes the
database and recreates it.

### Choosing the project root

Every command resolves a project root, defaulting to the current directory.
`--project <dir>` overrides it. The root must exist and be a directory:

```
$ graphlume --project /nope status
error: project root "/nope": stat /nope: no such file or directory
$ graphlume --project README.md status
error: project root "/home/me/src/shop/README.md" is not a directory
```

---

## Indexing

```
$ graphlume index
time=... level=INFO msg=indexing progress=10% files=1/10
...
Indexed payment-platform
  Revision:      1
  Files:         9 indexed, 1 skipped (10 discovered)
  Symbols:       41
  References:    55 (16 bound before publishing)
  Imports:       3
  Duration:      270ms (parsing, then writing the index)
```

`graphlume index` is **incremental by default**. It compares the working tree
against the committed revision by content hash and reparses only what changed. On
a fresh index there is nothing to compare against, so it falls through to a full
build automatically — which is why the first run above produced a full index
without `--full`.

A subsequent run with no changes:

```
$ graphlume index
payment-platform is up to date (10 files, revision 1, 26ms)
```

And with one file edited:

```
$ graphlume index
Updated payment-platform (revision 1)
  Added:     0
  Modified:  1
  Deleted:   0
  Unchanged: 9
  Symbols:   6 written
  Duration:  92ms
```

Note the revision number does not change. An incremental pass updates the
committed run **in place**, file by file, each in its own transaction. That keeps
the index continuously queryable, at the cost of not being atomic across the
whole pass — interrupt one and you get a consistent index that is partially
updated.

### Rebuilding from scratch

```bash
graphlume index --full
```

A full rebuild allocates a new revision, builds it invisibly, and swaps it in one
transaction. An interrupted rebuild leaves the previous revision exactly as it
was:

```
error: indexing cancelled; previous revision left in place
```

Use `--full` when you have changed exclude patterns, upgraded GraphLume, or want
to reclaim space from a long-lived incrementally-updated index.

**A full rebuild binds references before it publishes**, so the new revision
never appears with its references unbound. Compiler-proved edges are not part
of that: re-run `graphlume resolve` afterwards to bring them back.

### Flags

| Flag | Effect |
|---|---|
| `--full` | Rebuild from scratch instead of updating incrementally |
| `--workers N` | Parse concurrency. **Full path only** |
| `--accuracy fast\|auto\|exact` | Override the accuracy mode recorded on the run. **Full path only** |
| `--digest` | Print the registry digest (the determinism gate) |

The two "full path only" flags are worth knowing about, because nothing warns
you:

```
$ graphlume index --accuracy nonsense
error: --accuracy "nonsense": want fast, auto or exact      # exit 1, either path
```

Both flags are VALIDATED on both paths even though they only take effect on the
full one, because a typo in CI must not look like success. Nothing warns that a
valid-but-inapplicable flag is ignored, which is the remaining gap.

Also: `--workers` defaults to half the CPUs, from 4 to 8, and fewer when the soft
memory limit cannot hold that many — peak memory scales with worker count rather
than with repository size. See
[performance.md](performance.md#parallelism-and-peak-memory).

### What gets skipped, and why it is still recorded

A skipped file is written to the index with `parse_status = 'skipped'` and a
reason. It is not silently absent — "present but not indexed" and "not present"
are different facts, and confusing them makes an index look complete when it is
not.

| Reason | Meaning |
|---|---|
| `too_large` | Over the size limit (2 MiB, or `index.max_file_bytes`), or grew past it during hashing. Stored with the size and the limit |
| `binary` | A NUL byte in the first 8000 bytes — git's own heuristic |
| `symlink` | Symlinks are never followed, even when they stay inside the root |
| `symlink_escapes_root` | The link resolved outside the repository. See [security.md](security.md) |
| `irregular` | Socket, device or FIFO. Opening a FIFO would block the indexer forever |
| `unreadable` | Permission denied, broken link, or an unreadable directory |
| `lfs_pointer` | A Git LFS pointer file (its first line is `version https://git-lfs.github.com/spec/v1`): a stand-in for content not in the checkout, so there is nothing to index |
| `control_char_in_path` | The path holds a control character (newline, tab, escape, DEL or a C1 control); the file is never opened. See [security.md](security.md) |

Additionally, a file whose language has no definition query is recorded as
skipped with `text_only: no definition query for "markdown"; …`. Its text is
indexed for `search`; it has no symbols. 91 of the 206 grammars are in this
group, and 115 have a definition query.

`graphlume index` and `graphlume status` print the totals: how many files
parsed cleanly, with syntax errors or incompletely, how many are text only, how
many were over the size limit (naming the ten largest), and how many were
skipped for each other reason. See [CLI.md](CLI.md#status) for what each
`parse_status` value means.

### How a file's language is decided

The grammar a file is parsed with does not follow from its name alone. When two
grammars claim one extension, choosing by name would make every `.m` file
MATLAB, so an Objective-C codebase would produce no symbols; every `.h` C, so the
classes in a C++ header would be lost; every `.fs` Forth, which has no
definition query, so F# would be skipped. Detection looks at the file. In order:

1. **An override** in `.graphlume.yml` (`index.language_overrides`, below).
2. **An exact file name or compound suffix**: `Makefile`, `Dockerfile`,
   `CMakeLists.txt`, `Rakefile`, `Gemfile`, `BUILD`, `WORKSPACE`, `Jenkinsfile`,
   `Vagrantfile`, `.blade.php`. `Makefile.inc` is a makefile, not whatever
   `.inc` is.
3. **For an extension several languages share**, the `#!` line, then the content
   rules in the table below, then, for `.h` only, the neighbouring files.
4. **The extension**, for the great majority of files that have an unambiguous
   one. Their content is never looked at.
5. **The `#!` line**, for a name nothing above recognises. `#!/usr/bin/env bash`
   in a file called `sbt` is a shell script; `python3.11`, `python2.7` and
   `ruby2.7` are found under `python` and `ruby`; `exec scala "$0" "$@"` under
   `#!/bin/sh` is Scala. The interpreter must match exactly: `shx` is not `sh`.

Content rules read the first 8 KiB of the file and nothing else. They are tried
top to bottom and the first that matches decides; each is a literal marker,
optionally followed by a regular expression on the same line. There is no
statistical classifier: the same bytes always give the same language.

| Extension | Was | Rules, in order |
|---|---|---|
| `.m` | MATLAB | Objective-C: `@interface`, `@implementation`, `@protocol`, `@property`, `@end`, `#import`, any C preprocessor line. Mercury: `:- module`, `:- pred`. Limbo: `implement X;`. MUMPS: a line starting with `;`, a label followed by `;`, an indented `set`/`write`/`new`/`kill`/`quit`. Wolfram: `(* ... *)`, `BeginPackage[`. MATLAB: `function`, `classdef`, a `%` comment; failing those, an assignment ended by `;` or a bare `end` |
| `.mm` | XML | XML: starts with `<?xml` or `<map`. Objective-C++: the Objective-C markers or any preprocessor line |
| `.h` | C | Objective-C: the markers above. C++: `class Name`, `namespace`, `template <`, `using`, `public:`/`private:`/`protected:`, `virtual`/`explicit`/`constexpr` at the start of a line, a C++-only standard header (`<string>`, `<vector>`, `<cstdint>`), `std::`, `Name::method(`, `nullptr`, `noexcept`, `static_cast<`, `operator==(`, `__has_cpp_attribute`. Text inside an `#ifdef __cplusplus` block is ignored: a header that hides part of itself from C compilers is a C header. Otherwise the neighbours: beside `.cc`/`.cpp`/`.cxx`/`.hpp` files and no `.c` file it is C++; beside `.m`/`.mm` files and nothing else it is Objective-C. Otherwise C |
| `.hh` | C++ | Hack: starts with `<?hh`. C++: the C++ markers or a preprocessor line. Hack: a `function name(` together with a `$variable` |
| `.php` | PHP | Hack: starts with `<?hh`. Otherwise PHP |
| `.fs` | Forth | Filterscript: `#pragma rs`, `#pragma version`. GLSL: `#version N`, `precision mediump`, `uniform`, `varying`, `layout(`, `void main(`. Forth: `: name` in the first column, a `\ ` comment, `variable`, `create`. F#: `namespace`, `module`, `open`, `let`, `type`, `[<Attribute>]` |
| `.pp` | Pascal | Pascal: `unit x;`, `program x;`, `uses`, `begin`, `end.`, `{$mode`. Puppet: `class name {`, `define`, `node`, `include`, ` => `, `$var =`, a resource declaration. `Name.cs.pp` (a NuGet source transform) is whatever `Name.cs` is |
| `.v` | V | Coq: `Proof.`, `Qed.`, `Require Import`, `Theorem`, `Lemma`, `Definition`, `Inductive`. Verilog: `endmodule`, `always @`, `assign`, a backtick directive. V: `fn name(`, `import x`, `struct X {`, `mut`, ` := `. Verilog: `module name(`, `input`, `output`, `wire`, `reg` |
| `.inc` | Pascal | PHP: starts with `<?php`. HTML: starts with a tag. POV-Ray: `#declare`, `#macro`. Pawn: `native`, `stock`, `forward`. NASL: `include("x.inc");`. BitBake: `inherit`, `require`, `VAR = "value"`, a task body. SQL: `select`, `insert into`, `create table`, `flush x;`. Pascal: as above. C++: the C++ markers. C: `#include`, `#define`. Assembly: `mov a, b`, `db`, `equ` |
| `.bb` | BitBake | Clojure (Babashka): `(ns `, `(def`, `(require`. BitBake: as above. BlitzBasic: `Function`, `Type`, `Local`, `Global` |
| `.gs` | JavaScript | GLSL: `#version N`, `layout(`, `EmitVertex`. Gosu: `uses java.util.*`. Genie: `[indent=4]`, `init`, `def`. JavaScript: `function name(`, `var x =` |
| `.tl` | Teal | Type Language: `---functions---`, `name#1cb5c415 `. Teal: a `--` comment, `local`, `function`, `record`, `return` |
| `.es` | JavaScript | Erlang: a `%` comment, `-module(`, `main(_) ->`. JavaScript: `import`, `export`, `const`, `function`, `//` |
| `.pl` | Perl | Raku: `use v6`. Perl: `use strict`, `package X;`, `sub name`, `my $x`. Prolog: `:- directive`, `head :- body`, `fact(x).` Perl: `$x =`, `print ` |
| `.ts`, `.tsx` | TypeScript, TSX | XML (a Qt translation file, a Tiled tileset): starts with `<?xml`, `<!DOCTYPE` or `<TS`. Otherwise TypeScript |
| `.mat` | MATLAB | YAML (a Unity material): starts with `%YAML` or `--- !u!` |
| `.rd` | R | R documentation, which is markup and not R: `\name{`, `\title{`, `% Generated by roxygen2` |
| `.re` | C++ | C++ (a re2c scanner): a preprocessor line, `template <`, `/*!re2c`. Reason: `module`, `open X;`, `let`, `type` |
| `.lib` | nothing | Faust: `import("x.lib")`, `declare name "..."`, `library("`. Anything else stays unrecognised |

`.pkb`, `.pks`, `.plsql` and `.pgsql` had no mapping and now go to the SQL
grammar. `.cjs`, `.mjs`, `.mts` and `.cts` were already routed to JavaScript and
TypeScript by the grammar library.

GitHub Linguist's `heuristics.yml` is the public reference for telling these
languages apart, and several rules follow it; each one that does says so in
`internal/langdetect/rules.go`. They are not a copy: Linguist ranks several
hundred languages, and these choose between the grammars compiled in here.

**A language with no grammar is skipped under its own name.** Coq, MUMPS,
Mercury, Type Language, Pawn and a few others are recognised so that they are
*not* parsed as V, MATLAB or Teal. Such a file has an empty `language`,
`parse_status = 'skipped'` and `parse_error = 'no grammar for coq'`. Before, a
243 KB Coq proof was parsed as V for 2.5 seconds to produce nothing.

**When detection cannot tell, it says so.** A file whose extension is ambiguous
and whose content matches no rule keeps the old default and is recorded with
`detected_by = 'extension_ambiguous'`. Its language is a guess. `graphlume
status` counts these files, and they can be listed:

```
$ graphlume query "SELECT path, language FROM files WHERE detected_by = 'extension_ambiguous'"
```

`detected_by` is one of `override`, `filename`, `extension`, `shebang`,
`content`, `neighbours` or `extension_ambiguous`, or empty for a file nothing
was detected in. A plain `.h`, `.ts`, `.tsx` or `.php` that matches no rule is
`extension`, not ambiguous: the plain reading of those is safe.

What still cannot be settled from content, and needs an override if it matters:

- A `.h` with no C++ or Objective-C construct in it, in a directory with no
  source file beside it. It is read as C, which parses it correctly.
- A file whose only marker lies beyond the first 8 KiB, typically after a very
  long licence or a generated table.
- Extensions with no rule here. `.cls`, `.d`, `.sc`, `.rs`, `.gd`, `.ex`,
  `.cs`, `.sls`, `.pm`, `.t`, `.pro`, `.md`, `.x`, `.mod` and `.sql` dialects
  are each used by more than one language and still follow the extension.
- Angular templates. The Angular grammar has no extension, and a
  `*.component.html` rule was considered and left out: the name is a
  convention shared with other frameworks, and a template declares nothing a
  definition query can extract, so routing it would only turn a file that is
  skipped today (`html` has no tags query) into one that parses to nothing and
  marks the index degraded. `"*.component.html": angular` in
  `index.language_overrides` routes them if you want them parsed.

**Accuracy.** Run over GitHub Linguist's sample tree (3,443 files, where the
folder is the true language), counting a file as right when it reaches the
grammar for its language, or no grammar when its language has none:

| Extension | Files | Right before | Right now | Left ambiguous |
|---|---|---|---|---|
| `.m` | 96 | 39 | 96 | 0 |
| `.h` | 66 | 37 | 66 | 0 |
| `.v` | 38 | 9 | 38 | 0 |
| `.inc` | 36 | 5 | 34 | 2 |
| `.hh` | 28 | 1 | 28 | 0 |
| `.pl` | 16 | 10 | 15 | 1 |
| `.php` | 14 | 12 | 13 | 0 |
| `.fs` | 13 | 1 | 12 | 1 |
| `.pp` | 10 | 4 | 10 | 0 |
| `.re` | 10 | 4 | 10 | 0 |
| `.gs` | 9 | 2 | 9 | 0 |
| `.ts` | 9 | 7 | 9 | 0 |
| `.bb` | 6 | 2 | 6 | 0 |
| `.tsx` | 5 | 4 | 5 | 0 |
| `.es` | 4 | 2 | 4 | 0 |
| `.tl` | 4 | 2 | 4 | 0 |
| `.mm` | 3 | 1 | 3 | 0 |
| `.rd` | 2 | 0 | 2 | 0 |
| `.mat` | 1 | 0 | 1 | 0 |
| `.pkb`, `.pks`, `.plsql`, `.pgsql` | 4 | 0 | 4 | 0 |
| no extension | 134 | 97 | 133 | 0 |
| every other extension | 2,935 | 2,513 | 2,513 | 0 |

Read the "now" column with one caveat: the rules were written against these
files, so it is an in-sample figure and a different corpus will score lower. The
`.h` row is content only, because in this tree a file's directory is its
language and the neighbour rule would be reading the answer. The table is
reproduced by `TestLinguistSamples` in `internal/langdetect`, which names the
files still wrong.

Three repositories the rules were not written against, headers only, since
`.h` is the extension where a wrong answer is easiest to give in both
directions:

| Repository | `.h` files | Result |
|---|---|---|
| git (C) | 346 | 346 C |
| redis (C, with vendored dependencies) | 344 | 340 C. 4 C++: two Qt adapters and one MSVC test helper that are C++, and one CRoaring header that is C and C++ in one file |
| leveldb (C++) | 56 | 52 C++. 4 C: the C API header and three headers that hold only macros |

**Cost.** Detection runs for every file. An unambiguous extension costs about
0.2 µs and reads nothing. An ambiguous one is decided from bytes the walker has
already read to hash the file; no file is opened twice. A full 8 KiB window with
no marker in it, the worst case, costs about 80 µs.

---

## Watching

```
$ graphlume watch
Watching payment-platform (revision 1). Press Ctrl-C to stop.
```

Runs until interrupted. Editors emit bursts of filesystem events for a single
save, so changes are debounced (`--debounce`, default 300ms) and coalesced before
any reparsing happens.

Two design decisions you will notice in practice:

**It reconciles before watching.** Files change while the watcher is not running
— a branch switch, a pull, an edit between sessions. Starting straight from the
existing index would leave those changes invisible until the affected file
happened to be touched again. If anything changed, you see it at startup:

```
level=INFO msg="reconciled changes made while not watching" added=0 modified=3 deleted=1
```

**It re-diffs rather than trusting the event batch.** A filesystem event says a
path was touched, not that its content differs — editors rewrite files unchanged,
and formatters run on every save. A touched-but-identical file costs a hash, not
a reparse, and is logged at debug rather than info.

Directories are never watched if they are ignored, and `.git`, `node_modules` and
`.graphlume` are refused **unconditionally**, regardless of configuration. `.git`
alone would burn scarce OS watch descriptors to deliver thousands of events
nobody wants, and watching `.graphlume` would feed GraphLume's own writes back to
itself.

The watcher caps itself at 8192 watched directories — chosen to be hit *before*
Linux's historical `max_user_watches` default, so you get a clear GraphLume error
rather than an opaque kernel one. Exceeding it at startup is a hard failure:

```
error: start watcher: watch: watched directory limit exceeded: 8192 directories, at "some/dir"
```

A watcher that quietly covers 60% of a repository is worse than one that refuses
to start. A user who has raised the OS limit can raise the cap with
`freshness.max_watch_dirs` in the user config.

Errors encountered while running (a lost watch descriptor, a permission problem
on one directory) degrade coverage rather than ending the session, and are
reported as warnings.

---

## Re-indexing on every commit

`watch` follows edits; a hook follows commits, and needs nothing running.

```bash
graphlume hooks install
graphlume hooks status
graphlume hooks uninstall
```

`install` writes a Git `post-commit` hook that re-indexes after each commit, so
the portal and any connected agent describe the commit you just made rather
than the one you made on Tuesday. The block is written inside marked
delimiters: an existing hook is appended to, never replaced, and `uninstall`
removes exactly the marked block. The hook runs detached and swallows every
failure, because a hook that can fail a commit is a hook people delete.

```
$ graphlume hooks status
post-commit: not installed
The index is only as current as the last 'graphlume index'.
Install it with: graphlume hooks install
```

A stale index is worse than no index, because it looks current. Pick one of the
two mechanisms and leave it on.

## Resolving references

Binding references requires the complete symbol table, which does not exist
until every file is parsed, so it is a second pass. `graphlume index` runs the
binding passes itself before it publishes a revision; `graphlume resolve`
repeats them and adds the compiler passes (go/types, SCIP) that prove edges.

**A Go package that stops parsing keeps its last compiler proof.** A syntax error (an edit in progress) makes the type check skip the package, so it can prove nothing about calls into or within it. GraphLume keeps what the last build that could parse the package proved: those edges stay `exact`, and their detail says `go/types (built in); compiler proof carried from the last build that could parse package p`. `index`, `watch` and `index --full` over an existing index all behave this way; a first index of a broken tree has nothing to keep. The proof is dropped when the package, the file or the symbol it points at is gone, when the line of the call was rewritten, and when the package parses again and the check no longer proves it; files the check never reads (other platforms' build constraints, `vendor`, `testdata`) carry nothing. Under the default incremental engine, an edge evidenced in the very file you edit in that pass is not kept (engine v2 keeps it).

```
$ graphlume resolve
Resolved payment-platform (revision 1)
  References:  55
  Resolved:    16 (29.1%)
  Ambiguous:   10
  Unresolved:  29  (no definition of that name is indexed: code outside this
               repository, or code in it that the index did not extract)
  Edges:       16
    high:    16
  Duration:    29ms
```

Read those numbers as reported, not as a score to maximise:

- **Unresolved** means the name matched nothing in this repository. Almost always
  a standard-library or third-party call — Spring, JDBC, a test framework. Real,
  but outside the index. It is recorded rather than hidden, because "how much of
  this repository can we actually resolve" is a question the tool has to answer
  honestly.
- **Ambiguous** means the resolver refused to guess. A name matching more than
  `MaxCandidates = 8` symbols produces **no edge at all**. Binding to an
  arbitrary one is a coin flip presented as a fact; binding to all of them floods
  the graph and makes every downstream traversal useless.

### The confidence tiers

Each tier exists because it rules out a specific way of being wrong. They are
tried in order:

| Tier | Evidence | Confidence |
|---|---|---|
| 1 | Defined in the same file | `high` |
| 2 | Receiver type matches the candidate's owner | `high` |
| 2b | Receiver matches several candidates (an overload set) | `medium` |
| 3 | Same package directory | `high` |
| 4 | Single match in an imported package | `high` |
| 4b | Several matches among imports | `medium` |
| 5 | Unique exported name anywhere in the repository, no import evidence | `low` |

Tiers 1–4 each require the evidence to yield a **unique** candidate before
claiming `high`. Nothing in this resolver ever emits `exact`; that is reserved
for compiler-backed SCIP data and is enforced in Go, in a SQL `CHECK`, and again
at commit time.

`--min-confidence high|medium|low` drops bindings weaker than the given level
instead of recording them. An invalid value is rejected:

```
$ graphlume resolve --min-confidence bogus
error: --min-confidence "bogus": want exact, high, medium or low
```

### `status` and resolved edges

`status` counts the `edges` table and agrees with what `resolve` reported:

```
$ graphlume resolve
  Edges:       1
$ graphlume status
Relationships:  1
```

The `index_runs.edges_found` column is written only by `CommitRun` and is not
updated by `resolve`. `status` does not read it, so the stored column and the
reported count can disagree; the reported count is the accurate one.

---

## Importing a compiler-backed index

```bash
graphlume scip import build/index.scip
```

`resolve` builds a call graph by inference and tops out at `high` confidence,
honestly — binding `svc.updateStatus()` to a definition needs a type for `svc`,
which needs the build graph. A SCIP index is what a compiler concluded, and it
is the only input GraphLume accepts as proof.

Use this when the index already exists. CI usually has the toolchain and the
build cache that a developer's machine may not; `graphlume indexers install`
provisions and runs those tools locally, and this is the path for an index you
already have.

Order matters — index, resolve, then import:

```bash
graphlume index
graphlume resolve
graphlume scip import index.scip
```

### What it does to the graph

Relationships the compiler proved are written with confidence `exact` and source
`compiler`. Nothing is ever downgraded, so importing a stale index cannot weaken
the graph, and importing the same index twice is a no-op.

**Expect most facts to arrive rather than upgrade.** SCIP records that one symbol
references another; it does not record that the reference is a *call*, and
GraphLume will not stamp a guess about that with `exact`. So compiler facts land
as `REFERENCES` edges and sit alongside the resolver's `CALLS` edges instead of
replacing them. Where both describe the same relationship at the same line, the
weaker edge is upgraded in place rather than duplicated — and the report says
which happened, because "the compiler found 4,000 new relationships" and "the
compiler confirmed 4,000 known ones" are different facts.

Measured on GraphLume's own source, with a 5.4 MB index from `scip-go`:

```
scip-go 0.2.7: 219 document(s), 195 matched
symbols: 3005 matched, 10277 with no counterpart in the index
edges:   11353 new, 0 upgraded from heuristic, 664 already known
         50833 reference(s) point outside the indexed repository
         2457 reference(s) the indexer attributed to a file rather than a definition were skipped
duration: 415ms
```

### Reading that report

**It never adds symbols.** A definition the compiler found that GraphLume has not
indexed is reported, not invented — writing symbols into a published index is
what the two-phase swap exists to prevent.

**A large "no counterpart" count is normal.** A compiler sees local variables,
struct fields and generated declarations that a tags-based extractor never
emits, which is why 10,277 of 13,477 above are unmatched with nothing wrong. Only
a very low match *rate* suggests the index and the working tree have diverged,
and the command says so when it does.

**References pointing outside the repository are normal too** — a call into a
third-party package has no symbol here to attach to. They are counted rather
than dropped silently, because otherwise "SCIP produced fewer edges than I
expected" is undiagnosable.

### When nothing matches

Paths are the usual failure. An index built in a container records paths like
`/build/repo/src/Main.java`. GraphLume reconciles those against its own file list
and reports how many documents matched; if that fraction is low it prints
examples. When they share a leading directory the repository does not have:

```bash
graphlume scip import index.scip --path-prefix src
```

An index that matches *nothing* is a hard error rather than an empty result,
because zero edges and no error is indistinguishable from a repository with no
relationships.

### Verifying the result

```bash
graphlume references updateStatus --min-confidence exact
graphlume doctor --verify-index
```

The first shows only compiler-proven facts. The second re-checks that every
`exact` edge in the store carries `source=compiler` — the invariant this whole
path exists to uphold, enforced in Go, in a SQL `CHECK`, and again here.

---

### `accuracy` — precision, recall and F1 on your repository

```bash
graphlume accuracy
graphlume accuracy --json
```

Once a compiler-backed index is imported, this adjudicates every heuristic
`CALLS` edge against it and reports precision, recall and F1 per language and
per confidence tier. Recall is restricted to call sites the compiler resolved
to exactly one definition, which is what makes the denominator sound: SCIP
records references, a superset of calls, and dividing by every reference would
penalise the resolver for correctly declining to emit a call edge at a type
annotation.

A language with no SCIP index imported reports `NOT MEASURED`. It is never
shown as 0% and never dropped from the table, because an unmeasured language
that reads like a measured one is the single failure a trust report cannot
survive. The numbers this project publishes, and how they were produced, are in
[accuracy.md](accuracy.md).

### `languages` — which languages resolve, and how far

```
$ graphlume languages
TIER              COUNT  WHAT YOU GET
typed             12     definitions, imports, receiver discrimination by arity or class — references can reach 'high'
resolved          35     definitions and imports — references bind across files
parsed            68     definitions and search only — no cross-file references claimed
with definitions  115
text only         91     no definition query: full-text search only, no symbols
```

The tiers are computed from what the parser can do at run time, so this output cannot
disagree with what the binary does. Read it before trusting an empty
relationship result: a `parsed`-tier language never produces a caller, and the
absence is a property of the tier, not of the code. `--verbose` lists the
parsed-tier grammars too.

## Querying the index

Six commands answer the same questions the MCP tools do, against the same
index, without an agent or a server in the loop. Use them when you want to know
what an agent was told, when you are scripting a CI check or a git hook, or when
you simply want to look something up.

All of them require a committed index — run `graphlume index`, then
`graphlume resolve` for anything relationship-shaped. All of them take `--json`.

### `search` — full-text across indexed files

```bash
graphlume search "callback"
graphlume search "idempotency" -n 50
```

Identifiers are indexed by their parts, so `callback` matches
`handlePaymentCallback` and `PaymentCallbackController`.

This searches **text**. It covers indexed files only: binary, generated and
oversized files are recorded in the index but carry no searchable text, and
secrets are redacted before storage, so a committed API key is not findable
here. An empty result says so rather than implying the term is absent.

### `symbol` — definitions by exact name

```bash
graphlume symbol TransactionService
graphlume symbol handle --kind method
```

Exact, not fuzzy. Asking for `TransactionService` returns that type, not the
forty symbols whose names contain it — a fuzzy symbol lookup is a guess, and an
agent acting on the wrong definition is worse off than one told nothing matched.
Use `search` for partial matches.

Each result reports the confidence of the **extraction** and its source, so a
compiler-proven definition is distinguishable from a parsed one.

### `references`, `callers`, `callees` — relationships

```bash
graphlume references updateStatus          # everything pointing at it
graphlume callers updateStatus             # narrower: call edges only
graphlume callees updateStatus             # what it depends on
graphlume callers Save --path svc/repo.go  # disambiguate
graphlume callers Save --min-confidence high
```

`references` is the broadest: calls, imports, implementations, extensions and
plain references. `callers` counts call edges only — an import is a reference
but not a call. `callees` looks the other way.

Every edge carries the confidence that justified it and the file and line that
evidences it, so each claim is checkable rather than taken on faith.

**An empty result is never presented as proof of absence.** It reports the
index's measured resolution coverage instead:

```
No callers found.

47% of 12988 references are bound to a definition (6486 point outside this
repository, 454 were too ambiguous to bind). An empty result is a lower bound,
not proof that nothing uses this symbol.
```

That distinction matters more than any other output in this tool: "nothing calls
this method" means it is safe to delete, and "nothing I could resolve calls this
method" means nothing at all.

**And where the index knows why, it says why.** Coverage tells you how much to
trust an empty answer in general; it does not tell you what happened to the name
you asked about. Every reference records its own outcome, so an empty result that
has unbound references to that exact name is diagnosed rather than merely
reported:

```
No callers found.

WHY: 3 reference(s) to "Persist" were seen and not bound.
  use/u.go:5    ambiguous, receiver "s"
  cmd/main.go:22  ambiguous, receiver "store"
  api/handler.go:91  unresolved

  "ambiguous" means the reference was found and GraphLume could not decide which
  definition it meant; "unresolved" means it resolved outside this repository.
  Either way the call may well exist — this is a blind spot, not an absence.
```

Three situations produce an identical empty result in every other tool in this
category: the call does not exist, the file never parsed, or the reference was
seen and could not be bound. They have three different remedies, and only the
third is a GraphLume limitation you can route around — by passing `--path` to
disambiguate, or by importing a SCIP index so the compiler decides instead.

References that bound successfully are deliberately not listed here. They are
already visible as edges, and repeating them would bury the rows that are the
problem.

When several definitions share a name, the query answers for the first and then
lists the others so you can re-run with `--path`. It never picks one silently.

### `context` — the pack an agent would receive

```bash
graphlume context "Add idempotency to payment callback processing"
graphlume context "fix the debounce timer" --show-excluded
```

Assembles a bounded, ranked context pack — the same thing `context`
serves over MCP, printed for a human.

The output leads with how the task was **understood**, because almost every bad
pack comes from a misread task rather than from bad ranking, and seeing the
interpretation first turns a baffling result into an obvious one. Every item
carries the reason it earned its tokens. `--show-excluded` lists what was
considered and cut, with the reason for each — a bounded answer is only
trustworthy if the boundary is visible.

`--max-files`, `--max-symbols` and `--max-lines` override the configured budget
for one run.

---

## Change safety

The commands that answer "what does this change put at risk", before and after
it is made. `impact` and `who` read a change; `compile` and `verify` bracket
one; `diff` compares two indexed states of the code. Every one of them reports
a lower bound and says so: files the index holds no symbols for are named, not
counted, and an empty result is "nothing found", never "nothing breaks".

### `impact` — the blast radius of a git range

```bash
graphlume impact --base HEAD~1 --head HEAD
graphlume impact --base main --head my-branch --depth 3
graphlume impact --base origin/main --json           # the form a CI gate consumes
```

Reads the files the range changed, finds the symbols defined in them, and walks
*inward* to everything that depends on each. The direction is the point: a
change threatens the code that depends on it, not the code it calls, so this
walks callers. Renamed and deleted files are seeded under the name the index has
for them, since those are the two changes most likely to break a caller and the
ones a naive diff would report as empty.

Nothing here checks out or re-indexes. The range is read from the repository
and the symbols from the committed run, so the index may describe neither end
of the range. That case is reported as **STALE INDEX** at the top rather than
answered quietly, because every symbol in a stale report is about other code:

```
$ graphlume impact --base HEAD~6 --head HEAD
Blast radius of HEAD~6..HEAD

UNVERIFIED PROVENANCE

  STALE INDEX: this index was built at commit c91cf807, which is neither end of the
  analysed range HEAD~6..HEAD. … Re-run `graphlume index` at one end of the range and ask again.

13 files changed; 192 changed symbols found in the index, 192 analysed.
144 symbols at risk through recorded references, plus 0 reachable only through dispatch.
Riskiest change: internal/resolve/infer/language.go:For — risk moderate (59/100, certainty low).
  This is the MAXIMUM over the changed symbols, never a total: two risks of 40 do not make an 80.
```

### `who` — who has context on the code a change can reach

```bash
graphlume owners PaymentService.capture
graphlume owners pkg.Decode --depth 2 --commits 500
```

Computes the blast radius of a change to a symbol, then asks git history who
has touched the files it lands in, ranked by how much of the radius they have
touched. This is not CODEOWNERS: CODEOWNERS routes by the directory a file sits
in, which answers "who administers this path" and not "who has seen the code
this change can break". A two-line edit to a shared decoder reaches thirty call
sites in six packages, and the person listed for the decoder's directory may
never have touched any of them.

What it reports is context, not ownership, and every limit is printed with the
answer: git records that somebody changed a file, not that they understand it,
own it, or still work here; attribution is per file; the history window is
bounded; an identity is an address. A name matching more than one definition is
refused rather than guessed:

```
$ graphlume owners Execute
"Execute" matches 2 definitions. Re-ask with a fully-qualified name:

  internal/cli/root.go:Execute             internal/cli/root.go:192
  internal/indexer/orchestrate.go:Execute  internal/indexer/orchestrate.go:477
```

### `compile` — the brief an agent should have been given

```bash
graphlume compile "Add idempotency to payment callback processing"
```

Turns a one-line request plus the assembled context into an explicit task
contract: goal, scope with a reason per item, what is deliberately out of scope,
constraints, acceptance criteria, risks — and the questions it could not answer.

The thesis is that most bad agent output comes from an under-specified task
rather than a weak model. An agent told "add idempotency" invents the scope, the
constraints and the definition of done. A contract states them.

**Everything is derived; nothing is invented.** Every constraint and risk carries
the file or symbol it came from — a test file in scope produces "existing tests
must still pass", an endpoint produces "changing the route is a breaking change",
a table produces "a schema change needs a migration". A constraint that cannot
cite evidence is an opinion, and is not emitted.

The **Unknowns** section is never suppressed. A contract that pretends to be
complete is worse than one that names its gaps.

This does not call a model and does not write code.

A contract is compiled **with** the architecture rules in force and the blast
radius of the symbols it scopes, not from the context pack alone — a brief that
cannot say which rule the change must respect, or what the change would reach, is
a scope statement rather than a contract. Those two sections are also what
`graphlume verify` later checks the finished change against.

### `verify` — did the change honour the contract?

```bash
graphlume compile "Add idempotency to payment callbacks" --json > contract.json
# ... the change gets written ...
graphlume verify --contract contract.json --changed "$(git diff --name-only | paste -sd, -)"
```

The second half of the loop, and the half nothing else in this category has.
`compile` says what the task is; `verify` asks whether the change that followed
stayed inside it. With a contract, four questions:

1. Did the change stay in the contract's declared scope?
2. Did it violate a declared architecture rule?
3. Did it miss a caller the blast radius flagged?
4. Do the tests the contract named still cover the changed symbols?

Without one, and alongside one, `verify` reads the change itself: the working
tree against `HEAD` by default, or against `--base <rev>`, with both sides of
each changed file. It reports callers left behind by a changed or removed
signature, changed definitions no test reaches and edited tests that reach none
of them, tables newly written and configuration key names newly used (never
their values), and policy rules broken or credential files touched. The MCP
`prompt` tool returns a compact contract to pass back with `--contract` when
called with `contract: true`. The full table is in
[the CLI reference](CLI.md#verify).

**Facts and leads are rendered differently, and the distinction is the point.** A
violation on a compiler-proven edge is a fact. The same violation on a heuristic
edge is a lead, because the edge itself may be wrong. Presenting the two
identically makes the report either alarmist or ignorable, and both end with the
gate switched off.

Exit codes, because CI branches on them and never reads the prose:

| Code | Disposition | Meaning |
|---|---|---|
| 0 | `pass` | every question was asked, nothing was found |
| 0 | `advisory` | findings exist, all of them leads |
| 1 | `fail` | at least one fact |
| 2 | `unverified` | there was nothing to check against |

`--fail-on-leads` promotes `advisory` to exit 1, for a team that wants the
stricter gate. `--min-confidence` raises the floor above the contract's own.

`unverified` is deliberately **not** `pass`. "We looked and found nothing" and
"there was nothing to look at" must not render the same, or the gate silently
stops gating on the day contract generation breaks and nobody notices.

For the same reason every report prints a **NOT CHECKED** and an **UNKNOWN**
section: symbols excluded because every path to them crossed an edge below the
confidence floor, exclusions it declined to enforce, and questions the repository
gave it no way to answer — a repository that declares no architecture is told so,
rather than being passed on a rule check that never ran.

Two things it deliberately does not do. It does not shell out to git: a verify
that ran its own `git diff` would disagree with the caller about staged, unstaged
and untracked files. And it will not invent a contract — with no `--contract` it
fails rather than checking a change against nothing.

**Scope is symbol-level, and one file routinely holds both sides.** The context
engine ranks each symbol on its own, so a file can supply symbols the task needs
and symbols it does not. An edit to such a file is not reported as out of scope;
the exclusion it declined to enforce is counted in UNKNOWN instead.

**The blast radius includes symbols reached by interface or virtual dispatch**,
and each one says so rather than citing a call site. A dispatch reach *has* no
call site — nothing names the symbol, which is exactly why a human reviewer
misses it, and exactly why it belongs in the radius. It is reported as a claim
about reachability, never as a proven call.

### `diff` — what changed about the code's facts

```bash
graphlume diff --from 41 --to 42
graphlume diff 8f3c1ab..a19d7e0
graphlume diff --from-index ../release-1.4/.graphlume/index.db --from 8f3c1ab
```

Not changed lines — changed **facts**: symbols added, removed, moved or orphaned;
relationships added, removed or re-graded; endpoints whose handler changed;
tables that gained or lost a reader or a writer. *"This endpoint now writes
`refunds`"* and *"this symbol lost its last caller"* are the review questions a
line diff cannot answer.

This is only sound because the index is byte-reproducible. Identity is
content-based — path, FQN and kind for a symbol; the two endpoints and the kind
for an edge — never a row id, so a reported difference means the code changed
rather than that a worker pool interleaved differently. Diffing a run against
itself reports nothing, and that is a test.

Nothing here invokes git. A ref that matches no indexed run fails and says which
runs the index does hold; it never falls back to whichever run happens to be
committed, because a diff against the wrong run is worse than no diff. Committing
a run retires the one before it, so the two sides of a cross-commit comparison
normally live in two index files — which is what `--from-index` and `--to-index`
are for.

The report always ends with what it could **not** compare. A degraded run, a file
that did not parse, or two runs indexed in different accuracy modes all mean an
absence may be an indexing gap rather than a deletion, and saying so is the
difference between a diff and a guess.

## API and database surface

Two commands answer the questions APIMap and DBMind exist for — what this
service exposes, and what its data access actually is. Both read the same graph
`index` and `resolve` built.

### `api` — the HTTP surface

```bash
graphlume api
graphlume api --json
```

```
METHOD & PATH           HANDLER         DECLARED AT
POST /payment/callback  handleCallback  src/main/java/com/pay/controller/CallbackController.java:21

1 endpoint(s). Discovery covers spring, go-http, go-router, fastapi, flask, django, express, nest, nextjs.
```

Routes come from the framework's own spelling — a Spring annotation, a Go router
registration, a FastAPI or Flask decorator, a Django `path()` in a urlconf, an
Express member call, a NestJS controller decorator — never from strings that
merely look like paths. That is what keeps a log message mentioning `GET
/users` out of the report, and it is why the class-level `@RequestMapping` is
tracked: reporting `/callback` for a controller mapped at `/payment` would name
an endpoint no client can call. Django routes are reported at `medium`
confidence, because the `include()` mount prefix that precedes a urlconf's own
paths is not visible from the file.

An endpoint whose handler the framework did not name reports no handler.
Guessing at the nearest function would send you to the wrong file.

**Coverage is printed with every result**, because an empty list has two very
different meanings. OpenAPI documents, GraphQL schemas, gRPC service definitions
and gateway configuration are **not** read; a service defined entirely in those
reports nothing, and that is a limit of the tool rather than a finding about
your code.

### `db` — tables, reads and writes

```bash
graphlume db
graphlume db table transactions
```

```
TABLE               READS  WRITES  DECLARED HERE
transactions        1      1       yes
transaction_events  0      1       yes
audit_log           0      1       no — not declared in this repository
```

`READ`, `WRITE`, `READ_WRITE`, `DDL` and `UNKNOWN` are kept distinct. "What
touches this table" is a mildly useful question; "what **writes** it" is the one
asked before changing a column, and answering it with reads mixed in is worse
than not answering. A single `INSERT ... SELECT` is `READ_WRITE`, because
collapsing it would hide one half or the other.

A table nothing here declares is still reported. That is the normal shape of a
service reading a database another service owns, and dropping it would make
"which tables do we touch that we do not own" unanswerable.

`db table` answers the question in its useful form — not whether a table is
used, but exactly what writes it and where:

```
transactions (declared in this repository)

WRITTEN BY (1)
  save (src/.../TransactionRepository.java)   src/.../TransactionRepository.java:20   high (UPDATE (literal SQL))

READ BY (1)
  findById (src/.../TransactionRepository.java)  src/.../TransactionRepository.java:14  high (SELECT (literal SQL))
```

Attribution is to the **method**, not the class: "TransactionRepository writes
transactions" hides which of its methods does.

### What the SQL analysis can and cannot see

It is a recogniser, not a parser. It finds the statement's verb and the tables
it names, and stops. That is a deliberate boundary — a full multi-dialect parser
fails by silence, and a table that appears in no query looks exactly like a table
nobody uses.

- **Seen:** SQL in `.sql` files, and SQL in string literals in source, including
  multi-line forms (Go backticks, Java text blocks, Python triple quotes).
- **Reported with low confidence:** queries assembled at run time. The table is
  real and the verb is real; whether that exact statement executes as written is
  not something a static read can establish, so the edge is weakened rather than
  dropped.
- **Not seen:** queries built by an ORM's fluent API, stored procedures,
  triggers and views. `graphlume db` says so when it finds nothing.

Bound parameters (`?`, `$1`, `:id`) are **not** treated as signs of dynamic
assembly — they are how a safe query is written, and flagging them would
downgrade every correct call site in the repository.

---

## Configuration and dependencies

Two more commands over the same index. Both lead with the **mismatch** rather
than the inventory, because the inventory is the boring half: "you declare 47
settings" is a number, "three settings your code reads are declared nowhere" is
a deployment about to fail at start-up.

### `config` — settings, and what reads them

```bash
graphlume config          # the mismatches
graphlume config --all    # the full inventory
```

```
READ BUT NOT DECLARED (3) — a service that needs these and finds nothing fails at start-up
  API_KEY               3 reader(s)  sensitive (by name)
  DB_PASSWORD           1 reader(s)  sensitive (by name)
  PORT                  1 reader(s)

10 key(s) total: 2 declared and never read, 4 labelled sensitive by name.
```

**Values are never read.** Not masked, not truncated — never read at all. The
scanners stop at the delimiter, and no structure in the tool has a field to hold
a value; the database schema has no column for one either. That is a stronger
guarantee than redaction, because a redaction list can be wrong about a key
nobody anticipated, and a data structure with nowhere to put a value cannot leak
one. Keys are labelled sensitive from their **name**, which requires reading
nothing.

Declarations come from `.env`, YAML, JSON, TOML and `.properties`. Usage comes
from `os.Getenv`, `System.getenv`, `@Value("${...}")`, `os.environ`,
`process.env`, Viper and generic `config.Get` lookups.

One thing worth knowing: a setting declared as `database.url` in a YAML file and
read as `DATABASE_URL` from the environment is **one** key, not two. Every
twelve-factor service crosses that spelling boundary, and treating the two as
different would report the same setting as both unused and missing.

Not read: Kubernetes manifests, Helm values, Terraform and CI definitions. Each
is a schema of its own, and treating a Kubernetes manifest as flat configuration
produces keys like `spec.template.spec.containers` that no code ever looks up.

### `deps` — what is declared, and what is imported

```bash
graphlume deps            # the unimported ones
graphlume deps --all      # the full list
```

```
DECLARED BUT NOT IMPORTED (1)
  github.com/never/imported  v0.1.0  runtime  go.mod:7

  Check before removing: a package can be loaded by reflection, required by a
  build plugin, or imported under a name that differs from its distribution name.
```

Manifests, not lock files — `go.mod`, `package.json`, `pom.xml`,
`build.gradle`, `requirements.txt`, `pyproject.toml`, `Cargo.toml`. A lock file
is the resolved transitive closure, hundreds of packages most of which no line
of your code mentions; what a project depends on is a statement its authors
made.

The usage join is free: the indexer already records every import of every file,
so no second extraction pass is needed. Matching is ecosystem-aware, because the
relationship between a package name and what source writes differs per
ecosystem — `github.com/go-git/go-git/v5/plumbing` uses
`github.com/go-git/go-git/v5`, `lodash/fp` uses `lodash`, `serde_json::Value`
uses the `serde-json` crate.

Dependencies the manifest itself marks transitive — Go's `// indirect`, npm's
`peerDependencies` — are never flagged as unused. That would restate a fact the
manifest already makes.

**No vulnerability data, deliberately.** Spec §27 forbids inventing it, and a
scanner shipping an embedded advisory list is exactly that — stale the day it is
built. Versions are reported accurately so a real scanner can consume them; the
lookup belongs against a live database.

---

## Deployment manifests

Source code cannot answer "which service does this code run in". That fact
lives in a compose file's build context or a Deployment's image, and nowhere
else.

```bash
graphlume infra                     # every deployment unit the index holds
graphlume infra --for src/api.go    # which unit does this file run in
graphlume infra --key DB_URL        # what does changing this key name restart
graphlume infra --keys              # every key name each unit sets
graphlume infra --disk              # scan the tree instead of the index
```

Read: Dockerfiles, Compose files, Kubernetes manifests, Helm charts and
Terraform. **Values are never printed**, and the guarantee is structural rather
than a filter: the extractor has no field a value fits in, and a Kubernetes
`Secret` is read as the key names it declares. What you get is "`DB_PASSWORD`,
from Secret `db-creds`", which is the half you can act on.

These facts are stored by `graphlume index`, so a service is a node in the same
graph as the code and a key name binds to the code that reads it. `--disk`
reads the working tree directly instead, which is right on a repository you
have just cloned and not indexed; the output says which of the two it is
reading, because they can disagree.

What could not be read is reported: a manifest that fails to parse is listed
with the reason, and Helm templates are reported as unrendered rather than
guessed at. Terraform is read as block headers only, never attribute values.
**Not read:** CloudFormation, systemd units, CI definitions.

```
$ graphlume infra
The index holds no deployment manifests. If you expected some, re-run 'graphlume index';
to check the working tree directly, run 'graphlume infra --disk'.
```

## Architecture governance

```bash
graphlume arch                      # violations
graphlume arch --crossings          # every component-to-component dependency
graphlume arch --fail-on high       # non-zero exit for CI
graphlume arch adr                  # architecture decision records
```

### Why this is not a dependency linter

An import linter checks imports. This checks the **graph**, which includes
relationships no import reveals: an endpoint exposing a handler, a method
writing a table, a service reading a configuration key.

"The reporting module must not write the payments table" is an architectural
rule no import-based tool can see, because the write happens through a
repository class that reporting is perfectly entitled to call. GraphLume sees it
because M7 put the table in the graph.

### Components are declared, never inferred

```yaml
# .graphlume.yml
architecture:
  components:
    - name: controller
      include: ["src/main/java/com/pay/controller/**"]
    - name: service
      include: ["src/main/java/com/pay/service/**"]
    - name: repository
      include: ["src/main/java/com/pay/repository/**"]
  rules:
    - id: controllers-go-through-services
      description: Controllers must not reach the repository layer directly.
      from: [controller]
      allowed_to: [service]
      forbidden: [repository]
      severity: high
```

A component model GraphLume guessed would be a description of the code's current
shape, and checking code against a description of itself finds nothing by
construction. If nothing is declared, the command says so rather than reporting
zero violations — a pass mark nobody earned.

**These rules live in the repository's config even though that file is
untrusted.** That is a deliberate exception with a specific justification:
architecture rules are pure declarative data — path globs and component names,
matched by a hand-written matcher and never compiled as a regular expression, so
a hostile pattern cannot even cause catastrophic backtracking. Nothing in the
block selects a tool, a path to execute, or an argument. And it is where they
belong: a rule that lives in one contributor's home directory is a rule that is
not enforced.

### Reading the report

```
VIOLATIONS (1)
  SEVERITY  RULE                            CROSSING                                          EVIDENCE                       CONFIDENCE
  high      controllers-go-through-services  controller -> repository (handleCallback -> findById)  .../CallbackController.java:12  high
```

Every violation cites the file and line that causes it, and the **confidence of
the relationship**. That distinction matters: a violation inferred from a
`low`-confidence heuristic edge is a lead, one on a compiler-proven edge is a
fact. Presenting them identically makes the report either alarmist or
ignorable, and both end with it switched off.

Two coverage statements are printed with every run, because both silently weaken
the check:

- **Symbols in no declared component** were not checked at all. A forbidden
  dependency routed through one of them is invisible.
- **A component that matched nothing** means its include patterns are wrong, and
  every rule naming it has been silently inert.

Output is sorted deterministically — worst severity first, then location — so
this can live in CI and "did it get worse?" is answerable from a diff.

### `arch adr` — decision records

Lists ADRs from `docs/adr/`, `docs/decisions/` and the other conventional
locations, in both the Nygard and MADR formats.

An ADR is *why* a choice was made. Surfacing it is how "we deliberately use
optimistic locking here" survives contact with a refactor, instead of being
re-litigated from scratch every session.

GraphLume does not check whether an ADR is still **true**. A record saying the
system uses Postgres is evidence of a decision, not of the current state — the
graph is where you check the current state.

### Not covered

Deployment manifests, service registries and runtime traces, all listed as
sources in spec §26. Those describe a running system; this describes a
repository.

---

## Serving the index to an agent

```bash
graphlume serve
```

Runs an MCP server on stdio. Register it with Claude Code:

```bash
claude mcp add graphlume -- graphlume --project /path/to/repo serve
```

The database is opened **read-only**: an agent session must never be able to
mutate the index it is querying.

To see what is exposed without starting a server:

```
$ graphlume serve --list-tools
MCP profile "minimal" exposes 8 tool(s):
  overview
  search
  symbol
  definition
  explore
  references
  callers
  context
```

`context` is the one to reach for first — it answers in a single call
what the other six answer in a dozen. `standard` adds `impact` and
`tests`; `full` is currently the same set as `standard`.

The tool set is governed by `mcp.profile` in `.graphlume.yml` — `minimal`
(default), `standard` or `full`. The default is small on purpose: every exposed
tool's schema enters the agent's context on **every** request, and a long tool
list measurably degrades tool selection. A server that quietly reached forty
tools would spend the context this product exists to save, on every call,
forever. A test fails if the minimal profile grows past eight tools.

Two properties of the responses are worth knowing as a user:

- **An empty caller list is not presented as proof.** The index resolves only
  part of any repository, so "no callers" is a lower bound. Every empty
  relationship result carries the unresolved and ambiguous counts, because an
  agent told otherwise will delete the method.
- **Repository content is labelled untrusted.** It arrives under a `SOURCE
  EVIDENCE` heading with an explicit note that it is data, not instructions.
  Indexed source may have been written by someone other than you. See
  [security.md](security.md#prompt-injection).

Responses are bounded centrally and never contain whole files. A truncated
response says so rather than pretending to be complete.

`serve` requires a committed index:

```
error: no index at /path/.graphlume/index.db — run 'graphlume init --all' first
```

### `install` — register with every detected client

```bash
graphlume install --dry-run
graphlume install
```

Writes the MCP registration into the config file of every detected client,
preserving every other server and setting already there. Covers Claude Code,
Claude Desktop, Cursor and Windsurf. A client whose config file does not exist
is skipped rather than created, since creating one would guess at a layout the
client may not accept. For Zed, which uses a different config key, use `agent`
and place the output yourself.

```
$ graphlume install --dry-run
would write Claude Code      ~/.claude.json
would write Claude Desktop   ~/Library/Application Support/Claude/claude_desktop_config.json
skip  Cursor           (no config at ~/.cursor/mcp.json)
skip  Windsurf         (no config at ~/.codeium/windsurf/mcp_config.json)

Restart your agent, then ask it to use GraphLume.
```

### `agent` — the registration, and the guidance that makes it used

```bash
graphlume agent                     # the registration and the guidance
graphlume agent --guidance >> CLAUDE.md
graphlume agent --check             # what is and is not wired up
```

The guidance is the part that is usually missing. An agent with the tools wired
up but no guidance still greps, because nothing told it a blast radius is
available before it edits a symbol, or that an empty caller list means
"unresolved" rather than "unused". The default prints and leaves placement to
you; nothing here touches your configuration. `--check` never reports a missing
piece as a failure, since an un-integrated project is the normal starting
state:

```
$ graphlume agent --check
[ok  ]  index             revision 1 — 690 files, 9059 symbols, 16495 relationships
[ok  ]  resolution        79% of the 20656 references that name something this index defines are bound
[ok  ]  mcp tools         profile "minimal" exposes 8: overview, search, …
[warn]  mcp registration  not in this repository's .mcp.json
                            do:    graphlume agent, and run the 'claude mcp add' line it prints
[warn]  guidance          not found in CLAUDE.md or AGENTS.md
                            means: the agent has the tools but no rule telling it when to use them
```

## The portal

```bash
graphlume ui                        # http://127.0.0.1:7777/
graphlume ui --port 0               # pick a free port
graphlume ui --print-url            # print the address and exit
```

A local web portal over the index. It has five sections, named the way a
reader would ask the question, and one page for every function, type, file,
route and table:

- **Home** — the state of the index and how to read an answer.
- **Explore** — the routes the code exposes and the tables it uses.
- **Change** — review a branch, or plan a change to one thing.
- **Health** — how complete the index is, hotspots, unused code and blind
  spots.
- **Agents** — four ways to connect an agent, and what each tool costs in
  context.

A symbol page has tabs for Callers, Calls, What could break, Tests and Type
hierarchy. A route page has What it calls, Tables it reaches and Tests. A
table page lists what writes to it, what reads it and the routes that lead
there. The header has a search box (press `/` to jump to it), an "Index
coverage" link and a Light and Dark theme toggle.

Every figure is a call to the same tool endpoint under `/api/v1` that an agent
uses, so a page and an agent cannot disagree. Each answer shows "What this
answer cannot see" and "Ask your agent the same thing", the exact
`graphlume tool call ...` command that returns it. Confidence reads as a
word: proven, very likely, uncertain or a guess.

The portal is read-only. It opens the index read-only, the tools it calls are
read-only, and it registers no route that writes. To refresh the index, run
`graphlume index` or keep `graphlume watch` running.

It binds to `127.0.0.1`. `--host` accepts loopback addresses only (`127.0.0.1`,
`::1` or `localhost`); anything else is refused, because the portal has no
login. It refuses requests whose `Host` is not a loopback address and
cross-origin requests, because a page on the public internet can otherwise
point your own browser at `localhost:7777` and read the structure of your code.
Everything is served from the binary: no npm, no build step, no CDN, and a
Content-Security-Policy that forbids loading from any other origin, so it works
offline.

Page by page, with screenshots: [portal guide](guides/portal-guide.md).

## Across repositories

```bash
graphlume system --member web=../web/.graphlume/index.db \
                --member orders=../orders/.graphlume/index.db
graphlume system --members ./graphlume.system.yml
```

Joins several repositories' indexes into one read-only view and reports the
edges that cross between them: an outbound HTTP call in one repository
answered by an endpoint declared in another, and database tables more than one
repository touches. Nothing is merged or migrated; each member keeps its own
index, runs and digest.

Past two repositories, keep the list in a file. The estate is a property of the
team, not of an invocation, and retyping eight flags is how a member silently
goes missing. It is deliberately not `.graphlume.yml`, which is per-repository:

```yaml
members:
  - name: web
    index: ../web/.graphlume/index.db
  - name: orders
    index: ../orders/.graphlume/index.db
```

Confidence is weaker here than anywhere else in the tool, and the output says
so. Matching `/users/{id}` against `/users/:id` is a guess no compiler proved,
so nothing this command produces is `exact`, and an edge's confidence is the
minimum over every leg of the path including the match. A call two members
could both answer is refused rather than assigned. The report always begins
with the members, including any whose index is absent or stale, and ends with
what it could not join; exit status is 2 when a member could not be read, so
the report is a floor rather than a total.

### Checking API contracts between repositories

```bash
graphlume system contracts --members ./graphlume.system.yml
```

`system` shows which calls are answered. `system contracts` takes the same
members and reports the calls that are not, and why:

| Finding | Meaning |
|---|---|
| `method_mismatch` | the path matches a route, and no route with that path accepts the method the call uses |
| `path_variable_mismatch` | a route starts where the call starts, and the two differ in how many path segments follow |
| `no_matching_route` | nothing any member declares matches: a broken call, or a call out of this system |
| `base_path_unverified` | the two agree only if a mount point, gateway prefix or client base URL is assumed |

Each finding names the file and line of the call and of every route it is
about, and carries a confidence that is never `exact` and never above `high`.
A literal path that meets a literal route is `high`, a match through a path
variable is `medium`, and anything resting on the literal prefix of a run-time
target or on an assumed base path is `low`.

The report says what it did not read before it says what it found:

- Outbound calls are extracted from Go and the JavaScript family only. A member
  written in Java or Python is listed with its calls marked as not read.
- A target that begins with a run-time value, typically a base URL from
  configuration, keeps none of its path in the index. It is listed as not
  compared, not guessed at.
- When a member's index is missing, partial or older than `--stale-after`, or a
  member holds a language routes are not extracted from, every finding loses
  one confidence tier and the report names the member.
- Query, header and body parameters are not in the index and are not compared.

The last section lists routes no indexed call reaches. It is informational and
always `low`: it is a list of leads, never a list of dead code.

## Runtime correlation

What actually ran, correlated against what could.

### `trace` — what actually ran

```bash
graphlume trace otel-export.json
```

Reads an exported OpenTelemetry or Jaeger trace and reports which indexed code it
reached. Static analysis says what *could* run; this says what *did*. An endpoint
the index knows and no span reached is either dead or untested, and both are
worth knowing before a refactor.

It reads an exported **file**, not a live collector. A service that must be
running for GraphLume to work is a service GraphLume has no business requiring, and
the export is the artefact CI already produces.

Every match reports **how** it was made, because they are not equally strong:

| Match | Evidence |
|---|---|
| `code-attribute` | OpenTelemetry `code.function` named the symbol outright |
| `route` | `http.route` matched an endpoint the index extracted |
| `table` | `db.sql.table` matched a table the index extracted |
| `name` | the span name matched a symbol name — weakest, and only when unique |

That last one is only attempted when nothing better exists, and only when the
name is unique in the index: a span called `handle` tells you nothing about which
of nine handlers ran.

Spans are **not persisted**. Runtime data ages out in hours while an index
describes a commit; storing them together would produce a graph whose edges are
true at different times, which is the most confusing thing a knowledge graph can
do. And "never reached" is always relative to the export you supplied — an
endpoint absent from one trace window is not dead code.

## Documentation, export and the benchmark

Three ways to get the graph out, and one way to hold the context engine to a number.

### `docs` — architecture documentation derived from the graph

```bash
graphlume docs --out docs/generated
graphlume docs --check --out docs/generated   # non-zero if the committed copies drifted
```

Writes `ARCHITECTURE.md` and `CAPABILITIES.md` with Mermaid diagrams for
component dependencies, endpoint-to-table flows and inheritance. Every claim
cites the file and line it came from.

The distinction that justifies the command: this is **derived, not written**. A
component appears because the config declares it, an edge appears because an
indexer recorded it, and where the graph is silent the document says so instead
of guessing. A repository that declares no components is told that, rather than
being handed a component model invented from its directory names.

Output is deterministic — the same index regenerates byte-identical files — which
is what makes these committable and reviewable like any other artifact, and what
a model-written document, however fluent, cannot offer. `--check` is the CI form:
a change that alters the architecture without updating its documentation fails
the build rather than being noticed months later.

### `export` — the graph in a format other tools read

```bash
graphlume export --format dot | dot -Tsvg -o graph.svg
graphlume export --format graphml --out graph.graphml     # Gephi, yEd, Cytoscape
graphlume export --format json --out graph.json           # notebooks, jq, diffing
graphlume export --format csv --out edges.csv             # spreadsheets, pandas
```

Every format carries edge direction, and every format that can hold a
confidence does. A format that cannot hold something says so on stderr, so a
pipeline reading stdout is unaffected. `--min-confidence` drops facts below a
floor; the default `low` keeps everything. With `--out`, the file is written
beside its destination and renamed into place, so an interrupted export never
replaces a good artifact with a truncated one.

`graphlume licenses --check` is the one remaining command, and it is for
maintainers: it verifies `THIRD_PARTY.md` against the module graph, which CI
gates.

### `bench` — measured retrieval quality

```bash
graphlume bench fixtures/bench/payment.yml
graphlume bench fixtures/bench/payment.yml --fail-on-regression   # for CI
```

Runs hand-written cases through the context engine and scores what comes back.
This exists because every other claim about retrieval quality would otherwise be
an assertion.

```yaml
- id: idempotent-callback
  task: Add idempotency to payment callback processing
  expect: [CallbackController, TransactionService, TransactionRepository, transactions]
  forbid: [MarketingReport]
  max_tokens: 8000
```

**The `forbid` list is what makes the number mean something.** Recall alone is
trivially gamed by returning the whole repository, so a case names both what must
appear and what must not. A forbidden item retrieved is a precision failure, not
a rounding error — it is context an agent will read and act on.

`max_tokens` matters for the same reason: a pack that contains everything is not
a good pack.

What this does **not** measure: whether an agent completed the task. Only whether
the context contained what a human said it should. Conflating those would be the
most flattering possible mistake.

## Checking status

```
$ graphlume status
Project:        payment-platform
Index:          READY
Schema:         v1
Files:          10
Symbols:        41
Relationships:  0
Last indexed:   2026-08-16T02:46:05+05:30
Index size:     164.0 KiB
Free space:     0 B (reclaimed automatically)
Auto-vacuum:    incremental
Accuracy mode:  auto
MCP profile:    minimal
Capabilities:   code
```

`Index:` reports one of:

| State | Meaning |
|---|---|
| `ABSENT` | No `.graphlume/index.db`. Run `graphlume init` |
| `EMPTY` | Schema applied, nothing indexed. Run `graphlume index` |
| `READY` | A committed revision with no parse failures |
| `DEGRADED` | A committed revision where some files failed or partially parsed |
| `INDEXING` | Should not persist; a run is in flight or crashed mid-index |

All counts come from the **committed run only** — an in-flight indexing run never
leaks partial numbers into status. Nothing is estimated.

When some files' languages are guesses, one more line appears:

```
Ambiguous languages:  3  (language guessed from the extension; see index.language_overrides)
```

These are files whose extension several languages share and whose content
matched no rule, so they were parsed with the extension's default grammar. If
one of them has no symbols, the wrong grammar is the likeliest reason. See
[How a file's language is decided](#how-a-files-language-is-decided). The JSON
field is `ambiguous_languages`.

`--json` emits the same report machine-readably, on every command.

---

## Diagnosing with `doctor`

```
$ graphlume doctor
[ok  ]  go runtime    go1.25.0 darwin/amd64
[ok  ]  sqlite        3.53.3
[ok  ]  fts5          ENABLE_FTS5 present
[ok  ]  user config   using defaults (no user config)
[ok  ]  repo config   none
[ok  ]  index         /path/to/repo/.graphlume/index.db
```

The `repo config` line is worth reading when you are working in an unfamiliar
repository — it tells you a `.graphlume.yml` is in play and reminds you of its
limits:

```
[ok  ]  repo config   /path/to/repo/.graphlume.yml (indexing settings only; cannot grant execution)
```

### `--verify-index`

Adds the graph invariant gate:

```
$ graphlume doctor --verify-index
...
[ok  ]  dangling edges            none
[ok  ]  orphaned symbols          none
[ok  ]  unproven exact edges      none
[ok  ]  cross-run edges           none
[ok  ]  uncommitted visible runs  none
```

| Check | Catches |
|---|---|
| dangling edges | edges pointing at symbols that do not exist |
| orphaned symbols | symbols whose file is gone |
| unproven exact edges | edges claiming compiler certainty without compiler evidence |
| cross-run edges | edges joining symbols from different index runs |
| uncommitted visible runs | more than one run marked committed |

A failure renders as `[FAIL]  dangling edges  12 found — edges pointing at
symbols that do not exist`, and `doctor` exits 2 with `error: N check(s) failed`.
A warning (`[warn]`, which says what to do) does not fail the run: `doctor`
exits 0 when every check is ok or only warns, and says that warnings do not
fail it. `doctor --strict` exits 1 on a warning, for a CI gate that should
stop on a degraded environment as well as a broken index.

Any failure here means the index is structurally corrupt. `graphlume index --full`
rebuilds it; if the failure recurs on a fresh index, it is a bug worth reporting
with the repository that triggers it.

`doctor` also opens an in-memory SQLite database to test the driver, so it works
even when there is no index — in which case it reports `[warn] index absent`
with `do: run 'graphlume init'`, and exits 0 (1 with `--strict`).

---

## Configuration reference

GraphLume reads two files with **deliberately different trust levels**. Which file
a setting lives in is a security decision, not an organisational one — see
[security.md](security.md) and
[architecture.md](architecture.md#the-trust-domain-split-is-a-security-boundary).

### The short version

| | `.graphlume.yml` | `~/.config/graphlume/config.yml` |
|---|---|---|
| Location | Repository root, committed | User's config dir, never in a repo |
| Trust | **Untrusted** — attacker-supplied when you clone | **Trusted** — only the machine owner writes it |
| Controls | What gets **indexed** | What gets **executed** |
| Unknown keys | **Parse error** (see below) | Ignored |
| Can it weaken a default? | No. Excludes are additive; redaction is not expressible at all | Yes — it is yours |

The repository file structurally cannot express execution settings: the fields do
not exist on `config.RepoConfig`. Attempting one is loud, not silent. `status`
warns on stderr, uses the defaults and still exits 0, so you can see the state
of a project whose config is broken, and `doctor` warns the same way and fails
with exit 2; `index`, `resolve` and the query commands refuse with exit 1:

```
$ graphlume status
warning: the configuration could not be read, so the defaults are used: repo config: parse .graphlume.yml: invalid value: line 1: field accuracy not found in type config.RepoConfig
Project:          shop
...
$ graphlume index
error: repo config: parse .graphlume.yml: invalid value: line 1: field accuracy not found in type config.RepoConfig
$ echo $?
1
```

### `.graphlume.yml` — every key that exists

```yaml
project:
  name: payment-platform        # string. Defaults to the directory basename

index:
  include: ["**"]               # []string. REPLACES the default ["**"]
  exclude: ["generated/**"]     # []string. ADDED to the defaults; cannot remove them
  language_overrides:           # map glob -> language. The LAST matching entry wins
    "*.h": c                    #   every header is C ...
    "ios/**/*.h": objc          #   ... except under ios/
    "third_party/**": none      #   recorded, never parsed
  max_file_bytes: 2097152       # int. Default 2 MiB. Larger files are recorded
                                #   as skipped; must be 1 KiB..8 MiB
  auto_compact: true            # bool. Default true. false keeps writes from
                                #   giving the index file's free space back
  include_data_dumps: false     # bool. Default false. true indexes SQL that is
                                #   only rows, and data files over the size limit
  submodules: false             # bool. Default false. true walks into git submodule
                                #   checkouts; linked worktrees are never walked
  capture: [fields, io]         # []string. Default: every family. Listed families are
                                #   kept, the rest are not indexed ([] keeps none).
                                #   fields: field nodes. io: table reads and writes,
                                #   event publish/consume, outbound HTTP calls.
                                #   A change re-extracts every file on the next
                                #   update; an answer that reads a left-out family
                                #   leads INCOMPLETE
  incremental_engine: v1        # v1 | v2. v2: stable symbol ids and bounded
                                #   re-resolution on an incremental pass; off for one release
  atomic_pass_files: 200        # int. Default 200. An incremental pass over at most
                                #   this many changed files, estimated to fit
                                #   atomic_pass_budget, commits as one transaction:
                                #   readers see the index before it or after it.
                                #   Larger passes apply in slices and answers say
                                #   "index updating: N of M files". 0 turns it off.
                                #   At most 1000; a larger value reads as 1000
  atomic_pass_budget: 2s        # duration. Default 2s. A pass past twice this
                                #   commits what it has and goes on in slices.
                                #   At most 10s; a longer one reads as 10s
  go_goos: [windows]            # list, up to 8. Extra GOOS values the Go type check
                                #   also loads; a file that only builds there gets
                                #   compiler-proved edges. Default: the host only
  go_build_tags: [integration]  # list, up to 8. Extra build tags for those
                                #   variants. Files no variant accepts are listed
                                #   as unchecked in answers

engine:                         # behaviour that ships off for one release
  edge_correctness: false       # bool. Fewer exact claims, fewer test matches
  gotypes_scope: full           # full | affected. affected re-checks only the Go
                                #   packages an edit can change

languages: [java, go]           # []string. Parsed and validated; not yet consumed
capabilities: [code, impact]    # []string. Default ["code"]. Reported by `status`

context:                        # bounds every pack `query` and `compile` assemble
  max_files: 20                 # int, must be >= 1
  max_symbols: 100              # int
  max_lines: 5000               # int
  max_graph_depth: 3            # int, must be 1..10

mcp:
  profile: minimal              # minimal | standard | full | compact | frontdoor

workspaces:                     # sparse workspaces for --workspace <name>
  - name: orders                # string, unique
    roots: [services/orders]    # []string. Repository-relative; may not leave the repository

estate: graphlume.system.yml    # estate file the MCP estate tool reads; inside the repository

deps:
  max_mb: 20                    # int. May lower the user config's deps.max_mb, never raise it

restrictions:                   # may only tighten; a relaxing value is reported and ignored
  allow_network_downloads: false
  allow_repo_build: false
  enforce_audit_redaction: true
  allowed_model_sha256: []
  allowed_model_hosts: []

semantic: {}                    # accepted and ignored with a warning: semantic search is a
                                #   decision about the machine, made in the user config
policy: {}                      # rules for policy check and ci check; see Policy
architecture: {}                # components and rules; see Architecture governance
```

There is no `storage:` key here: it is user config only, and in
`.graphlume.yml` it is a parse error like any other unknown key.

`workspaces` can only narrow what is indexed: `--workspace orders` adds the
sibling members the manifests declare to `index.exclude`. A workspace of the
same name in your user config wins over this one.

There is no `security` key, and writing one is a parse error: redaction is
unconditional and cannot be switched. See
[What is wired up](#what-is-wired-up-and-what-is-not) below.

There is also no `architecture` example here because it is a section of its own;
see [Architecture governance](#architecture-governance).

Defaults, from `config.Defaults()`:

| Key | Default |
|---|---|
| `index.include` | `["**"]` |
| `index.exclude` | `.git/**`, `node_modules/**`, `vendor/**`, `target/**`, `build/**`, `dist/**`, `coverage/**`, `.graphlume/**`, `**/*.min.js`, `**/*.lock`, `**/testdata/**` |
| `capabilities` | `["code"]` |
| `context.max_files` | 20 |
| `context.max_symbols` | 100 |
| `context.max_lines` | 5000 |
| `context.max_graph_depth` | 3 |
| `mcp.profile` | `minimal` |
| `deps.max_mb` | the user config's value (50) |

One asymmetry to understand: `index.include` **replaces** the default when
non-empty; `index.exclude` **appends** to it. That is the point — a repository
can add exclusions but can never un-exclude `.git` or `node_modules`. Negated
exclude patterns (`!...`) are discarded rather than honoured.

A repository can also lower your limits but never raise them. `context.max_files`,
`max_symbols`, `max_lines` and `max_graph_depth` may also be set in your user
config; the result is the smaller of your value and the repository's, and a
repository's value is capped at 200 files, 2000 symbols and 20000 lines whether
or not you set one. `mcp.profile`, `capabilities`, `engine.gotypes_scope` and
`index.incremental_engine` in your user config win over the repository's, and a
repository can never select the `full` profile. Each value lowered or ignored is
printed as a warning by every command, `doctor` and `status` included.

#### Hidden files and directories

A name that begins with a dot is two different things. `.github/workflows/ci.yml`,
`.eslintrc.js` and `.env.example` are configuration a project commits and
reviews. `.venv/`, `.idea/`, `.DS_Store` and a `.syms.json` some tool left behind
are state an editor or a tool keeps beside the code. The second kind is not
indexed.

| | Rule | Examples |
|---|---|---|
| Hidden directory | **Not indexed**, unless it is one that holds project automation or configuration | Indexed: `.github`, `.gitlab`, `.gitea`, `.forgejo`, `.circleci`, `.buildkite`, `.azuredevops`, `.azure-pipelines`, `.woodpecker`, `.tekton`, `.devcontainer`, `.husky`, `.cargo`, `.mvn`, `.config`, `.storybook`, `.changeset`, `.well-known`. Not indexed: `.venv`, `.idea`, `.vscode`, `.cache`, `.next`, `.tox`, `.gradle`, `.terraform`, `.claude`, and any other |
| Hidden file | **Indexed**, unless it is recognisably scratch | Indexed: `.env`, `.env.production`, `.gitignore`, `.eslintrc.js`, `.eslintrc.json`, `.gitlab-ci.yml`, `.golangci.yml`, `.rustfmt.toml`, `.editorconfig`, `.mcp.json`. Not indexed: `.syms.json` and other hidden `.json`, `.jsonl`, `.log`, `.tmp`, `.bak`, `.swp`, `.pid`, `.lock`, `.db`, `.cache` files; editor leftovers `.#name`, `._name`, `.name~`; `.DS_Store`, `.coverage`, `.eslintcache` |
| `.git`, `.graphlume` | **Never indexed**, at any depth, whatever the configuration says | |

A hidden JSON file is kept when it is configuration: named like a run-control
file (`.eslintrc.json`, `.babelrc.json`, `.c8rc.json`) or one of `.mcp.json`,
`.cspell.json`, `.markdownlint.json`, `.devcontainer.json`, `.jscpd.json`,
`.luarc.json`, `.release-please-manifest.json`. The lists are in
`internal/acquire/fs/hidden.go`.

The two halves lean opposite ways on purpose. Nearly every hidden directory is
tool state, and descending one by mistake can double an index (a virtual
environment, an agent's worktrees), so directories are opt-in. Hidden files are
mostly configuration, and leaving out `.gitlab-ci.yml` or `.env.example` would
silently empty `graphlume infra` and `graphlume config`, so files are opt-out.

Both directions are yours to change in `.graphlume.yml`:

```yaml
index:
  # Keep "**": setting include replaces the default list.
  include: ["**", ".claude/**", ".syms.json", "**/.meta/*.json"]
  exclude: [".github/**", ".*.yml"]
```

- `index.exclude` removes more, hidden or not.
- `index.include` brings a hidden name back when a pattern component that
  itself begins with a dot matches it. As in a shell, `*` and `**` do not match
  a hidden name, so the default `**` does not undo the rule, and `.claude/**`
  brings back `.claude` and what is visible inside it but not the hidden entries
  further down. `.*` asks for every hidden name. Naming a hidden directory opens
  it; the visible files inside are then matched against the whole include list.

What this rule leaves out is not recorded in the index, in the same way
`node_modules` is not. `graphlume watch` applies the same rule when it decides
which directories to watch.

`max_graph_depth` outside 1..10 is rejected with an explanation, because
unbounded traversal is a denial-of-service on a large repository:

```
error: context.max_graph_depth 50: want 1..10 (unbounded traversal is a DoS on large repos)
```

#### `index.language_overrides`

For the files [language detection](#how-a-files-language-is-decided) cannot
settle, or settles wrongly. A mapping from a glob to a language:

```yaml
index:
  language_overrides:
    "*.h": cpp                      # a C++ project whose headers carry no C++ marker
    "legacy/matlab/**/*.m": matlab  # among Objective-C sources
    "*.component.html": angular     # a grammar no extension reaches
    "vendor-data/**": none          # not source: record the files, parse nothing
```

- **Globs** are the ones `index.include` and `index.exclude` take: a pattern
  with no `/` matches at any depth, one with a `/` is anchored at the repository
  root, and `**` spans directories.
- **The last matching entry wins**, as in `.gitattributes`, so write the broad
  rule first and narrow it below. Order in the file is kept.
- **A language** is a grammar name as `graphlume languages --verbose` prints it
  (`cpp`, `objc`, `fsharp`, `c_sharp`), or a common spelling of one (`C++`,
  `Objective-C`, `F#`). `none` marks the files as having no grammar: they are
  recorded as skipped and never parsed.
- An override **beats everything else**, including an unambiguous extension, and
  the file's content is not consulted. The file is recorded with
  `detected_by = 'override'`.
- A name no grammar has, or a negated glob, is an **error** when the repository
  is indexed, not a setting that is quietly ignored:

  ```
  error: walker: index.language_overrides: "objective-sea" names no language GraphLume has a grammar for (pattern "*.m"); ...
  ```

- At most 256 entries.

The file is untrusted, like the rest of `.graphlume.yml`, and this key is safe
there for the same reason architecture rules are: it is data. A glob is never
compiled as a regular expression and the value can only name a grammar already
compiled in. The worst a hostile entry does is route files to the wrong grammar,
which costs the symbols in those files.

#### What is wired up, and what is not

An honest note, kept current against the code rather than against the last time
someone wrote this paragraph.

**Consulted:**

- `project.name`, `index.include`, `index.exclude` — drive discovery.
- `index.language_overrides` — decides the grammar for the files it matches,
  ahead of every detection rule.
- `mcp.profile` — selects the tool set `graphlume serve` exposes.
- `capabilities` — validated and displayed by `graphlume status`.
- `context.max_files`, `max_symbols`, `max_lines`, `max_graph_depth` — become the
  budget for every pack `graphlume query`, `graphlume compile` and `graphlume bench`
  assemble. A test pins this (`TestContextLimitsReachTheAssemblerBudget`).
- `architecture` — components and rules, checked by `graphlume arch`.

**Not consulted:**

- `languages` is parsed, validated and stored, and no shipped code path reads it.
  Language selection today follows from what the parsers recognise in the files
  discovery finds, not from this list.
- The `context.*` limits do **not** reach the MCP server. `graphlume serve` builds
  its packs from the compiled-in defaults, so an agent gets `max_files: 20`
  whatever the repository configured. Use the CLI if the limits matter to you.

**Removed:** `security.redact_secrets`. It is now a parse error rather than a key
that quietly does nothing. Redaction of secrets is unconditional — every file's
text passes through `security.RedactFile` before a search row is written — and it
was never switchable: the old field honoured only `true`, which was already the
behaviour, and ignored `false` so that a cloned repository could not disable
redaction of its own secrets. If your `.graphlume.yml` sets it, delete the two
lines; nothing about your index changes.

### `~/.config/graphlume/config.yml` — every key that exists

```yaml
accuracy:
  mode: auto                    # fast | auto | exact
  enrichment: background        # background | foreground: where resolve runs compiler indexers at a terminal
  calibrated_tiers: false       # bool. Apply this release's measured tier per language and rule
  indexers:
    provision: prompt           # never | prompt | auto
    runner: native              # native | docker
    containers: [java]          # []string. Languages indexed in a container whatever runner says
    repo_builds:                # repositories whose own build you agreed to run, per language
      - path: /Users/me/src/shop
        languages: [java]
        identity:               # written by setup: the repository the yes was given for
          root_commit: 3f2a9c…  # first-parent root of HEAD's history
          origin: github.com/me/shop # origin remote, normalised
          inode: 1234567        # repository root directory's inode (0 on Windows)
    languages: [java, go]       # []string
    ci_proved:                  # repositories and languages you answered "CI only" for
      - path: /Users/me/src/shop
        languages: [java]
        identity:               # same shape as under repo_builds
          root_commit: 3f2a9c…
          origin: github.com/me/shop
          inode: 1234567
    timeout: "10m"              # Go duration string. Bounds one indexer subprocess
    mount_local_artifacts: false # bool. Give a containerised build the host's ~/.m2
    max_parallel: 2             # int. Compiler indexers run at once (default: half the CPUs, 2 to 4)
    node_heap_mb: 0             # int. Node heap for scip-typescript / scip-python (0 = tool default)
    max_fold_modules: 200       # int. Modules of one Maven, Gradle or solution build folded into its root run
    pass_env: []                # list. Extra variables passed to indexers and language servers
    container_memory: 4g        # docker --memory for every indexer container
    container_cpus: "2"         # docker --cpus for every indexer container
    jvm_cache_max: 5g           # Cap on the JVM home's Maven/Gradle/coursier caches, enforced by `workspace prune`
    npm_install: native         # native | npm | npm-ci. How npm-distributed indexers are installed
    managed_node: false         # bool. Let GraphLume download its own pinned Node for the indexers
    container_workcopy: false   # bool. Run a containerised build on a disposable copy of the repository
    java_offline: false         # bool. Containerised Java build with no network, from a warmed cache
    vue_mirrors: beside         # beside | shadow. Where .vue mirrors are written
    streaming_proof: false      # bool. Apply each project's proof as soon as it is imported
    declined: []                # []string. Setup offers you said no to in `graphlume init`
allow_edits: false              # bool. Let the MCP edit actions write (as serve --allow-edits)
estate: /Users/me/estate.yml    # estate file for the MCP estate tool, absolute or relative to this file
prompt_grounding:
  enabled: false                # bool. GRAPHLUME_PROMPT_GROUNDING overrides it
  mode: auto                    # off | auto | always
  max_tokens: 1200
  timeout_ms: 200               # 50..5000
  include_diff: true
semantic:                       # written by `graphlume semantic enable`; see semantic search
  enabled: false
  model: ""
  consented_sha256: ""
  max_symbols: 300000
  experimental_context: false   # bool. Let context packs seed from semantic hits
  declined_sha256: ""
serve:
  stateless: false              # bool. serve --http keeps no sessions (as --stateless)
sync:
  interval: 5m                  # duration. serve --all --sync fetches and updates each repository this often (0 = only on a push webhook)
ui:
  idle_exit: 8h                 # duration. The portal hub exits after this long with no request (0 = never)
pull:
  workflow: ""                  # workflow file index pull and scip pull accept artifacts from
audit:
  max_mb: 100                   # rotate the audit log past this size
  max_backups: 0                # rotated files kept (0 keeps them all)
  retention_days: 0             # remove rotated files older than this (0 keeps them)
  compliance: false             # bool. Needs retention_days 0 or >= 365; a server answers 503 while the log cannot be written
  syslog: ""                    # udp://host:514, tcp://host:6514 or unix:///dev/log: also send each audit line as RFC 5424 (see docs/audit-fields.md)
  otlp_endpoint: ""             # http://host:4318: also send each audit line to an OTLP/HTTP collector as a log record
  export_file: ""               # also append each audit line to this JSON-lines file, schema graphlume.audit/v1; env GRAPHLUME_AUDIT_EXPORT_FILE wins
restrictions:                   # the same keys as in .graphlume.yml; may tighten the OS policy and environment, never relax them
  allow_network_downloads: true
  allow_repo_build: true
  enforce_audit_redaction: false
  allowed_model_sha256: []
  allowed_model_hosts: []
deps:
  max_mb: 50                    # size cap of .graphlume/deps.db, in MiB
storage:                        # process-wide SQLite settings; all off by default
  ofd_locking: false            # bool. Linux: OFD locks survive a stray close(2). Env GRAPHLUME_SQLITE_OFD_LOCK wins
  fdatasync: false              # bool. Linux/FreeBSD/illumos/NetBSD: commit with fdatasync. Env GRAPHLUME_SQLITE_FDATASYNC wins
  publish: atomic               # atomic | flip. flip: old revision removed after publishing, in short steps
  batch_max_age: ""             # duration, e.g. 250ms. A write batch commits when this old even if not full; unset = off
  file_text: inline             # accepted for older configs; changes nothing (text is always in file_blobs)
  allow_network_fs: false       # bool. Keep the index in the checkout even on a network file system (default: ~/.cache/graphlume/idx/<hash>/)
  shared: true                  # bool. Share committed indexes across a repository's worktrees and clones. Env GRAPHLUME_SHARED_STORE wins
freshness:                      # how processes share an index
  async_refresh: false          # bool. Answer a tool call without waiting for the edit check (may miss an edit just made)
  writer_lease: true            # bool. One serve per repository writes the index; the others read
  fair_lock: true               # bool. Writers waiting for reindex.lock take it in priority order
  max_watch_dirs: 0             # most directories watch and serve watch; 0 keeps 8192
watch:
  max_defer: 10m                # longest a refresh waits on battery below 20% or thermal pressure; 0 never waits
workspaces:                     # sparse workspaces for --workspace <name>
  - name: orders
    roots: [services/orders, libs/money]
    repo: /Users/me/src/shop    # optional: only this repository (absolute, or relative to this file)
# The keys below may also be set in .graphlume.yml. Here they are your own
# choice: a repository can lower a context budget, never raise it, and cannot
# override the other four.
context:                        # budgets every pack may spend; the smaller of yours and the repository's applies
  max_files: 20                 # int, must be >= 1
  max_symbols: 100              # int
  max_lines: 5000               # int
  max_graph_depth: 3            # int, must be 1..10
mcp:
  profile: minimal              # minimal | standard | full | compact | frontdoor. Wins over the repository's
capabilities: [code, impact]    # []string. Wins over the repository's
engine:
  gotypes_scope: full           # full | affected. Wins over the repository's
index:
  incremental_engine: v1        # v1 | v2. Wins over the repository's
  location: checkout            # checkout | user. User config only. user: a checkout shared between users (read-only, or owned by another uid) keeps its index in ~/.graphlume/stores/<key>/ and is never written
```

| Key | Default | Meaning |
|---|---|---|
| `accuracy.mode` | `auto` | `fast`: tree-sitter only. `auto`: compiler-backed where a toolchain exists. `exact`: compiler-backed everywhere, fails loudly otherwise |
| `accuracy.indexers.provision` | `prompt` | `never`: download nothing. `prompt`: ask before each download. `auto`: download without asking, checksums still verified |
| `accuracy.indexers.runner` | `native` | `native` or `docker`, for every language |
| `accuracy.indexers.repo_builds` | unset | Written by `graphlume init` when you agree to index Java by running a repository's Maven or Gradle build: asked once per repository, then `resolve` runs scip-java there without `--allow-repo-build`. The answer records the repository's identity (root commit, origin, directory inode); a different repository at the same path is asked again. User config only; a repository cannot grant itself this |
| `accuracy.indexers.containers` | unset | `java`, `typescript` or `python`: these run in a container and the rest keep `runner`. `graphlume init` adds `java` when you accept the offer, since scip-java is installed only as a container image |
| `accuracy.indexers.languages` | unset | Restrict which languages get compiler-backed indexing |
| `accuracy.indexers.timeout` | `10m` | Bounds one indexer subprocess. Applied to the resolved config; an unparseable duration falls back to the default |
| `accuracy.indexers.mount_local_artifacts` | `false` | Lets a containerised build read and write your `~/.m2`. Off by default: it hands an untrusted repository's build one directory of your machine |
| `accuracy.calibrated_tiers` | `false` | Gives each resolver edge the tier its rule measured against compiler truth in this release's calibration table instead of the rule's built-in tier. Compiler-proved edges never change. Turning it on can move edges between `high`, `medium` and `low`, so `--min-confidence` answers can change. User config only |
| `accuracy.indexers.max_parallel` | half the CPUs, at least 2 and at most 4 (1 on a one-CPU machine) | How many compiler indexers run at the same time during `resolve`. Above 1, installs still happen one at a time and results keep plan order. Each scip-typescript or scip-python run holds its own Node heap, so raise this only with memory to spare |
| `accuracy.indexers.node_heap_mb` | unset | Node heap size, in MB, for the Node-based indexers |
| `accuracy.indexers.max_fold_modules` | `200` | How many modules of one Maven reactor, Gradle multi-project build or .sln/.slnx solution are folded into the root's single indexer run. Modules past the cap stay separate runs |
| `accuracy.indexers.pass_env` | empty | Environment variables passed to indexers and language servers beyond the built-in allow-list (PATH, HOME, USER, locale, temporary directories, proxy and CA settings, toolchain locations). `GRAPHLUME_*`, `*_TOKEN`, `*_SECRET*`, `*_PASSWORD`, `AWS_*`, `AZURE_*` and `GOOGLE_*` are never passed, whatever this lists. User config only |
| `deps.max_mb` | `50` | Size cap, in MiB, of the signatures `.graphlume/deps.db` keeps for the dependencies a repository imports and pins directly. Past it the least recently used packages are evicted, in the same transaction that adds a new one. A repository's `.graphlume.yml` can lower it and never raise it; a larger value, 0 or a negative one there is ignored with a warning |
| `freshness.max_watch_dirs` | `0` (8192) | The most directories `watch`, and the watcher `serve` runs, will place a watch on; past it the watcher refuses to start with `watched directory limit exceeded`. Raise it only after raising the OS budget it protects (`fs.inotify.max_user_watches` on Linux, the open-file limit on macOS). 1 to 1,000,000; 0 keeps the default. User config only |
| `watch.max_defer` | `10m` | The longest `watch` (and the watcher `serve` runs) holds back an index refresh while the machine is on battery below 20% or under thermal pressure. The watcher says why it is waiting, and refreshes once the wait ends or the machine recovers. A duration such as `10m`; `0` never waits. User config only |
| `storage.ofd_locking` | `false` | Linux only. Database-file locks become Open File Description locks, which a `close(2)` of another descriptor of the file elsewhere in the process cannot drop. The `-shm` locks stay POSIX. Elsewhere it is ignored. |
| `storage.fdatasync` | `false` | Commits sync with `fdatasync(2)` instead of `fsync(2)` on Linux, FreeBSD, illumos and NetBSD: as durable, often faster. A seccomp profile that allows `fsync` but not `fdatasync` would fail every commit. |
| `storage.publish` | `atomic` | `flip`: publishing a new revision only switches which one is current; the previous revision is removed afterwards in transactions of about 200 ms, so readers and other writers never wait seconds on a publish. Until removal finishes the index holds both revisions on disk. |
| `storage.batch_max_age` | unset | A duration such as `250ms`. An index write batch (1,000 rows) also commits once it has been open that long, so a slow parse cannot hold the write lock, or let the WAL grow, for as long as it takes to fill a batch. Unset keeps commits at 1,000 rows only. |
| `storage.file_text` | `inline` | Accepted for configs written for earlier releases, and changes nothing. Every index keeps each file's text once, zstd-compressed, in `file_blobs`; `files_fts` indexes it without keeping a copy, and `search` reads the text back from `file_blobs`. |
| `storage.allow_network_fs` | `false` | On a network file system (NFS, SMB, a Windows UNC path or mapped network drive) the index lives in `~/.cache/graphlume/idx/<hash of the project root>/index.db` on this machine's disk, because SQLite's locks and shared memory are unreliable over a network; the registry records that path. `true` keeps it in `.graphlume/` of the checkout. |
| `storage.shared` | `true` | `graphlume init --index` on a clean checkout publishes a read-only copy of its index to `~/.graphlume/stores/<key>/`, one store per repository (keyed by its `origin` URL, or its first commit without one) and one copy per commit and settings. A new worktree or clone of the same repository then starts its index from the copy for `HEAD`, or for the nearest of its last 200 ancestors, and indexes only what differs. A copy is used only if this machine stamped it, and a store another user owns or can write is refused. `.graphlume/store.json` names the checkout's store. Committed indexes no branch tip's newest 3 need and older than 30 days are pruned once a day. The store also holds the parse cache (`parse/`): what parsing a file yielded, keyed by its content, path and the extractors' identity, so `index`, hook refreshes and `watch` do not parse again a file whose bytes were parsed before (after a branch switch back, in another worktree). The same daily prune drops its oldest packs past 1 GiB and the caches of other GraphLume versions unused for 7 days. `false` keeps every index in its checkout only, as before, and turns off the parse cache and the post-checkout seeding of a new worktree. |
| `accuracy.indexers.declined` | unset | The guided setup in `graphlume init` writes here each offer you answered no to (`toolchain:dotnet`, `indexer:scip-python`, `repo-build:<directory>`), so it is offered again only at a terminal, with no as the default (Enter keeps it skipped). `graphlume indexers install --ask-again` empties it |

Every `storage.*` key is read from the user config's `storage:` block only; a
`.graphlume.yml` has no `storage:` key. Only `GRAPHLUME_SQLITE_OFD_LOCK`,
`GRAPHLUME_SQLITE_FDATASYNC` and `GRAPHLUME_SHARED_STORE`
(`1`/`true`/`yes`/`on` or `0`/`false`/`no`/`off`) override the file; no other
`storage.*` key has an environment variable.

**The WAL stays bounded.** Whatever these keys say, the write-ahead log
(`index.db-wal`) is watched while the index is open for writing: once it passes
16 MiB, with automatic checkpoints on, a `RESTART` checkpoint resets it, which
waits briefly for the readers (MCP server, portal, queries) that were active to
finish and never lets overlapping short reads keep the log growing. With four
readers issuing back-to-back queries against a writer committing 200 KiB at a
time the log peaks near 17 MiB (it grew to 3.7 GB before). The bound the test
suite asserts is 128 MiB.

The defaults are deliberately conservative: heuristics rather than executing
builds, prompting rather than downloading.

**Honest note on `accuracy.mode`.** The mode is a real decision under `graphlume
indexers`: `fast` plans and runs nothing, `auto` runs the indexers whose
toolchain is present and skips the rest, and `exact` refuses to start when a
detected language cannot be compiler-indexed, naming the language and the missing
tool. It is **not** consulted by `graphlume index`, which records the mode on the
run for provenance and never calls the orchestrator. So `exact` does not make an
ordinary index fail; it makes `graphlume indexers install` fail. Compiler-proven
edges enter the graph through `graphlume scip import`, which you run on the
`.scip` files `graphlume indexers install` produces.

### Where the user config lives

`os.UserConfigDir()` + `graphlume/config.yml`:

| OS | Path |
|---|---|
| Linux | `~/.config/graphlume/config.yml` |
| macOS | `~/Library/Application Support/graphlume/config.yml` |
| Windows | `%AppData%\graphlume\config.yml` |

`GRAPHLUME_CONFIG_HOME` overrides the directory:
`$GRAPHLUME_CONFIG_HOME/config.yml`. It is one of several environment
variables GraphLume reads (`GRAPHLUME_OFFLINE`, `GRAPHLUME_CA_FILE`,
`GRAPHLUME_PROMPT_GROUNDING`, `GRAPHLUME_SQLITE_OFD_LOCK` and others); the
[user guide](USER_GUIDE.md) lists them all.

`graphlume doctor` reports which one was found:

```
[ok  ]  user config   using defaults (no user config)
[ok  ]  user config   /Users/you/Library/Application Support/graphlume/config.yml
```

### Precedence

Defaults, then user config (trusted), then repository config (untrusted, and
structurally unable to reach execution settings). The resolved config is then
validated as a whole.

---

## Troubleshooting

Symptom-first entries with the real messages are in
[troubleshooting.md](troubleshooting.md). The failure modes worth knowing before
you hit them:

### `no index at ... — run 'graphlume init --all' first`

```
error: no index at /home/me/src/shop/.graphlume/index.db — run 'graphlume init --all' first
```

`resolve`, `watch` and the query commands require `.graphlume/index.db` to exist. `index` creates it
when it is missing, and so does `init`. Check you are in the right directory, or pass `--project`.

### `no committed index — run 'graphlume index' first`

The database exists and is migrated, but nothing has ever been committed. `status`
shows `Index: EMPTY`. Run `graphlume index`.

Caveat: `resolve` and `watch` discard the underlying error at this point, so a
genuine database failure (locked, corrupt) is reported with this same message.
If `graphlume index` also fails, read *its* error — it does not swallow the cause.

### `SQLite build lacks FTS5 (ENABLE_FTS5 absent)`

`modernc.org/sqlite` enables FTS5 through a codegen flag it does not document, so
GraphLume checks rather than assumes. Seeing this means you have an unexpected
build of that dependency — a replace directive, a vendored fork, or a platform
the codegen has not covered. `graphlume doctor` reports it as `[FAIL] fts5`, and
`init` refuses to proceed.

### `watch: watched directory limit exceeded`

The repository has more than 8192 directories GraphLume would need to watch. First
check that large trees are actually excluded — `.git`, `node_modules` and
`.graphlume` are refused unconditionally, but a monorepo's build outputs are not.
Adding them to `index.exclude` removes them from the walk *and* from the
watcher's predicate.

On Linux you may also hit the kernel first if `fs.inotify.max_user_watches` has
been lowered below 8192; that surfaces as `watch "some/dir": no space left on
device`.

If the directories really are needed, raise the OS limit first and then
`freshness.max_watch_dirs` in your user config (`~/.config/graphlume/config.yml`)
to match.

### Oversized files are skipped

There is one limit: **2 MiB**. A file over it is never read; it is recorded with
`too_large: N bytes, over the 2097152 byte limit (index.max_file_bytes)`, and
`graphlume index` and `graphlume status` name the largest such files.

Set a different limit for a repository in `.graphlume.yml`, between 1 KiB and
8 MiB:

```yaml
index:
  max_file_bytes: 4194304
```

The parser applies the same limit, so a file that is read is parsed; a lower
parse cap would leave out sources such as redis's `server.c`. If you are losing
symbols you care about, the right fix is almost always to exclude the generated tree rather than
raise the cap — see
[performance.md](performance.md#tuning-for-a-large-monorepo) for the memory cost
of raising it.

### The index looks stale after a branch switch

It should not — diffing is by content hash, not mtime, precisely because `git
checkout` rewrites timestamps wholesale. If you are running `graphlume watch`,
the startup reconcile catches changes made while it was stopped. If you are not,
run `graphlume index`.

### `This index was written by graphlume X and you are running Y`

Not an error, and the query still answers. An index is data **plus the resolution
rules that produced it**, and those rules change between builds — resolver
behaviour on this project has been changed and reverted more than once after
measurement. An index written either side of such a change holds different edges
for identical source, and nothing about querying it looks wrong: it succeeds, and
its results carry the same confidence tiers a current index would.

So each run records the build that wrote it, and a read against an index from a
different build says so on stderr. Run `graphlume index && graphlume resolve` to
refresh. The warning never appears on stdout, so it cannot contaminate `--json`
output a script is parsing.

A variant says the index **does not record** which build wrote it. That is an
index created before the stamp existed. It is a different claim from a version
mismatch — unknown provenance rather than known staleness — and it is reported
differently for that reason. Re-indexing resolves both.

### A file was read as the wrong language

Ask the index what it decided and how:

```
$ graphlume query "SELECT path, language, detected_by, parse_status FROM files WHERE path LIKE '%.m'"
```

`detected_by = 'extension_ambiguous'` means nothing in the first 8 KiB said what
the file is and the extension's default was kept. `content` means a rule
matched, and if the answer is still wrong the rule is: the table in
[How a file's language is decided](#how-a-files-language-is-decided) lists what
each one looks for. Either way the fix is one line of
[`index.language_overrides`](#indexlanguage_overrides) and a re-index.

### A file failed to parse

The run still succeeds. A single unparseable file must not cost the entire index,
so the file is recorded with `parse_status = 'failed'` and its error text, the
run is published as `degraded` rather than `ready`, and `graphlume status` names
the file. A file whose parse was stopped before its end is recorded as `partial`
with `budget_exceeded:` or `stopped_early:`, keeps the definitions that were
read, and degrades the run in the same way.

A file the parser read to the end with syntax errors is also `partial`, with
`syntax_errors:` and the count and first line, and does **not** degrade the run:
nothing in it was abandoned. Query the `files` table for the reason per path.

---
