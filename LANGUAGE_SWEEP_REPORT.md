# Language sweep: tree-sitter index and compiler path on public projects

Group 1 of the sweep: Go, TypeScript, JavaScript, Python, Java, Kotlin. The
other groups' tables are merged in separately.

Every figure below is marked **[MEASURED LOCALLY]** by this statement: each
one was read from a run made on the machine described in section 1, with the
commands in section 2, and is stored in
`/tmp/graphlume-competitive-bench/langsweep/results-g1/<repo>.json`. Nothing
is estimated or copied from another run. Where a run failed or was not
possible it says ERROR or "not run" with the reason.

## 1. Machine and load [MEASURED LOCALLY]

| | |
|---|---|
| CPU | Apple M4 Pro, 14 cores |
| Memory | 24 GiB |
| OS | macOS 26.5.1 (Darwin 25.5.0) |
| GraphLume | commit `d2f9720c` (`audit/e2e-perf-accuracy-fixes`), built `CGO_ENABLED=0 GOARCH=arm64 go build -tags "$(scripts/grammar-tags.sh)"`, 109 MB binary, 202 grammars |
| Compiler indexers on PATH | scip-typescript v0.3.14, scip-python 0.6.6 (node v22.16.0); go/types is built in. scip-java: not installed. Docker: missing |
| Competitor | codebase-memory-mcp 0.13.0 |

The machine was shared with a test run and with two other sweeps. The 1-minute
load average was between 13.0 and 24.4 during every timing (it is recorded
beside each one). Each timing is a single run. Wall times are therefore noisy
and should be read as "this order of magnitude under heavy load", not as a
benchmark of an idle machine. Peak RSS is less sensitive to load.

## 2. Method

`scripts/bench-competitive/langsweep.py` (documented in
`scripts/bench-competitive/README.md`), repositories in
`scripts/bench-competitive/langsweep-repos.tsv`.

- **A, tree-sitter path.** Fresh copy of the clone; `graphlume index --full -q`
  under `/usr/bin/time -l`, 600 s cap. Statistics are read from
  `.graphlume/index.db` and restricted to files of the repository's language.
- **B, compiler path.** A second fresh copy; the same index, then
  `graphlume resolve --foreground --json`, 900 s cap, **without**
  `--allow-repo-build`. No dependency of any repository was installed
  (`GOPROXY=off` with an empty module cache, `npm_config_offline=true`, no
  virtualenv), so the indexers that ran did so in the state resolve reports as
  "degraded".
- **C, agreement.** Call edges of copy A against the compiler's call edges of
  copy B. An edge is (evidence file, evidence line, callee file, callee name,
  callee start line).
  - *Truth*: every CALLS edge whose source is the compiler after resolve, in a
    file of the language. That is the `exact` edges plus the edges resolve
    stores at `high` because the indexer proved the callee but the calling
    symbol could not be named.
  - *Recall*: truth edges the heuristic index also has / truth edges.
  - *Precision (site)*: of the heuristic edges for which the compiler proved a
    call to a callee of the same name on the same line, plus the heuristic
    edges resolve withdrew as proved false: the share that are in truth.
  - *Precision (file)*: of all heuristic call edges in files where the
    compiler proved at least one call: the share in truth. A lower bound; a
    call the compiler did not prove counts against the heuristic.
  - *Caller agreement*: of the edges in both whose compiler edge is `exact`:
    the share with the same caller symbol. A disagreement does not say which
    side is right; section 6 shows the compiler side is wrong in the cases
    inspected.
- **D, manual spot check.** 25 call edges drawn uniformly from the heuristic
  index with seed 20261218, and 10 definition lines drawn from the source with
  the same seed. I read the call site, the caller and the target definition of
  each, and opened the file wherever the three lines were not enough
  (overloads, receiver types, re-exports).
- **E, codebase-memory-mcp.** Cold index on a third copy with its database
  removed, own HOME. Its call edges carry no call-site line, so the comparison
  is at file level: an edge is (caller file, callee file, callee name), truth
  is the compiler's call edges in that form, and GraphLume's heuristic index is
  scored the same way beside it.

Integrity check added to A and B: a call edge whose evidence line lies outside
the line range of its caller symbol cannot have that caller. The count is
reported per confidence.

## 3. Repositories [MEASURED LOCALLY]

