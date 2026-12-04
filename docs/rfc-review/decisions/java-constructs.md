# Decision: the Java `constructs` rule agrees with the compiler on 5% (calibration finding)

**Status: RESOLVED.** The adjudicator was fixed as recommended in section 4 (see Resolution at the end). Original verdict follows. **INVESTIGATED, no code changed at the time.** Verdict: **measurement artefact (primary), not a resolver bug.** A small
secondary comparison flaw adds noise in both directions. The same artefact deflates the committed table for Python,
TypeScript and Go.

## Question

Calibration (commit b30eb59, VERIFICATION-runs.md "Java part, second pass") reports `java / constructs / high` at
precision 0.0524 (15 of 286 adjudicated edges, 5 repositories). Is the rule wrong, or is the comparison?

## Data

Measured 2026-12-04 on `dev` at b30eb59, read-only, from the calibration scratch directory that produced that table
(`evidence/*.json` for the heuristic verdicts, `c/<repo>/.graphlume/index.db` for the compiler side). The compiler call
sites were re-dumped with `registry.TruthCallSites` (the exact function `adjudicate` uses) through a throwaway
subcommand, since removed. Nothing in the repository changed except this file; nothing was resolved or indexed again.

## 1. What a `constructs` edge is

- Rule: the Java resolver's constructor-call rule. Reason text "constructs the type the receiver names (X)", key
  `constructs` via `infer.ReasonKey`, kind `INSTANTIATES`, tier `high`.
