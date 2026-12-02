# Research: SCIP indexer setup and execution (disputed items)

Track: alternatives for the review items on indexer provisioning and execution that the final review did not fully accept: `final-review.md` §3.2 items 2, 5, 6, 12, 13 and 14, the §3.3 Tier 3 row, and `bp-skeptic-r2.md` B3, B4 and B5.

Researched 2026-12-02. The repo was read at branch `dev`. Upstream facts come from source fetched with `gh api` from the GitHub repos and from unpkg/registry.npmjs.org. Nothing was installed or run. Anything I did not check against a primary source is marked **[unverified]**.

---

## 0. Facts found here that change or sharpen an earlier ruling

| # | Fact | Evidence | Effect on the ruling |
|---|---|---|---|
| F1 | **The published `@sourcegraph/scip-python` tarball is a self-contained webpack bundle.** `dist/scip-python.js` requires only Node built-ins (assert, child_process, crypto, events, fs, net, os, path, process, readline, stream, url, util, v8, worker_threads, zlib). `vendor.js` and `pyright-internal.js` contain no `require("…")` of a package. The webpack config's only external is `fsevents` (optional). The eight packages it declares in `dependencies` are installed but **never loaded** at runtime. | `packages/pyright-scip/webpack.config.js` (externals: fsevents only); a grep of `require("…")` over `unpkg.com/@sourcegraph/scip-python@0.6.8/dist/*.js` | For scip-python the "npm transitive gap" (B4) does not exist at runtime. The verified tarball **alone** is the whole program, so no npm resolution is needed. |
| F2 | **scip-typescript's runtime closure is exactly four packages, and none of them has a dependency of its own:** `commander ^12.1.0`, `google-protobuf ^3.21.4`, `progress ^2.0.3`, `typescript ^5.6.2`. Because `typescript` is a **floating range**, two machines that install scip-typescript 0.3.14 on different days can get different TypeScript compilers, so the "exact" proof is not reproducible across machines today. | `unpkg.com/@sourcegraph/scip-typescript@0.3.14/package.json`; registry metadata of the four packages | A lockfile matters for **determinism** as well as supply chain. The resolved TypeScript version belongs in the provenance and in the pulled-proof key (§3.2 item 1.6). |
| F3 | **The download client already honours `HTTPS_PROXY`:** `Proxy: http.ProxyFromEnvironment` is set. | `internal/download/download.go:133-136` | §3.2 item 6 bullet "the standalone channel's HTTP client must honour HTTPS_PROXY" is **already done**. Only the CA gap below remains. |
| F4 | **Go ignores `SSL_CERT_FILE`/`SSL_CERT_DIR` on macOS and Windows.** Those platforms verify through system APIs (Keychain, CryptoAPI). | Go `crypto/x509` `cert_pool.go:108-111` (go1.26.0); package doc `x509.go:18` | "Inherit `SSL_CERT_FILE`" (item 6) holds only on Linux and BSD. A corporate CA that exists only as a PEM file needs an explicit opt-in on macOS and Windows. |
| F5 | **scip-typescript takes an explicit tsconfig *file* path as a positional project argument** (`ts.parseCommandLine(['-p', project])`, then "if it is not a directory, use it as the file"). Document paths are `path.relative(options.cwd, file)`, **not** relative to the tsconfig's location. GraphLume **already** indexes through out-of-tree tsconfigs for workspace, Svelte and fallback cases (`--cwd projectDir … <outDir>/…-tsconfig`). | `dist/src/main.js` `indexSingleProject`, `ProjectIndexer.js:130`; `internal/indexer/run.go:276-290, 855-864, 1008-1068` | Item 14's objection "relocating changes rootDir/document paths" **does not hold for TypeScript**. Moving the inferred tsconfig out of the tree is a small change. |
| F6 | **`--infer-tsconfig` is itself the code that writes into the tree:** `fs.writeFileSync(tsconfigFileName, inferTsconfig(projectPath))`. Its logic is ~40 lines: `{}` if any .ts/.tsx file, else `{"compilerOptions":{"allowJs":true}}`, giving up after 1000 entries. | `dist/src/inferTsconfig.js`, `main.js` | GraphLume can compute the same answer in Go and stop passing `--infer-tsconfig`. |
| F7 | **scip-python has no config-path flag.** It builds `CommandLineOptions(process.cwd())` with no `configFilePath`. It looks for **`scip-pyrightconfig.json` first**, then `pyrightconfig.json`, in the project root and then upward, and only falls back to `pyproject.toml` when neither is found. | `packages/pyright-scip/src/config.ts` (`configFileNames`, `_getConfigOptions`); `MainCommand.ts` option list | (a) A truly out-of-tree Python config needs an upstream change. (b) **Existing bug:** `stagePythonConfigs` writes `pyrightconfig.json` whenever none exists (`compilerindex.go:662-686`). For a project that configures pyright in `pyproject.toml [tool.pyright]` (extraPaths, executionEnvironments), that file **silently replaces** the project's own configuration for the run. |
| F8 | **Every Java run deletes the user's build output.** GraphLume's Maven goals are `clean verify` (`internal/indexer/java.go:86`), and the repo is bind-mounted read-write (`run.go:470-475`), so `clean` wipes the developer's real `target/`. Native runs do the same in place. scip-java also: writes `target/scip-targetroot` or `build/scip-targetroot` **inside the tree** unless `--targetroot` is given; runs `./gradlew` when it is executable, which downloads a Gradle distribution; and uses `--cleanup` by default. | `java.go:80-108`; upstream `IndexCommand.kt:53-78`, `GradleBuildTool.kt:77-95`; `docs/getting-started.md` ("may perform side-effects … like cleaning the compile cache") | Strengthens the Tier 3 dispute in a new direction. The problem is not just "`:ro` breaks Maven": today's **rw** mount lets indexing destroy build state. A disposable copy of the tree fixes both (§1). |
| F9 | **`Proof.Apply` begins with a whole-run `ClearCompilerProof`** (deletes all `compiler_coverage` and resets every ruled-out reference of the run). | `internal/resolve/scipimport/proof.go:306-310`; `internal/registry/compilerproof.go:30-47` | Per-project streaming cannot call `Apply` per project as it stands. It needs a scoped clear (§3). |
| F10 | **`index_runs.mutation_seq` already exists.** `MarkMutated` bumps it in every in-place writer (resolve, gotypes, incremental, compiler import), and `DeleteFile` bumps it too. | `internal/registry/inplace.go:137-145`; `delete.go:45`; `fingerprint.go:39-60` | B5's "symbols-generation counter" does not need new schema. Reuse `mutation_seq`. |
| F11 | **`gcexportdata.Read` only promises to read `Write` output "at the same source code version".** Export data keeps `file:line:col` positions (which is what `loader.pos` = `PositionFor(p,false)` uses). Invalid types are encodable ("only appears in packages with errors"). gopls keys its cache on a per-package hash plus dependency keys, inside a directory named by **the hash of the gopls executable**. | `go/gcexportdata/gcexportdata.go:18-20,126-133` (v0.52.0); `internal/gcimporter/predeclared.go:72-73`; `iexport.go:270-273`; `gopls/internal/cache/check.go:1544-1590`; `gopls/internal/filecache/filecache.go:366,433-470` | Confirms B3's key list. It adds three inputs, see §4. |

