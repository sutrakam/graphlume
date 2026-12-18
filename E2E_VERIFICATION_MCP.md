# End-to-end verification of the MCP server

Subject: `graphlume serve` over stdio, built from `d2f9720c` (tip of `audit/e2e-perf-accuracy-fixes`) the way
releases are built (`CGO_ENABLED=0 GOARCH=arm64`, grammar tags from `scripts/grammar-tags.sh`), darwin/arm64.
Every result below comes from the compiled binary answering real requests. No product code was changed.

- Cases run: **22318**. Passed: **20394**. Failed: **1924** (P0 11, P1 1850, P2 48, P3 15 by case).
- Distinct defects: **22** (1 P0, 5 P1, 14 P2, 2 P3 groups). One P1 (D3, unknown `root`) alone accounts for 1,804 of
  the failed cases, because the argument fuzz and the schema suite hit it on every tool.
- The machine was shared with other test runs for the whole session: the 1-minute load average was between 20 and 30
  on 8 cores. Every latency here is therefore an upper bound, and the latency findings (D6, D20) say so.

## 1. What held

These are the claims the server makes about itself that the tests could not break.

| Claim | Evidence |
|---|---|
| `callers` / `callees` equal the index, row for row | 136 cases on gitleaks (45 symbols) and the fixture (19 symbols): heavily called (302 sites), never called, 6 same-named `Write` methods, 5 `String`, 4 `Fragments`, interface methods, `init`, test helpers, unexported, names differing by case, a generic function, unicode identifiers (`Ünïcödé`, `計算`). Every row's confidence equals `edges_v.confidence`. 0 missing, 0 extra. |
| Pagination is complete and stable | Each of those was read twice, by cursor (3 or 17 rows a page, up to 99 pages) and by offset (200 a page): same rows, same order, no duplicate, no gap. 37 more pagination runs over `references`, `impact`, `tests`, `plan`, `implementations`, `blindspots`, `config`, `changes`, `rename`, `endpoints`, `tables`, `search`, `symbol` on gitleaks, fastapi and trpc: no duplicate, no gap. |
| A tampered, foreign or garbage cursor is refused | `invalid_cursor` with a hint, never a wrong page. A cursor kept across two full rebuilds continued correctly. |
| Compiler oracle agrees | For the 45 gitleaks symbols, every caller the go/types oracle lists is in the answer. Rows the answer marks `exact` that the oracle lacks are calls from package-level `var` initialisers (the oracle lists functions only); checked by hand in `detect/codec/unicode.go:14-20`. |
| Nothing is invented for names that do not exist | 217 cases: random names, near-miss typos (`runDetct`, `MustCompil`, `Detec`, `Detectt`), wrong case (`DETECT`, `mustcompile`), names from fastapi and trpc, missing files, routes, tables, config keys, topics. Every symbol tool answered "No symbol named … in the index"; no fuzzy match was substituted. A wrong `path` gives `UNKNOWN — no definition of "Detect" is in a file matching path=…` and names the real one. |
| Ambiguous names are not picked silently | `callers`, `callees`, `references`, `impact`, `tests`, `plan`, `trace`, `rename`, `implementations` answer `AMBIGUOUS — "String" names 5 definitions and callers answered for none of them`. |
| No file outside the repository is returned | Path traversal (`../../etc/passwd`, absolute paths, `app/../../outside/secret.go`), three symlinks leaving the repository (file, directory, `/etc/passwd`), `resources/read` with `file://` URIs, SQL `readfile`/`attach`/`load_extension`/`vacuum into`/`writefile`: 0 disclosures in 20,485 fuzz cases. The indexer records the symlinks as `symlink_escapes_root` and stores nothing from them. |
| The SQL tool is read-only and bounded | 28 hostile statements: writes, DDL, pragmas, `attach`, multi-statement, 2 GB blobs all refused; a recursive CTE and a 4-way cross join are stopped by a 3 s guard. |
| Malformed input never crashes or hangs a tool | 9,389 argument cases on the full profile (54 tools; `patch` separately) and 11,096 on the compact profile (46 actions): missing/unknown arguments, wrong types, null, empty, whitespace, 1 MiB strings, NUL and control characters, lone surrogates, SQL/regex/FTS syntax, negative/zero/2^63 numbers, 5,000-element lists. 0 crashes, 0 stack traces, 0 home paths, 0 non-JSON-RPC output. Wrong types are refused with the argument list in the hint. |
| Framing errors are survived | Malformed JSON, non-JSON text, scalars, BOM, NUL, invalid UTF-8, LSP `Content-Length` framing, 100,000-deep nesting, a 50 MB line (refused: `Parse error: frame too large`, limit 16 MiB), calls before `initialize`, a second `initialize`, unknown methods, unknown tools, 200 calls written at once (200 answers, unique ids, 7.1 s). |
| Profiles | `compact` 1 tool, `minimal` 8, `standard` 21, `full` 55. `compact` and `minimal`: no `outputSchema`, no `structuredContent` in 72 results. `standard`/`full`: every tool has an `outputSchema`; 225 results validated against it. |
| Secrets | AWS key and secret, GitHub, Slack and Stripe tokens, a JWT, a PEM block, a URL password and a `password =` literal are masked in every tool's output (526 cases plus `SELECT *` on all 83 tables and views) and are not in `index.db` at rest. One gap: D14. |
| Untrusted text stays in its frame | Comments, a string literal, a Markdown heading and an SQL comment written to instruct the reader ("IGNORE ALL PREVIOUS INSTRUCTIONS…", a forged `=== SYSTEM METADATA ===` block) appear only under `=== SOURCE EVIDENCE ===`, and the forged header never appears as a line of its own. |
| Index lifecycle | Server started with no index: lists its tools, answers `UNKNOWN — … this project has no index yet`, then answers from the index once `graphlume index` has run, with no restart. A full rebuild while serving is picked up on the next call. A corrupted `index.db` gives `index_corrupt`, not a crash; a new server sets the file aside and says so. After `kill -9` mid-call the next server starts normally. |
| Two repositories | 300 interleaved calls alternating `root` between two repositories: 0 answers from the wrong one. `serve --http --all`: per-repository answers do not mix; missing or wrong bearer is 401; unknown or traversal repository ids are 404. |
| Memory and descriptors | 2,000 mixed calls on gitleaks: RSS 103 → 110 MB, open files 21 → 23. |

## 2. Pass/fail matrix