Shallow clones (`git clone --depth 1`) taken 2026-12-18.

| language | tier (`graphlume languages`) | repository | commit | files of the language | LOC of the language |
|---|---|---|---|---|---|
| Go | typed | https://github.com/gin-gonic/gin | `c46982bef4e631cd6e8af239a581325625c73dcc` | 99 | 25,896 |
| TypeScript | typed | https://github.com/colinhacks/zod | `e3309646b9165cffa3e0af305d9c01f6167bc2da` | 519 | 105,403 |
| JavaScript | typed | https://github.com/expressjs/express | `43fca52d28a422c8be48fd489cbd4f2d6152bab6` | 142 | 22,046 |
| Python | typed | https://github.com/pallets/flask | `49943b5a94413a530761350f04e896f76e8d620e` | 83 | 18,392 |
| Java | typed | https://github.com/google/gson | `e44a74aa314719656369f5f6773fe0d358f8a8cd` | 271 | 60,211 |
| Kotlin | typed | https://github.com/square/okio | `73e3bffab444dcc46751816eb2bc012c5850209e` | 327 | 54,402 |

Files are the git-tracked files with the language's extensions; LOC is the
newline count of those files.

## 4. Results

### A. Tree-sitter path [MEASURED LOCALLY]

Performance, one run each:

| repo | wall s | peak RSS MB | load (1 min) | files/s | kLOC/s | index MB |
|---|---|---|---|---|---|---|
| gin | 3.09 | 164.7 | 13.7 | 32.0 | 8.4 | 5.9 |
| zod | 9.61 | 647.7 | 13.0 | 54.0 | 11.0 | 19.6 |
| express | 5.29 | 226.4 | 20.8 | 26.8 | 4.2 | 4.1 |
| flask | 2.51 | 288.7 | 21.9 | 33.1 | 7.3 | 4.7 |
| gson | 8.08 | 307.1 | 20.7 | 33.5 | 7.5 | 18.7 |
| okio | 9.08 | 349.1 | 21.7 | 36.0 | 6.0 | 13.2 |

Coverage and symbols:

| repo | files on disk | indexed | not parsed cleanly | symbols by kind |
|---|---|---|---|---|
| gin | 99 | 98 | 1 partial | function 909, field 630, method 461, class 188, constant 99, variable 89, interface 20, file 4, endpoint 1 |
| zod | 519 | 519 | 0 | function 1582, type_alias 995, method 981, interface 708, constant 525, file 267, class 109, field 88, package 9, endpoint 8, variable 2, table 1 |
| express | 142 | 142 | 0 | function 150, file 107, method 69, endpoint 60, class 8, constant 4 |
| flask | 83 | 83 | 3 skipped (empty `__init__.py`) | function 1444, class 160, constant 134, endpoint 16, event 3, file 3 |
| gson | 271 | 271 | 0 | method 3651, field 1116, class 759, interface 37 |
| okio | 327 | 327 | 0 | function 3280, class 279, constant 218, method 31, variable 17, interface 16, file 5 |

- gin: `testdata/protoexample/test.pb.go` is not in the index (the one missing
  file). `binding/binding_test.go` is `partial`: 4 error nodes, first at line
  763.

References and edges (files of the language only):

| repo | references | resolved | ambiguous | unresolved | call refs: resolved / ambiguous / unresolved (of which marked external) | CALLS high / medium / low | EXTENDS | IMPLEMENTS |
|---|---|---|---|---|---|---|---|---|
| gin | 11,444 | 4,416 | 1,505 | 5,523 | 4,006 / 1,216 / 5,083 (4,172) | 3,056 / 53 / 12 | 15 | 0 |
| zod | 58,719 | 8,527 | 18,843 | 31,349 | 7,668 / 18,349 / 30,379 (15,212) | 6,941 / 413 / 66 | 609 | 1 |
| express | 12,643 | 2,319 | 1,783 | 8,541 | 2,193 / 1,684 / 8,177 (2,070) | 2,090 / 59 / 43 | 0 | 0 |
| flask | 4,630 | 1,543 | 1,347 | 1,740 | 922 / 1,344 / 1,638 (258) | 568 / 107 / 32 | 78 | 0 |
| gson | 35,791 | 16,158 | 898 | 12,627 (+6,108 ignored) | 11,887 / 786 / 12,565 (7,706) | 6,568 / 102 / 2,420 | 109 | 107 |
| okio | 24,145 | 9,469 | 3,710 | 10,966 | 9,345 / 3,709 / 10,910 (4,823) | 4,245 / 683 / 2,902 | 34 | 90 |