---

## 1. Tier 3 container: `:ro` source plus `--network=none`

**(a) Why we disagreed.** A read-only source mount breaks Maven and Gradle, which write `target/`, `build/` and `.gradle/`, and both need the network to resolve dependencies (`internal/indexer/run.go:435-450`).

**(b) Research.**
- **Repo today** (`run.go:466-525`):
  - `docker run --rm -v repo:/work -v out:/out -u uid:gid -e HOME=/out -e JDK_JAVA_OPTIONS=-Duser.home=/out`, plus an optional `~/.m2` mount;
  - no `--read-only`, `--cap-drop`, `--security-opt` or resource limits;
  - caches are discarded every run (the comment at :492-496 says "a cold dependency download per run");
  - the same pattern is used for Node (`dockerNodeCommand`, :566-600).
- **scip-java upstream:**
  - the image moved to `ghcr.io/scip-code/scip-java` (the docs' `docker run -v $(pwd):/sources …`). GraphLume pins `sourcegraph/scip-java@sha256:…` on Docker Hub (`provision.go:286-287`), which is fine for a digest pin, but the next pin bump should follow the new registry;
  - `--targetroot <path>` redirects the SemanticDB/SCIP shards out of the tree (`IndexCommand.kt:53-59`);
  - the Gradle path runs `./gradlew` when present (`GradleBuildTool.kt:80-83`), which downloads the wrapper distribution (network), and always runs `--no-daemon --init-script`;
  - the docs say the image "needs to download all external dependencies of your codebase on every invocation".
- **Maven:**
  - `MAVEN_ARGS` (Maven ≥ 3.9.0) prepends arguments from the environment. That lets GraphLume add `-o` **without touching the argv** that scip-java parses (java.go:107 notes that a second flag broke scip-java's parsing);
  - the Maven version in the pinned image is **[unverified]**;
  - `dependency:go-offline` is known to miss lazily resolved plugin dependencies **[unverified, widely reported]**;
  - it still executes the repo's core extensions (`.mvn/extensions.xml`), so a "fetch" phase still runs repository-chosen code with network.
- **Gradle:**
  - `GRADLE_RO_DEP_CACHE` points at a directory containing `modules-2`, mounted read-only;
  - "If a dependency is missing from the read-only cache, it will be downloaded and added to the writable cache";
  - `--offline`: "Gradle will not attempt to access the network… If the required modules are not in the dependency cache, the build will fail" (docs.gradle.org dependency_caching);
  - the wrapper distribution also needs to be pre-seeded under `GRADLE_USER_HOME/wrapper/dists` for offline use **[unverified exact path behaviour under GRADLE_RO_DEP_CACHE: the read-only cache covers modules only]**.
- **Runtime flags:**
  - Docker and Podman both support `--read-only` (root filesystem), `--tmpfs`, `--mount type=bind,…,readonly`, `--cap-drop=ALL`, `--security-opt no-new-privileges`, `--pids-limit`, `--memory` and `--network=none`;
  - Podman has an overlay volume, `-v src:dst:O`, whose writes go to a throwaway upper layer. Docker has no equivalent bind option;
  - rootless Podman needs `--userns=keep-id` for the output to be owned by the user **[unverified on Podman 5 defaults]**.

**(c) Alternatives.**

| Option | What | For | Against |
|---|---|---|---|
| A. Status quo plus hardening flags | Keep the rw repo mount. Add `--cap-drop=ALL --security-opt=no-new-privileges --pids-limit=4096 --memory=…`, a `--read-only` root filesystem and `--tmpfs /tmp`. | Trivial, and no behaviour change for builds. | `clean` still wipes the user's `target/`, and the build can still modify tracked files in the real tree. |
| B. **Disposable working copy** | GraphLume makes a copy-on-write snapshot of the project on the host and mounts **that** rw at `/work`; the real repo is not mounted, or is mounted `:ro` at `/src` for reference. Copy method: APFS `clonefile` (`cp -c`) on macOS, `FICLONE` reflink on btrfs/xfs, otherwise a plain copy of `git ls-files` plus untracked non-ignored files, excluding `target/ build/ .gradle/ node_modules/`. On Podman, use `-v repo:/work:O` instead. Caches go in named volumes (`graphlume-m2`, `graphlume-gradle`) so they survive between runs. `scip-java --targetroot /out/targetroot`. | Fixes F8 (no `clean` of the user's tree, no `scip-targetroot` or stray `?/` in the tree). Works for native runs too. The persistent cache volumes remove the cold download per run. | A full copy costs disk and time on large repos (a reflink or clone is O(metadata) **[unverified timing]**). Copy semantics need care: symlinks pointing outside, submodules. |
| C. Two-phase offline | Phase 1, with network: `mvn dependency:go-offline` / `gradle --dry-run` into a cache volume. Phase 2: `--network=none`, `MAVEN_ARGS=-o` or `--offline`, `GRADLE_RO_DEP_CACHE`. | Phase 2 has no exfiltration path at all. | Phase 1 still runs repository-chosen code (extensions, settings plugins) **with** network, so the gain is partial. go-offline is incomplete, which causes flaky failures. Twice the build start-up. |

**(d) Recommendation.**
- **B as the default container recipe, plus A's hardening flags, plus an opt-in `--offline` that is C phase 2 only.** The opt-in means "network=none against a cache you warmed earlier", with a doctor check that the cache volume exists.
- Recipe:
  ```
  docker run --rm --read-only --tmpfs /tmp:rw,size=1g \
    --cap-drop=ALL --security-opt=no-new-privileges --pids-limit=4096 --memory=<cfg> \
    -u UID:GID -e HOME=/home -v graphlume-jvm-home:/home \
    --mount type=bind,src=<snapshot>,dst=/work \
    --mount type=bind,src=<outDir>,dst=/out \
    [--network=none -e MAVEN_ARGS=-o]  # offline opt-in only
    image@sha256:… scip-java index --output /out/index.scip --targetroot /out/targetroot …
  ```
  - Podman: replace the snapshot with `-v <repo>:/work:O` and add `--userns=keep-id`.
  - Native runs: run in the same snapshot directory (closes F8 natively as well).
  - Document paths: scip-java reports paths relative to its working directory, so a snapshot at the same relative layout gives identical documents **[unverified: needs the equivalence test below]**.
- Effort **M**.
- Risk:
  - copy cost on huge monorepos (mitigation: snapshot only the project subtree plus parent POMs, and use reflink where available);
  - named volumes persist cache data. That is a privacy note (the dependency cache only), and `indexers clean` must remove them.
- **Verification.**
  1. Run the snapshot path on spring-petclinic and commons-lang and check that `git status --ignored` is byte-identical before and after, including `target/`.
  2. The SCIP document set is identical to today's rw-mount run.
  3. With `--offline` and a warmed volume: success with `--network=none`. With a cold volume: a clear "warm the cache first" error.
  4. A test asserts the argv contains `--cap-drop=ALL` and `no-new-privileges` and **never** `--privileged` or a docker socket.

**(e) URLs.**
- https://github.com/scip-code/scip-java/blob/main/docs/getting-started.md
- https://github.com/scip-code/scip-java/blob/main/scip-java/src/main/kotlin/org/scip_code/scip_java/commands/IndexCommand.kt
- https://github.com/scip-code/scip-java/blob/main/scip-java/src/main/kotlin/org/scip_code/scip_java/buildtools/GradleBuildTool.kt
- https://maven.apache.org/configure.html (MAVEN_ARGS, 3.9.0)
- https://docs.gradle.org/current/userguide/dependency_caching.html
- https://docs.podman.io/en/latest/markdown/podman-run.1.html (`:O` overlay volumes) **[not re-fetched this session]**
- https://docs.docker.com/reference/cli/docker/container/run/ **[not re-fetched]**

---

## 2. Staging `tsconfig.json` / `pyrightconfig.json` outside the tree

**(a) Why we disagreed.** We believed relocating the configs changes `rootDir`, document paths and pyright `executionEnvironments`, and that Vue mirrors must sit beside the sources (`compilerindex.go:646-686`, `staging.go:12-27`).

**(b) Research.**
- **TypeScript.** F5 and F6.
  - `scip-typescript index [projects...]` accepts a directory or a **file path**. Options: `--cwd`, `--infer-tsconfig`, `--pnpm-workspaces`, `--yarn-workspaces`, `--output`, `--no-global-caches`, `--max-file-byte-size` (`dist/src/CommandLineOptions.js`).
  - `relative_path` is computed from `--cwd`. TypeScript resolves the tsconfig's `include`/`exclude`/`baseUrl` relative to the config file, and absolute paths are accepted. GraphLume's `writeStandInTsconfig` already writes absolute globs (`run.go:1052-1060`).
  - **One semantic difference:** `Packages.symbol()` walks up from each file looking for `package.json` and stops at `projectRoot`. With an out-of-tree project argument, `projectRoot` is the staging directory, so for a file with no `package.json` between it and the repo root, the walk continues **above** the repo and could pick up `~/package.json` (`dist/src/Packages.js`). This only affects SCIP *package* names, not document paths, and it is already the behaviour of today's workspace, Svelte and fallback stand-ins.
- **Vue.**
  - The `.vue.ts` mirrors exist so that `import X from './Foo.vue'` resolves: TypeScript tries `Foo.vue.ts` beside the importer.
  - **The out-of-tree option is `compilerOptions.rootDirs`**: `["<project>", "<shadow>/<project>"]` makes TypeScript treat both trees as one virtual directory for relative imports. Mirrors then live in `<outDir>/shadow/<same relative path>/Foo.vue.ts`.
  - The cost is that their SCIP `relative_path` becomes `../…/shadow/...` relative to `--cwd`. `internal/resolve/scip/paths.go:290` already maps `.vue.ts` to `.vue`, so that mapper would also strip the shadow prefix.
  - `rootDirs` behaviour for extension-appended lookups (`./Foo.vue` → `Foo.vue.ts` in the other root) is **[unverified: prototype required]**.
- **Python.** F7.
  - No `--config`/`--project` flag (`MainCommand.ts:54-82`).
  - `--target-only` restricts files but still requires `--cwd` to contain them (`indexer.ts:124-134,216`).
  - Running with `--cwd` = staging directory makes every repo file fail `filepath.indexOf(projectRoot) != 0`, so nothing is indexed.
  - The upstream `_getConfigOptions` already has a `configFilePath` branch, so a `--config <file>` flag would be a small upstream patch **[unverified: not proposed upstream]**.
  - Without a config, pyright's defaults are applied (`**/node_modules`, `**/__pycache__`, `**/.*`), so `.venv` is already excluded and only non-dot `venv/`, `env/`, `build/`, `dist/` and `site-packages` need the staged exclude list.
- **`.git/info/exclude`.**
  - It only hides files from `git status`. Editors, bundlers (Vite/webpack watch), jest and pylance still see them, and a stray `pyrightconfig.json` changes the user's **IDE** analysis while present.
  - It mutates `.git`, which is shared by all worktrees.
  - At best it is cosmetic crash-hygiene.

**(c) Alternatives, per indexer.**

| Indexer | Option | For | Against |
|---|---|---|---|
| scip-typescript | **T1: replace `--infer-tsconfig` with a GraphLume-written out-of-tree tsconfig** (`{}`/allowJs decided in Go, plus `extends`-free absolute `include`), run with `--cwd projectDir <stagedFile>` | Zero files in the tree for this case. The mechanism is already in production for stand-ins. | The package-name walk caveat; mitigate by keeping in-tree inference only when the project has no `package.json` at its root. |
| | T2: keep `--infer-tsconfig` plus ledger | No change. | Leaves the most common stray file. |
| Vue/Svelte mirrors | **V1: shadow tree plus `rootDirs`**, with the path mapper stripping the shadow prefix | No files beside the user's components (the 1,462-file incident in `staging.go`). | Needs a prototype; `rootDirs` plus the extension lookup is unverified; the projects' own `rootDirs` must be merged. |
| | V2: shadow tree inside `<repo>/.graphlume/shadow/` (already GraphLume-owned and ignored) | Paths stay under `--cwd`, so the mapping is a simple prefix strip. | Still "in the tree", though in GraphLume's own ignored directory. |
| | V3: status quo plus ledger plus marker sweep | Works today. | Editors and bundlers see the mirrors while a run is live. |
| scip-python | **P1: write `scip-pyrightconfig.json` instead of `pyrightconfig.json`**, and only when there is no `pyrightconfig.json` and no `[tool.pyright]` in `pyproject.toml` | Pyright, pylance and basedpyright ignore that filename, so a leftover file cannot change the user's editor. It also fixes the F7(b) override bug. | Still a file in the tree. |
| | P2: upstream `--config <path>` patch, then truly out of tree | Clean. | Depends on upstream. A fork means carrying a patched build and re-pinning. |
| | P3: skip the config, rely on pyright defaults, pass the excludes another way | No file. | No CLI way to pass excludes or extraPaths, so the src-layout proof is lost (the click regression in `compilerindex.go:651-656`). |

**(d) Recommendation.**
- **T1 now (S).**
- **P1 now (S)**, including the `[tool.pyright]` guard, which is a correctness fix in its own right.
- **Open an upstream issue/PR for P2.**
- **Prototype V1, falling back to V2 (M).**
- Keep the ledger and add the startup marker sweep that §3.2 item 14 asked for.
- Keep the honest claim "never leaves untracked files behind". With T1+P1+V2, the claim "never writes outside `.graphlume/` except `scip-pyrightconfig.json`" becomes reachable.
- **Verification.**
  1. Equivalence test: for each fixture (a TS project with no tsconfig, a JS-only project, Vue/Nuxt, Svelte, Python src-layout, Python with `[tool.pyright]`), the old and new staging give identical SCIP `relative_path` sets and identical symbol and occurrence multisets, modulo the documented package-name walk.
  2. A test that `git status --porcelain --ignored` is unchanged **during** the run for TS (poll while the indexer runs).
  3. A test that a `pyproject.toml` `[tool.pyright] extraPaths` is honoured, which fails today.

**(e) URLs.**
- https://unpkg.com/@sourcegraph/scip-typescript@0.3.14/dist/src/main.js
- https://unpkg.com/@sourcegraph/scip-typescript@0.3.14/dist/src/CommandLineOptions.js
- https://unpkg.com/@sourcegraph/scip-typescript@0.3.14/dist/src/Packages.js
- https://github.com/sourcegraph/scip-python/blob/main/packages/pyright-scip/src/config.ts
- https://github.com/sourcegraph/scip-python/blob/main/packages/pyright-scip/src/MainCommand.ts
- https://github.com/sourcegraph/scip-python/blob/main/packages/pyright-scip/src/indexer.ts
- https://www.typescriptlang.org/tsconfig/#rootDirs **[not re-fetched]**

---

## 3. Streaming per-project proof (scoped apply and withdraw)

**(a) Why we disagreed.** It is not "just scheduling". Releasing the lock between projects breaks the `SharedTables` and `MarkScope` invariants, and `Apply`, withdrawal and prune run once at the end (`compilerindex.go:433-438,545-591`; `import.go:270-271,526-528,992-1007`).

**(b) Code facts.**
- **Background path** (`compilerindex.go:433-459,473-497`):
  - all indexers run with no lock;
  - `BeforeImport` takes the lock (`internal/cli/enrich.go:280-293`, `lockIndexRetrying`) and picks `CurrentRun`;
  - `changedFiles(files, current)` builds `skip`, the files edited since the indexers read them;
  - then every import runs, and `Apply` → `WithdrawContradictedCalls` → `PruneFileCallers` run (:573-591), all under one lock.
- **`Proof` is a whole-pass accumulator:**
  - `covered` (path → tool), `sites`, `declared`, `matchedIDs`, `own`;
  - `Apply` clears the whole run's proof first (F9);
  - `ruledOut` (`proof.go:506-524`) returns `none` if `holds(path,name)` is true for any `otherIn` path, where `holds` = "a symbol of that name exists in that file that is not in `matchedIDs`".
- **Monotonicity.**
  - `matchedIDs` and `covered` only grow as projects land, so `holds` can only flip true→false and verdicts can only go `none`→`weak`/`strong`. An early withdrawal therefore never needs undoing, **except** when a file is covered by more than one project (overlapping tsconfigs or `include` reaching outside the project directory).
  - In that case a partial `siteTally` can satisfy `outside+other+alias >= refs` before the second project adds `inRepo > 0`.
  - This is the one non-monotone case, and the algorithm must defer it.
- **`contradictedSQL`** (`registry/contradicted.go:19-40`) is local to a file and line, so a scope is a single `AND hf.path IN temp.scope` predicate.
- **`PruneFileCallers`** is a whole-run `DELETE` of orphan `file` symbols. Scoping is easy (`AND file_id IN scope`), and running it again is idempotent.
- **Generation counter:** `index_runs.mutation_seq` (F10).

**(c) Alternatives.**

| Option | What | For | Against |
|---|---|---|---|
| S0. Status quo | One lock after all indexers exit. | Proven, simple. | Proof jumps at the end, and the lock is held for the import of every project. |
| S1. **Scoped streaming plus final pass** (the algorithm below) | Per-project short lock, scoped apply, withdraw and prune, then a final whole-run pass. | Proof climbs per project, lock hold time is bounded per project, and the final state equals batch. | New scoped registry methods; reloads tables when another writer intervened. |
| S2. Stream into a shadow run, then swap | Import into a private copy, atomically switch at the end. | No reader ever sees partial state. | Doubles the write volume, needs run-swap semantics, and gives up "proof climbs" for readers anyway. |

**(d) Recommended algorithm (S1).**
```
state: proof (whole-pass accumulator, kept as today), shared SharedTables, marks MarkScope,
       lastSeq int64 = -1, runID = -1, deferred = set of files, done = []projects
for each project p in out.Steps order (same fixed order as today):
    await indexer(p)
    lock()                                   // lockIndexRetrying, short
      cur := CurrentRun()
      if runID != -1 && cur.ID != runID:     // a full re-index replaced the run
          unlock(); abandon streaming; requeue all done projects; return to batch path (S0)
      runID = cur.ID
      seq := mutationSeq(runID)
      if seq != lastSeq:                     // another writer ran between our locks
          shared = &SharedTables{}           // reload lazily
          marks  = &MarkScope{}              // next settlement is whole-run (settled=false)
      skip := changedFiles(files, reg.Files(runID))   // recomputed per lock
      import p with Collect(proof).ShareTables(shared).ShareMarkScope(marks)
      scope := files p's documents covered
      multi := scope ∩ (files covered by >1 project so far  ∪  files under another pending project's dir)
      deferred += multi
      final := scope − deferred
      proof.ApplyScoped(runID, final)        // ClearCompilerProofIn(final); RecordCoverage(final);
                                             // decide sites whose path ∈ final; withdraw(ruled ∩ final)
      reg.WithdrawContradictedCallsIn(runID, final)
      reg.PruneFileCallersIn(runID, final)
      reg.MarkMutated(runID)
      lastSeq = mutationSeq(runID)           // read AFTER our own bump
    unlock()
final lock:
    if seq moved: reload shared
    proof.Apply(runID)                       // unchanged whole-run apply: clears and recomputes everything
    WithdrawContradictedCalls(runID); PruneFileCallers(runID); MarkMutated
```
- **Why the final pass is safe.**
  - `Apply` is already "clear the run's proof, then write it". Whole-run re-application after scoped passes therefore lands in exactly the batch state for coverage and ruled-out marks.
  - Withdrawals are deletes. By monotonicity, the scoped withdrawals are a subset of what the batch rule withdraws, given that multi-covered files are deferred, so the final pass only adds deletions.
- **Re-binds:** `WithdrawContradictedCalls` re-binds references before deleting. Scoped and final runs re-bind the same `(file, line, old)` keys, so re-binding is idempotent.
- **The one real hazard: skip drift.**
  - A file skipped in lock k (the user edited it) is not imported, but it is in a later lock's scope. Exclude `skip` paths from `final` too.
  - The final pass must recompute `skip` and **exclude** those files from `covered` before `Apply`.
  - This is the same as today's single `skip`, but recomputed.
- **Readers between locks** see:
  - exact edges for project p;
  - p's contradicted heuristics already withdrawn, except in deferred multi-covered files;
  - later projects still heuristic.
  
  This is the advertised "proof climbs" state, and it is not the "exact next to contradicted" state B5 worried about, except in deferred files. Those are listed in the enrich status as "settling".
- **Cost.**
  - Table reloads happen only when `mutation_seq` moved, which is rare in background runs.
  - `MarkScope` reset costs one whole-run settlement (36 s of 125 on the 144-project repo, per `import.go:261-263`). It is paid only after an interleaved writer, and the slow path is measurable.
- Effort **L** (new scoped registry methods `ClearCompilerProofIn`, `WithdrawContradictedCallsIn`, `PruneFileCallersIn`, and `Proof.ApplyScoped`). Risk: medium, mitigated by the gate below.
- **Verification (equivalence gate).**
  1. For fixtures with 1, 3 and 144 projects (the last a synthetic one, including two overlapping tsconfigs that cover a shared file), streamed and batch must give byte-identical `edges`, `symbol_references(resolution, resolution_source, resolved_symbol_id)`, `compiler_coverage` and `symbols(kind='file')` dumps.
  2. Fault injection: between locks k and k+1, run an incremental edit (which bumps `mutation_seq` and writes symbols). Assert that the result equals batch with that edit applied.
  3. Another fault: replace the run (full re-index) mid-stream and assert the abandon-and-requeue path.
  4. Property test, randomised project order × interleaved edits: the final state equals batch.

---

## 4. Package-scoped go/types export-data cache

**(a) Why we disagreed.** The key in the blueprint was incomplete, the "~15 s → <1 s" figure is unproven, and an incomplete key produces confidently wrong `exact` edges (B3).

**(b) Research.**
- **API.**
  - `gcexportdata.Write(out, fset, pkg)` (indexed, deep format) and `Read(in, fset, imports, path)`.
  - Upstream: the format "evolves with each Go release"; `Read` supports "files produced by `Write` at the same source code version"; `NewReader`/`Find`/`NewImporter` are deprecated.
  - `IExportShallow`'s doc says outright: "if you plan to save export data in the file system, be sure to include a cryptographic digest of the executable in the key".
  - Invalid types are encodable (predeclared index includes `Typ[Invalid]`), so packages with type errors or the fake "C" can be exported.
  - Positions are kept as file, line and column (fake file set on import). That is compatible with `loader.pos = fset.PositionFor(p,false)` (`loader.go:501`) **as long as filenames are stable**, and the export embeds the **absolute** filename.
- **gopls' key** (`check.go:1544-1590`):
  - package ID, name, path; module `go` version; import map (`impPath → depID`); identities of compiled and Go and asm files; types sizes (word size, max align); and the dependency keys (`depKeys`, with typerefs reachability);
  - all inside a cache directory keyed by the gopls **executable hash** (`filecache.go:433-470`).
- **GraphLume today:**
  - two build contexts: `host` = `build.Default` for repo files, and `pure` = `build.Default` with `CgoEnabled=false` for dependencies and std (`loader.go:128-131`);
  - `FakeImportC: true` for both (`:600-603, :1088-1091`);
  - per-module `GoVersion` for repo units only (`:603`, `:327`);
  - dependencies checked with `IgnoreFuncBodies` and `stripBodies` (`strip.go`);
  - a heap `MemoryLimit` beyond which dependencies become **stubs** (`loader.go:57-59`), which makes results depend on memory pressure;
  - `Overlay` for unsaved patches (`:47-51`).
  - `build.Default.ReleaseTags` comes from the Go version **GraphLume was compiled with**, not from the user's toolchain.

**Complete cache key (what B3 listed, plus the three marked NEW):**
1. **NEW: digest of the GraphLume executable.** This subsumes the x/tools version, the `strip.go` version, the GraphLume Go version (`ReleaseTags`, go/types semantics) and the cgo policy. It follows gopls' practice and the upstream advice.
2. Context identity:
   - GOOS, GOARCH;
   - `host` versus `pure` context;
   - `CgoEnabled`;
   - build tags and `ToolTags` (GOEXPERIMENT);
   - **types.Sizes**.
3. Package identity:
   - import path;
   - **resolved directory** (vendor, replace, go.work, `allPath` first-module-wins);
   - for a repository package, the **repo root's absolute path** (NEW: the export embeds absolute filenames, so a worktree must not reuse it), or rewrite filenames to repo-relative on write.
4. Inputs:
   - names and SHA-256 of the files **selected** by `MatchFile` under that context;
   - for a dependency, `module@version` plus the go.sum `h1:` hash can stand in for the file hashes, because the module cache is immutable;
   - for std, the GOROOT `VERSION` plus the GOROOT path.
5. `GoVersion` given to `types.Config` (the repo module's `go` directive; empty for dependencies).
6. Dependency keys: the import map → dependency **export-data digests** (see "early cutoff" below).
7. **NEW, exclusions rather than keys.** Never write a cache entry for a package whose check:
   - hit a stub, which depends on `MemoryLimit` and heap state;
   - had a parse failure or `safeCheck` recovered a panic;
   - ran under an `Overlay`;
   - was cut off by `Timeout`.

   These results are nondeterministic or transient, and caching them is how the "confidently wrong exact" failure would happen.

**cgo.** With `FakeImportC`, every `C.x` is untyped or invalid. Exporting such a package bakes in "invalid", which is exactly what a cold check would produce, so it is **consistent**, not wrong. The equivalence test proves this. The `pure` context (cgo off) selects the `!cgo` fallback files of dependencies, so the key must carry the context, which item 2 does.

**Early cutoff.** Key dependents on the **digest of a dependency's export data**, not on its source key. A body-only edit to repo package P re-checks P with bodies (its facts change), but P's export digest is unchanged, so no dependent is re-checked. This, not the dependency/std cache, is the mechanism that could make edit latency small. The `cmd/go` build cache uses the same idea **[unverified detail]**.

Caveats:
- Implementations (`implements.go`) are cross-package. Re-running the implements pass needs the `*types.Package` of every repo package, which is now cheap (read from export data). That pass must run over all of them whenever **any** export digest changed.
- Edges from Q into P use P's object positions. If P's export is unchanged but its **positions** shifted (a body edit above a declaration moves its line), the export bytes **do** change (positions are encoded), so early cutoff will not fire. Line-shifting edits therefore still cascade to dependents.
- To get the cutoff, key on a position-insensitive digest and re-read positions from P's fresh export. That is an optimisation to measure, not to assume **[unverified gain]**.

**(c) Alternatives.**

| Option | What | For | Against |
|---|---|---|---|
| G1. **Dependency and std cache only** | Cache export data of `pure`-context dependency and GOROOT packages, keyed by executable digest + context + `module@version`/h1 + resolved directory. | The cheapest win: the std and dependency closure is "most of the memory" and time (`strip.go` comment). The inputs are immutable, so the key is nearly trivially complete. | Repo-package edits still re-check reverse importers. |
| G2. G1 plus repo-package cache with early cutoff | As G1, plus repo packages keyed as above, dependents keyed on dependency export digests. | Sub-second edits for body-only changes **[unproven]**. | Positions make the cutoff fire less often than hoped; implements needs a global pass; the key is complex. |
| G3. `go list -export` | Use the go command's build cache. | The cache is maintained by Go. | Needs the toolchain and a child process; the compiler's export format diverges from gcexportdata from go1.28 (upstream doc lines 25-29); rejected already. |

**(d) Recommendation.**
- **Measure first, then G1 (M). G2 only if the measurement says repo checking dominates (L).**
- **Measurement plan.**
  1. Add phase timers to `gotypes.Result.Stats`: std load, dependency load, repo check, implements, extract.
  2. Record p50 and p95 over a replayed edit trace (the last 200 commits of three repos: this repo, a Kubernetes-sized module, a multi-GOOS repo such as golang.org/x/sys), cold and warm.
  3. Report the baseline against the 12.8 s figure (`incremental.go:503-506`).
- **Storage:** `os.UserCacheDir()/graphlume/gotypes/<exe-digest>/<sha256(key)>`, written to a temp file and renamed, size-capped with LRU, and readable only by the user (0600).
- Risk: medium (G1 low).
- **Verification.**
  1. Equivalence gate: cold and cached runs must give byte-identical fact sets (edges, implements, type errors).
  2. Run it on: this repo; a repo with cgo (mattn/go-sqlite3 as a dependency); a repo with `//go:build` per-GOOS files run under GOOS=linux and GOOS=darwin hosts in CI; a go.work multi-module repo.
  3. A fuzz-style test that mutates one key input at a time (tag, go directive, replace target, executable digest) and asserts a cache miss.
- Gate it behind `--gotypes-cache` until the gate is green for two releases.

**(e) URLs.**
- https://github.com/golang/tools/blob/v0.52.0/go/gcexportdata/gcexportdata.go
- https://github.com/golang/tools/blob/v0.52.0/internal/gcimporter/iexport.go (lines 248-290)
- https://github.com/golang/tools/blob/v0.52.0/internal/gcimporter/predeclared.go
- https://github.com/golang/tools/blob/master/gopls/internal/cache/check.go (`localPackageKey`)
- https://github.com/golang/tools/blob/master/gopls/internal/filecache/filecache.go
- https://go.dev/issue/68898

---

## 5. npm channel: transitive verification

**(a) Why we disagreed.** We agreed on the gap but contested the details: `npm ci` cannot `--global`, the lockfile provenance, native optional dependencies, and environment leakage (B4; `provision.go:50-61, 914-982`).

**(b) Research.**
- **Today** (`provision.go:914-982`):
  - `npm pack pkg@ver` into scratch, then check SHA-256 against the pin (and the same per peer);
  - then `npm install --global --prefix ~/.graphlume/npm --ignore-scripts --legacy-peer-deps <tarballs>`, with `Env: os.Environ()`;
  - dependencies resolve by range from whatever registry is configured.
- **Closures** (F1, F2):
  - scip-python: **0** runtime packages beyond its own tarball (a webpack bundle);
  - scip-typescript: **4** packages, all with zero dependencies of their own, but `typescript` floats;
  - svelte2tsx 0.7.63: `scule`, `dedent-js`, plus peers svelte 5.57.3 (15 dependencies: acorn, esrap, devalue, magic-string, …) and typescript. This is the only real tree.
- **npm facts:**
  - `npm ci` needs `package.json` plus `package-lock.json` (or `npm-shrinkwrap.json`) in sync; it deletes `node_modules`; it does not support `--global`; it verifies each `integrity` (sha512);
  - `replace-registry-host` (default `npmjs`) rewrites `registry.npmjs.org` in `resolved` to the configured registry, so mirrors work;
  - `--ignore-scripts` on the CLI overrides the environment **[unverified per npm 11; B4 says safe]**.
- **No standalone binaries:**
  - neither sourcegraph/scip-typescript nor scip-python publishes standalone binaries or SEA builds **[unverified beyond the npm file lists, which show none]**;
  - scip-python reads `dist/typeshed-fallback/**` from disk (`index.js` sets `__rootDirectory`), and scip-typescript's `typescript` reads `lib.*.d.ts` from disk;
  - so a Node SEA or `bun build --compile` would need those files extracted at runtime anyway.

**(c) Alternatives.**

| Option | What | For | Against |
|---|---|---|---|
| N1. Embedded `package.json` + `package-lock.json`, `npm ci --ignore-scripts` into `<toolchain>/<ix>@<ver>/` | The final review's plan. | Standard; npm checks sha512 for every package. | Needs npm; `LookPath`/`locateInstalled` change; the lockfile must be regenerated in a clean environment; the environment's `.npmrc` still applies (integrity catches substitution). |
| N2. **GraphLume-native install, no npm** | Embed a manifest per indexer: `{name, version, tarball URL, sha512 integrity, node_modules path}`. Fetch each tarball with the existing download client (proxy plus ledger), verify the hash, and extract with a hardened tar reader (strip `package/`, refuse `..`, absolute paths, symlinks and devices) into `<toolchain>/<ix>@<ver>/node_modules/<name>`. Write a small launcher (`node <dir>/node_modules/@sourcegraph/scip-python/index.js`). | No npm needed (only node). No lifecycle scripts can exist. Every byte is pinned by **our** digest. Identical on all OSes. It feeds the `indexers bundle` air-gap pack directly (the tarballs are the pack). It also fixes F2 determinism. | GraphLume owns node_modules layout: trivial when flat (scip-python 1 package, scip-typescript 5); svelte's tree must be checked for version conflicts (flat layout fine if none **[unverified]**). Needs a generator script for the manifest. |
| N3. `npm pack` the closure and vendor tarballs in the release | As N2, but the tarballs ship inside GraphLume archives or a sidecar. | Fully offline. | Adds ~25 MB (scip-python unpacked 20 MB; typescript ~23 MB unpacked) per release **[sizes from npm metadata, compressed sizes unverified]**. Licence files must ride along. |
| N4. pnpm or bun | Different package managers. | Content-addressed stores. | Another tool to require; same lockfile problems. |

**(d) Recommendation.**
- **N2 (M).**
- The manifest generator (`scripts/indexers/npm-manifest`) runs `npm install --package-lock-only --ignore-scripts` in a clean container for the pinned version, converts the lockfile into the Go manifest, and **prints the transitive diff** in the pin-bump PR, as §3.2 item 2 required.
- Keep N1 as the fallback the code path can reuse if a future pin acquires a native optional dependency (detectable: the lockfile has `os`/`cpu` fields or `hasInstallScript: true`, and the generator fails on it).
- The existing `TarballSHA256` pins stay as the top-level check, with sha512 `integrity` added for every entry.
- Effort M. Risk: low to medium (the tar extraction hardening is the security-sensitive part; reuse the existing archive extraction if `download` has one **[unverified]**).
- **Verification.**
  1. On Linux, macOS and Windows CI, a clean `HOME` with npm **absent from PATH**: install, then index a TS, JS, Python and Svelte fixture, and get SCIP identical to the npm-installed path. For scip-typescript, pin the typescript version that npm resolved for the comparison.
  2. Tamper tests: one changed byte in any tarball gives `ErrChecksumMismatch` before extraction; a tarball with `../x` or a symlink entry is refused.
  3. `indexers list` shows the resolved TypeScript version.

**(e) URLs.**
- https://github.com/sourcegraph/scip-python/blob/main/packages/pyright-scip/webpack.config.js
- https://github.com/sourcegraph/scip-python/blob/main/packages/pyright-scip/index.js
- https://unpkg.com/@sourcegraph/scip-python@0.6.8/?meta
- https://unpkg.com/@sourcegraph/scip-typescript@0.3.14/package.json
- https://docs.npmjs.com/cli/commands/npm-ci **[not re-fetched]**
- https://docs.npmjs.com/cli/using-npm/config#replace-registry-host **[not re-fetched]**
- https://nodejs.org/api/single-executable-applications.html **[not re-fetched]**

---

## 6. Pinned Node / hermetic toolchain

**(a) Why we disagreed.** This was not a disagreement; it was left open ("pin Node, or state the supported range"). Node is currently whatever is on PATH. Docker mode already pins `node@sha256:e137…` (`provision.go:219-220`).

**(b) Research.**
- Neither indexer declares `engines`.
- scip-python's `index.js` feature-detects source-map APIs back to Node 14.18 (`index.js` lines 5-24).
- The TypeScript 5.9 floor is Node 14.17 **[unverified]**.
- Node publishes per-version `SHASUMS256.txt`, signed by the release keys, for every platform tarball or zip **[unverified this session; long-standing practice]**.
- The download channel already supports pinned URL plus SHA-256 (`ChannelStandaloneRelease`).

**(c) Alternatives.**
1. **State a range and preflight it:** `node --version` must be ≥ the current LTS minus one, checked in `indexers list`. S, zero risk. Not hermetic.
2. **Managed Node:** a `node` pin per OS and architecture via `ChannelStandaloneRelease` into `toolchains/node@<ver>/`. Used only for GraphLume-run indexers, never put on the user's PATH. M, about 30-50 MB per platform **[unverified sizes]**; adds a pin to bump for Node security releases.
3. Node SEA or bun-compiled single binaries per indexer. L. The disk-read requirements in §5(b) make this fragile, and the result would be a GraphLume-built binary, which is a new provenance claim.
4. Docker runner as the hermetic option. Already exists.

**(d) Recommendation.** **1 now, 2 opt-in (`indexers install --managed-node`)**, and use 2 automatically for the air-gap bundle, since the pack needs a Node anyway. Do not pursue 3. Record `node --version` in the provenance and SCIP metadata next to the indexer version.
- **Verification:**
  1. A matrix test with Node 20, 22 and 24 producing identical SCIP for the fixtures (expected identical; any difference becomes a pin requirement).
  2. A SHASUMS mismatch refuses the install.

**(e) URLs.**
- https://nodejs.org/dist/ (SHASUMS256.txt.asc) **[not re-fetched]**
- https://github.com/nodejs/release#release-schedule **[not re-fetched]**

---

## 7. Air-gap and corporate proxy

**(a) Why we disagreed.** "Inherit before inventing flags"; we only asked for proxy support in the HTTP client.

**(b) Research.**
- **Go HTTP:** `http.ProxyFromEnvironment` reads `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` (and the lowercase forms), never proxies `localhost`, and caches the environment at first use. GraphLume's download client uses it (F3).
- **Go TLS roots:** `SSL_CERT_FILE` and `SSL_CERT_DIR` apply **only on Unix other than macOS**. macOS uses the Keychain and Windows the system store (F4). Corporate MITM CAs are usually installed in those stores by MDM, so most users are fine. A user with only a PEM file is not.
- **`go install` (goEnv, `runner.go:481-492`):**
  - inherits `GOPROXY`, `HTTPS_PROXY` and `SSL_CERT_FILE`;
  - forces `GOSUMDB=sum.golang.org`. That still works behind a GOPROXY that proxies the sumdb (the go command tries `<proxy>/sumdb/sum.golang.org/supported` **[unverified this session; documented in `go help module-auth`]**);
  - `GOTOOLCHAIN=go1.26.x` may download a toolchain module through GOPROXY.
- **npm:** reads `~/.npmrc`, `npm_config_*`, `HTTPS_PROXY`, `cafile` and `strict-ssl`. Node additionally honours `NODE_EXTRA_CA_CERTS`.
- **Docker:**
  - `docker pull` uses the **daemon's** proxy settings (daemon.json or systemd environment), **not** GraphLume's environment;
  - `docker run` containers get proxy variables injected from the client's `~/.docker/config.json` `proxies` **[unverified this session]**.
- **rustup/cargo:** `HTTPS_PROXY` plus `RUSTUP_AUTO_INSTALL=0` (rustup ≥ 1.28.1) to stop a repo's `rust-toolchain.toml` from triggering downloads.

**(c) Alternatives.**
1. Pure inheritance plus documentation. S. Leaves PEM-only CAs broken on macOS and Windows.
2. **One opt-in environment variable** `GRAPHLUME_CA_FILE` (no flag): appended to `x509.SystemCertPool()` in the download client's `TLSClientConfig.RootCAs`, and also exported as `NODE_EXTRA_CA_CERTS` to Node children when unset. S.
3. A full `--proxy`/`--ca` flag set. Duplicates the standard variables and invites misconfiguration.

**(d) Recommendation.**
- **2 plus documentation, plus the bundle from §3.2 item 6.** The minimum surface is:
  - `HTTPS_PROXY`, `NO_PROXY`, `GOPROXY` and `.npmrc`, inherited as today;
  - `GRAPHLUME_CA_FILE`, the only new knob;
  - `indexers bundle` / `install --from` for a true air gap. With N2 (§5) the bundle is just the pinned tarballs, binaries and Node, plus a manifest.
- `doctor` prints the effective proxy (credentials redacted), which roots source is in use, and the Docker daemon's proxy (`docker info --format '{{.HTTPSProxy}}'`).
- **Verification:**
  1. An integration test with a local MITM proxy (`httptest` TLS server as the CONNECT proxy) and a custom CA: download succeeds only with `GRAPHLUME_CA_FILE` set, on all three OSes.
  2. A test that `goEnv` still clears `GOPRIVATE`, `GONOSUMDB`, `GONOSUMCHECK` and `GOINSECURE` (exists) and that `GRAPHLUME_CA_FILE` never disables verification.

**(e) URLs.**
- https://github.com/golang/go/blob/go1.26.0/src/crypto/x509/cert_pool.go (lines 106-117)
- https://github.com/golang/go/blob/go1.26.0/src/net/http/transport.go (ProxyFromEnvironment)
- https://rust-lang.github.io/rustup/environment-variables.html
- https://blog.rust-lang.org/2025/03/04/Rustup-1.28.1/
- https://docs.docker.com/engine/daemon/proxy/ **[not re-fetched]**
- https://nodejs.org/api/cli.html#node_extra_ca_certsfile **[not re-fetched]**

---

## 8. Indexer auto-fix in `doctor`

**(a) Why we disagreed.** Auto-fix would run repository builds (Maven, Gradle, MSBuild, `npm install` in the repo), which executes repository code without consent (§3.2 item 5).

**(b) Research.** The fixes `indexers list` would suggest fall into two classes:
- **GraphLume-owned and idempotent:**
  - install a pinned indexer into `~/.graphlume` or toolchains;
  - remove stale staged files (ledger);
  - clear the gotypes or indexer cache;
  - warm a cache volume, which itself runs builds and so belongs in the next class;
  - `rustup which rust-analyzer` with `RUSTUP_AUTO_INSTALL=0`.
- **Repo-executing:** `mvn`/`gradle` warm-up, `npm install` in the repo (needed for workspace resolution), `dotnet restore`, `svelte-kit sync`/`nuxi prepare` (generated tsconfigs, cf. `run.go:822-833`).

**(c) Alternatives.**
1. Print-only `Fix` column. S, zero risk; the user copies the command.
2. **`indexers fix --safe`**: applies only an allowlisted set of GraphLume-owned actions, each shown first, dry-run by default, `--yes` to apply. Repo-executing fixes are printed and never run. S-M.
3. Full auto-fix with per-language consent (the B5 consent model). Rejected: consent to "index Java" is not consent to "run svelte-kit sync".

**(d) Recommendation.**
- **1 + 2.** The allowlist is a Go `switch`, not configuration; each action names the directory it writes and is limited to GraphLume-owned roots (`~/.graphlume`, `os.UserCacheDir()/graphlume`, the repo's `.graphlume/`). Output: `--json` and `--strict` as already agreed.
- **Verification:**
  1. A table test that every `Fix` kind is classified `safe` or `prints-only`, and that `safe` actions write only under owned roots (run in a sandbox `HOME`, then diff the filesystem).
  2. A test that no `safe` action spawns `mvn`, `gradle`, `npm`, `dotnet` or `node` with `cmd.Dir` inside the repo.

**(e) URLs.**
- https://rust-lang.github.io/rustup/environment-variables.html
- https://blog.rust-lang.org/2025/03/04/Rustup-1.28.1/

---

## Summary table

| # | Item | Recommendation | Effort | Risk |
|---|---|---|---|---|
| 1 | Tier 3 container | Disposable CoW working copy (Podman `:O`), hardening flags, `--targetroot /out`, persistent cache volumes, opt-in `--network=none` + `MAVEN_ARGS=-o`/`--offline` | M | Copy cost on large repos |
| 2 | Out-of-tree configs | TS: GraphLume-written out-of-tree tsconfig (drop `--infer-tsconfig`). Python: `scip-pyrightconfig.json` plus a `[tool.pyright]` guard, and an upstream `--config`. Vue: prototype `rootDirs` shadow tree, fallback `.graphlume/shadow` | S / S / M | Package-name walk caveat (TS) |
| 3 | Streaming proof | Per-project lock, scoped Apply/withdraw/prune, `mutation_seq` reload, multi-covered files deferred, final whole-run pass, equivalence gate | L | Medium |
| 4 | go/types cache | Measure, then dependency and std export cache (key includes the executable digest; never cache stubbed, overlaid or failed checks); repo cache with early cutoff only if justified | M (L) | Medium |
| 5 | npm transitive | GraphLume-native verified-tarball install from an embedded manifest (no npm); `npm ci` fallback | M | Low-medium |
| 6 | Node | Preflight range now; managed Node opt-in and in bundles; record `node --version` in provenance | S/M | Low |
| 7 | Air-gap/proxy | Inherit; proxy already honoured; add only `GRAPHLUME_CA_FILE`; doctor shows the effective settings; bundle | S | Low |
| 8 | Doctor fix | `Fix` column plus `indexers fix --safe` limited to an allowlist of GraphLume-owned actions | S-M | Low |