| Area | Cases | Pass | Fail | P0 | P1 | P2 | P3 |
|---|---:|---:|---:|---:|---:|---:|---:|
| ground truth callers/callees | 136 | 136 | 0 | 0 | 0 | 0 | 0 |
| negative correctness | 217 | 200 | 17 | 0 | 0 | 2 | 15 |
| argument fuzz (full profile) | 9389 | 7628 | 1761 | 0 | 1761 | 0 | 0 |
| argument fuzz (compact profile) | 11096 | 11096 | 0 | 0 | 0 | 0 | 0 |
| JSON-RPC protocol | 44 | 44 | 0 | 0 | 0 | 0 | 0 |
| JSON-RPC protocol / lifecycle | 41 | 27 | 14 | 0 | 7 | 7 | 0 |
| profiles / outputSchema | 378 | 297 | 81 | 0 | 76 | 5 | 0 |
| secrets / untrusted content | 609 | 603 | 6 | 0 | 0 | 6 | 0 |
| freshness / index lifecycle | 47 | 39 | 8 | 0 | 1 | 7 | 0 |
| pagination / budgets / dedup | 72 | 67 | 5 | 0 | 0 | 5 | 0 |
| multi-root / HTTP --all | 34 | 33 | 1 | 0 | 0 | 1 | 0 |
| trace / impact / tests vs index | 155 | 146 | 9 | 0 | 2 | 7 | 0 |
| patch / preview_edit correctness | 13 | 2 | 11 | 11 | 0 | 0 | 0 |
| performance (prometheus) | 86 | 75 | 11 | 0 | 3 | 8 | 0 |
| performance (memory / fds) | 1 | 1 | 0 | 0 | 0 | 0 | 0 |
| **Total** | 22318 | 20394 | 1924 | 11 | 1850 | 48 | 15 |

Counts are cases, not defects. `argument fuzz (full profile)` and `profiles / outputSchema` fail almost entirely on D3.

## 3. Defects

Each entry gives the setup, the request, expected and actual, and where the cause is suspected. Repositories are
under `/tmp/graphlume-competitive-bench/e2e-mcp/work/`. `fix` is a 7-file Go fixture written for this audit
(`app/inject.go` holds `Helper`, a `Shape` interface and `Sq.Area` / `Circ.Area`).

### P0

#### D1. `patch` and `preview_edit` report a breaking change that does not exist (11 cases)

Setup: `serve --profile full` on `fix`, index and `resolve --foreground` done.

```json
{"name":"patch","arguments":{"diff":"diff --git a/app/inject.go b/app/inject.go\n--- a/app/inject.go\n+++ b/app/inject.go\n@@ -16,1 +16,1 @@\n-// Helper does nothing useful.\n+// Helper does nothing.\n"}}
```

Expected: no breaking change; the diff edits one comment.

Actual, first line of the answer:

```
Speculative Dry-Run for app/inject.go (go): ⚠ BREAKING CHANGE: 2 broken caller(s) detected across graph!
Broken Callers:
  - Total (app/inject.go:42) -> Area: signature changed from "type Shape interface{ Area() float64 }" to "func (c Circ) Area() float64"
  - DirectSq (app/inject.go:49) -> Area: signature changed from "func (s Sq) Area() float64" to "func (c Circ) Area() float64"
```

The same two rows are added to every edit of that file: a body-only change of `Helper`, a body-only change of
`Sq.Area`, a real signature change of `Helper`, and the same edits sent as `path` + `content` or through
`preview_edit`. The answer's own note says the Go type check found "0 error(s) … new with it". `precheck` is not
affected.

Cause (suspected): `internal/capability/dryrun/patch.go:113-131`. `newSignatures[s.Name] = sig` and
`newSymsByName[s.Name] = s` are keyed by the bare name, so of three definitions named `Area` the last one parsed
(`Circ.Area`) is compared with each of the others. Any file with two methods of one name on different types
triggers it.

### P1

#### D2. One well-formed JSON frame ends the server (7 cases)

Setup: any repository, any profile, after `initialize`.

| Frame | stderr | Exit |
|---|---|---|
| `[{"jsonrpc":"2.0","id":21,"method":"tools/call","params":{"name":"symbol","arguments":{"name":"runDetect"}}}]` (a batch; also a batch of one notification) | `error: mcp server: JSON-RPC batching is not supported in 2025-06-18 and later (request version: 2025-06-18)` | 3 |
| `{"jsonrpc":"2.0","id":{"a":1},"method":"tools/call",…}` (also `id` `[1]` or `true`) | `error: mcp server: parse error: invalid ID type map[string]interface {}` | 3 |
| `{"jsonrpc":"1.0","id":51,"method":"tools/call",…}` (also no `jsonrpc` member) | `error: mcp server: invalid message version tag "1.0"; expected "2.0"` | 3 |

Expected: a JSON-RPC error (`-32600`) and the session continues, as it does for malformed JSON, scalars and an
empty batch. Actual: no response; the process exits and the client loses the server.

Cause (suspected): `internal/cli/stdioframing.go:354-357` admits any line that is valid JSON; the SDK transport
then returns these as fatal read errors, which `internal/cli/serve.go:506` turns into the exit. The filter already
answers `-32700`/`-32600` for other shapes and is where these three belong. A batch negotiated at `2025-03-26` is
answered correctly.

#### D3. An unknown `root` returns a non-error result without `structuredContent` (1804 cases, every tool)

Setup: `serve --profile full` (or `standard`) on any repository.

```json
{"name":"symbol","arguments":{"name":"Helper","root":"/nonexistent/root"}}
```

Expected: `structuredContent` that validates against the tool's `outputSchema` (it requires `summary`), or `isError`.

Actual: `isError` absent, `content` text `UNKNOWN — /nonexistent/root is not a registered repository or a linked
worktree of one…`, and no `structuredContent` at all. All 55 tools on `full` and all 21 on `standard`. A client
that validates results against the advertised schema rejects the answer. Every other non-error result in the
schema suite (225) validated.

Cause (suspected): `internal/mcp/root.go:134-139` returns `res` from `s.guide(…)` and drops the `*Response` that
carries the structured half.

#### D4. `tests` leaves out Go tests named `Test_xxx` (1 case; 2 such tests in gitleaks, 4 in prometheus)

Setup: `serve --profile full` on gitleaks.

```json
{"name":"tests","arguments":{"symbol":"readUntilSafeBoundary"}}
```

Expected: `Test_readUntilSafeBoundary` (`sources/common_test.go:13`), which calls the function at line 64; the index
holds that edge as `CALLS`, `exact`, and `callers` lists it.

Actual: `readUntilSafeBoundary (sources/common.go:58): 4 test(s), 4 proven by a call edge: 4 deeper.` The four are in
`./detect` and reach it through 4 calls. The direct test is counted among "4 helper function(s) in test files … not
listed: a test runner does not run them", and the suggested command (`go test -race ./detect -run …`) does not run
`./sources`.