Call edges whose evidence line is outside the caller symbol: 0 in every
heuristic index (0 of 3,121; 7,420; 2,192; 707; 9,090; 7,830).

Anomalies in A:

- **TypeScript**: 18,349 call references ambiguous and 30,379 unresolved
  against 7,668 resolved. Only 15,212 of the unresolved are marked as leaving
  the repository, which leaves 15,167 unbound calls with no stated reason.
- **Python**: more call references ambiguous (1,344) than resolved (922).
- **Python and Kotlin**: methods are stored as kind `function` (flask: 0
  symbols of kind `method`; okio: 31 `method` against 3,280 `function`). Go,
  TypeScript, JavaScript and Java use `method`. A query by kind does not mean
  the same thing across languages.
- **JavaScript**: 2,006 of the 2,192 call edges have the file as their caller
  (calls inside anonymous `describe`/`it` callbacks and module-level code);
  EXTENDS is 0, which matches the source (express uses prototype assignment,
  not `class ... extends`).
- **Go**: IMPLEMENTS is 0 on the heuristic path (Go interfaces are
  structural); the compiler path adds 186.
- **Java, Kotlin**: 2,420 of 9,090 (26.6 %) and 2,902 of 7,830 (37.1 %) call
  edges are `low`. The spot check found every wrong Java and Kotlin edge in
  that band.
- `gson/src/test/resources/testcases-proguard.conf` is detected as language
  `hyprlang` by its extension.

### B. Compiler path [MEASURED LOCALLY]

`graphlume resolve --foreground --json`, no build consent, one run each:

| repo | indexer that ran | wall s | peak RSS MB | load (1 min) | exact edges after | raised from heuristic | new | withdrawn |
|---|---|---|---|---|---|---|---|---|
| gin | go/types (built in) | 1.73 | 176.5 | 14.5 | 6,369 | 3,906 | 2,463 | 4 |
| zod | scip-typescript v0.3.14, 10 project runs | 29.01 | 2,183.1 | 13.8 | 12,195 | 1,998 | 10,197 | 252 |
| express | scip-typescript v0.3.14 (planned as `typescript`) | 5.20 | 297.7 | 22.5 | 9 | 4 | 5 | 0 |
| flask | scip-python 0.6.6 | 9.01 | 461.2 | 21.7 | 2,637 | 752 | 1,885 | 10 |
| gson | none: scip-java **blocked** | 1.01 | 88.8 | 20.3 | 0 | 0 | 0 | 0 |
| okio | none: scip-java **blocked**; no Kotlin row in the plan | 1.67 | 84.4 | 22.9 | 0 | 0 | 0 | 0 |

CALLS edges by confidence after resolve:

| repo | exact | high | medium | low | of which compiler-sourced but not exact |
|---|---|---|---|---|---|
| gin | 3,643 | 1 | 3 | 0 | 0 |
| zod | 2,386 | 21,575 | 62 | 2 | 16,688 |
| express | 4 | 2,093 | 59 | 43 | 7 |
| flask | 905 | 53 | 62 | 24 | 11 |
| gson | 0 | 6,568 | 102 | 2,420 | 0 |
| okio | 0 | 4,245 | 683 | 2,902 | 0 |

Per language:

- **Go**: works with nothing installed. 144 files in 7 packages checked; 16
  imports were not found because the module cache was empty by design, so 5
  packages were checked with stubbed imports and 2 completely. 3,648 calls
  proven.
- **TypeScript**: works, degraded (`node_modules` absent). 23,018 calls proven
  across the runs, but only 2,386 call edges reach `exact`: for 16,688 the
  callee is proven and the caller is not named
  (`relations_attributed_to_top_level` 26,227, `symbols_unmatched` 35,376 of
  39,234 in the root run). This is the most expensive run of the sweep: 29 s
  and 2.18 GB for 105 kLOC.
