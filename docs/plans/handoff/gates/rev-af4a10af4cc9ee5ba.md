## Review of a33fc3e: docs, config and specs

Commit a33fc3e changes 70 files (+6,447 lines) and touches **no file under internal/portal/**. The last commit to change map.js is 78c19d6.

### Tests run (at a33fc3e)
- `go test ./internal/mcp/ -run 'Doc|Reference|Profile|Count' -count=1`: ok.
- `TestToolReferenceMatchesTheServer` and `TestExportedTableIsDocumented` (internal/mcp/docs_reference_test.go), run verbose: both PASS. The mcp-tools.md tables match the registered schemas.
- No test checks that every CLI command appears in docs/CLI.md. internal/cli/docs_sync_test.go only covers the gate workflow and install page; `TestSystemGoCommandsAreDocumented` only covers `system`. Nothing caught the missing CLI docs.
- `gofmt -l` lists 8 files the commit touched: names.go, config.go, context/prompt.go, dx/scope.go, auditsummary.go, answers_test.go, minconfidence_test.go, structure_test.go. CI's gofmt check would fail.

### Critical
1. **The portal doc's central claim is false.** docs/PORTAL_ARCHITECTURE_AND_FIXES.md:79 says "All hardcoded static SVGs were removed", and 3.1 is titled "100% Dynamic". At this commit, map.js still falls back to fixed demo data from the private `pulse` repository:
   - Pipeline: map.js:338, 341, 357, 427–430 (`edge-gateway`, `gatewayHealth`, table `devices`, `writeJSON()`)
   - Radial: 448–449, 472–474, 509–511
   - Cluster: 551–555 (`messaging-service`, `catalog-service`)
   - Sequence: 579–580, 613–615

   Pipeline also shows every endpoint in the repository when none match the folder (map.js:326–328). That contradicts doc :86, which promises an empty state. On any repository without these paths, the portal draws nodes that do not exist: the same `ExecuteCheckout` failure the doc says was fixed (:20–28).
2. **.mcp.json would be published, and it only works on the author's machine.** It hardcodes `/Users/satyendra/Documents/AI-TOOLS/graphlume` and an absolute audit-log path. scripts/publish-exclude.txt does not exclude `.mcp.json`, `AGENTS.md` or `docs/PORTAL_ARCHITECTURE_AND_FIXES.md`. Its leak check (publish.sh:72) looks for module paths and employer names, not `/Users/`, so all three would ship.
3. **The portal doc would also ship** with:
   - `/Users/...` paths (:4–5)
   - the private repository name `pulse` and its sizes (:5, :13)
   - "Audited & Built By: Antigravity AI Engine" (:6), which breaks the memory rule against AI attribution
   - references to `verify_all_fixes.py` (:173) and `graphlume_world_class_ux_mock.html` (:24), neither of which is tracked in the repository

### High
4. **docs/CLI.md and docs/reference/cli.md have no section** for `prompt`, `handoff`, `scope` or `snapshot pack|pull`, although they are registered in root.go. There is also no USER_GUIDE text, so users cannot find these features.
5. **CHANGELOG.md has no entry.** The top section is [1.0.1] - 2026-11-26 and there is no [Unreleased] section. Nothing records the 6 new MCP tools, 4 CLI commands or the config keys.
6. **mcp-tools.md overstates two tools.**
   - `verify_symbols` (mcp-tools.md:85, 791): described as "Pre-write compiler and LSP diagnostics verification". In production `lspRunner` is nil: `SetLSPRunner` has no non-test caller, and prewrite.go:72 falls back immediately. So it is only `go/parser` syntax checking for .go files, and **every non-Go file passes**.
   - `skeleton` (:84, :783): "70-90% token reduction" is measured nowhere. slice/skeleton.go just reports whatever ratio it gets.
   - `skeleton` also accepts absolute paths (mcp/skeleton.go:35) and reads any file, with no check that the path is inside the repository.
7. **The full-profile count (49, or 48 without an estate) is internally consistent**, and the test passes. But the six new tools are full-only, so agents on `minimal` or `compact` never see them, and the docs never mention that.

### Medium
8. Portal doc claims that are stale or unverifiable:
   - :193: the terminal shortcut "Ctrl + `" is not bound. Only ⌘K/Ctrl K exists (app.js:2023).
   - :102: says the node path opens `#/map?at=`, but the code calls `go({v:'map',at})`, so the URL format is unconfirmed.
   - :129: "query/sql" is two verbs (`query` or `sql`).
   - :130: also accepts `refresh` and `index`.

   Accurate claims: the CSP (portal.go:96–97), the 18 test names (they match portal_test.go), `runTerminalCmd` (app.js:2078), the CSS classes (app.css:607–611), and the `at !== S.at` reset (map.js:186). Also, "zero custom data routes" (:71) is undercut by the Cluster view, which issues raw SQL through `childrenQuery`.
9. **Some commit-message claims have no matching code.**
   - Warm snapshot (internal/dx/snapshot.go:29): packs with a raw `os.Open` copy of a WAL-mode database. There is no checkpoint and no `VACUUM INTO`, so it can miss committed pages.
   - The CLI hardcodes gitSHA `"head"` and schema version `1` (cli/snapshot.go:32).
   - It uses gzip, not the zstd the spec names.
   - "Hybrid int8 embeddings": internal/semantic only has quantisation helpers plus an `Embedder` interface. It has no implementation and no caller outside its own package.
10. **The plan docs are excluded from the export** (`docs/plans/` is listed in publish-exclude.txt, and publish.sh:73 rejects any reference to it), so they are safe. They name `pulse` and v1.1 work that is not released.

### Low
11. AGENTS.md is the standard guidance block and contains nothing private. As a root file it is fine to publish, but for contributors it duplicates CLAUDE.md-style guidance.
12. Naming is inconsistent: `taint_check` and `verify_symbols` use snake_case while every other tool is one word or kebab-case. The structure test maps them to the CLI's `policy` and `verify`, so the names differ between surfaces.

### The four specs as documents

The two "next_gen" files are not duplicates. "(1)" is a 391-line Phases A–D rewrite of the 141-line version.

**They contradict each other and the repository:**
- **Confidence words.** The enterprise plan (:13, :144) uses exact/high/medium/low, which matches the repo. Next-gen (1) (:7, :91) uses `exact|inferred|semantic`, with `min_confidence: "inferred"`. That is not a valid value in the repo, and it adds a fifth word.
- **Config file.** The enterprise plan (:72) uses `.graphlume/config.json`. The repo uses `.graphlume.yml` (config.go:559), which it treats as attacker-supplied (config.go:5).
- **Index writes.** The enterprise plan (:29–30) wants readers opening with `mode=ro` and a rebuild to `index.db.tmp` followed by an atomic rename. Next-gen (1) (:66–67) wants WAL incremental patching, and next-gen (:21) a rename only on bulk changes. The repo writes in place under an index lock with mutation sequences (CHANGELOG 1.0.1 Fixed). The three models are incompatible and no spec reconciles them.

**They conflict with the repo's own invariants:**
- **Network.** docs/security.md:302 says nothing makes a network request by default. The specs add an Ollama HTTP client, OTLP and SIEM export, and `snapshot pull --url` (Phase E :180).
- **Only a compiler may claim `exact`.** The specs have `refactor` and taint return `exact` paths built from heuristic graph traversal (next-gen :115, :128).
- **Empty means unresolved.** Next-gen (:115) promises "zero false claims of completeness", but the rule needs an explicit "unresolved" state, not a promise.

**The targets are unmeasured:**
- "50–80% token burn" reduction (next-gen :131, :142)
- 70–85% (Phase E :89) versus 70–90% (the tool docs)
- under 150 ms p95 from save to queryable, idle RSS under 35 MB, `check` under 100 ms (next-gen (1) :137)
- prompt grounding under 200 ms p95 (enterprise plan :86)
- a 150 ms git timeout (enterprise plan :53); that is unrealistic on a large monorepo, given resolve takes about 4 minutes on the 22,000-file monorepo cited in the CHANGELOG
- "100% race-free"

None names a corpus or a baseline. The repo's BENCHMARKING.md style would require both.

**Missing operational concerns:**
- **New tables have no migrations.** The specs add `repo_conventions`, `symbol_signals`, a commit-history table and `vectors.db`, but give no migration and no `schema_version` bump. The commit creates none of them.
- **Defaults are not stated.** For prompt grounding the toggle precedence is given, but not whether it is opt-in or opt-out.
- **Commit subjects** go into the index, called "redacted" (next-gen (1) :212) but with no redaction rules.
- **OTLP export** sends tool names, token counts and anomalies off the machine, with no consent model.
- **Snapshot pull** trusts a SHA-256 that arrives from the same place as the file.
- **The LSP pool** (Phase E :255) has no lifecycle or security model for spawning gopls, tsserver or pyright on files an attacker controls.

**How much of the specified surface exists:**
- **Missing:** watch/watcher.go, debouncer.go, delta.go, wal.go; internal/rules/ (and `check --rules`, `check_rules`); semantic/embedder.go, onnx.go, ollama.go, store.go, hybrid.go; temporal/gitlog.go and adr.go; verify/lsp_client.go; internal/federation/; internal/refactor/ (no write tools); `ingest-signals`.
- **Present:** the enterprise plan's three features (prompt, handoff, audit summary); Phase E's skeleton, cache_order, denylist, miner, deadcode, prewrite (fallback only), criticality, tour, snapshot, ide_manifest and scope, each about 60–180 lines; and taint, fanout, hotspot and contracts_extract.
- **Unclear:** redact.go and exporter_otlp.go exist, but they predate this commit.

My estimate: roughly 35–45% of the specified files exist, and many of those are unwired or reduced to a fallback. The commit message's claim that all the phases are implemented, including "hybrid int8 embeddings", "shadow compiler/LSP verification" and "multirepo contract extraction", is not supported by the code.