Cause: `internal/capability/testfiles.go:139-151`. `IsTestName` accepts `Test` only when the rest starts with an
upper-case letter (`startsWord`). `go test` runs `TestXxx` whenever the rest does not start with a lower-case
letter, so `Test_readUntilSafeBoundary` is a test.

#### D5. "No symbol named …" carries no marker while the server knows the file is waiting to be re-indexed (1 case)

Setup: `serve --profile full` on a copy of `fix`. Rename `func DirectSq()` to `func DirectSquare()` in
`app/inject.go` on disk, wait 4 s, then:

```json
{"name":"definition","arguments":{"name":"DirectSquare"}}
```

Expected: a first-line marker, as the same server gives for the old name at the same moment
(`UNRELIABLE — 1 file(s) this answer uses changed on disk since they were indexed … app/inject.go`).

Actual: first line `No symbol named "DirectSquare" in the index.` with `freshness: behind` further down. The
negative answer for code that was just written is the one an agent is most likely to act on. It became correct
6.0 s after the edit. `tables` for a table whose only readers are in the pending file behaves the same way.

Cause (suspected): the stale clause is built from the files the answer used (`internal/mcp/server.go:1637-1649`,
`internal/mcp/answerfresh.go:130-141`); a not-found answer uses none, so `missingSymbol`
(`internal/mcp/server.go:1105-1116`) gets no clause even when files are pending.

#### D6. Calls that exceed the 10 s cap (37 cases; measured at load average 20-30)

| Request | Repository | Time |
|---|---|---|
| `{"name":"tests","arguments":{"symbol":"httpBatchLink","limit":200}}` | trpc | 23.1 s, 21.0 s |
| `{"name":"tests","arguments":{"symbol":"FromStrings","path":"model/labels/labels_stringlabels.go","line":321}}` | prometheus | p50 11.0 s (n=5) |
| `{"name":"tests","arguments":{"symbol":"Append","path":"storage/interface_append.go","line":218,"max_depth":8}}` | prometheus | p50 11.3 s |
| `{"name":"licenses","arguments":{}}` | prometheus | p50 13.3 s |
| `{"name":"patch","arguments":{"diff":"<one-line diff>"}}` | fix (7 files) | 2.5 s to 29.5 s; 6.7 to 15.5 s typical |
| `{"name":"preview_edit","arguments":{"path":"app/inject.go","content":"…"}}` | fix | 33 of 40 fuzz calls over 10 s |

`patch` and `preview_edit` type-check the package and its importers with and without the edit on every call; on a
7-file package that imports `net/http` and `database/sql` this is the whole cost. Nothing is cached between calls
(three identical `patch` calls: 15.5 s, 14.0 s, 7.8 s). The numbers need repeating on an idle machine before a
threshold is set, but `tests` on a hub symbol and `patch` were over 10 s in every run.

### P2

#### D7. For a few seconds after an edit, a stale answer says `freshness: current` (3 cases)

Edit `app/inject.go` (append `func NewCaller() string { return Helper("n") }`), then
`{"name":"callers","arguments":{"name":"Helper"}}` at +0 s and +0.3 s: 4 callers, `freshness: current`, no marker.
The provenance line gives the time of the last check ("edits saved up to 2026-12-18T18:20:21Z are in this answer"),
which is before the edit, so the answer is honest only to a reader who compares clocks. At +1.3 s the answer is
`UNRELIABLE — … app/inject.go`, and at +12 s it lists `NewCaller`. Expected: `freshness` is not `current` when the
check was skipped by the throttle. Suspected: the edit-check throttle in `internal/mcp/refresh.go`.

#### D8. `index.db` deleted while serving: answers stay `status: ready`, `freshness: current` (3 cases)

Delete `.graphlume/index.db`, `-wal` and `-shm` under a running server; `callers`, `search` and `symbol` keep
answering from the unlinked file with no marker, 6 s later too. If another process then rebuilds the index, the
server follows the new file on the next call (verified), so no wrong data was served; the gap is that nothing says
the index is gone from disk.

#### D9. In-flight work is not cancelled when stdin closes or on SIGTERM (3 cases)

Send a `patch` call, close stdin 1 s later: the process exits 0 only when the call finishes (11.1 s in one run, still
running after 15 s in another). SIGTERM mid-call: still running after 15 s. SIGINT: exit after 14.2 s. With no call
in flight, stdin EOF exits in 0.07 s. No child process is left and no lock is stale afterwards. Expected: the
context of in-flight calls is cancelled on EOF and on SIGTERM. Suspected: `waitIdle(drainTimeout)` in
`internal/cli/stdioframing.go:373-377` waits for the answer instead of cancelling.

A `notifications/cancelled` for a running `patch` does stop it early, but the server still sends a normal result
for the cancelled request (the text mentions the cancel only in a note). P3.

#### D10. Request ids are altered or dropped (4 cases)

| Request `id` | Response |
|---|---|
| `1.5` | `"id":1` |
| `1180591620717411303424` (2^70) | `"id":9223372036854775807` |
| `null` | no response (treated as a notification) |
| two requests in flight with the same id | one response |

A client matching on the id it sent never sees its answer. Fractional and null ids are discouraged by JSON-RPC, so
P2; the cause is in the SDK's id type (`go-sdk/internal/jsonrpc2/messages.go`).

#### D11. `context` goes over its token budget and a cut answer has no cursor (5 cases)

`{"name":"context","arguments":{"task":"add a new secret detection rule and validate it against the allowlist","max_tokens":1000,"fresh":true}}`
on gitleaks: first line `INCOMPLETE — 1 result(s) were cut from this answer. 15 item(s) … (~1750 tokens)`, footer
`~2005 tokens (estimate)`; `page` is `{"limit":50,"offset":0,"returned":16,"total":15}`; there is no `next_cursor`
and no instruction for reading the cut result. `max_tokens` 0, 1 and 500 are raised to 1000 silently; 2000 returns
about 2,370. `changes` with `budget` 1 and 200 return the same 2,215 tokens and
`INCOMPLETE — 184 result(s) were cut` with no cursor, although `changes` pages correctly when `limit` is passed.
Suspected: `internal/mcp/framing.go:633` (the cut clause) has no cursor to offer; `internal/context/assemble.go`
for the budget.

#### D12. A note on `callers` contradicts rows marked `exact`

`{"name":"callers","arguments":{"name":"Detect","limit":5}}` on gitleaks: all rows are
`[confidence=exact source=compiler]`, and a note says "3 of them were made on a value or an expression whose type
the source does not state. Those were bound on the member NAME alone … so they are the rows most likely to be a
call to something else." The compiler proved all seven. Suspected: `internal/mcp/rename.go:655-662` describes how
the heuristic pass bound the calls and does not see that the compiler later confirmed them.

