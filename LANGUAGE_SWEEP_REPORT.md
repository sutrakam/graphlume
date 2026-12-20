# Language sweep: tree-sitter index and compiler path on public projects

Sections 1 to 8: group 1 of the sweep (Go, TypeScript, JavaScript, Python,
Java, Kotlin) at `d2f9720c`. Section 9: groups 2 and 3 (Rust, C, C++, C#,
Swift, Scala, Objective-C, Zig; Ruby, PHP, Dart, Elixir, Lua, Bash, Haskell,
OCaml, R, Perl, Julia) at the same commit. Section 10: all 26 repositories
re-run on the final merged binary (`7cd69aa0`), before against after.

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

## 9. Groups 2 and 3 at `d2f9720c` [MEASURED LOCALLY]

Folded in from the two group notes (`/tmp/graphlume-competitive-bench/langsweep/notes-g2.md`, `notes-g3.md`).
Both groups ran before `langsweep.py` existed, with their own runners (`g2/run.py`, `g3_runner.py`) and the same
binary, seed (20261218), caps and isolation. Their C step uses a narrower definition than section 2 (truth = `exact`
edges only); section 10 recomputes both groups with `langsweep.py`'s definition, before and after.

### 9.1 Group 2: Rust, C, C++, C#, Swift, Scala, Objective-C, Zig