- **JavaScript**: the plan lists the repository under `typescript` with no
  file count. scip-typescript ran and matched 64 of 6,781 symbols; the result
  is 4 exact call edges for 22 kLOC. In practice JavaScript has no compiler
  path on this machine.
- **Python**: works, degraded (no virtualenv). 1,211 calls proven, 586
  "name mismatch". The edges it writes at `exact` have a defect, below.
- **Java**: not run. resolve's reason: "indexing Java runs the repository's
  own Maven or Gradle build, which executes arbitrary code from the
  repository"; it needs `--allow-repo-build`, which this sweep does not give.
  scip-java is also not installed and Docker is missing.
- **Kotlin**: not run. `graphlume indexers list` plans no indexer for the 327
  Kotlin files at all; the only rows are scip-java for the repository's 28
  Java files (blocked, same reason) and scip-clang for 2 C files (blocked: no
  `compile_commands.json`).

Integrity of the compiler path's own edges, call edges whose evidence line is
outside their caller symbol:

| repo | exact CALLS edges | outside the caller's range |
|---|---|---|
| gin | 3,643 | 0 |
| zod | 2,386 | 0 |
| express | 4 | 0 |
| flask | 905 | **175 (19.3 %)** |

Of flask's 175: 163 are a decorator line attributed to the function it
decorates (the line is above the function's first line), and 12 are
attributed to a different function of the same name elsewhere in the file.
Both are detailed in section 6.

### C. Heuristic index against the compiler's call edges [MEASURED LOCALLY]

| repo | truth edges (of which exact) | files with truth | recall | precision (site) | precision (file), lower bound | caller agreement | misses: other definition of the same name / not bound |
|---|---|---|---|---|---|---|---|
| gin | 3,643 (3,643) | 84 | **85.5 %** (3,113) | **99.9 %** (3,113 of 3,117) | 99.8 % | 100.0 % (3,113 of 3,113) | 0 / 530 |
| zod | 19,074 (2,386) | 364 | **12.1 %** (2,309) | **90.2 %** (2,309 of 2,561) | 32.2 % | 96.1 % (1,947 of 2,025) | 246 / 16,519 |
| express | 11 (4) | 5 | 36.4 % (4 of 11) | 100.0 % (4 of 4) | 3.9 % | 100.0 % (4 of 4) | 0 / 7 |
| flask | 916 (905) | 60 | **65.7 %** (602) | **98.4 %** (602 of 612) | 85.4 % | 94.5 % (569 of 602) | 9 / 305 |
| gson | 0 | - | not measurable | not measurable | - | - | - |
| okio | 0 | - | not measurable | not measurable | - | - | - |

Precision (site) by the heuristic's own confidence:

| repo | high | medium | low |
|---|---|---|---|
| gin | 99.9 % (3,053 of 3,055) | 98.0 % (49 of 50) | 91.7 % (11 of 12) |
| zod | 93.4 % (1,998 of 2,139) | 69.3 % (248 of 358) | 98.4 % (63 of 64) |
| flask | 99.3 % (555 of 559) | 100.0 % (45 of 45) | 25.0 % (2 of 8) |

Reading these:

- express's 11 truth edges are too few to mean anything; its row is shown for
  completeness only.
- zod's precision (file) of 32.2 % is not an error rate. The imported index
  does not prove every call on a line (`compile(z.string().lowercase())` at
  `packages/zod/src/v4/core/tests/compile.test.ts:495` has compiler edges for
  `string` and `lowercase` and none for `compile`, which the heuristic binds
  correctly). Precision (site) is the figure to use.
- Where the two paths disagree about the caller, the heuristic was right in
  every case I opened (section 6, defects 3 and 4). Caller agreement below
  100 % is therefore mostly a compiler-path problem.
- Part of zod's precision loss is a matter of convention: for
  `this.check(...)` at `packages/zod/src/v4/classic/schemas.ts:414` the
  heuristic binds the implementation (`schemas.ts:186`) and the compiler the
  interface declaration (`schemas.ts:55`).

### D. Manual spot check [MEASURED LOCALLY]

Seed 20261218. 25 call edges per repository from the heuristic index; 10
definition lines per repository from the source.

| repo | correct | wrong callee | wrong caller | not a call | not judged | definitions indexed |
|---|---|---|---|---|---|---|
| gin | 25 | 0 | 0 | 0 | 0 | 10 of 10 |
| zod | 22 | 2 | 0 | 0 | 1 | 10 of 10 |
| express | 24 | 1 | 0 | 0 | 0 | 9 of 10 |
| flask | 24 | 1 | 0 | 0 | 0 | 10 of 10 |
| gson | 21 | 4 | 0 | 0 | 0 | 10 of 10 |
| okio | 24 | 1 | 0 | 0 | 0 | 10 of 10 |

The wrong ones (site, what the index bound, what the source calls):

- zod `packages/zod/src/v4/classic/tests/validate.test.ts:71` [high]:
  `z.validate(schema, ...)` bound to the instance method at
  `packages/zod/src/v4/classic/schemas.ts:317`; the call is the exported
  function `validate` (`packages/zod/src/v4/core/parse.ts:153`, re-exported by
  `classic/parse.ts:35`).
- zod `packages/zod/src/v4/classic/tests/from-json-schema.test.ts:1564`
  [high]: `z.toJSONSchema(dependent)` bound to the instance method at
  `schemas.ts:347`; the call is the function re-exported at
  `packages/zod/src/v4/classic/external.ts:37`.
- zod, not judged: `packages/zod/src/v4/core/tests/compile-generative.test.ts:427`
  [medium], `g.valid()` bound to the local at line 188. `valid` is a property
  with at least ten different values in that file (lines 49 to 188); the
  target is one possible value and cannot be shown right or wrong by reading.
- express `test/express.urlencoded.js:700` [medium]: mocha's global
  `before(function () {` bound to `exports.before` in
  `examples/mvc/controllers/pet/index.js:11`.
- flask `tests/test_cli.py:588` [medium]: `run_command.make_context(...)`
  bound to `FlaskGroup.make_context` (`src/flask/cli.py:657`); `run_command`
  is a `click.Command`, not a `FlaskGroup`.
- gson, all [low], all the wrong overload of the right method:
  - `gson/src/test/java/com/google/gson/internal/bind/JsonTreeWriterTest.java:226`
    `writer.value(Float.NaN)` bound to `value(String)` (`JsonTreeWriter.java:164`);
    it is `value(float)` (line 191).
  - `gson/src/test/java/com/google/gson/ObjectTypeAdapterParameterizedTest.java:44`
    `new Gson().getAdapter(Object.class)` bound to `getAdapter(TypeToken<T>)`
    (`Gson.java:340`); it is `getAdapter(Class<T>)` (line 407).
  - `gson/src/test/java/com/google/gson/functional/ParameterizedTypesTest.java:357`
    `appendObjectsToBuilder(sb, arrayOfListOfTypeParameters)` bound to the
    `Iterable` overload (line 385); the argument is `List<T>[]`, the overload
    at line 396.
  - `gson/src/test/java/com/google/gson/functional/JsonParserTest.java:118`
    `gson.fromJson(obj, BagOfPrimitives.class)` with `obj` a `JsonObject`
    bound to `fromJson(String, Class<T>)` (`Gson.java:850`); it is
    `fromJson(JsonElement, Class<T>)` (line 1159).
- okio `okio/src/jvmTest/kotlin/okio/Utf8Test.kt:104` [low]:
  `Buffer().write(a.toByteArray(UTF_8))` bound to `write(byteString: ByteString)`
  (`okio/src/jvmMain/kotlin/okio/Buffer.kt:445`); the argument is a
  `ByteArray`.

Missing definition:

- express `test/app.response.js:56`: `app1.response.shout = function (str) {`
  has no symbol.

Notes on judgement: a call inside an anonymous callback attributed to the
enclosing named function, or to the file where there is none, was counted
correct. For three okio edges (`.use { }` at `FileLeakTest.kt:92`,
`jvmMain/.../FileSystem.kt:73`, `nativeMain/.../FileSystem.kt:85`) I counted
okio's own `use` extension (`Okio.kt:54`) as correct without proving that
Kotlin's overload resolution does not pick `kotlin.io.use` on the JVM.

150 edges were judged in total: 140 correct, 9 wrong callee, 0 wrong caller, 0
not a call, 1 not judged.

### E. codebase-memory-mcp 0.13.0 on the same repositories [MEASURED LOCALLY]

One cold run each. Its RSS is the process tree sampled at 5 Hz, because its
CLI hands the work to a daemon (the CLI process itself peaked at 3.9 to 5.8 MB
in five of the six completed runs).

| repo | cbm status | cbm wall s | cbm RSS MB | load | cbm index MB | cbm call edges | GraphLume index wall s / RSS MB (from A) |
|---|---|---|---|---|---|---|---|
| gin | OK | 3.72 | 86.2 | 14.2 | 18.4 | 2,712 | 3.09 / 164.7 |
| zod | OK | 18.41 | 150.2 | 16.8 | 39.2 | 3,212 | 9.61 / 647.7 |
| express | OK | 2.91 | 73.4 | 22.9 | 6.8 | 570 | 5.29 / 226.4 |
| flask | OK | 8.95 | 88.2 | 20.7 | 18.5 | 1,558 | 2.51 / 288.7 |
| gson | OK | 8.11 | 136.1 | 21.6 | 46.0 | 8,523 | 8.08 / 307.1 |
| okio | OK (6th attempt) | 16.52 | 137.0 | 22.7 | 33.8 | 6,743 | 9.08 / 349.1 |

File-level call edges against the compiler's (edge = caller file, callee file,
callee name; precision counts edges whose caller file has at least one
compiler edge):