- Source: the enclosing definition (method, initialiser, or field's class). Target: the **class symbol** `X`
  (for example `Gson.java:Gson`), not a constructor symbol (`Gson.Gson`, which the index also holds as a `method`).
  Overload is not modelled; there is one edge per `new` site.
- The compiler side does the same by design: `internal/resolve/scipimport/import.go` (~line 914) rewrites a promoted
  CALLS/REFERENCES edge whose target is a class to `INSTANTIATES`, "so that 'what calls this function' is answered
  from edges that point at callables". In the truth index the compiler edge at `new Gson()` is
  `INSTANTIATES | exact | compiler | ...Gson.java:Gson`, the same row the heuristic edge was upgraded into.

## 2. Why the adjudicator scores them wrong

`scripts/bench/calibrate/adjudicate.go`, `case "INSTANTIATES"`, assumes the compiler's callee is a constructor
(comment: "the compiler points at its constructor, whose name differs (<init>, __init__, constructor)") and demands
`t.CalleeFQN == e.DstFQN + "." + t.CalleeName`. But the truth callee for these sites is the class itself, so
`CalleeFQN == DstFQN` and the test fails: scored **Wrong** although the two answers are identical. The assumption was
never true for the compiler import GraphLume has. Two further flaws: any member of the edge's class on the same line
counts as a match (so `new W3CDom().fromJsoup(in)` scores Correct because of `fromJsoup`), and any unrelated call in
the same file on the line counts as a contradiction (so `new X(canonicalize(c))` scores Wrong because of `canonicalize`).

### Categories of the 286 adjudicated edges

| Category | Count | What it is |
|---|---|---|
| Wrong, truth callee **is the same class** the edge names | **266** | identical answer, scored Wrong by the artefact |
| Wrong, truth callee is a different call on the line (constructor nested as an argument) | 5 | the line's one compiler target is the outer method (`canonicalize`, `createFactory`, `nextQuotedValue`); the edge to the right class is not contradicted |
| Correct, but only by accident: truth callee is a method of the edge's class | 15 | `new W3CDom().fromJsoup(in)`: the compared symbol is `fromJsoup`, not the constructor |
| Total | 286 | 15 + 271 Wrong, as published |

Per repository, the 266: gson 105, jsoup 66, junit4 54, slf4j 39, spring-petclinic 2 (the other 5 wrong are gson, the
15 correct are junit4 11, jsoup 3, gson 1). Nothing in the 271 is a wrong overload, a same-named class from another
package, an anonymous or inner class mistake, a record/enum, or a diamond problem: the 266 include anonymous classes
(`new TypeAdapter<Locale>() {`), inner classes (`TestClass.MethodComparator`) and fields; the 5 include a diamond
(`new DefaultDateTypeAdapter<>(...)`). In every one the heuristic target equals the compiler's, or the compiler says
nothing about that constructor.

### Hand-checked against source (all in the clones the compiler indexed)

| # | Site | Source line | Edge target | Compiler callee at the line | Verdict |
|---|---|---|---|---|---|
| 1 | petclinic VetController.java:76 | `Vets vets = new Vets();` | Vets | Vets (same symbol) | edge right, scored Wrong |
| 2 | petclinic PetController.java:102 | `Pet pet = new Pet();` | Pet | Pet | right |
| 3 | gson JsonTreeWriter.java:127 | `JsonObject object = new JsonObject();` | JsonObject | JsonObject | right |
| 4 | gson TypeAdapters.java:946 | `new TypeAdapter<Locale>() {` | TypeAdapter | TypeAdapter | right (anonymous class, supertype named) |
| 5 | gson Gson.java:545 | `JsonTreeWriter writer = new JsonTreeWriter();` | JsonTreeWriter | JsonTreeWriter | right |
| 6 | junit4 TestClass.java:33 | `... METHOD_COMPARATOR = new MethodComparator();` | TestClass.MethodComparator | same | right (nested class) |
| 7 | junit4 RunNotifier.java:100 | `new SafeNotifier() {` | RunNotifier.SafeNotifier | same | right |
| 8 | jsoup Document.java:28 | `private OutputSettings outputSettings = new OutputSettings();` | Document.OutputSettings | same | right (field initialiser) |
| 9 | jsoup Tokeniser.java:43 | `final TokenData dataBuffer = new TokenData();` | TokenData | same | right |
| 10 | slf4j Log4jRuleSet.java:48 | `new SingleConversionRule(Pattern.compile(...), "...")` | SingleConversionRule | same | right |
| 11 | slf4j EventRecordingLogger.java:62 | `new SubstituteLoggingEvent();` | SubstituteLoggingEvent | same | right |
| 12 | gson GsonTypes.java:107 | `... ? new GenericArrayTypeImpl(canonicalize(...)) : c` | GsonTypes.GenericArrayTypeImpl | GsonTypes.canonicalize | edge right, comparison on the wrong call |
| 13 | gson DefaultDateTypeAdapter.java:103 | `createFactory(new DefaultDateTypeAdapter<>(this, datePattern))` | DefaultDateTypeAdapter | DateType.createFactory | right (diamond) |
| 14 | gson JsonReader.java:1270 | `nextQuotedValue(quote, new JsonStringBuilder())` | JsonReader.JsonStringBuilder | JsonReader.nextQuotedValue | right |
| 15 | junit4 TestSuite.java:205 | `addTest(new TestSuite(testClass));` | TestSuite | TestSuite.addTest | right, scored Correct only because `addTest` is a member |
| 16 | jsoup W3CDom.java:104 | `(new W3CDom().fromJsoup(in))` | W3CDom | W3CDom.fromJsoup | right, scored Correct by accident |

16 of 16 edges are the correct class. Corrected over the 286: 266 agree exactly with the compiler, 20 are not
comparable (the compiler has no claim about that constructor), 0 contradict. Precision on the comparable edges is
266/266. Coverage stays at 266/5,497 = 0.048, still under the 30% floor, so the cell stays held, but for coverage
only. (Why only 5% of sites have a compiler line fact is a separate question, not investigated: the compiler import
promotes one target per line and `Type x = new Type(args...)` lines with other calls are excluded as ambiguous.)

## 3. Other languages: the same artefact, and it is in the committed table

The `Adjudicate` INSTANTIATES branch is language-blind. Every INSTANTIATES edge in the 20-repository evidence, by
whether the compiler's callee is the edge's own class:

| Language | INSTANTIATES edges scored Wrong with truth == the class itself | Other wrong | Correct |
|---|---|---|---|
| Python (class calls) | 1,551 | 0 | 0 |
| TypeScript (`new`) | 192 | 12 (same flaw as Java's 5: another call on the line) | 0 |
| Go (composite literals) | 66 | 0 | 0 |
| Java | 266 | 5 | 15 (accidental) |
| C#, Kotlin | none adjudicated (not in the corpus / no truth) | | |

Unlike Java, these edges carry the ordinary reason keys of the language (`same_file`, `imported_by_name`, ...), so the
artefact is folded into rules that also hold plain calls, and it **lowers published precision** in
`internal/calibration/table_gen.go`:

| Cell | Published precision | Without the artefact (estimate) |
|---|---|---|
| python imported_by_name (low, calibrated) | 0.476 | about 1.00 (412 call + 454 construct edges, all agree) |
| python qualified_package (high) | 0.437 | about 1.00 |
| python re_exported (high) | 0.369 | about 1.00 |
| python same_file (medium, calibrated) | 0.706 | about 0.99 (6 genuinely wrong calls) |
| python multiple_imports (low) | 0.438 | higher, not recomputed |
| typescript same_file (high, calibrated) | 0.964 | about 1.00 (the 12 become unadjudicable) |
| go same_file / same_package / qualified_module | 0.985 / 0.985 / 0.931 | about 1.00 / 1.00 / higher |

The estimates match the published fractions exactly where checked (python imported_by_name: 412/866 = 0.476), which
confirms the cause. Python's "low" and "high" claims were judged against deflated numbers, so the next calibration
can move Python tiers (up for some, and the "held" high cells may become calibrated). This is a larger consequence
than the Java rule.

## 4. Recommendation

**Fix the comparison. Do not touch the resolver, the tier, or the edges.**

Smallest correct change, all in `scripts/bench/calibrate/adjudicate.go`, `INSTANTIATES` branch:

1. Correct when a truth callee in the edge's file has `CalleeName == DstName` and `CalleeFQN == DstFQN` (the class
   itself), or `CalleeFQN == DstFQN + "." + CalleeName` with the same name (a constructor symbol, kept for indexers
   that point there).
2. Wrong only when a truth callee with `CalleeName == DstName` points at a different FQN (a same-named other class).
3. Otherwise Unadjudicable. That removes the two noise paths: members of the class on the line (15 accidental
   Correct) and unrelated calls on the line (5 + 12 spurious Wrong).

Blast radius:

- Code: `adjudicate.go` and `adjudicate_test.go` (the existing INSTANTIATES cases at lines 28-29 pin the old
  assumption; add the class-is-callee, nested-constructor-argument and same-named-class cases).
- Data: re-run `adjudicate` for all 20 repositories (offline, from the existing `h/` and `c/` indexes via the
  `adj.sh` helper in the calibration directory; no network, no new builds), then `calibrate table` to rewrite
  `internal/calibration/table_gen.go` and the CHANGELOG fragment. The corpus hash is unchanged.
- Goldens: any test that pins table values (`main_test.go` builds a table from fixture evidence; check
  `internal/calibration` tests) and VERIFICATION-runs.md tables. **No extractver bump, no re-index, no resolver or
  edge change**, so nothing in users' indexes moves; only the calibration table and what it says about tiers.
- Expected: java constructs n=266, precision 1.000, coverage 0.048, status held (coverage floor) and the claimed
  `high` stands; python imported_by_name, qualified_package, re_exported, same_file and TS/Go same_file rise to about
  0.99-1.00. The table regeneration may produce tier changes for Python; the existing policy decides them, and they
  should be reviewed since today's Python numbers rest on the artefact.

Rejected alternatives: demoting `constructs` (it would lower a claim the compiler confirms 266 of 266 times);
dropping the edges (loses "what constructs this class" for no benefit); changing the resolver to point at constructor
symbols (the compiler import itself targets the class, and the INSTANTIATES-at-class convention is what `callers`
relies on). A second, separate gain is possible: raising coverage by letting truth see lines with a constructor plus
other calls; that is a calibration-design change, not required here.

## Resolution (2026-12-04)

Changed: `scripts/bench/calibrate/adjudicate.go` INSTANTIATES branch (and `adjudicate_test.go`). A truth callee with the edge's class
name that is the class itself (`CalleeFQN == DstFQN`) or its same-named constructor symbol scores Correct; a same-named callee at a
different FQN scores Wrong; everything else (a method of the class on the line, an unrelated call, a `<init>`-named callee) is
unadjudicable. The members-of-the-class case is decided as unadjudicable, as section 2 analysed. The rule stays language-blind: the record
showed Python, TypeScript and Go with the same artefact and no language needing otherwise.

Re-run offline for all 20 repositories, then `calibrate table`. Verdict moves: Java 266 Wrong to Correct, 5 Wrong and 15 Correct to
unadjudicable; Python 1,551, TypeScript 192 and Go 66 Wrong to Correct; TypeScript 12 Wrong to unadjudicable.

New numbers: java `constructs` n=266, 5 repos, precision 1.000, LB 1.000, coverage 0.048, high, held (coverage floor only). Python
`imported_by_name` 0.476 to 1.000 (low to high, calibrated), `same_file` 0.706 to 0.985 (LB 0.981, medium to high, calibrated),
`qualified_package` 0.437 to 1.000 and `re_exported` 0.369 to 1.000 (both still held, under the 5-repository floor), TypeScript `same_file`
0.964 to 1.000, Go `same_file` 0.985 to 1.000. Full table: `docs/superpowers/plans/VERIFICATION-runs.md`, "Corrected".