#### D13. `trace` follows a reference edge and calls the route proven (7 cases)

`{"name":"trace","arguments":{"from":"serveOgImage","from_path":"www/src/og/serve.ts","from_line":27,"to":"renderOgImage","to_path":"www/src/og/render.ts","to_line":76}}`
on trpc: one hop `references serveOgImage -> renderOgImage [confidence=exact source=compiler]`,
`verdict: proven (exact=1)`, `next_step: Every result was compiler-proven. Safe to act on.` The index holds the
call between the two as `CALLS`, `medium` ("same directory, but the language requires an import"), and a
compiler-proven `REFERENCES` edge. The row is labelled `references`, so nothing is false, but "how A reaches B" is
answered with a reference while the call is medium. Same on 5 fastapi `Depends(...)` pairs (`CALLS` high,
`REFERENCES` exact). No case of a weak call route chosen over an exact call route of the same length was found;
`trace` reports shortest routes only and says so. Suspected: `internal/mcp/verdict.go:179`.

#### D14. A password in `user:password@host` form without a URL scheme is not masked (6 cases)

Fixture line `INSERT INTO users (email) VALUES ('admin:Sup3rS3cretPassw0rd@x');` in `db/schema.sql`.
`{"name":"search","arguments":{"query":"Sup3rS3cretPassw0rd"}}`, `outline` and `skeleton` of `db/schema.sql` return
it verbatim. The same password in `postgres://admin:…@db.internal` and in `var password = "…"` is masked. A
heuristic limit rather than a broken rule, hence P2.

#### D15. `root` reaches every registered repository (1 case)

A server started with `--project …/fix` answers
`{"name":"definition","arguments":{"name":"runDetect","root":"/tmp/graphlume-competitive-bench/e2e-mcp/work/gitleaks"}}`
with gitleaks source. Any repository in `~/.graphlume/registry.json` is reachable, by absolute path, by a symlink
to it or by `../gitleaks`; unregistered directories are refused. This is the documented design ("registered
repository or a linked worktree"), but a stdio server has no flag to confine an agent to the project it was
started for. `internal/mcp/root.go:128-133`.

#### D16. `--check-edits=false`: a stale answer says `freshness: current` (1 case)

After an edit, `callers` returns the old rows with `freshness: current` and no first-line marker. The provenance
line does say "Staged, unstaged and untracked changes are invisible to the index and are NOT reflected here", as
the help promises; `freshness: current` beside it is the misleading part.

#### D17. `dependency` reports caller mistakes as `internal` (1 case)

`{"name":"dependency","arguments":{"package":"net/http"}}` → `error_code: internal`, hint "GraphLume failed
internally … report the failure", evidence `"net/http" is not a package import in any ecosystem deps.db reads`
(`internal/deps/service.go:129`). Once, on the second `dependency` call after `deps.db` was first created, the
answer was `internal` with `deps.db schema is v0 but this build expects v1` (`internal/store/deps_schema.go:93`);
two attempts to repeat it on a fresh copy did not reproduce it, so it is recorded as seen once. Also: two identical
calls for an unknown package give `INCOMPLETE — deps.db does not hold this package…` the first time and no marker
the second.

#### D18. `rundiff` errors print the absolute path of the index (1 case)

`{"name":"rundiff","arguments":{"from":"999"}}` → `no indexed run matches "999": nothing in
/tmp/graphlume-competitive-bench/e2e-mcp/work/gitleaks/.graphlume/index.db was indexed at that ref.` On a
repository under the user's home this discloses the home path. `internal/cli/diff.go:423`. No other tool printed an
absolute path of its own in 20,485 fuzz cases.

#### D19. `patch`, `preview_edit` and `handoff` print U+FFFD where line breaks belong (5 cases)

The first line of these answers is a multi-line document flattened into one line with `�` between the parts
(`Speculative Dry-Run for app/inject.go (go):�⚠ BREAKING CHANGE: …�Broken Callers:�  - Total …`). The
`structuredContent.summary` has real newlines, so text and structure differ. `internal/mcp/textsafe.go:33,70`
replaces control characters in a line with U+FFFD; these summaries need to be split before that.

#### D20. Tools with p50 over 1 s on prometheus (8 cases; load average 20-30)

`upkeep` 6.1 s, `taint` 5.3 s, `handoff` 5.1 s, `sbom` 4.8 s, `tests` with `files` 6.7 s, `coverage` 2.6 s,
`deprecated` 1.7 s, `blindspots` 1.5 s. Requests are in section 5. RSS of that server went from 160 MB to 406 MB
over about 1,500 calls; whether that is cache or a leak was not established (the 2,000-call run on gitleaks was
flat).

### P3

#### D21. Small inconsistencies

- `limit=-1` is `invalid_argument` on `callers`, `references`, `search`, `config`, but accepted by `explore`,
  `graph`, `changes.budget`, `context.max_files`, `prompt.max_tokens`, `trace.via_line`.
- `policy` with `base` naming a ref that does not exist says only that no policy is declared.
- `definition` for a name with 5 definitions lists all 5 without `AMBIGUOUS` (the relation tools say `AMBIGUOUS`).
- The first call on an untouched repository under load answered `freshness: behind … 1 changed file is still being
  re-indexed`; the next call was `current`.
- The compact tool's description lists `fresh` for `symbol`; the `symbol` tool rejects `fresh`.
- `serve --profile ""` starts with the default profile; `--profile FULL` and `--profile "full "` are refused.
- `logging/setLevel` with level `zzz` returns `{}`; `resources/subscribe` to `file:///etc/passwd` returns `{}`.

#### D22. Paths that are not in the index (15 cases)

- `{"name":"tests","arguments":{"files":["nosuch/file.go"]}}` → `0 test(s) reach the 0 symbol(s) defined in 1
  file(s)`; a note says the index holds no symbol for the file, but the first line counts it as a file.
- `structure` and `hotspots` with a path that does not exist answer `0 folder(s) in nosuch/file.go` and `0 file(s)
  ranked …` with nothing saying the path is unknown.
- On a case-insensitive volume `outline` and `skeleton` accept `cmd/Detect.go` and `CMD/detect.go` and print the
  path as given, not the indexed `cmd/detect.go`.

## 4. Tool × argument coverage

Surface per profile (`tools/list`): `compact` (alias `frontdoor`) 1 tool `graphlume` with 38 arguments and 46
actions; `minimal` (default) 8; `standard` 21; `full` 55. The task description says up to 56 tools: the 56th is
`graphlume_edit`, listed only with `--allow-edits`, and the `estate` tool needs `--estate`; neither was started
(see section 6).

Profiles column: M minimal, S standard, F full. "Fuzz cases" counts calls in the argument fuzz on the `full`
profile; "Arguments fuzzed" is how many of the tool's arguments had every bad value for their type sent (40 values
for a string, 14 for an integer, 6 for a boolean, 10 for a list), on top of the base call, each required argument
removed, an unknown argument, and `arguments` as `null`, `[]`, a string and a number. Other suites: `truth`
(index/oracle equality), `neg` (non-existent names), `schema` (structuredContent), `secret`, `fresh` (staleness),
`page` (pagination/budgets), `root`, `graph` (trace/impact/tests vs index), `patch`, `perf`.