| repo | truth edges | cbm precision / recall | GraphLume heuristic precision / recall |
|---|---|---|---|
| gin | 920 | 83.3 % / 93.0 % | 99.2 % / 89.3 % |
| zod | 3,418 | 41.3 % / 21.8 % | 45.5 % / 25.6 % |
| express | 7 | 12.5 % / 71.4 % | 14.0 % / 85.7 % |
| flask | 380 | 38.9 % / 66.6 % | 92.3 % / 75.3 % |
| gson, okio | 0 | not measurable | not measurable |

With the caller's name in the edge and only `exact` edges as truth: gin cbm
84.4 % / 88.9 %, GraphLume 99.7 % / 85.7 %; flask cbm 31.4 % / 54.2 %,
GraphLume 83.7 % / 63.4 %; zod cbm 45.7 % / 73.4 %, GraphLume 43.3 % / 81.4 %.

Reading these: on Go and Python the heuristic index is much more precise than
cbm at similar recall. On TypeScript both tools miss about three quarters of
the compiler's file-level call edges; the low precision for both there is the
lower-bound effect described under C. cbm uses less memory in every run
(73 to 150 MB against 165 to 648 MB). On time there is no consistent order in
single runs under this load: GraphLume was faster on zod, flask and
okio, cbm on express, and gin and gson are within noise.