REPOS (git clone --depth 1 https://github.com/<repo>)

| lang | repo | sha | tracked files | lang files | lang lines (non-blank) | tier |
|---|---|---|---|---|---|---|
| rust | BurntSushi/ripgrep | 3e85c6c148fd | 231 | 105 | 58530 (52966) | typed |
| c | redis/redis | 41eb2cb372fb | 1963 | 848 | 433598 (384295) | resolved |
| cpp | fmtlib/fmt | 1c82ecb4c2d6 | 148 | 74 | 72560 (63331) | typed |
| csharp | Humanizr/Humanizer | 2af006adb52d | 2772 | 737 | 155613 (141431) | typed |
| swift | Alamofire/Alamofire | e2b7fd322870 | 573 | 102 | 46025 (38741) | resolved (heuristic only) |
| scala | scala/scala-parser-combinators | 5089919984e0 | 67 | 53 | 4746 (4114) | typed |
| objc | AFNetworking/AFNetworking | d9f589cc2c1f | 211 | 80 | 15470 (12378) | resolved |
| zig | zigtools/zls | ceb8d3f6a070 | 115 | 91 | 58143 (51739) | resolved |

A1. TREE-SITTER INDEX, cold, `graphlume index --full -q` (whole repo, all languages in it)

| lang | wall s | peak RSS MB | load1 before | lang files ok/partial/on disk | files indexed/discovered | parse_failures | panics | lang lines per s |
|---|---|---|---|---|---|---|---|---|
| rust | 5.64 | 201 | 22.3 | 105/0/105 | 229/229 | 0 | 0 | 10377 |
| c | 22.32 | 1069 | 21.0 | 674/170/848 | 1963/1963 | 0 | 0 | 19426 |
| cpp | 5.11 | 615 | 18.0 | 40/32/74 | 148/148 | 0 | 0 | 14199 |
| csharp | 31.35 | 1146 | 16.6 | 731/6/737 | 2759/2759 | 0 | 0 | 4963 |
| swift | 8.64 | 490 | 17.5 | 96/6/102 | 568/568 | 0 | 0 | 5326 |
| scala | 1.52 | 151 | 18.1 | 55/0/53 | 67/67 | 0 | 0 | 3122 |
| objc | 3.32 | 289 | 17.3 | 73/7/80 | 210/210 | 0 | 0 | 4659 |
| zig | 2.82 | 273 | 16.5 | 83/8/91 | 114/114 | 0 | 0 | 20618 |

A2. SYMBOLS BY KIND (files of the language only)

| rust | class 383, constant 89, file 9, function 3072, interface 7, package 42, type_alias 48 |
|---|---|
| c | class 1587, file 54, function 15191 |
| cpp | class 1244, file 9, function 3996, interface 1, method 800, package 200, type_alias 490 |
| csharp | class 1098, field 2235, file 154, function 182, interface 22, method 5479, package 495 |
| swift | class 606, constant 253, field 1051, function 13, interface 28, method 2115, type_alias 46 |
| scala | class 67, field 80, function 364, interface 20, type_alias 21, variable 42 |
| objc | class 148, constant 14, field 237, file 1, function 58, interface 6, method 852, type_alias 17, variable 1 |
| zig | class 321, constant 998, field 952, file 10, function 1335, method 414, type_alias 71, variable 25 |

A3. REFERENCES (files of the language only)

| lang | total | bound | ambiguous | unresolved | unresolved % | of unresolved, marked external |
|---|---|---|---|---|---|---|
| rust | 21790 | 9093 | 2894 | 9803 | 45.0% | 5204 |
| c | 107659 | 76504 | 5763 | 25392 | 23.6% | 0 |
| cpp | 20344 | 6805 | 1378 | 12161 | 59.8% | 1811 |
| csharp | 27850 | 11471 | 1491 | 14888 | 53.5% | 1773 |
| swift | 10373 | 5967 | 2101 | 2305 | 22.2% | 472 |
| scala | 1293 | 546 | 39 | 708 | 54.8% | 176 |
| objc | 3717 | 1133 | 66 | 2518 | 67.7% | 485 |
| zig | 12866 | 3951 | 2186 | 6729 | 52.3% | 1955 |

A4. EDGES BY KIND AND CONFIDENCE (source symbol in a file of the language) high/medium/low

| rust | CALLS 8621 (6417/1932/272) ; IMPLEMENTS 128 (9/109/10) ; INSTANTIATES 295 (290/4/1) |
|---|---|
| c | CALLS 74926 (58948/6737/9241) |
| cpp | CALLS 5821 (3478/95/2248) ; EXTENDS 149 (141/2/6) ; INSTANTIATES 754 (675/5/74) |
| csharp | CALLS 10525 (8421/457/1647) ; EXTENDS 87 (5/71/11) ; IMPLEMENTS 61 (0/34/27) ; INSTANTIATES 738 (738/0/0) |
| swift | CALLS 3967 (2592/337/1038) ; INSTANTIATES 1992 (1212/269/511) |
| scala | CALLS 282 (184/7/91) ; EXTENDS 81 (28/18/35) ; INSTANTIATES 176 (148/28/0) |
| objc | CALLS 1382 (1159/69/154) ; EXTENDS 31 (9/22/0) ; INSTANTIATES 1 (1/0/0) |
| zig | CALLS 3940 (3037/197/706) |

B. COMPILER PATH, `graphlume resolve --foreground -q` on a second fresh copy after index (no --allow-repo-build)

| lang | wall s | peak RSS MB (tree) | load1 | compiler files covered | CALLS exact after | of which raised from high/medium/low | new exact CALLS | CALLS after exact/high/medium/low |
|---|---|---|---|---|---|---|---|---|
| rust | 23.92 | 1381 | 13.7 | {'rust-analyzer': 102} | 7441 | 5536/699/154 | 1052 | 7441/1266/800/103 |
| c | 2.49 | 184 | 12.3 | none | 0 | 0/0/0 | 0 | 0/58948/6737/9241 |
| cpp | 0.78 | 82 | 12.8 | none | 0 | 0/0/0 | 0 | 0/3478/95/2248 |
| csharp | 39.42 | 496 | 19.4 | none | 0 | 0/0/0 | 0 | 0/8421/457/1647 |
| swift | 0.44 | 86 | 21.7 | none | 0 | 0/0/0 | 0 | 0/2592/337/1038 |
| scala | 0.44 | 80 | 21.2 | none | 0 | 0/0/0 | 0 | 0/184/7/91 |
| objc | 0.28 | 64 | 21.1 | none | 0 | 0/0/0 | 0 | 0/1159/69/154 |
| zig | 0.40 | 69 | 20.7 | none | 0 | 0/0/0 | 0 | 0/3037/197/706 |

E. codebase-memory-mcp cold index, same repos (`codebase-memory-mcp cli --quiet index_repository`), cache and daemon wiped before each

| lang | cbm wall s | cbm peak RSS MB (process tree) | load1 | cbm CALLS edges from lang files | graphlume wall s | graphlume RSS MB | graphlume CALLS edges |
|---|---|---|---|---|---|---|---|
| rust | 19.32 | 116 | 22.7 | 6012 | 5.64 | 201 | 8621 |
| c | 50.48 | 693 | 23.6 | 35339 | 22.32 | 1069 | 74926 |
| cpp | 26.62 | 258 | 24.6 | 5552 | 5.11 | 615 | 5821 |
| csharp | 61.61 | 370 | 28.1 | 5803 | 31.35 | 1146 | 10525 |
| swift | 15.28 | 174 | 24.5 | 8129 | 8.64 | 490 | 3967 |
| scala | 13.18 | 68 | 24.9 | 609 | 1.52 | 151 | 282 |
| objc | 19.87 | 104 | 24.7 | 820 | 3.32 | 289 | 1382 |
| zig | 10.61 | 110 | 25.2 | 4920 | 2.82 | 273 | 3940 |

Notes on A:
- 0 parse failures, 0 panics, 0 unaccounted files in all 8 repos. "partial" = tree-sitter error nodes, definitions in those regions may be lost:
  C 170/844 files (20%), C++ 32/72 (44%), ObjC 7/80, Zig 8/91, Swift 6/102, C# 6/737, Rust 0, Scala 0.
- Language detection: fmt include/fmt/base.h and fmt-c.h indexed as C (base.h is an 8-line stub, harmless); redis: 4 .h files indexed as C++.
- Scala "55 ok / 53 on disk": the 2 extra are .sbt files.
- cbm RSS is the sampled process-tree sum (its CLI alone reports 6-9 MB by rusage, ObjC 89 MB); a detached daemon would be missed, so treat cbm RSS as a lower bound.
- GraphLume was faster than cbm on all 8 repos (1.9x to 8.7x wall) and used more memory on all 8 (1.5x to 3.1x).
- Call-edge counts are not comparable one to one: GraphLume files constructor calls under INSTANTIATES (Swift 1992, Scala 176, C++ 754, C# 738).

#### B. Compiler path: what ran
- Rust: rust-analyzer 1.99.1 ran without build consent (toolchain bin dir put on PATH; cargo offline, sandbox CARGO_HOME stayed at 60 KB, so no crate was fetched). 101 files covered; 7441 exact CALLS (5536 raised from high, 699 from medium, 154 from low, 1052 new); 82 heuristic calls withdrawn as proven false. A second rust-analyzer run on fuzz/ took 15.1 s and imported nothing.
- C (redis): none. Only deps/hiredis (CMake) is planned, as "cpp scip-clang blocked: no compile_commands.json"; the Makefile-built src/ tree is not planned at all. scip-clang is not installed either.
- C++ (fmt): none. scip-clang blocked: no compile_commands.json, and it needs --allow-repo-build.
- C# (Humanizer): none. "blocked: needs dotnet" (dotnet and scip-dotnet absent). resolve still took 39.4 s (scip-typescript on website/ ran 2.7 s; the rest is the resolve pass itself).
- Swift: none exists ("heuristic only"). ObjC: scip-clang blocked, no compile_commands.json. Zig: "No indexable projects detected".
- Scala: none. The sbt project (build.sbt, no gradle file) is reported as "java scip-java blocked: needs gradle".

#### C. Heuristic vs compiler (Rust only; no other language produced exact edges)
Definition: site = (evidence file, evidence line, callee name); edge = site + (callee file, callee start line).
C = exact CALLS edges in the resolved copy; H = CALLS edges of the separate index-only copy; Hc = H on sites present in C.
precision = |Hc & C| / |Hc| ; recall = |Hc & C| / |C|. Line granularity; two same-named calls on one line are one site.
- H 8621, C 7441, Hc 6431, agree 6400 -> precision 99.52%, recall 86.01%.
- precision by tier: high 5547/5564 (99.69%), medium 699/703 (99.43%), low 154/164 (93.90%).
- 1041 compiler edges the heuristic did not have (1010 with no heuristic edge at the site): mostly method calls on a call result or inside assert!(), e.g. crates/ignore/src/walk.rs:1830 state.is_quit(), crates/ignore/src/overrides.rs:71 self.0.num_whitelists().
- 2190 heuristic edges are on sites the compiler has no exact edge for (1761 of them in files it read): unverified, mostly macro calls.
- 31 false positives on covered sites, e.g. crates/globset/src/lib.rs:530 debug! bound to the cfg twin at :151, compiler says :156; crates/ignore/src/walk.rs:285 metadata_internal bound to :289, compiler :299 (#[cfg] twins).
- Callers agree on 6389 of 6400.
- Compiler-path defect: 3 exact edges carry a caller whose range does not contain the evidence line: crates/ignore/src/pathutil.rs:22 and :59 (two edges) are attributed to `imp` at 149-166; the calls sit in other nested `imp` fns (#[cfg] twins at :21 and :58). The heuristic index has 0 such edges in any of the 8 languages.

#### D. Manual spot check, 25 random heuristic call edges per language

| lang | correct | wrong callee | wrong caller | not a call | cannot judge |
|---|---|---|---|---|---|
| rust | 25 | 0 | 0 | 0 | 0 |
| c | 25 | 0 | 0 | 0 | 0 |
| cpp | 21 | 2 | 0 | 0 | 2 |
| csharp | 21 | 4 | 0 | 0 | 0 |
| swift | 24 | 1 | 0 | 0 | 0 |
| scala | 21 | 4 | 0 | 0 | 0 |
| objc | 24 | 1 | 0 | 0 | 0 |
| zig | 21 | 4 | 0 | 0 | 0 |

Every non-correct edge (confidence in brackets):
- cpp test/os-test.cc:198 [low] open_buffered_file() bound to same-file open_buffered_file(int& fd) at :397; the zero-argument call is test/util.cc:14 (FILE** fp defaulted).
- cpp test/format-test.cc:444 [low] string_view("source") (a constructor) bound to a conversion operator `operator fmt::string_view` in test/core-test.cc:914.
- cpp include/fmt/chrono.h:1718 [low] to_nonnegative_int: two enable_if overloads (:1005, :1013), first taken; cannot judge.
- cpp include/fmt/format.h:1819 [low] reserve(...) inside decltype of a type alias, 4 overloads; cannot judge.
- cpp side finding, edge correct but reason wrong: include/fmt/format.h:3443 write_int is [high] "declared on the enclosing type (size_padding)"; write_int (:3352) is a free function after that struct closes at :3348.
- csharp tests/Humanizer.Tests/TimeSpanHumanizeTests.cs:934 [low] Humanize(3, true, ...) bound to the overload at TimeSpanHumanizeExtensions.cs:23; the bool second argument selects :54.
- csharp src/Humanizer/Localisation/WordsToNumber/SuffixScaleWordsToNumberConverter.cs:260 [low] TryParseCompound(words[..tensIndex], ...) on a ReadOnlySpan bound to the string overload :156; it is the span overload :174.
- csharp src/Humanizer/NumberToTimeSpanExtensions.cs:171 [low] Seconds((double)seconds) bound to Seconds(this byte) :144; it is Seconds(this double) :249.
- csharp src/Humanizer/NumberToTimeSpanExtensions.cs:619 [low] Weeks((double)input) bound to itself (:618, a false recursion); it is Weeks(this double) :728.
- swift Tests/ProtectedTests.swift:59 [low] protected.write("\(i)") bound to the closure overload Source/Core/Protected.swift:113-114; it is write(_ value:) :121.
- scala RegexParsersTest.scala:45, :47, :73, :97 [low] parseAll(p, "string") bound to parseAll(p, in: Reader[Char]) RegexParsers.scala:185; a String argument selects the CharSequence overload :193.
- objc AFNetworking/AFHTTPSessionManager.m:349 [low] initWithBaseURL:sessionConfiguration: bound to initWithBaseURL: (AFHTTPSessionManager.h:114); the two-keyword selector is :126. Methods are named by first keyword only.
- zig src/bsp.zig:92 and src/features/code_actions.zig:250 [low] std.ArrayList `.initCapacity(...)` bound to Stack.initCapacity src/analysis.zig:5357.
- zig src/diff.zig:49 [low] eds.appendAssumeCapacity (eds is std.ArrayList, declared :37) bound to Completions.appendAssumeCapacity src/features/completions.zig:69.
- zig src/features/selection_range.zig:54 [MEDIUM] stack.pop() (stack is a std.ArrayList, declared :32) bound to Stack.pop src/analysis.zig:5378, reason "receiver is named after the type that declares it".

Definitions: 10 seeded picks per language (g2/defs.py), by-name follow-up where the symbol starts on an attribute line, plus hand probes.
- rust 9/10. Missing: crates/pcre2/src/lib.rs:16 `mod matcher;` (out-of-line module). Probe: enum variants have no symbol (crates/core/flags/lowargs.rs:127 HelpShort). Methods in impl blocks are kind `function` (0 `method` symbols in Rust files).
- c 10/10. Probes missing: global variables (src/server.c:86 `struct redisServer server;`, src/server.c:599, src/server.h:238). Object-like #define: 0 of 4817 have a symbol; function-like: 2000 of 2030.
- cpp 7/10. Missing: src/os.cc:50 `#define S_IRGRP 0`, test/module-test.cc:35 `#define FMT_POSIX(call) call`, test/test-assert.h:9 (include guard). Probes missing: include/fmt/core.h:553 `template <typename Char> class basic_string_view` has NO class symbol (its members are free `function` symbols, and `is_constant_evaluated` is recorded as spanning 544-574); core.h:689 enumerator `none`. Macros in C++ files: 0 of 664 function-like and 0 of 445 object-like have a symbol (FMT_ASSERT, FMT_THROW, FMT_STRING, FMT_COMPILE, FMT_ENABLE_IF all absent). class/struct with body: 907 of 991 lines have a symbol.
- csharp 10/10. Probes missing: const and static readonly fields (src/Humanizer/Bytes/ByteSize.cs:42 MinValue, :45 BitsInByte; src/Humanizer/Inflections/InflectionUnicodeData.cs:276), 0 symbols of those names anywhere; only properties are `field`. Enum members: src/Humanizer/Plurality.cs has a symbol for the enum only.
- swift 7/7 real definitions (3 picks were local `let`, not counted) and 6/6 probes (enum case, init, subscript, deinit, static let). Source/Core/Session.swift:32 is stored under the name "`default`" with the backticks (15 such names).
- scala 6/6 real definitions (4 local vals not counted), 5/5 probes. `object` is kind `variable`. Local and anonymous-class defs are not indexed (341 of 383 `def` lines have a symbol; e.g. js/.../PositionCache.scala:23 put).
- objc 10/10. Outside the sample: AFNetworking/AFURLSessionManager.m is "partial: 809 error nodes"; methods at :686 dataTasks, :700 invalidateSessionCancelingTasks, :1270 copyWithZone and `@implementation _AFURLSessionTaskSwizzling` :347 have no symbol, and there are bogus symbols `function if` at :668 and :670 (6 `if` functions in ObjC files) and `function NSStringFromSelector` at :666 (a call). Method lines with a symbol: 852 of 876.
- zig 5/5 real definitions (4 locals not counted; src/main.zig:6 `const tracy = @import("tracy")` has no symbol, import aliases are skipped), 5/5 probes. Function-local types missing (tests/analysis/capture.zig:128).

#### E. Like-for-like accuracy, same method on cbm's CALLS edges (25 each, same seed)

| lang | GraphLume correct | cbm correct | cbm wrong callee | cbm wrong caller | cbm cannot judge |
|---|---|---|---|---|---|
| rust | 25 | 12 | 13 | 0 | 0 |
| cpp | 21 | 13 | 10 | 1 | 1 |
| csharp | 21 | 23 | 1 | 1 | 0 |

cbm's Rust and C++ errors are name-suffix matches onto unrelated repo symbols for std calls: ripgrep crates/cli/src/lib.rs:192 File::from -> CommandError::from (process.rs:66); crates/cli/src/process.rs:226 drop(stdout) -> Drop::drop (:247); fmt gmock-gtest-all.cc:14297 std::string(...) -> `struct string` in test/format-test.cc:2770; test/format-test.cc:2118 fclose -> test::fclose. Two cbm targets are fields, not methods (ripgrep jsont.rs:140, util.rs:291).
On C# cbm was better in this sample: its one wrong callee is TimeSpanHumanizeTests.cs:671 Humanize -> an explicit interface implementation (:1025); its wrong caller is a property initializer attributed to the file (ScaleLeadingCompoundWordsToNumberConverter.cs:384). GraphLume's 4 C# misses are all overload selection.
Samples are 25 edges: +/- about 20 points at 95%, so only the Rust and C++ gaps are clear.

#### Ranking, worst to best
1. C++ - 44% of files partial; no macro is a symbol (0/664, 0/445); fmt's core class has no symbol (core.h:553); 59.8% of references unresolved; 39% of CALLS are low; 21/25; compiler path needs compile_commands.json and build consent.
2. Objective-C - the main implementation file loses methods and gains bogus `if` symbols (AFURLSessionManager.m); selectors cut to the first keyword; protocol conformance makes no edge (AFURLRequestSerialization.h:96 `@interface AFHTTPRequestSerializer : NSObject <AFURLRequestSerialization>`: 0 IMPLEMENTS edges, 0 EXTENDS edges to any protocol); 67.7% unresolved; no compiler path.
3. Zig - 4/25 wrong, one at medium: std-library receiver calls bound to a same-named repo method; 52.3% unresolved; no compiler indexer.
4. Swift - CONFIRMED: 0 EXTENDS, 0 IMPLEMENTS edges and 0 inheritance references in the whole index, although 50 type declarations in Source/ have an inheritance clause, e.g. Source/Core/DataStreamRequest.swift:28 `public final class DataStreamRequest: Request, @unchecked Sendable` (no edge of any kind DataStreamRequest -> Request). 24/25; no compiler path exists.
5. Scala - overloads resolved by position, not argument type (4/25, one pattern); sbt project misreported as gradle, so no compiler path; 54.8% unresolved.
6. C# - overload selection (4/25, all low, one false self-recursion); const/static readonly fields and enum members not indexed; slowest index (31.4 s, 4963 lines/s, 1146 MB) and a 39.4 s resolve that proves nothing for C#; contradictory status text "syntax_errors: 0 error nodes and 0 missing tokens" on ByteSize.cs and NoMatchFoundException.cs; no dotnet on the machine.
7. C - 25/25; 20% of files partial; object-like macros and globals not indexed; redis src/ is not planned for the compiler path.
8. Rust - 25/25, 99.5% precision and 86.0% recall against rust-analyzer; defects: 3 exact edges with the wrong caller (pathutil.rs:22, :59), enum variants unindexed, a wasted 15.1 s fuzz/ run.


### 9.2 Group 3: Ruby, PHP, Dart, Elixir, Lua, Bash, Haskell, OCaml, R, Perl, Julia

#### HEADLINE

```
- No group-3 language has a compiler path on this machine. `resolve` produced 0 exact edges for every one of the 11 languages, so C (heuristic vs compiler agreement) is NOT MEASURABLE for this group.
- Heuristic spot check (25 edges/language, seed 20261218): PHP, Bash, Haskell, R, Perl 25/25; Lua and OCaml 24/25; Ruby 23/25; Dart and Elixir 22/25; Julia 19/25.
- Dart has no inheritance edges at all (confirmed). Bash misses the main function of nvm.sh and does not follow `\. file`. Julia and Elixir ignore arity / dispatch.
- Against codebase-memory-mcp on the same three repos: Ruby 23 vs 14 correct, PHP 25 vs 20, Dart 22 vs 13.

```

#### MACHINE AND CAVEATS

```
- 14 cores, shared with two other sweep agents. Load average 15-26 during every timing (per-run `uptime` is in each JSON). All timings are single runs (Dart: 4 runs) and noisy.
- Binary: /tmp/graphlume-competitive-bench/langsweep/bin/graphlume (built by the group-1 agent; prints "dev (commit none)", so I could not verify from the binary that it is d2f9720c). My own build attempt failed (GOPROXY=off against the read-only module cache: "module lookup disabled"), log in results-g3/build.log.
- langsweep.py did not exist; I used my own runner (g3_runner.py), reusing bench.py's queries.
- HOME for graphlume = langsweep/home-g3, for cbm = langsweep/home-cbm-g3. The rtk wrapper wrote its history.db into home-g3.

```

#### REPOS (git clone --depth 1; LOC = lines in tracked files with the listed extensions)

```
lang     repo                         SHA           tracked  lang files  LOC      tier
Ruby     sinatra/sinatra              2e3f79139154  292      147 .rb     24,259   typed
PHP      slimphp/Slim                 7b020de7d22e  145      125         16,885   typed (listed "heuristic only, no compiler-backed indexer")
Dart     dart-lang/http               3dff6d3baae0  727      355         127,812  resolved (listed "heuristic only")
Elixir   phoenixframework/phoenix     b962e71f36a1  513      207         53,887   resolved
Lua      luarocks/luarocks            85bfe36c8124  513      162         35,772   resolved
Bash     nvm-sh/nvm                   2c3c81460220  690      8 by ext (587 detected as bash) 9,389 by ext  resolved
Bash     bats-core/bats-core          5b252c171df0  385      288         10,787   resolved
Haskell  haskell/aeson                f8e9b7a11a00  1206     129         25,046   resolved
OCaml    ocaml-ppx/ppxlib             2e01bbc0078d  492      291         96,477   resolved
R        tidyverse/dplyr              819c99f7284b  469      195         39,340   resolved
Perl     mojolicious/mojo             89ca62a64af9  409      274         74,054   resolved
Julia    JuliaData/DataFrames.jl      f995e957e0b9  113      73          57,644   resolved
All suggested repos cloned; none substituted.

```

#### A. TREE-SITTER PATH (`graphlume index --full -q`, cold, fresh copy; counts restricted to files of the language)

```
repo        wall s  RSS MB  load  files idx (ok/partial/skipped)  call refs  bound  ambig  unres  CALLS high/med/low   EXTENDS  IMPLEMENTS  INSTANTIATES
sinatra     3.01    142     21.2  162 (162/0/0)                   15,253     28%    16%    56%    1446/532/2267        90       20          48
Slim        3.23    159     20.7  125 (125/0/0)                   5,811      27%    9%     64%    1061/125/0           54       22          404
http        22.16   796     21.3  355 (355/0/0)                   28,390     17%    12%    71%    2624/389/301         0        0           1443
phoenix     5.11    382     22.0  207 (207/0/0)                   17,840     33%    0%     67%    3976/1319/591        0        0           0
luarocks    4.85    289     19.4  192 (191/1/0)                   10,282     28%    1%     71%    2793/38/8            0        0           0
nvm         5.33    644     18.9  587 (582/5/0)                   20,885     41%    17%    42%    8490/0/0             0        0           0
bats-core   2.00    355     17.2  305 (286/10/9)                  4,877      15%    13%    72%    722/0/0              0        0           0
aeson       4.53    458     15.8  130 (127/1/2 symlinks)          10,182     35%    0%     64%    3364/0/96            0        0           72
ppxlib      8.63    465     15.1  295 (276/17/2)                  23,149     64%    12%    24%    14046/0/334          0        0           0
dplyr       7.97    273     16.0  195 (195/0/0)                   22,547     27%    0%     73%    6017/0/60            0        0           8
mojo        5.82    480     17.5  280 (265/15/0)                  46,750     8%     0%     92%    3492/0/0             0        0           0
DataFrames  10.13   450     17.3  73 (71/2/0)                     36,627     8%     0%     92%    1915/0/801           0        0           57
Symbols by kind are in each results-g3/<lang>-<repo>.json (A_stats.symbols_by_kind_lang).
Dart re-runs (results-g3/rerun-dart-julia.txt): wall 34.16 / 45.88 / 24.20 s, RSS 407 / 396 / 403 MB, user CPU 4.6-4.9 s (first run 19.6 s), load 25-26. The self-reported "Duration" was 16.3-21.9 s, i.e. 3-24 s less than the measured wall. Julia re-run: 20.87 s wall, 190 MB.

```

#### Anomalies found in A

```
1. Dart: no inheritance edges. 0 EXTENDS, 0 IMPLEMENTS, and 0 extends/implements references extracted, against 209 class declarations that use extends/implements/with (e.g. pkgs/http/lib/retry.dart:17 `final class RetryClient extends BaseClient`, pkgs/http/lib/src/abortable.dart:40). CONFIRMED.
2. Dart: 331 of the 844 edges graded high as "defined in the same file" point at a name defined more than once in that file. Members of `extension type` get no container in their name (673 of 4435 Dart methods), so they collide (bindings.dart:20484 `_$invoke` of HostnameVerifier).
3. Bash, nvm.sh parses "partial" (19 error nodes): 15 of 169 functions have no symbol, including the main entry point `nvm()` (nvm.sh:5600) and nvm_iojs_prefix (nvm.sh:2419), nvm_version, nvm_resolve_alias, nvm_auto.
4. Bash: `\. ../../../nvm.sh` (505 test files source nvm.sh this way) is not recorded as an import (10 bash import rows in the whole repo). Result: of 1,914 `nvm_*` call references under test/, 62 are bound, 1,812 are ambiguous; nvm_version_greater is defined in exactly one file yet its 15 test call sites are ambiguous. Only 15 of 8,490 bash call edges cross a file.
5. Elixir: no function has a recorded arity (0 of 1,790), no reference is ever "ambiguous", and there are 0 EXTENDS/IMPLEMENTS edges against 32 `@behaviour`, 10 `defimpl`, 361 `use` lines.
6. Julia: 92% of call references unresolved; 0 EXTENDS against 27 `<:` subtype declarations; 801 of 2,716 edges are low "several definitions of the name".
7. Perl: 92% unresolved (object method calls are left unbound); 0 EXTENDS against 108 `use Mojo::Base 'Parent'` / `use parent` lines; `has attr` accessors have no symbol.
8. Haskell: 904 `instance` declarations, 0 IMPLEMENTS edges, no symbol for an instance.
9. OCaml: 858 method symbols against 1,275 `method` lines; class map_top_down (src/context_free.ml:704-1288) has no method symbols (`method! expression` at :837). 17 files parse partially.
10. Lua: vendor/ (5 .lua + 2 .tl files, e.g. vendor/argparse.lua) is not discovered and not counted among skipped files (506 discovered of 513 tracked).
11. Ruby: 369 edges are graded high on "the only method of this name in the file; which object receives the call is decided at run time". A 12-edge probe of that class found 1 wrong: lib/sinatra/base.rb:213, `status` inside Sinatra::Response#drop_body? (Rack::Response#status) bound to Sinatra::Helpers#status (:285).
12. All Bash, Perl edges and 97-99% of Lua, Haskell, OCaml, R edges are graded high; there is no medium tier in those languages.

```

#### B. COMPILER PATH (`graphlume resolve --foreground -q`, no build consent, on a second copy)

```
repo        wall s  RSS MB  indexer for the language                                        exact edges of the language
sinatra     0.37    69      scip-ruby (pinned 0.5.1): "not run: scip-ruby is not installed"   0
Slim        0.44    62      none exists (PHP is "heuristic only")                           0
http        1.27    93      none exists (Dart is "heuristic only"); scip-java/scip-clang for the embedded Android/C++ blocked  0
phoenix     4.66    258     none for Elixir; scip-typescript 0.3.14 ran on the JS assets: 225 exact CALLS + 52 exact REFERENCES, all JavaScript  0
luarocks    0.25    69      none for Lua; scip-clang blocked (no compile_commands.json)       0
nvm         1.10    194     none for Bash; scip-typescript ran on a test fixture, index not imported  0
bats-core   1.24    168     none for Bash; scip-python 0.6.6 ran on docs/source               0
aeson       0.35    73      none                                                            0
ppxlib      1.11    82      none                                                            0
dplyr       0.40    68      none                                                            0
mojo        0.47    81      none                                                            0
DataFrames  0.29    71      none                                                            0
Final edge counts by confidence equal the A table in every case (resolve reported "this pass found nothing new to bind").
On PATH: scip-typescript, scip-python, ruby, php, perl. Absent: scip-ruby, ruby-lsp, phpactor, dart, elixir, lua, ghc, ocaml, Rscript, julia. `graphlume indexers pins` lists no indexer for PHP, Dart, Elixir, Lua, Bash, Haskell, OCaml, R, Perl or Julia.

```

#### C. HEURISTIC VS COMPILER: NOT MEASURED. No compiler-proven call edge exists for any group-3 language (B), so there is no reference set. The 277 exact edges in phoenix are JavaScript (group 1's language).

```

```

#### D. MANUAL SPOT CHECK (GraphLume heuristic CALLS edges, 25 per repo, seed 20261218; judgments in results-g3/spotcheck-judgments.json)

```
repo        correct  wrong callee  wrong caller  not a call  cannot judge  sample confidence     defs found (10 sampled)
Slim        25       0             0             0           0             25 high               10/10
nvm         25       0             0             0           0             25 high               9/10
bats-core   25       0             0             0           0             25 high               10/10
aeson       25       0             0             0           0             25 high               6/10
dplyr       25       0             0             0           0             25 high               10/10
mojo        25       0             0             0           0             25 high               8/9
luarocks    24       1             0             0           0             24 high, 1 med        7/10
ppxlib      24       0             1             0           0             24 high, 1 low        5/5
sinatra     23       2             0             0           0             6 high, 5 med, 14 low 10/10
http        22       3             0             0           0             23 high, 1 med, 1 low 10/10
phoenix     22       2             0             1           0             19 high, 3 med, 3 low 10/10
DataFrames  19       5             0             0           1             19 high, 6 low        10/10

```

#### Every non-correct edge

```
- Dart, high: pkgs/http2/test/client_test.dart:329 `clientFun()` bound to the first of 18 same-named local functions (:53); the one in scope is :302.
- Dart, high: pkgs/ok_http/lib/src/jni/bindings.dart:20489 `_$invokeMethod` in extension type HostnameVerifier bound to Call$Factory's at :6593 (69 same-named statics in the file).
- Dart, high: pkgs/cupertino_http/lib/src/native_cupertino_bindings.dart:30673 `isA(object$)` bound to NSCondition.isA (:1111); own isA is :30686 (55 same-named).
- Elixir, high: lib/phoenix/controller.ex:1092 `|> send_resp(status, body)` is Plug.Conn.send_resp/3; bound as recursion to local `defp send_resp/4` (:1089).
- Elixir, medium: test/mix/tasks/phx.gen.schema_test.exs:256 `assert_file(migration, fn ...)` bound to assert_file/1 (installer/test/mix_helper.exs:97); the /2 clause is :118.
- Elixir, high, not a call: lib/phoenix/logger.ex:147 `&__MODULE__.phoenix_channel_joined/4` is a function capture (target is right).
- Julia, high: src/abstractdataframe/abstractdataframe.jl:836 `length(Set(col))` bound to Base.length(itr::PartitionIterator{<:AbstractDataFrame}) (:2986).
- Julia, low: abstractdataframe.jl:1910 `size(df, 2)` bound to the one-argument method (:400); src/dataframerow/dataframerow.jl:286 `size(r, 1)` likewise (:352); test/tables.jl:8 `length(n.elements)` bound to the method being defined; src/groupeddataframe/groupeddataframe.jl:1021 `parent(key)` (GroupKey, :641) bound to the GroupedDataFrame method (:334).
- Julia, low, cannot judge: src/dataframe/insertion.jl:114 (dispatch depends on runtime type).
- Ruby, medium: sinatra-contrib/spec/respond_with_spec.rb:44 `format.json { }` is Format#method_missing (respond_with.rb:126); bound to Sinatra::JSON#json (json.rb:97).
- Ruby, low: sinatra-contrib/spec/namespace_spec.rb:720 nested `namespace '/bar'` is the Sinatra::Namespace DSL; bound to the spec helper (:13).
- Lua, medium: spec/build_spec.lua:468 `write_file` is the local alias of test_env.write_file (:6); bound to another file's `local function write_file` (spec/util/git_repo.lua:50).
- OCaml, high, wrong caller: src/context_free.ml:887 attributed to class map_top_down; enclosing `method! expression` (:837) has no symbol.
Over-confident wrong edges (wrong at high): Dart 3, Elixir 1 (+1 capture), Julia 1, OCaml 1 (caller). None in Ruby, PHP, Lua, Bash, Haskell, R, Perl samples.

```

#### Definitions missing (10 sampled per repo by definition keyword)

```
- Lua: spec/util/git_repo.lua:71 (`try = function()` table field); vendor/argparse.lua:414 and :1211 (vendor/ not indexed).
- Bash: nvm.sh:2419 nvm_iojs_prefix.
- Haskell: instance heads src/Data/Aeson/Types/FromJSON.hs:1820, :2128, :2447, :2653 (methods inside are symbols).
- Perl: lib/Mojolicious/Command/Author/inflate.pm:8 `has usage` (one sampled line was POD, excluded).
- OCaml: 5 of the 10 sampled lines were local let-bindings (my regex over-matched), excluded; 5/5 real definitions found.

```

#### E. COMPETITOR: codebase-memory-mcp 0.13.0 (`cli --quiet index_repository`, cold, own HOME, own daemon stopped and DB wiped before each run)

```
repo        cbm wall s  cbm RSS MB  load  cbm CALLS  | GraphLume wall s  RSS MB  CALLS (language files only)
sinatra     2.95        71          21.7  2,128      | 3.01              142     4,245
Slim        5.28        89          20.7  1,590      | 3.23              159     1,186
http        9.19        177         20.7  2,485      | 22.16             796     3,314
phoenix     7.06        101         20.3  3,163      | 5.11              382     5,886
luarocks    12.56       90          21.3  2,978      | 4.85              289     2,839
nvm         26.53       83          25.2  3,741      | 5.33              644     8,490
bats-core   4.23        67          25.1  306        | 2.00              355     722
aeson       537.62      106         22.3  1,758      | 4.53              458     3,460
ppxlib      22.75       93          23.6  3,640      | 8.63              465     14,380
dplyr       62.58       174         25.4  2,245      | 7.97              273     6,077
mojo        94.89       91          25.3  1,983      | 5.82              480     3,492
DataFrames  10.01       118         20.3  1,188      | 10.13             450     2,716
cbm RSS is the larger of two 5 Hz samples (process tree; all cbm processes carrying my HOME), because the work happens in a daemon-spawned worker that /usr/bin/time does not see (its own figure was 5-8 MB). cbm CALLS counts cover every language in the repo and include constructor and route edges. cbm's daemon is one per OS account: runs collided with the other agents' cbm daemons ("active account daemon uses a different cache directory") and were retried; nvm succeeded on attempt 3, the first pass of bats-core, aeson, ppxlib, dplyr, mojo failed and was re-run. bench.py's cbm_project() replaces dots, which misses the DB for DataFrames.jl; fixed in my runner.
GraphLume is faster on 9 of 12 repos (119x on aeson, 16x on mojo, 8x on dplyr), equal on 2 (sinatra, DataFrames), slower on Dart (22-46 s vs 9.2 s). GraphLume uses 1.6-7.8x more memory on every repo.

```

#### cbm spot check, same seed, 25 CALLS edges with a code target (Route pseudo-targets excluded: 326 sinatra, 33 Slim, 0 http)

```
repo     tool       correct  wrong callee  wrong caller  not a call
sinatra  GraphLume  23       2             0             0
sinatra  cbm        14       10            1             0
Slim     GraphLume  25       0             0             0
Slim     cbm        20       5             0             0
http     GraphLume  22       3             0             0
http     cbm        13       4             1             7
cbm's errors: Ruby name-only binding (Kernel#warn, Array#compact, RSpec `it`/`context`, proc `.call` bound to repo methods); PHP prophecy stubs and one wrong `handle`; Dart static-constant and enum accesses, local variables and parameters recorded as calls. cbm's samples include constructor calls, which GraphLume files under INSTANTIATES, so the populations are not identical.

```

#### RANKING, WORST TO BEST (GraphLume, this group)

```
1. Dart: no inheritance graph (0 of 209 declarations); 3/25 wrong, all at high, all from picking the first of several same-named definitions in a file (331 such high edges); extension-type members unscoped; 71% unresolved; no compiler indexer exists; slowest and largest in the group and the only repo where cbm is faster.
2. Bash: main function of nvm.sh missing (nvm.sh:5600) plus 14 others; `\. file` not followed, so tests are not linked to the script (15 cross-file edges of 8,490; 1,812 ambiguous). The 50/50 sample is almost entirely trivial same-file calls.
3. Julia: 19/25; dispatch by arity and type ignored (abstractdataframe.jl:836 at high); 92% unresolved; no subtype edges.
4. Elixir: 22/25; arity never recorded, so pipes and multi-arity clauses bind wrong (controller.ex:1092 at high); captures counted as calls; no behaviour/protocol edges.
5. Ruby: 23/25; errors sit in medium/low, but a 369-edge class of run-time-dispatch bindings is graded high (base.rb:213 wrong); 53% of edges are low; scip-ruby not installed, so nothing is proven.
6. Perl: 25/25 on what it binds, but binds 8% of call references; no inheritance edges (108 declarations); `has` attributes missing.
7. Haskell: 25/25; no instance symbols or IMPLEMENTS edges (904 instances).
8. OCaml: 24/25; object methods under-extracted (858 of 1,275), wrong caller at context_free.ml:887; 17 partial parses.
9. Lua: 24/25; vendor/ silently excluded; table-field functions not symbols; cross-file local function bound (build_spec.lua:468).
10. R: 25/25, 10/10 definitions.
11. PHP: 25/25 all at high with typed-receiver evidence, 10/10 definitions, inheritance edges present.

```

## 10. Re-score on the final binary: before (`d2f9720c`) and after (`7cd69aa0`) [MEASURED LOCALLY]

Run 2026-12-19 on the same machine, one language at a time, nothing else heavy
running (1-minute load 6.0 to 9.3, mostly the endpoint scanner).

- **After binary**: `integrate/v1.1.0` at `7cd69aa0` (every fix branch merged),
  `CGO_ENABLED=0 go build -tags "$(scripts/grammar-tags.sh)" -o /tmp/graphlume-competitive-bench/final/bin/graphlume ./cmd/graphlume`.
- **Runner**: this repository's `scripts/bench-competitive/langsweep.py`, steps
  `ts,cc,agree`, with `LANGSWEEP_ROOT=/tmp/graphlume-competitive-bench/final/langsweep`
  and one repository list for all three groups
  (`final/langsweep/langsweep-repos.tsv`: the group 1 rows plus the group 2 and 3
  repositories at the same commits). The Rust toolchain directory was put on
  `PATH` as group 2 did, so rust-analyzer ran; scip-typescript and scip-python as
  in section 1. Spot checks (D) and codebase-memory-mcp (E) were not re-run.
- **Before**: the heuristic and resolved indexes the sweep left on disk
  (`langsweep/work/g1`, `work-g2/{ts,rs}`, `work-g3/{hx,res}`), read with the same
  queries as after by `final/langsweep/compare.py` (output `compare.json`), so both
  columns are computed one way. Agreement (C) is `langsweep.py`'s `agreement()` on
  both sides; for Rust this replaces group 2's narrower figure (99.52 % / 86.01 %).
- **Error nodes**: the sum of the counts in `files.parse_error` ("N error nodes")
  over files of the language. Partial files: `parse_status = 'partial'`.

### 10.1 Tree-sitter index, files of the language only

| group | repo | language | files | partial files b/a | error nodes b/a | symbols b/a | edges b/a | CALLS b/a | EXTENDS+IMPLEMENTS b/a | call refs resolved % b/a |
|---|---|---|---|---|---|---|---|---|---|---|
| g1 | gin | go | 98 | 1 / 1 | 4 / 4 | 2,401 / 2,401 | 4,405 / 4,405 | 3,121 / 3,121 | 15 / 15 | 38.9 / 38.9 |
| g1 | zod | typescript,tsx | 519 | 0 / 0 | 0 / 0 | 5,275 / 5,443 | 8,467 / 18,983 | 7,420 / 16,297 | 610 / 610 | 13.6 / 30.1 |
| g1 | express | javascript | 142 | 0 / 0 | 0 / 0 | 398 / 450 | 2,331 / 2,387 | 2,192 / 2,133 | 0 / 0 | 18.2 / 17.7 |
| g1 | flask | python | 83 | 0 / 0 | 0 / 0 | 1,760 / 1,765 | 1,585 / 1,659 | 707 / 767 | 78 / 78 | 23.6 / 23.7 |
| g1 | gson | java | 271 | 0 / 0 | 0 / 0 | 5,563 / 5,641 | 16,015 / 16,153 | 9,090 / 9,090 | 216 / 216 | 47.1 / 47.1 |
| g1 | okio | kotlin | 327 | 0 / 0 | 0 / 0 | 3,846 / 3,846 | 9,380 / 9,386 | 7,830 / 7,829 | 124 / 124 | 39.0 / 39.0 |
| g2 | ripgrep | rust | 105 | 0 / 0 | 0 / 0 | 3,650 / 4,003 | 9,044 / 9,021 | 8,621 / 8,598 | 128 / 128 | 41.4 / 41.3 |
| g2 | redis | c | 844 | 170 / 170 | 1,612 / 1,612 | 16,832 / 23,081 | 74,926 / 74,935 | 74,926 / 74,935 | 0 / 0 | 71.1 / 71.1 |
| g2 | fmt | cpp | 72 | 32 / 32 | 668 / 668 | 6,740 / 8,028 | 6,724 / 10,607 | 5,821 / 9,704 | 149 / 149 | 33.3 / 52.9 |
| g2 | Humanizer | c_sharp | 737 | 6 / 6 | 10 / 10 | 9,665 / 10,830 | 11,411 / 13,674 | 10,525 / 10,571 | 148 / 148 | 40.9 / 41.1 |
| g2 | Alamofire | swift | 102 | 6 / 6 | 3 / 3 | 4,112 / 4,112 | 5,959 / 5,999 | 3,967 / 3,968 | 0 / 39 | 57.5 / 57.5 |
| g2 | scala-parser-combinators | scala | 55 | 0 / 0 | 0 / 0 | 594 / 594 | 539 / 539 | 282 / 282 | 81 / 81 | 38.5 / 38.5 |
| g2 | AFNetworking | objc | 80 | 7 / 5 | 839 / 24 | 1,334 / 1,364 | 1,414 / 1,478 | 1,382 / 1,440 | 31 / 37 | 30.2 / 28.8 |
| g2 | zls | zig | 91 | 8 / 8 | 17 / 17 | 4,126 / 4,218 | 3,940 / 3,848 | 3,940 / 3,848 | 0 / 0 | 30.7 / 30.0 |
| g3 | sinatra | ruby | 162 | 0 / 0 | 0 / 0 | 1,392 / 1,753 | 4,403 / 4,480 | 4,245 / 4,317 | 110 / 110 | 28.4 / 28.6 |
| g3 | Slim | php | 125 | 0 / 0 | 0 / 0 | 1,028 / 1,029 | 1,666 / 2,212 | 1,186 / 1,186 | 76 / 76 | 27.4 / 27.4 |
| g3 | http | dart | 355 | 0 / 0 | 0 / 0 | 10,407 / 10,409 | 4,757 / 7,249 | 3,314 / 3,495 | 0 / 256 | 16.8 / 17.4 |
| g3 | phoenix | elixir | 207 | 0 / 0 | 0 / 0 | 2,577 / 2,577 | 5,889 / 6,581 | 5,886 / 5,872 | 0 / 17 | 33.1 / 33.2 |
| g3 | luarocks | lua | 192 | 1 / 1 | 2 / 2 | 1,225 / 1,228 | 2,839 / 2,799 | 2,839 / 2,799 | 0 / 0 | 27.9 / 27.4 |
| g3 | nvm | bash | 587 | 5 / 5 | 24 / 5 | 5,511 / 5,542 | 8,490 / 10,956 | 8,490 / 10,956 | 0 / 0 | 41.0 / 52.9 |
| g3 | bats-core | bash | 305 | 10 / 10 | 27 / 27 | 771 / 773 | 722 / 722 | 722 / 722 | 0 / 0 | 14.9 / 14.9 |
| g3 | aeson | haskell | 130 | 1 / 1 | 6 / 6 | 2,830 / 2,830 | 3,532 / 3,665 | 3,460 / 3,460 | 0 / 133 | 35.2 / 35.2 |
| g3 | ppxlib | ocaml | 295 | 17 / 17 | 200 / 200 | 10,665 / 10,665 | 14,380 / 14,389 | 14,380 / 14,380 | 0 / 9 | 63.8 / 63.8 |
| g3 | dplyr | r | 195 | 0 / 0 | 0 / 0 | 953 / 953 | 6,085 / 6,087 | 6,077 / 6,077 | 0 / 0 | 27.3 / 27.3 |
| g3 | mojo | perl | 280 | 15 / 15 | 20 / 20 | 1,737 / 2,052 | 3,492 / 4,129 | 3,492 / 4,026 | 0 / 103 | 7.5 / 8.7 |
| g3 | DataFrames.jl | julia | 73 | 2 / 2 | 19 / 19 | 1,460 / 1,460 | 2,773 / 2,781 | 2,716 / 2,716 | 0 / 8 | 7.7 / 7.7 |

What moved, and what it comes from (merged branch in brackets):

- **TypeScript (zod)**: call edges 7,420 → 16,297 and resolved call references
  13.6 % → 30.1 %: the namespace import through the package's own name is now
  followed (`fix/callee-binding`, `f5aef660`, `73e1b001`). Agreement below.
- **C++ (fmt)**: symbols +1,288, call edges 5,821 → 9,704, resolved calls
  33.3 % → 52.9 %: macros, enum members and constants are definitions now
  (`08670f29`).
- **C (redis)**: symbols 16,832 → 23,081 (object-like macros, globals and enum
  members, `08670f29`); call edges unchanged.
- **Objective-C (AFNetworking)**: error nodes 839 → 24 and partial files 7 → 5
  (`b0699388`); methods named by the whole selector (`320ef7aa`), which is why
  resolved call references fell 30.2 % → 28.8 %: a call now has to match the whole
  selector. EXTENDS+IMPLEMENTS 31 → 37.
- **Bash (nvm)**: error nodes 24 → 5 (`45ddd1ef`), call edges 8,490 → 10,956,
  resolved calls 41.0 % → 52.9 %: `\. file` is recorded as sourcing (`7166c421`).
- **Inheritance where there was none**: Swift 0 → 39, Dart 0 → 256, Elixir 0 → 17,
  Haskell 0 → 133, OCaml 0 → 9, Perl 0 → 103, Julia 0 → 8
  (`79302463`, `66760bf9`, `eb21681e`, `7c3f04bd`, `b1c9aa25`).
- **Perl (mojo)**: symbols 1,737 → 2,052 (`has` accessors, `d40a23c8`).
- **Ruby (sinatra)**: symbols 1,392 → 1,753 (route blocks are handler symbols, `1fa7dd10`).
- **Fewer call edges, by design**: express 2,192 → 2,133 (a bare call in an ES
  module no longer binds to another module's function, `f8b4127a`, and the mocha
  `before` binding of defect 6 is gone), luarocks 2,839 → 2,799 (`b3699de9`), zls
  3,940 → 3,848 (`210b9f68`, a call on a local goes to its declared type),
  ripgrep 8,621 → 8,598. These are not checked against a compiler (only ripgrep
  is, below).
- **After the regression fixes (`fix/regress-recall`, merged into `dev`).**
  These figures were measured after the tables in this section, which still
  show the measured-before-fix numbers. The full sweep was not re-run.
  - luarocks: +53 correct and −38 wrong call edges. A bare call of a local
    taken from a required module's table now binds to that module's function
    (`faff5d3a`).
  - The edges lost on express (59) and zls (208) are wrong bindings, removed by
    design.

### 10.2 Heuristic index against the compiler's call edges

Same definitions as section 2. Only repositories where the compiler path
produced call edges have a row; the rest are listed once.

| repo | side | exact edges after resolve | truth (of which exact) | in both | recall % | precision (site) % | precision (file) % | caller agreement % (compared) | misses: wrong pick / unbound |
|---|---|---|---|---|---|---|---|---|---|
| gin | before | 6,369 | 3,643 (3,643) | 3,113 | 85.5 | 99.9 | 99.8 | 100.0 (3,113) | 0 / 530 |
| gin | after | 6,369 | 3,643 (3,643) | 3,113 | 85.5 | 99.9 | 99.8 | 100.0 (3,113) | 0 / 530 |
| zod | before | 12,195 | 19,074 (2,386) | 2,309 | 12.1 | 90.2 | 32.2 | 96.1 (2,025) | 246 / 16,519 |
| zod | after | 12,273 | 11,707 (2,386) | 2,390 | 20.4 | 93.9 | 15.1 | 100.0 (2,124) | 147 / 9,170 |
| express | before | 9 | 11 (4) | 4 | 36.4 | 100.0 | 3.9 | 100.0 (4) | 0 / 7 |
| express | after | 11 | 11 (4) | 4 | 36.4 | 100.0 | 3.9 | 100.0 (4) | 0 / 7 |
| flask | before | 2,637 | 916 (905) | 602 | 65.7 | 98.4 | 85.4 | 94.5 (602) | 9 / 305 |
| flask | after | 2,640 | 1,017 (1,006) | 662 | 65.1 | 99.0 | 86.5 | 100.0 (662) | 6 / 349 |
| ripgrep | before | 12,123 | 7,849 (7,441) | 6,789 | 86.5 | 98.8 | 80.1 | 99.8 (6,400) | 38 / 1,022 |
| ripgrep | after | 13,536 | 8,163 (7,749) | 6,769 | 82.9 | 98.8 | 80.1 | 100.0 (6,380) | 35 / 1,359 |

No compiler call edges in the language, before or after: gson (0 exact before / 0 after), okio (0 exact before / 0 after), redis (0 exact before / 0 after), fmt (0 exact before / 0 after), Humanizer (40 exact before / 40 after), Alamofire (0 exact before / 0 after), scala-parser-combinators (0 exact before / 0 after), AFNetworking (0 exact before / 0 after), zls (0 exact before / 0 after), sinatra (0 exact before / 0 after), Slim (0 exact before / 0 after), http (0 exact before / 0 after), phoenix (277 exact before / 277 after), luarocks (0 exact before / 0 after), nvm (0 exact before / 0 after), bats-core (0 exact before / 0 after), aeson (0 exact before / 0 after), ppxlib (0 exact before / 0 after), dplyr (0 exact before / 0 after), mojo (0 exact before / 0 after), DataFrames.jl (0 exact before / 0 after). The exact edges counted for Humanizer and phoenix are in other languages of those repositories (JavaScript, TypeScript).

Reading these:

- **Caller agreement is 100.0 % on every repository with truth** (gin 3,113,
  zod 2,124, express 4, flask 662, ripgrep 6,380 edges compared). Before it was
  96.1 % on zod, 94.5 % on flask and 99.8 % on ripgrep: defects 3 and 4 (a call
  attributed to a class, a decorated function or the last of several nested
  functions of one name) are gone on both paths (`b5968824`, and `48090fb1` for a
  route's function-literal handler).
- **zod**: recall 12.1 % → 20.4 % and precision (site) 90.2 % → 93.9 %; misses
  that the heuristic did not bind at all 16,519 → 9,170. Truth itself shrank
  from 19,074 to 11,707 edges while the `exact` part stayed 2,386: the
  compiler-sourced `high` edges with the file as caller fell from 16,688 to 9,321,
  because the compiler path now names the innermost enclosing definition. The
  lower precision (file), 32.2 % → 15.1 %, is the heuristic binding about 8,900
  more calls in files where the compiler proved few; it is a lower bound, not an
  error rate (section 4 C).
- **flask**: recall 65.7 % → 65.1 % on a larger truth (916 → 1,017); edges in
  both 602 → 662, precision (site) 98.4 % → 99.0 %.
- **ripgrep (regression, small)**: recall 86.5 % → 82.9 %. The compiler path
  proves more (truth 7,849 → 8,163), and the heuristic index has 20 fewer of
  the compiler's edges than before (6,789 → 6,769; heuristic call edges 8,621 →
  8,598). Precision (site) is unchanged at 98.8 %. The 20 edges are listed in
  `final/langsweep/ripgrep-lost.txt`.
  **Fixed after this run** (`a7c3406f`: a Rust `mod` declaration no longer
  hides the module's file from a scoped call, and a dotted receiver is never a
  module). Recall is back to 83.2 %. Most of the drop was the larger truth
  (7,849 → 8,163); the real loss was 23 edges, now restored.
- No repository gained a row: Java, Kotlin, C, C++, C#, Swift, Scala,
  Objective-C, Zig and all of group 3 still have no compiler call edges on this
  machine without build consent.

### 10.3 Timings of this run: not reported

The binary this sweep ran was built exactly as the brief's command says,
`CGO_ENABLED=0 go build ...` with no `GOARCH`. The installed Go is the
darwin/amd64 build (section 1 of the competitive report, caveat 1), so that
command produced an x86_64 binary that ran under Rosetta. Counts, edges and
agreement do not depend on the architecture; wall time and memory do, so this
run's timings (in `results-g*/<repo>.json`) are not comparable with section 4
and are not reported. The competitive benchmark was re-run with an arm64 build.

### 10.4 Reproduce

```
export LANGSWEEP_ROOT=/tmp/graphlume-competitive-bench/final/langsweep
export LANGSWEEP_REPOS=$LANGSWEEP_ROOT/langsweep-repos.tsv
export LANGSWEEP_GRAPHLUME=/tmp/graphlume-competitive-bench/final/bin/graphlume
for g in g1 g2 g3; do python3 scripts/bench-competitive/langsweep.py run --group $g --steps ts,cc,agree; done
python3 $LANGSWEEP_ROOT/compare.py > $LANGSWEEP_ROOT/compare.json
```

Data: `$LANGSWEEP_ROOT/results-g{1,2,3}/<repo>.json`, working copies under
`$LANGSWEEP_ROOT/work/<group>/<repo>-{ts,cc}`, before/after figures in
`compare.json`.