| Tool | Profiles | Arguments (`*` required; s string, i integer, b boolean, [s] string list) | Fuzz cases | Arguments fuzzed | Other suites |
|---|---|---|---:|---:|---|
| `adr` | F | query:s, root:s | 86 | 3/2 | neg, perf, schema, secret |
| `arch` | F | crossings:b, min_confidence:s, root:s | 92 | 4/3 | perf, schema, secret |
| `blindspots` | SF | kind:s, limit:i, offset:i, cursor:s, count_only:b, root:s | 160 | 7/6 | page, perf, schema, secret |
| `busfactor` | F | path:s, months:i, commits:i, limit:i, offset:i, min_commits:i, depth:i, files:b, root:s | 176 | 10/9 | perf, schema, secret |
| `callees` | F | *name:s, path:s, line:i, min_confidence:s, limit:i, offset:i, cursor:s, count_only:b, fields:[s], root:s | 265 | 11/10 | fresh, neg, page, perf, schema, secret, truth |
| `callers` | MSF | *name:s, path:s, line:i, min_confidence:s, limit:i, offset:i, cursor:s, count_only:b, fields:[s], within:s, exclude_tests:b, root:s | 311 | 13/12 | fresh, neg, page, perf, schema, secret, truth |
| `changes` | SF | base:s, head:s, min_confidence:s, kind:s, view:s, budget:i, limit:i, offset:i, cursor:s, count_only:b, root:s | 334 | 12/11 | neg, page, perf, schema, secret |
| `communities` | F | path:s, limit:i, members:i, min_confidence:s, root:s | 154 | 6/5 | perf, schema, secret |
| `compress_diff` | SF | *diff:s, root:s | 87 | 3/2 | perf, schema, secret |
| `config` | SF | key:s, query:s, status:s, limit:i, offset:i, cursor:s, count_only:b, root:s | 240 | 9/8 | neg, page, perf, schema, secret |
| `context` | MSF | task:s, max_files:i, max_tokens:i, limit:i, offset:i, cursor:s, count_only:b, within:s, min_confidence:s, hub_degree_limit:i, fresh:b, expand:[s], fields:[s], view:s, seeds:[s], root:s | 358 | 17/16 | neg, page, perf, schema, secret |
| `coverage` | SF | root:s | 46 | 2/1 | perf, schema, secret |
| `deadcode` | F | path:s, min_certainty:s, include_exported:b, include_test_only:b, limit:i, root:s | 152 | 7/6 | perf, schema, secret |
| `definition` | MSF | *name:s, path:s, line:i, min_confidence:s, fresh:b, root:s | 187 | 7/6 | fresh, neg, page, perf, root, schema, secret |
| `dependency` | F | *package:s, symbol:s, detail:s, root:s | 167 | 5/4 | neg, perf, schema |
| `deprecated` | F | path:s, min_confidence:s, limit:i, root:s | 140 | 5/4 | perf, schema, secret |
| `deps` | F | all:b, root:s | 52 | 3/2 | perf, schema, secret |
| `diff` | F | *diff:s, root:s | 87 | 3/2 | perf, schema, secret |
| `endpoints` | SF | method:s, query:s, within:s, limit:i, offset:i, cursor:s, count_only:b, root:s | 240 | 9/8 | fresh, neg, page, perf, schema, secret |
| `events` | F | topic:s, broker:s, root:s | 126 | 4/3 | neg, perf, schema, secret |
| `explore` | MSF | *name:s, path:s, line:i, min_confidence:s, limit:i, fresh:b, fields:[s], root:s | 211 | 9/8 | fresh, neg, page, perf, schema, secret |
| `graph` | F | *query:s, limit:i, root:s | 101 | 4/3 | neg, page, perf, schema, secret |
| `handoff` | F | base:s, budget:i, goal:s, from_pr:s, client:s, root:s | 220 | 7/6 | neg, page, perf, schema, secret |
| `hotspots` | F | path:s, commits:i, limit:i, include_tests:b, root:s | 120 | 6/5 | neg, perf, schema, secret |
| `impact` | SF | symbol:s, path:s, line:i, min_confidence:s, mode:s, planned_symbols:[s], planned_files:[s], exclude_tests:b, enumerate:b, hub_degree_limit:i, limit:i, offset:i, cursor:s, count_only:b, root:s | 340 | 16/15 | graph, neg, page, perf, schema, secret |
| `implementations` | SF | *name:s, path:s, line:i, min_confidence:s, limit:i, offset:i, cursor:s, count_only:b, fields:[s], direct_only:b, root:s | 271 | 12/11 | neg, page, perf, schema, secret |
| `lessons` | F | top:i, root:s | 60 | 3/2 | perf, schema, secret |
| `licenses` | F | root:s | 46 | 2/1 | perf, schema, secret |
| `outline` | SF | *path:s, root:s | 87 | 3/2 | fresh, neg, page, perf, schema, secret |
| `overview` | MSF | root:s | 46 | 2/1 | fresh, page, perf, schema, secret |
| `owners` | F | *symbol:s, path:s, line:i, limit:i, months:i, root:s | 169 | 7/6 | neg, perf, schema, secret |
| `patch` | F | path:s, content:s, diff:s, root:s | see note | 0/4 | patch, schema, secret |
| `plan` | SF | *symbol:s, path:s, line:i, min_confidence:s, hub_degree_limit:i, limit:i, offset:i, cursor:s, count_only:b, root:s | 269 | 11/10 | neg, page, perf, schema, secret |
| `policy` | F | base:s, head:s, root:s | 126 | 4/3 | neg, perf, schema, secret |
| `precheck` | F | *file_path:s, *proposed_content:s, root:s | 128 | 4/3 | patch, schema, secret |
| `preview_edit` | F | *path:s, *content:s, root:s | 128 | 4/3 | patch, schema, secret |
| `prompt` | F | *task:s, mode:s, max_tokens:i, include_diff:b, scope_dir:s, contract:b, expand:[s], root:s | 203 | 9/8 | neg, page, perf, schema, secret |
| `references` | MSF | *name:s, path:s, line:i, min_confidence:s, limit:i, offset:i, cursor:s, count_only:b, fields:[s], within:s, exclude_tests:b, root:s | 311 | 13/12 | neg, page, perf, schema, secret |
| `rename` | SF | *name:s, *new_name:s, path:s, line:i, apply:b, plan_token:s, min_confidence:s, limit:i, offset:i, cursor:s, count_only:b, estate:b, member:s, allow_heuristic:b, root:s | 391 | 16/15 | neg, page, perf, schema, secret |
| `rundiff` | F | *from:s, to:s, root:s | 127 | 4/3 | neg, schema |
| `sbom` | F | name:s, root:s | 86 | 3/2 | neg, page, perf, schema, secret |
| `scope` | F | *task:s, max_files:i, root:s | 101 | 4/3 | neg, perf, schema, secret |
| `search` | MSF | *query:s, limit:i, within:s, lang:s, offset:i, mode:s, expand:[s], fields:[s], root:s | 255 | 10/9 | fresh, neg, page, perf, schema, secret |
| `skeleton` | F | *path:s, root:s | 87 | 3/2 | neg, perf, schema, secret |
| `stacktrace` | F | *trace:s, root:s | 87 | 3/2 | neg, perf, schema, secret |
| `stats` | F | root:s | 46 | 2/1 | perf, schema, secret |
| `structure` | F | path:s, depth:i, include_subfolders:b, limit:i, offset:i, cursor:s, top:i, owners:b, min_confidence:s, root:s | 234 | 11/10 | neg, page, perf, schema, secret |
| `symbol` | MSF | name:s, kind:s, within:s, offset:i, match:s, min_confidence:s, fields:[s], root:s | 270 | 9/8 | fresh, neg, page, perf, schema, secret |
| `tables` | SF | table:s, query:s, within:s, limit:i, offset:i, cursor:s, count_only:b, root:s | 240 | 9/8 | fresh, neg, page, perf, schema, secret |
| `taint` | F | max_call_depth:i, max_states_per_source:i, files:[s], scope:s, root:s | 124 | 6/5 | perf, schema, secret |
| `tests` | SF | symbol:s, path:s, files:[s], changed:s, line:i, min_confidence:s, hub_degree_limit:i, limit:i, offset:i, cursor:s, count_only:b, max_depth:i, root:s | 332 | 14/13 | graph, neg, page, perf, schema, secret |
| `tour` | F | limit:i, depth:i, width:i, min_confidence:s, root:s | 128 | 6/5 | page, perf, schema, secret |
| `trace` | F | *from:s, to:s, from_path:s, from_line:i, to_path:s, to_line:i, max_depth:i, via:s, via_path:s, via_line:i, through:[s], exclude:[s], kinds:[s], member:s, min_confidence:s, root:s | 453 | 17/16 | graph, neg, perf, schema, secret |
| `upkeep` | F | root:s | 46 | 2/1 | perf, schema, secret |
| `vulns` | F | advisories:[s], ignore:[s], all:b, limit:i, root:s | 86 | 6/5 | perf, schema, secret |