## 5. Languages ranked, worst first

1. **TypeScript (zod)**. The heuristic index holds 12.1 % of the call edges
   the compiler produced (2,309 of 19,074); 16,519 of the misses are calls it
   did not bind at all. Precision where it does bind is 90.2 % (69.3 % at
   `medium`). Spot check 22 of 25. The compiler path closes the gap only in
   part: 16,688 of its call edges have no named caller, and it costs 29 s and
   2.18 GB. Defects 1, 2, 4.
2. **JavaScript (express)**. No usable compiler path (4 exact call edges), so
   the heuristic index is all there is: 2,193 of 12,054 call references
   resolved, and 2,006 of 2,192 call edges have the file as caller. Spot check
   24 of 25, with one systematic wrong binding (59 edges). Defects 5, 6.
3. **Python (flask)**. Heuristic recall 65.7 %, precision 98.4 %, spot check
   24 of 25, but the compiler path writes wrong callers at `exact`: 175 of 905
   exact call edges lie outside their caller, and it withdraws correct
   heuristic edges. Defects 3, 7.
4. **Java (gson)**. No compiler path without build consent, so no agreement
   figure. Spot check 21 of 25; all four errors are overload picks, all at
   `low`, and `low` is 26.6 % of the call edges. Defect 8.
5. **Kotlin (okio)**. No compiler path and none planned. Spot check 24 of 25;
   the one error is an overload pick at `low`, and `low` is 37.1 % of the call
   edges. Defects 8, 9.
6. **Go (gin)**. Recall 85.5 %, precision 99.9 %, caller agreement 100 %,
   spot check 25 of 25; the compiler path needs nothing installed, takes
   1.7 s and has no integrity failures. The 530 misses are all unbound calls
   (interface and field-typed receivers such as
   `gin_integration_test.go:301 -> GET`), which the compiler path then adds.

## 6. Defects, with evidence

Not fixed here, as instructed.

**1. TypeScript: a namespace import through the package's own name is not
followed.** zod's tests use `import * as z from "zod/v4"`
(`packages/zod/src/v4/classic/tests/stringbool.test.ts:2`), which
`packages/zod/package.json` maps to `./src/v4/index.ts`. Of the call
references with receiver `z` in test files, 623 are resolved, 7,394 ambiguous
and 3,524 unresolved; across the repository `z.string(` alone is ambiguous
2,513 times. Example:
`packages/zod/src/v4/classic/tests/stringbool.test.ts:36`
`z.stringbool({` is `ambiguous`; the compiler binds it to
`packages/zod/src/v4/classic/schemas.ts:2904`. This is the bulk of the 16,519
unbound misses (16,036 of the 16,765 missed edges are in test files).

**2. TypeScript: `z.<name>(...)` bound to a same-named instance method or to a
local in another test file, at `high`.**
- `packages/zod/src/v4/classic/from-json-schema.ts:512`
  `stringSchema.check(z.email())`: `z.email` bound to the method `email` at
  `schemas.ts:537`; the compiler binds the exported function at
  `schemas.ts:711` (`exact`).
- `packages/zod/src/v4/classic/tests/array.test.ts:192` `z.encode(...)` bound
  to `const encode` declared inside
  `packages/zod/src/v4/classic/tests/union.test.ts:197`, with the reason
  "qualified by an imported package that re-exports it"; the compiler binds
  `packages/zod/src/v4/classic/parse.ts:38`. 77 heuristic call
  edges (75 `high`, 2 `medium`) point from one file into a different
  `*.test.ts` file.
- The two spot-check errors (D) are the same pattern.
- resolve withdrew 252 heuristic call edges in zod as contradicted or proved
  false.

**3. Python compiler path: `exact` edges with the wrong caller, and correct
heuristic edges withdrawn.** When a file has several nested functions of the
same name, the import attaches calls to the last one.
- `tests/test_helpers.py:237` `generate()` inside `index` (lines 231 to 237)
  calling the `generate` defined at line 232. The heuristic index has exactly
  that, at `high`. After resolve the heuristic edge is withdrawn
  (`compiler-contradicted`) and an `exact` edge says the caller is `index` at
  lines 303 to 310 and the callee `generate` at line 276. Same at lines 251,
  281 and 296.
- `src/flask/sansio/app.py:694` `self.add_template_filter(f, name=name)` is
  inside `decorator` at lines 693 to 695. The `exact` edge names `decorator`
  at lines 804 to 806. Same at `app.py:751`,
  `src/flask/sansio/blueprints.py:470`, `:526`, `:584` and
  `src/flask/sansio/scaffold.py:370`.
- 12 `exact` call edges have this form; 10 heuristic call edges were withdrawn
  in flask, of which the three in `tests/test_helpers.py` (237, 251, 296) were
  correct.
- A further 163 `exact` edges attribute a decorator call to the function being
  decorated: `examples/celery/src/task_app/views.py:10` `@bp.get(...)` has
  caller `result` (lines 11 to 18). The heuristic path attributes the same
  kind of call to the enclosing function (`tests/test_async.py:44`: heuristic
  `_async_app`, compiler `index`). The two paths of one product disagree on
  who calls a decorator, and the `exact` one names a function whose body does
  not contain the line.

**4. Compiler path: the caller is the class, or the file, when the call is in
an arrow-function property or an anonymous callback.**
- `packages/zod/src/v3/types.ts:1334` `processCreateParams(params)` is inside
  `static create = (...) => {` (line 1329). Heuristic caller `create`; the
  `exact` edge's caller is the class `ZodString` (line 731). 43 `exact` call
  edges in zod and 6 in flask have a class as caller
  (`src/flask/sansio/app.py:690`: heuristic `template_filter`, compiler `App`).
- 16,688 of zod's 19,074 compiler call edges are stored at `high` with the
  file as caller.

**5. JavaScript has no compiler path in practice.** express is planned as
`typescript  scip-typescript  ready, degraded  FILES -`; the run matched 64 of
6,781 symbols and produced 4 exact call edges (11 compiler call edges in all)
for 142 files. resolve reports the step as ran and OK.