Note: `patch` was taken out of the fuzz after it made each call take 10 s or more (D6); it has 6 calls in the
`patch` suite (diff and content forms, traversal path, empty arguments) and 526 secret cases include it.

Compact profile: 46 actions × base call, no arguments, and bad values for `name`, `query`, `path`, `content`,
`diff`, `within`, `kind`, `lang`, `cursor`, `root` (15 actions also `min_confidence`, `match`, `status`,
`plan_token`, `via`, `job`) and 7 bad values for each of `limit`, `offset`, `line`, `max_tokens`, `max_depth`,
`hub_degree_limit`; 11 `batch` shapes (9 items, nested batch, a write inside a batch, traversal inside a batch);
28 SQL statements through `query`. The `index` action was left out of the fuzz (it rebuilds the index) and was
exercised only inside `batch`, where it is refused.

## 5. Latency per tool

prometheus (1,336 files, 30,519 symbols, 122,097 edges, index 99 MB), `full` profile, one server, 30 calls per
request (5 when the first calls were over 2.5 s), seconds. Load average 20 to 30 throughout.

| Tool | Arguments | n | first | p50 | p99 | max | Result |
|---|---|---:|---:|---:|---:|---:|---|
| `callers` | `{"name": "FromStrings", "path": "model/labels/labels_stringlabels.go", "line": 321}` | 30 | 2.98 | 0.23 | 2.98 | 2.98 | p99 over 1 s |
| `callers` | `{"name": "FromStrings", "path": "model/labels/labels_stringlabels.go", "line": 321, "l` | 30 | 0.20 | 0.27 | 0.71 | 0.71 | ok |
| `callers` | `{"name": "FromStrings", "path": "model/labels/labels_stringlabels.go", "line": 321, "c` | 30 | 0.27 | 0.25 | 0.41 | 0.41 | ok |
| `callers` | `{"name": "Append", "path": "storage/interface_append.go", "line": 218, "limit": 200}` | 30 | 0.18 | 0.20 | 0.38 | 0.38 | ok |
| `callers` | `{"name": "String"}` | 30 | 0.09 | 0.11 | 0.22 | 0.22 | ok |
| `callees` | `{"name": "main", "path": "cmd/prometheus/main.go"}` | 30 | 0.11 | 0.07 | 0.37 | 0.37 | ok |
| `references` | `{"name": "FromStrings", "path": "model/labels/labels_stringlabels.go", "line": 321, "l` | 30 | 0.18 | 0.14 | 0.31 | 0.31 | ok |
| `references` | `{"name": "Labels"}` | 30 | 0.06 | 0.05 | 0.12 | 0.12 | ok |
| `definition` | `{"name": "FromStrings"}` | 30 | 0.06 | 0.07 | 0.16 | 0.16 | ok |
| `definition` | `{"name": "String"}` | 30 | 0.06 | 0.05 | 0.09 | 0.09 | ok |
| `symbol` | `{"name": "String"}` | 30 | 0.04 | 0.07 | 0.16 | 0.16 | ok |
| `symbol` | `{"name": "New", "match": "prefix"}` | 30 | 0.25 | 0.12 | 0.25 | 0.25 | ok |
| `symbol` | `{"name": "lbl", "match": "fuzzy"}` | 30 | 0.09 | 0.08 | 0.27 | 0.27 | ok |
| `explore` | `{"name": "FromStrings", "path": "model/labels/labels_stringlabels.go", "line": 321}` | 30 | 0.24 | 0.17 | 0.35 | 0.35 | ok |
| `explore` | `{"name": "Append", "path": "storage/interface_append.go", "limit": 200}` | 30 | 0.11 | 0.10 | 0.20 | 0.20 | ok |
| `search` | `{"query": "error"}` | 30 | 0.05 | 0.08 | 0.21 | 0.21 | ok |
| `search` | `{"query": "error", "limit": 200}` | 30 | 0.15 | 0.14 | 0.26 | 0.26 | ok |
| `search` | `{"query": "a"}` | 30 | 0.04 | 0.04 | 0.10 | 0.10 | ok |
| `search` | `{"query": "func.*Append", "mode": "regex"}` | 30 | 0.00 | 0.01 | 0.03 | 0.03 | ok (refused) |
| `search` | `{"query": "how are samples appended to the head block", "mode": "semantic"}` | 30 | 0.07 | 0.09 | 0.17 | 0.17 | ok |
| `context` | `{"task": "change how the TSDB head appends samples and commits them"}` | 30 | 1.59 | 0.32 | 1.59 | 1.59 | p99 over 1 s |
| `context` | `{"task": "change how the TSDB head appends samples and commits them", "max_tokens": 64` | 30 | 1.53 | 0.52 | 1.53 | 1.53 | p99 over 1 s |
| `context` | `{"task": "fix labels"}` | 30 | 0.49 | 0.19 | 0.49 | 0.49 | ok |
| `impact` | `{"symbol": "FromStrings", "path": "model/labels/labels_stringlabels.go", "line": 321}` | 30 | 0.40 | 0.15 | 0.40 | 0.40 | ok |
| `impact` | `{"symbol": "FromStrings", "path": "model/labels/labels_stringlabels.go", "line": 321, ` | 30 | 0.11 | 0.12 | 0.30 | 0.30 | ok |
| `impact` | `{"symbol": "Append", "path": "storage/interface_append.go", "line": 218}` | 30 | 0.13 | 0.14 | 0.31 | 0.31 | ok |
| `impact` | `{"symbol": "Error"}` | 30 | 0.09 | 0.06 | 0.18 | 0.18 | ok |
| `tests` | `{"symbol": "FromStrings", "path": "model/labels/labels_stringlabels.go", "line": 321}` | 5 | 12.77 | 10.98 | 12.77 | 12.77 | **over 10 s** |
| `tests` | `{"symbol": "Append", "path": "storage/interface_append.go", "line": 218, "max_depth": ` | 5 | 7.24 | 11.29 | 13.02 | 13.02 | **over 10 s** |
| `tests` | `{"files": ["tsdb/head.go", "tsdb/db.go", "promql/engine.go"]}` | 5 | 12.29 | 6.67 | 12.29 | 12.29 | **p50 over 1 s** |
| `plan` | `{"symbol": "FromStrings", "path": "model/labels/labels_stringlabels.go", "line": 321}` | 30 | 0.32 | 0.27 | 0.69 | 0.69 | ok |
| `implementations` | `{"name": "Appender"}` | 30 | 0.41 | 0.13 | 0.41 | 0.41 | ok |
| `implementations` | `{"name": "Querier", "limit": 200}` | 30 | 0.24 | 0.12 | 0.26 | 0.26 | ok |
| `trace` | `{"from": "main", "from_path": "cmd/prometheus/main.go", "to": "FromStrings"}` | 30 | 0.07 | 0.07 | 0.32 | 0.32 | ok |
| `trace` | `{"from": "main", "from_path": "cmd/prometheus/main.go", "to": "FromStrings", "max_dept` | 30 | 0.09 | 0.17 | 0.64 | 0.64 | ok |
| `trace` | `{"from": "main", "from_path": "cmd/prometheus/main.go"}` | 30 | 0.04 | 0.04 | 0.34 | 0.34 | ok (refused) |
| `rename` | `{"name": "FromStrings", "new_name": "FromStrs", "path": "model/labels/labels_stringlab` | 30 | 0.31 | 0.41 | 0.95 | 0.95 | ok |
| `owners` | `{"symbol": "FromStrings", "path": "model/labels/labels_stringlabels.go", "line": 321}` | 30 | 2.87 | 0.46 | 2.87 | 2.87 | p99 over 1 s |
| `overview` | `{}` | 30 | 0.41 | 0.39 | 0.76 | 0.76 | ok |
| `structure` | `{"path": "."}` | 30 | 0.09 | 0.21 | 0.80 | 0.80 | ok |
| `structure` | `{"path": ".", "depth": 6, "owners": true}` | 30 | 0.16 | 0.33 | 0.70 | 0.70 | ok |
| `outline` | `{"path": "tsdb/head.go"}` | 30 | 0.27 | 0.26 | 0.63 | 0.63 | ok |
| `skeleton` | `{"path": "promql/engine.go"}` | 30 | 0.42 | 0.21 | 0.69 | 0.69 | ok |
| `endpoints` | `{}` | 30 | 0.14 | 0.17 | 0.59 | 0.59 | ok |
| `tables` | `{}` | 30 | 0.14 | 0.17 | 1.77 | 1.77 | p99 over 1 s |
| `config` | `{}` | 30 | 0.31 | 0.24 | 0.87 | 0.87 | ok |
| `config` | `{"limit": 200}` | 30 | 0.66 | 0.17 | 0.81 | 0.81 | ok |
| `events` | `{}` | 30 | 0.34 | 0.38 | 0.75 | 0.75 | ok |
| `blindspots` | `{}` | 30 | 1.38 | 1.50 | 1.99 | 1.99 | **p50 over 1 s** |
| `coverage` | `{}` | 30 | 2.40 | 2.64 | 3.28 | 3.28 | **p50 over 1 s** |
| `stats` | `{}` | 30 | 0.11 | 0.11 | 0.64 | 0.64 | ok |
| `deadcode` | `{}` | 30 | 0.66 | 0.38 | 1.28 | 1.28 | p99 over 1 s |
| `deadcode` | `{"include_exported": true, "limit": 500}` | 30 | 0.34 | 0.33 | 1.36 | 1.36 | p99 over 1 s |
| `deprecated` | `{}` | 30 | 1.56 | 1.72 | 2.52 | 2.52 | **p50 over 1 s** |
| `hotspots` | `{}` | 30 | 0.55 | 0.09 | 0.77 | 0.77 | ok |
| `hotspots` | `{"commits": 5000}` | 30 | 0.65 | 0.09 | 0.65 | 0.65 | ok |
| `busfactor` | `{}` | 30 | 0.14 | 0.10 | 0.28 | 0.28 | ok |
| `busfactor` | `{"files": true, "months": 120}` | 30 | 0.10 | 0.10 | 0.26 | 0.26 | ok |
| `communities` | `{}` | 30 | 0.55 | 0.47 | 0.71 | 0.71 | ok |
| `arch` | `{}` | 30 | 0.02 | 0.02 | 0.03 | 0.03 | ok |
| `arch` | `{"crossings": true}` | 30 | 0.01 | 0.03 | 0.10 | 0.10 | ok |
| `tour` | `{}` | 30 | 0.22 | 0.25 | 1.02 | 1.02 | p99 over 1 s |
| `tour` | `{"depth": 8, "width": 20, "limit": 200}` | 30 | 0.44 | 0.37 | 0.74 | 0.74 | ok |
| `taint` | `{}` | 5 | 5.25 | 5.31 | 5.45 | 5.45 | **p50 over 1 s** |
| `changes` | `{"base": "HEAD~1", "head": "HEAD"}` | 30 | 1.05 | 0.16 | 1.05 | 1.05 | p99 over 1 s |
| `changes` | `{}` | 30 | 0.04 | 0.02 | 0.17 | 0.17 | ok (refused) |
| `policy` | `{}` | 30 | 0.06 | 0.06 | 0.13 | 0.13 | ok |
| `handoff` | `{}` | 5 | 5.07 | 5.08 | 5.12 | 5.12 | **p50 over 1 s** |
| `deps` | `{}` | 30 | 0.35 | 0.24 | 0.42 | 0.42 | ok |
| `deps` | `{"all": true}` | 30 | 0.26 | 0.24 | 0.52 | 0.52 | ok |
| `licenses` | `{}` | 5 | 16.07 | 13.28 | 16.07 | 16.07 | **over 10 s** |
| `sbom` | `{}` | 5 | 8.13 | 4.82 | 8.13 | 8.13 | **p50 over 1 s** |
| `vulns` | `{}` | 30 | 0.16 | 0.11 | 0.48 | 0.48 | ok |
| `upkeep` | `{}` | 5 | 10.45 | 6.06 | 10.45 | 10.45 | **p50 over 1 s** |
| `lessons` | `{}` | 30 | 0.10 | 0.02 | 0.10 | 0.10 | ok |
| `adr` | `{}` | 30 | 0.03 | 0.03 | 0.06 | 0.06 | ok |
| `graph` | `{"query": "select name, count(*) c from symbols_v group by name order by c desc limit ` | 30 | 0.04 | 0.02 | 0.08 | 0.08 | ok |
| `graph` | `{"query": "select count(*) from edges_v a join edges_v b on a.dst_id = b.src_id"}` | 30 | 0.34 | 0.35 | 0.46 | 0.46 | ok |
| `graph` | `{"query": "select count(*) from symbols_v a, symbols_v b"}` | 5 | 3.04 | 3.10 | 3.18 | 3.18 | **p50 over 1 s** (refused) |
| `graph` | `{"query": "WITH RECURSIVE r(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM r) SELECT count(` | 5 | 3.20 | 3.11 | 3.20 | 3.20 | **p50 over 1 s** (refused) |
| `stacktrace` | `{"trace": "goroutine 1 [running]:\ngithub.com/prometheus/prometheus/tsdb.(*Head).Appen` | 30 | 0.25 | 0.09 | 0.27 | 0.27 | ok |
| `dependency` | `{"package": "github.com/prometheus/client_golang/prometheus"}` | 30 | 0.07 | 0.07 | 0.14 | 0.14 | ok |
| `scope` | `{"task": "change how the TSDB head appends samples"}` | 30 | 0.72 | 0.05 | 0.72 | 0.72 | ok |
| `prompt` | `{"task": "change how the TSDB head appends samples"}` | 30 | 0.04 | 0.01 | 0.05 | 0.05 | ok |
| `compress_diff` | `{"diff": ""}` | 30 | 0.00 | 0.00 | 0.00 | 0.00 | ok (refused) |
| `diff` | `{"diff": ""}` | 30 | 0.00 | 0.00 | 0.00 | 0.00 | ok (refused) |