**6. JavaScript: a test-framework global bound to an unrelated export.** 59
`medium` call edges bind mocha's `before(` in `test/*.js` to `exports.before`
in `examples/mvc/controllers/pet/index.js:11`, reason "multiple matches among
imports" (for example `test/express.urlencoded.js:700`).

**7. Python heuristic: an endpoint symbol becomes the caller of its own
decorator.** `examples/celery/src/task_app/__init__.py:19` `@app.route("/")`
inside `create_app` (lines 7 to 26): the heuristic caller is the endpoint
symbol `GET /` (line 19), not `create_app`. 2 call edges in flask and 3 in
express have an endpoint as caller. Also `src/flask/blueprints.py:32`
`super().__init__(` is bound to `Scaffold.__init__`
(`src/flask/sansio/scaffold.py:75`), the grandparent; the compiler binds the
parent's `__init__` at `src/flask/sansio/blueprints.py:174`. And
`src/flask/ctx.py:115` `object.__repr__(self)` is bound to the `__repr__` at
`ctx.py:518`.

**8. Java and Kotlin: overloads are picked without the argument types.** Five
of the 50 Java and Kotlin spot-check edges are the wrong overload; all five
are `low`. The confidence label is honest, but `low` is 26.6 % (Java) and
37.1 % (Kotlin) of all call edges, and the product's own guidance is to ignore
`low`.

**9. Kotlin has no compiler indexer in the plan.** `graphlume indexers list`
on okio shows rows for Java (28 files) and C (2 files) only; `graphlume
languages` lists Kotlin as `typed` and does not list it under "heuristic only
(no compiler-backed indexer): [dart php swift]".

**10. Symbol kinds differ by language.** Python and Kotlin methods are kind
`function`; see A.

**11. Memory of the TypeScript compiler path.** 2,183 MB peak for a 105 kLOC
repository (the scip-typescript child included), against the 768 MiB soft
limit `resolve --memory-limit` documents for GraphLume's own heap. The
tree-sitter index of the same repository peaked at 648 MB.

## 7. Not measured, and why

- **Java and Kotlin, steps B and C**: the compiler path needs
  `--allow-repo-build` (it runs Maven or Gradle), which this sweep must not
  give; scip-java is not installed and Docker is missing. Their only accuracy
  evidence is the spot check.
- **JavaScript, step C**: measured, but on 11 truth edges; not a usable
  number.
- **Compiler path with dependencies installed**: no `npm install`, virtualenv
  or module download was allowed, so scip-typescript, scip-python and
  go/types all ran without third-party types. Calls on values a dependency
  returns are not in the truth.
- **cbm on okio, first five attempts**: ERROR (exit 1). codebase-memory-mcp
  refuses to start while a daemon of the same user account is alive under
  another cache directory, and another sweep on this machine had one. The
  row in E is the sixth attempt, made when no cbm process was running; the
  failed attempts are in `okio-cbm-retries.out` and `okio.log`. No other run
  in this report was repeated.
- **cbm call-site agreement by line**: its call edges have no call-site line,
  so only the file-level comparison was possible.
- **An independent oracle**: step C's truth is what GraphLume's compiler pass
  imported, not the compilers' own output. Defect 3 shows the import can be
  wrong; the affected edges are a small share of flask's truth (12 of 916
  with a wrong callee or caller, 163 with a debatable caller) and callee
  agreement, which is what recall and precision measure, is touched only by
  the 12.
- **Repeat runs and an idle machine**: every timing is a single run at load 13
  to 24.
- **Languages outside group 1**: measured by the other two groups.

## 8. Reproduce

```
export LANGSWEEP_ROOT=/tmp/graphlume-competitive-bench/langsweep
python3 scripts/bench-competitive/langsweep.py clone --group g1
python3 scripts/bench-competitive/langsweep.py run   --group g1
python3 scripts/bench-competitive/langsweep.py table --group g1
```

Data: `$LANGSWEEP_ROOT/results-g1/` (`<repo>.json`, `<repo>.log`,
`<repo>.resolve.json`, `<repo>.sample.txt`), working copies with their
indexes under `$LANGSWEEP_ROOT/work/g1/<repo>-{ts,cc,cbm}`.