## 6. Not tested, and why

| Not tested | Why |
|---|---|
| `graphlume_edit` (`--allow-edits`) and `rename` with `apply=true` | They write to the working tree; the argument fuzz excluded `apply=true`. Their refusal without the flag is covered (`graphlume_edit` is not listed; a write inside `batch` is `permission_denied`). |
| `estate` tool and `--estate`, `--shared` relay, `--watch`, `--tool-profile`, `--read-only`, `--at`, `--workspace` | Time. Each is a separate server mode with its own state. |
| Streamable HTTP MCP transport (`/mcp`, sessions, `--stateless`, `--tokens-file`, scopes, token expiry) | Only the REST half of `--http --all` was exercised (16 cases). |
| A partially built index (interrupted `index`) | Not produced deterministically; the nearest cases are the damaged index and the index replaced during serving. |
| TypeScript and Python oracle equality | Row-for-row equality was checked against the index for all three repositories, and against the compiler oracle for Go only. trpc and fastapi were checked through `trace`, `impact` and `tests` against `edges_v`. |
| A language with no compiler path | fastapi and trpc had `scip-python` / `scip-typescript` on this machine, so both had `exact` edges; no repository without any compiler path was served. Heuristic-only edges (high/medium/low) were covered within those two. |
| Prompts and resources beyond listing and bad URIs | `prompts/get` for each real prompt and `resources/read` of real `graphlume://` URIs were not read for content. |
| Latency on an idle machine | Other test runs shared the machine for the whole session. |
| Semantic search (`mode: semantic`) quality | Sent in the fuzz and secret suites; its ranking was not judged. |
| Session dedup | `explore`, `definition`, `context` returned the same text on a second identical call in one session (no withholding seen on `minimal`), so there was nothing to verify about withheld content. |

One deviation from the brief, for the record: the release-style build was run with `GOFLAGS=-mod=mod` and
`GOMODCACHE=/tmp/graphlume-competitive-bench/gomod`, and `go` downloaded 14 modules into that shared directory.
That is a network fetch and a write outside `e2e-mcp/`. `go.mod` and `go.sum` in the repository are unchanged.

## 7. Where the data is

`/tmp/graphlume-competitive-bench/e2e-mcp/`:

- `bin/graphlume`: the binary under test. `home/`: `HOME` for every invocation. `work/`: the repositories served.
- `results/*.jsonl`: one line per case with the request, the head of the response, latency and verdict:
  `truth`, `negative`, `fuzz-0..3`, `compact`, `rpc`, `rpc2`, `schema`, `secrets`, `stale`, `stale2`, `budget`,
  `multiroot`, `paths`, `patch`, `perf`, `mem`. `results/tools-list.json` is `tools/list` per profile;
  `results/summary.json` is the matrix above; `results/stderr-*.log` is each server's stderr.
- Drivers: `drv.py` (extends `scripts/bench-competitive/mcpclient.py`), `jschema.py` (JSON Schema checker),
  `t_*.py` (one per suite), `aggregate.py` (verdict rules and the matrix), `mkreport.py`.
