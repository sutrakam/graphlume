# W6: SCIP and indexer setup / execution Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:**
- Install, verify and run the SCIP indexers without trusting the npm registry's dependency resolution.
- Never write into the user's tree.
- Never run an untrusted build against the real checkout.
- Make each project's compiler proof visible as soon as that project is imported.

All of this ships in v1.1.0. Each user-visible phase sits behind a config key that defaults to the old behaviour (README M18).

**Architecture:** The work is in `internal/indexer` (provisioning, toolchain probes, command building) and `internal/download` (verified fetch, plus a new hardened extractor in `internal/archive`). It also touches:
- `internal/pipeline` (the compiler pass and its proof);
- `internal/registry` (scoped proof SQL);
- `internal/resolve/gotypes` (export-data cache);
- `internal/cli` (`indexers list|fix|bundle|install --from`, `doctor`).

Each change is a small, separately testable unit. The two pieces with a correctness risk each ship behind an equivalence test that compares the new path with the old one on the same fixture:
- streamed proof;
- the go/types cache.

**Tech Stack:** Go 1.26 (toolchain go1.26.11), pure Go with `CGO_ENABLED=0`, and modernc.org/sqlite v1.56.0 (JSON1 built in). Packages used:
- `os.Root` (Go ≥1.25: `MkdirAll`, `OpenFile`);
- `golang.org/x/tools/go/gcexportdata`: x/tools v0.52.0 is already in the module graph and in go.sum, but not yet a direct `require` in go.mod. Task 19 promotes it, with no new download;
- `archive/tar`, `archive/zip`, `compress/gzip`, `crypto/sha512`.

Commit rules for every task:
- Commit with `git commit -m "<area>: <what changed for the user>"`.
- No `Co-Authored-By` and no AI attribution.
- Author is the repo default (Satyendra Singh <hi@satyendra.dev>).
- Never push, tag or release.

---

## Corrections to the review

1. **goEnv's location.** The review cites `internal/indexer/provision.go:24-29` for the variables that disable checksums. They are in `goEnv` at `internal/indexer/runner.go:481-492`, which clears `GOFLAGS, GOPRIVATE, GONOSUMDB, GONOSUMCHECK, GOINSECURE` and sets `GOSUMDB=sum.golang.org`. Task 2 adds a regression test there and does not move the code.
2. **No archive extractor to reuse.** `internal/download` has none: `download.go` only fetches and verifies. `internal/dx/snapshot.go:227 ExtractSnapshot` extracts a fixed allowlist of names and cannot be reused for npm tarballs or Node archives. Task 3 writes a new hardened extractor, `internal/archive`, built on `os.Root`.
3. **The 12.8 s is not a cache baseline.** The review cites 12.8 s at `internal/pipeline/incremental.go:503-506` as the baseline for the go/types cache. That figure was a spurious whole-module check, triggered when a non-Go file changed, and it has since been fixed (commit `47d53ce` and the uncommitted `incremental_slices.go` work). Task 18 measures first, and Task 19 is gated on that measurement.
4. **The marker-and-sweep already exists.** The staging ledger is written by `writeStagingLedger` and replayed by `recoverStaged` (`internal/pipeline/staging.go`), and `compilerindex.go:233` calls it on every pass. Only a sweep that runs *outside* a compiler pass is new: `doctor` and `indexers fix` call it (Task 11).
5. **Scoped proof is not monotone.** Per-project "ruled out" verdicts are not stable as more projects are imported:
   - `Proof.own` grows with every import: `cover()` adds `f.Packages` at `internal/resolve/scipimport/proof.go:167-172`;
   - `ruledOut` returns "none" as soon as a package is in `own` (`proof.go:506-524`).

   So a ruled-out mark written after project 1 can be wrong after project 2. Streaming therefore writes per project only these:
   - coverage: `ClearCompilerProofIn` + `RecordCompilerCoverage`;
   - per-line contradicted-call withdrawal and file-caller pruning, scoped to that project's files (`WithdrawContradictedCallsIn`, `PruneFileCallersIn`).

   Ruled-out marks, installed-copy marks and `Proof.withdraw` still run only in the final whole-run `Apply` (Task 16, Task 17). Withdrawal scoped to a line can run early because it needs a compiler edge on that same line. Edges from later projects do not change that line unless a later project covers the same file, and files covered by more than one project are deferred.
6. **A Vue shadow outside the project is not viable.** The review proposes `.graphlume/shadow` outside the project for Vue mirrors (V1). `internal/resolve/scip/paths.go:285-288` (`cleanDocumentPath`) rejects any document path that starts with `../`, and the TypeScript program's documents are made relative to `--cwd` = the project dir. So the shadow must sit **inside** the project: `<projectDir>/.graphlume/shadow/…` (V2, Task 12), with `rootDirs` in a stand-in tsconfig. `cleanDocumentPath` then maps `.graphlume/shadow/<rel>.vue.ts` back to `<rel>.vue`.
7. **An offline JVM run needs a warmed JDK cache.** The review's "offline JVM run" (`--network=none` + `MAVEN_ARGS=-o`) misses that the scip-java v0.14.1 image entrypoint runs `coursier java --jvm 21,17`, which downloads a JDK the first time (`bin/scip-java-docker-script.sh` at tag v0.14.1). An offline run therefore needs a warmed home cache, not only a warmed `~/.m2`. Task 14 requires a `.graphlume-warmed` marker written by one successful online run. Whether `COURSIER_MODE=offline` also works is [unverified]; it is not relied on.
8. **Named volumes are root-owned.** Docker named volumes are created root-owned, and the scip-java run uses `-u uid:gid`, so a named volume for the Maven/Gradle cache would not be writable. Task 13 uses a host bind directory at `os.UserCacheDir()/graphlume/jvm-home` instead.
9. **`--json` already exists.** `indexers list --json` already prints the plan through `emitJSON(out, plan)` (`internal/cli/indexers.go`). Task 21 adds `rows` *beside* the existing keys by embedding `indexer.Plan` in a wrapper struct, so current JSON consumers keep working.
10. **M18 and the default.** The review asks for `npm_install` to default to native. That contradicts README M18 ("off for one release"). Here every new install/run path defaults to the old behaviour in v1.1.0, with two exceptions:
    - the Node version advisory: text only;
    - the out-of-tree inferred tsconfig. Task 10 proves it gives the same index while no longer writing `tsconfig.json` into the user's project.

## Upstream facts verified (2026-12-02)

| Fact | Source checked | Value |
|---|---|---|
| scip-typescript 0.3.14 integrity / deps / bin | registry.npmjs.org/@sourcegraph/scip-typescript/0.3.14 | `sha512-hsT18RFTZaVVKWnWbkn6DJinQ6Ka0Qf2c2vNZpNiu/RG9qAnJZVQ7Q+UxEIi+W3lFD7KwQuxD2z7ATcu2oHxDQ==`; deps `commander ^12.1.0`, `google-protobuf ^3.21.4`, `progress ^2.0.3`, `typescript ^5.6.2`; bin `dist/src/main.js`; no install scripts |
| scip-python 0.6.8 | registry.npmjs.org/@sourcegraph/scip-python/0.6.8 | `sha512-sSQASCJ022nX6tygIxxK4prCNjWBw/fhXkk8kc60BRdS37ECAFtTU3pGXTf7rOb6JCoc+bhB6EtLnrHR3wZfbw==`; bin `index.js`; no dependencies (bundled); no install scripts |
| commander 12.1.0 (MIT) | registry | `sha512-Vw8qHK3bZM9y/P10u3Vib8o/DdkvA2OtPtZvD871QKjy74Wj1WSKFILMPRPSdUSx5RFK1arlJzEtA4PkFgnbuA==` |
| progress 2.0.3 (MIT) | registry | `sha512-7PiHtLll5LdnKIMw100I+8xJXR5gW2QwWYkT6iJva0bXitZKa/XMrSbdmg3r2Xnaidz9Qumd0VPaMrZlF9V9sA==` |
| google-protobuf 3.21.4 (BSD-3-Clause AND Apache-2.0) | registry | `sha512-MnG7N936zcKTco4Jd2PX2U96Kf9PxygAPKBug+74LHzmHXmceN16MmRcdgZv+DGef/S9YvQAfRsNCn4cjf9yyQ==` |
| typescript 5.9.3 (Apache-2.0) | registry | `sha512-jl1vZzPDinLr9eUt3J/t7V6FgNEw9QjvBPdysz9KfQDD41fQrC2Y4vKQdiaUpFT4bXlb1RHhLpp8wtm6M5TgSw==` (already pinned by sha256 `10e108c9…87a1d3` for svelte2tsx) |
| Tarball URL pattern | registry | `https://registry.npmjs.org/<name>/-/<basename>-<version>.tgz` (scoped name keeps the scope in the path, the basename drops it) |
| Node v24.22.3 "Krypton" LTS (2026-11-10, >14 days old) | nodejs.org/dist/v24.22.3/SHASUMS256.txt (the `.asc` signature was **not** GPG-verified, see Task 8) | darwin-arm64.tar.gz `ff6e17d4874b76d272212b908cc020d6e815fba5a6c7eaaa06add725840307fd`; darwin-x64.tar.gz `977614af0504c81045e7fd85596dbca0e5f951b96681516dadafedcca8c447f7`; linux-arm64.tar.gz `261af2af250dfd7e9f25cf151d1b2713a0adf8f10a9ad116c4947f68627affe8`; linux-x64.tar.gz `061ec3e3062115705b56b51fa9cc330ab50d34b6969387d4e4b1a50c6809acc2`; win-arm64.zip `b3cc74a295b39d4f273271e96f58c06dd2b35757ca12abec64c7d0598b434f14`; win-x64.zip `e612af99f626ab415ea225af6bce5c971feb448cb5cae250bb1c3fa50c5f7d9f` |
| Node lines | nodejs.org/dist/index.json | 26.x "Lithium" LTS (v26.14.0), 24.x "Krypton", 22.x "Jod" (v22.23.5), 20.x "Iron" (v20.20.2) |
| scip-java v0.14.1 | github.com/sourcegraph/scip-java tag v0.14.1 (commit 7cfa63d5) | `index --targetroot <dir>`, `--cleanup/--no-cleanup`. Gradle: `gradle --no-daemon --init-script … -Dscip.targetroot=… <args after -->`, so `--offline` reaches gradle. Image: eclipse-temurin:25, Maven 3.10.0, Gradle 9.8.2, `WORKDIR /sources`, `JAVA_TOOL_OPTIONS` sets the trustStore |
| Maven `MAVEN_ARGS` | maven.apache.org/configure.html | honoured from Maven 3.9.0; the image's 3.10.0 qualifies |
| Podman `:O` volume | docs.podman.io podman-run `--volume` | overlay mount, writes discarded on exit, source must not change while mounted |
| scip-typescript `--infer-tsconfig` | scip-typescript 0.3.14 `dist/src/inferTsconfig.js`, `main.js:132-142` | writes `tsconfig.json` **into the project dir**: `{}` if any .ts/.tsx is found in the first 1000 entries (node_modules not skipped), else `{"compilerOptions":{"allowJs":true}}` |
| Licences | GitHub API `license.spdx_id` | scip-java, scip-ruby, scip-dotnet, scip-typescript, scip-go: Apache-2.0; scip-python: NOASSERTION (repo LICENSE is Apache-2.0 text); node: NOASSERTION (MIT-style LICENSE file shipped in the archive) |

## Config keys added (Task 1)

All of these are **user config only** (`accuracy.indexers.*` in `UserConfigPath()`), like `mount_local_artifacts`. A repository's `.graphlume.yml` cannot set them.

| YAML key | Config field | Values | v1.1.0 default | Used by |
|---|---|---|---|---|
| `npm_install` | `IndexerNPMInstall` | `npm`, `native`, `npm-ci` | `npm` | Task 6 |
| `managed_node` | `IndexerManagedNode` | bool | `false` | Task 8 |
| `container_workcopy` | `IndexerContainerWorkcopy` | bool | `false` | Task 13 |
| `java_offline` | `IndexerJavaOffline` | bool | `false` | Task 14 |
| `vue_mirrors` | `IndexerVueMirrors` | `beside`, `shadow` | `beside` | Task 12 |
| `streaming_proof` | `IndexerStreamingProof` | bool | `false` | Task 17 |

`GRAPHLUME_GOTYPES_CACHE=1` (env, Task 19) and `GRAPHLUME_CA_FILE` (env, Task 2) are environment variables, not config keys. The first is an experiment switch. The second is machine trust that has to work before any config is read.

## File map

| File | Status | Responsibility | Tasks |
|---|---|---|---|
| `internal/config/config.go`, `config_test.go` | modify | six new user-only keys, defaults, validation | 1 |
| `internal/indexer/orchestrate.go` | modify | copy new keys into Plan / Provisioner / Executor; Node preflight; managed Node in Toolchain | 1, 7, 8 |
| `internal/indexer/provision.go` | modify | channel switch to native/npm-ci; standalone into toolchains dir | 1, 4, 6 |
| `internal/indexer/run.go` | modify | Executor fields; inferred tsconfig out of tree; Java work copy, hardening, targetroot, jvm-home, offline | 1, 10, 13, 14 |
| `internal/indexer/runner.go`, `runner_test.go` | modify | LookPath through toolchains; goEnv regression test; CA env for children | 2, 4 |
| `internal/download/download.go`, `download_test.go` | modify | SHA-512 SRI, `GRAPHLUME_CA_FILE`, `ChildEnv`, `ProxyReport` | 2 |
| `internal/archive/extract.go`, `extract_test.go` | create | hardened tar.gz / zip extraction into an `os.Root` | 3 |
| `internal/indexer/toolchains.go`, `toolchains_test.go` | create | `ToolchainsDir`, `ToolchainDir`, legacy migration | 4 |
| `internal/indexer/npmmanifest.go`, `npmmanifest_test.go` | create | embedded pinned npm closure | 5 |
| `scripts/indexers/npm-manifest/main.go` | create | regenerates the manifest from the registry (maintainer tool) | 5 |
| `internal/indexer/npmnative.go`, `npmnative_test.go` | create | native install + launcher + npm-ci fallback | 6 |
| `internal/indexer/node.go`, `node_test.go` | create | Node version parse, preflight, managed Node pins and install | 7, 8 |
| `internal/pipeline/compilerindex.go` | modify | Node version in cache key/sidecar; Vue shadow switch; streaming loop; build-config key | 7, 12, 17, 20 |
| `internal/cli/commands.go` (doctor) | modify | proxy/CA check; staged-files check | 9, 11 |
| `internal/indexer/inferred.go`, `inferred_test.go` | create | out-of-tree inferred tsconfig | 10 |
| `internal/pipeline/staging.go`, `staging_test.go` | modify | exported `SweepStaged` | 11 |
| `internal/pipeline/compilerindex_vue.go`, `vueshadow_test.go` | modify/create | Vue shadow tree + stand-in tsconfig | 12 |
| `internal/resolve/scip/paths.go`, `paths_test.go` | modify | map `.graphlume/shadow/` back | 12 |
| `internal/indexer/workcopy.go`, `workcopy_test.go` | create | disposable copy of the repo for container builds | 13 |
| `internal/indexer/java.go`, `java_args_test.go` | modify | `javaArgsWith` (targetroot, offline) | 13, 14 |
| `internal/registry/compilerproof.go`, `contradicted.go`, `filecaller.go`, `scoped_test.go` | modify/create | `ClearCompilerProofIn`, `WithdrawContradictedCallsIn`, `PruneFileCallersIn` | 15 |
| `internal/resolve/scipimport/proof.go`, `proof_scoped_test.go` | modify/create | `ApplyScoped`, `Covered`, `Uncover` | 16 |
| `internal/pipeline/compilerstream_proof.go`, `streamproof_test.go` | create | per-project proof loop + streamed==batch gate | 17 |
| `internal/resolve/gotypes/loader.go`, `result.go`, `exportcache.go`, `exportcache_test.go` | modify/create | phase timers; export-data cache | 18, 19 |
| `scripts/bench/gotypestrace/main.go` | create | measurement harness | 18 |
| `internal/pipeline/compilerpull.go`, `compilerpull_test.go` | modify | pulled proof keyed on build config | 20 |
| `internal/cli/indexers.go`, `indexers_test.go` | modify | list columns, `--strict`, `fix --safe`, `bundle`, `install --from` | 21, 23, 24 |
| `internal/indexer/rustup.go`, `rustup_test.go` | create | `rustup which rust-analyzer` discovery | 22 |
| `internal/indexer/fix.go`, `fix_test.go` | create | the safe-fix allowlist | 23 |
| `internal/indexer/bundle.go`, `bundle_test.go` | create | air-gap pack writer / installer | 24 |
| `.github/workflows/weekly.yml` | modify | Windows indexer job (dispatch-only) | 25 |

## Dependency order

```
1 ─┬─ 6, 8, 12, 13, 14, 17 (read the new keys)
2 ─┼─ 6, 8, 9 (SHA-512, CA, ChildEnv)
3 ─┼─ 6, 8, 24 (extractor)
4 ─┴─ 6, 8, 22, 23, 24 (toolchains dir)
5 ── 6 ── 24
7 ── 8
10 ── 11
15 ── 16 ── 17   (17 also: W0 Task "oracle", W4 Task "ticketed hand-off")
18 ── 19
13 ── 14
20, 21, 22, 25 independent (21 before 23; 23 needs 4, 11, 19)
```

Safe serial order: 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 18, 19, 20, 21, 22, 23, 24, 25, 17.

---

### Task 1: Config keys and their plumbing into Plan, Provisioner and Executor

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/config/config.go:318-372` (UserConfig.Accuracy.Indexers);
  - `internal/config/config.go:596-622` (Config indexer fields);
  - `internal/config/config.go:698-733` (Defaults);
  - `internal/config/config.go:1010-1062` (applyUser);
  - `internal/config/config.go:1148-1200` (Validate);
  - `internal/indexer/orchestrate.go:155-210, 345-412, 772-806`.
- Do not touch: `internal/cli/*`, `internal/pipeline/incremental*.go`, `internal/pipeline/reresolve.go`. Other people have uncommitted work in those files.
- Done when: `go test -race ./internal/config/... ./internal/indexer/...` passes and `go vet ./...` is clean.

**Files:**
- Modify: `internal/config/config.go`
- Modify: `internal/config/config_test.go`
- Modify: `internal/indexer/orchestrate.go`
- Modify: `internal/indexer/provision.go` (Provisioner struct only)
- Modify: `internal/indexer/run.go` (Executor struct only)

- [ ] **Step 1: Write the failing test.** Append to `internal/config/config_test.go`:

```go
// The W6 keys default to the pre-1.1 behaviour (README M18) and only user
// config can change them.
func TestW6IndexerKeysDefaultOffAndAreUserOnly(t *testing.T) {
	d := Defaults()
	if d.IndexerNPMInstall != NPMInstallNPM || d.IndexerManagedNode || d.IndexerContainerWorkcopy ||
		d.IndexerJavaOffline || d.IndexerVueMirrors != VueMirrorsBeside || d.IndexerStreamingProof {
		t.Fatalf("defaults changed behaviour: %+v", d)
	}

	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	writeFile(t, filepath.Join(home, "config.yml"), `
accuracy:
  indexers:
    npm_install: native
    managed_node: true
    container_workcopy: true
    java_offline: true
    vue_mirrors: shadow
    streaming_proof: true
`)
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.IndexerNPMInstall != NPMInstallNative || !cfg.IndexerManagedNode || !cfg.IndexerContainerWorkcopy ||
		!cfg.IndexerJavaOffline || cfg.IndexerVueMirrors != VueMirrorsShadow || !cfg.IndexerStreamingProof {
		t.Fatalf("user config not applied: %+v", cfg)
	}

	repo := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	writeFile(t, filepath.Join(repo, RepoConfigName), `
accuracy:
  indexers:
    npm_install: native
    managed_node: true
    container_workcopy: true
`)
	cfg, err = Load(repo)
	if err == nil && (cfg.IndexerNPMInstall != NPMInstallNPM || cfg.IndexerManagedNode || cfg.IndexerContainerWorkcopy) {
		t.Fatal("SECURITY: repo config changed how indexers are installed or run")
	}
}

func TestW6IndexerKeysValidate(t *testing.T) {
	c := Defaults()
	c.IndexerNPMInstall = "yarn"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "npm_install") {
		t.Fatalf("npm_install: yarn accepted: %v", err)
	}
	c = Defaults()
	c.IndexerVueMirrors = "elsewhere"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "vue_mirrors") {
		t.Fatalf("vue_mirrors: elsewhere accepted: %v", err)
	}
}
```

- [ ] **Step 2: Run it and confirm it fails.**

Run: `go test ./internal/config/ -run 'TestW6' -count=1`
Expected: FAIL to build. The errors read `undefined: NPMInstallNPM`, `d.IndexerNPMInstall undefined`, and so on.

- [ ] **Step 3: Add the keys.** In `internal/config/config.go`:

(a) Add the constants after the `ProvisionPolicy` block (after the `Valid()` that ends near line 90):

```go
// How GraphLume installs its npm-distributed indexers
// (accuracy.indexers.npm_install).
const (
	// NPMInstallNPM runs `npm install --global --prefix ~/.graphlume/npm`
	// over tarballs GraphLume verified: the 1.0 behaviour and the 1.1
	// default. npm resolves the dependencies.
	NPMInstallNPM = "npm"
	// NPMInstallNative fetches every package of the closure from an
	// embedded manifest, checks each SHA-512, and unpacks it with no npm.
	NPMInstallNative = "native"
	// NPMInstallNPMCI writes the embedded closure as a package-lock.json and
	// runs `npm ci --ignore-scripts`, so npm installs exactly that closure.
	NPMInstallNPMCI = "npm-ci"
)

// Where Vue single-file-component mirrors are written
// (accuracy.indexers.vue_mirrors).
const (
	VueMirrorsBeside = "beside" // <file>.vue.ts next to the component (1.0)
	VueMirrorsShadow = "shadow" // <project>/.graphlume/shadow/<rel>.vue.ts
)
```

(b) In `UserConfig.Accuracy.Indexers`, directly after `MountLocalArtifacts bool \`yaml:"mount_local_artifacts"\``, add:

```go
			// NPMInstall is how npm-distributed indexers are installed:
			// npm (default), native or npm-ci. USER CONFIG ONLY.
			NPMInstall string `yaml:"npm_install"`
			// ManagedNode lets GraphLume download a pinned, SHA-256-checked
			// Node for the indexers when none is usable. USER CONFIG ONLY.
			ManagedNode bool `yaml:"managed_node"`
			// ContainerWorkcopy runs a containerised build on a disposable
			// copy of the repository instead of the checkout. USER CONFIG ONLY.
			ContainerWorkcopy bool `yaml:"container_workcopy"`
			// JavaOffline runs the containerised Java build with no network,
			// from a cache a previous online run warmed. USER CONFIG ONLY.
			JavaOffline bool `yaml:"java_offline"`
			// VueMirrors is where .vue mirrors are written: beside or shadow.
			VueMirrors string `yaml:"vue_mirrors"`
			// StreamingProof applies each project's compiler proof as soon as
			// that project is imported, instead of after the last one.
			StreamingProof bool `yaml:"streaming_proof"`
```

(c) In `type Config`, directly after `IndexerNodeHeapMB          int`, add:

```go
	// W6 keys; see UserConfig.Accuracy.Indexers. User config only.
	IndexerNPMInstall        string
	IndexerManagedNode       bool
	IndexerContainerWorkcopy bool
	IndexerJavaOffline       bool
	IndexerVueMirrors        string
	IndexerStreamingProof    bool
```

(d) In `Defaults()` (line 698), inside the returned literal, add:

```go
		IndexerNPMInstall: NPMInstallNPM,
		IndexerVueMirrors: VueMirrorsBeside,
```

(e) In `applyUser` (line 1010), directly after the `NodeHeapMB` block (`cfg.IndexerNodeHeapMB = ...` closes at about line 1055), add:

```go
	if v := strings.TrimSpace(uc.Accuracy.Indexers.NPMInstall); v != "" {
		cfg.IndexerNPMInstall = v
	}
	if v := strings.TrimSpace(uc.Accuracy.Indexers.VueMirrors); v != "" {
		cfg.IndexerVueMirrors = v
	}
	cfg.IndexerManagedNode = uc.Accuracy.Indexers.ManagedNode
	cfg.IndexerContainerWorkcopy = uc.Accuracy.Indexers.ContainerWorkcopy
	cfg.IndexerJavaOffline = uc.Accuracy.Indexers.JavaOffline
	cfg.IndexerStreamingProof = uc.Accuracy.Indexers.StreamingProof
```

(f) In `Validate()`, directly after the `IndexerRunner` check (line 1176), add:

```go
	switch c.IndexerNPMInstall {
	case "", NPMInstallNPM, NPMInstallNative, NPMInstallNPMCI:
	default:
		return fmt.Errorf("accuracy.indexers.npm_install %q: want npm, native or npm-ci", c.IndexerNPMInstall)
	}
	switch c.IndexerVueMirrors {
	case "", VueMirrorsBeside, VueMirrorsShadow:
	default:
		return fmt.Errorf("accuracy.indexers.vue_mirrors %q: want beside or shadow", c.IndexerVueMirrors)
	}
```

Check that `RepoConfig` (read by `loadRepoConfig`, line 883) does not get these fields: grep `type RepoConfig` and confirm it has no `Indexers` field of the `UserConfig` type. If it embeds the same struct, the repo-only assertion in the test catches it. In that case, clear the six fields in the repo-apply function in the same way `MountLocalArtifacts` is ignored there.

- [ ] **Step 4: Plumb the keys into the indexer package.**

In `internal/indexer/orchestrate.go`, `type Plan struct` (lines 155-210), add after `MountLocalArtifacts`:

```go
	// W6 keys copied from config (user config only).
	NPMInstall        string
	ManagedNode       bool
	ContainerWorkcopy bool
	JavaOffline       bool
```

In `NewPlanWith`, in the `plan := Plan{...}` literal (lines 353-365), add:

```go
		NPMInstall:          cfg.IndexerNPMInstall,
		ManagedNode:         cfg.IndexerManagedNode,
		ContainerWorkcopy:   cfg.IndexerContainerWorkcopy,
		JavaOffline:         cfg.IndexerJavaOffline,
```

In the planning `prov := &Provisioner{...}` (line 400), add `NPMInstall: cfg.IndexerNPMInstall, ManagedNode: cfg.IndexerManagedNode,`.

In `Execute`'s `prov := &Provisioner{...}` (line 775), add `NPMInstall: plan.NPMInstall, ManagedNode: plan.ManagedNode,`.

In `Execute`'s `exec := &Executor{...}` (line 790), add `ContainerWorkcopy: plan.ContainerWorkcopy, JavaOffline: plan.JavaOffline,`.

In `internal/indexer/provision.go`, `type Provisioner struct`, add:

```go
	// NPMInstall is config accuracy.indexers.npm_install: "", "npm",
	// "native" or "npm-ci". Empty means npm.
	NPMInstall string
	// ManagedNode is config accuracy.indexers.managed_node.
	ManagedNode bool
```

In `internal/indexer/run.go`, `type Executor struct`, add:

```go
	// ContainerWorkcopy is config accuracy.indexers.container_workcopy.
	ContainerWorkcopy bool
	// JavaOffline is config accuracy.indexers.java_offline.
	JavaOffline bool
```

- [ ] **Step 5: Run the test and confirm it passes.**

Run: `go test ./internal/config/ -run 'TestW6' -count=1 -v`
Expected: `--- PASS: TestW6IndexerKeysDefaultOffAndAreUserOnly` and `--- PASS: TestW6IndexerKeysValidate`, then `ok`.

- [ ] **Step 6: Run the package checks.**

Run: `go build ./... && go vet ./... && go test -race ./internal/config/... ./internal/indexer/...`
Expected: every package `ok`.

- [ ] **Step 7: Commit.**

```bash
git add internal/config/config.go internal/config/config_test.go internal/indexer/orchestrate.go internal/indexer/provision.go internal/indexer/run.go
git commit -m "config: six user-only indexer keys, each off by default, for the 1.1 install and run changes"
```

---

### Task 2: Downloads take a SHA-512, honour GRAPHLUME_CA_FILE, and hand the CA to child processes

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/download/download.go:58-75` (Request);
  - `internal/download/download.go:111-215` (Verified);
  - `internal/download/download_test.go:1-60`;
  - `internal/indexer/runner.go:425-495` (envWith, goEnv).
- Do not touch: `internal/indexer/provision.go`.
- Done when: `go test -race ./internal/download/... ./internal/indexer/ -run 'TestGoEnv'` passes.

**Files:**
- Modify: `internal/download/download.go`
- Create: `internal/download/trust.go`
- Create: `internal/download/trust_test.go`
- Modify: `internal/download/download_test.go`
- Modify: `internal/indexer/runner_test.go`

- [ ] **Step 1: Write the failing tests.** Append to `internal/download/download_test.go`:

```go
func sri512(b []byte) string {
	h := sha512.Sum512(b)
	return "sha512-" + base64.StdEncoding.EncodeToString(h[:])
}

func TestVerifiedAcceptsSHA512Alone(t *testing.T) {
	body := []byte("tarball bytes")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer ts.Close()
	dest := filepath.Join(t.TempDir(), "f")
	if err := Verified(context.Background(), Request{URL: ts.URL, SHA512: sri512(body), Dest: dest, What: "f"}); err != nil {
		t.Fatalf("Verified: %v", err)
	}
	bad := filepath.Join(t.TempDir(), "g")
	err := Verified(context.Background(), Request{URL: ts.URL, SHA512: sri512([]byte("other")), Dest: bad, What: "g"})
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("err = %v, want ErrChecksumMismatch", err)
	}
	if _, statErr := os.Stat(bad); !os.IsNotExist(statErr) {
		t.Fatal("mismatched file left on disk")
	}
}

func TestVerifiedRefusesWithNoDigest(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("x")) }))
	defer ts.Close()
	err := Verified(context.Background(), Request{URL: ts.URL, Dest: filepath.Join(t.TempDir(), "f"), What: "f"})
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("err = %v, want ErrChecksumMismatch for an unpinned download", err)
	}
}

func TestVerifiedChecksBothDigestsWhenBothPinned(t *testing.T) {
	body := []byte("both")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer ts.Close()
	err := Verified(context.Background(), Request{URL: ts.URL, SHA256: digest(body), SHA512: sri512([]byte("not it")),
		Dest: filepath.Join(t.TempDir(), "f"), What: "f"})
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("a wrong SHA-512 was ignored because the SHA-256 matched: %v", err)
	}
}
```

Add `"crypto/sha512"` and `"encoding/base64"` to that file's imports if they are not already there.

Create `internal/download/trust_test.go`:

```go
package download

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func writeTestCA(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "graphlume test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRootCAsAddsGraphlumeCAFile(t *testing.T) {
	t.Setenv(CAFileEnv, writeTestCA(t))
	pool, src, err := RootCAs()
	if err != nil || pool == nil {
		t.Fatalf("RootCAs: %v", err)
	}
	if !strings.Contains(src, "GRAPHLUME_CA_FILE") {
		t.Fatalf("source = %q, want it to name GRAPHLUME_CA_FILE", src)
	}
}

func TestRootCAsRefusesUnreadableOrEmptyFile(t *testing.T) {
	t.Setenv(CAFileEnv, filepath.Join(t.TempDir(), "missing.pem"))
	if _, _, err := RootCAs(); err == nil {
		t.Fatal("a missing CA file was accepted silently")
	}
	empty := filepath.Join(t.TempDir(), "empty.pem")
	_ = os.WriteFile(empty, []byte("not a cert"), 0o600)
	t.Setenv(CAFileEnv, empty)
	if _, _, err := RootCAs(); err == nil {
		t.Fatal("a file with no certificate was accepted")
	}
}

func TestChildEnvExportsCAToNodeOnlyWhenUnset(t *testing.T) {
	ca := writeTestCA(t)
	t.Setenv(CAFileEnv, ca)
	env := ChildEnv([]string{"PATH=/bin"})
	if !slices.Contains(env, "NODE_EXTRA_CA_CERTS="+ca) {
		t.Fatalf("NODE_EXTRA_CA_CERTS not exported: %v", env)
	}
	env = ChildEnv([]string{"PATH=/bin", "NODE_EXTRA_CA_CERTS=/mine.pem"})
	if !slices.Contains(env, "NODE_EXTRA_CA_CERTS=/mine.pem") || slices.Contains(env, "NODE_EXTRA_CA_CERTS="+ca) {
		t.Fatalf("user's NODE_EXTRA_CA_CERTS overridden: %v", env)
	}
}

func TestProxyReportNamesEffectiveProxyWithoutCredentials(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://user:secret@proxy.example:3128")
	t.Setenv("NO_PROXY", "")
	r := ProxyReport("https://registry.npmjs.org/")
	if !strings.Contains(r, "proxy.example:3128") || strings.Contains(r, "secret") {
		t.Fatalf("report = %q", r)
	}
}
```

Append to `internal/indexer/runner_test.go`:

```go
// The checksum database must stay on for every go command GraphLume runs,
// whatever the user's environment says. See goEnv (runner.go).
func TestGoEnvRefusesChecksumDisablingVariables(t *testing.T) {
	for _, kv := range []string{"GOFLAGS=-insecure", "GOPRIVATE=*", "GONOSUMDB=*", "GONOSUMCHECK=1", "GOINSECURE=*", "GOSUMDB=off"} {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	env := goEnv()
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "GOFLAGS", "GOPRIVATE", "GONOSUMDB", "GONOSUMCHECK", "GOINSECURE":
			t.Errorf("%s survived goEnv: %q", k, kv)
		case "GOSUMDB":
			if kv != "GOSUMDB=sum.golang.org" {
				t.Errorf("GOSUMDB = %q", kv)
			}
		}
	}
}
```

Before you run it, read `goEnv`'s signature at runner.go:481. If it takes `extra ...string`, the call `goEnv()` is correct. Otherwise adapt the call to the real signature and leave the assertions unchanged.

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/download/ -count=1 -run 'SHA512|NoDigest|BothDigests|RootCAs|ChildEnv|ProxyReport'`
Expected: FAIL to build. The errors are `unknown field SHA512 in struct literal`, `undefined: CAFileEnv`, `undefined: RootCAs`, `undefined: ChildEnv` and `undefined: ProxyReport`.

Run: `go test ./internal/indexer/ -count=1 -run TestGoEnvRefuses`
Expected: PASS. This is a regression guard for behaviour that already exists, so it passes now.

- [ ] **Step 3: Implement it.**

(a) In `download.go`, `type Request struct`, add after `SHA256 string`:

```go
	// SHA512 is an npm-style Subresource Integrity string, "sha512-<base64>".
	// At least one of SHA256 and SHA512 must be set; when both are, both
	// must match.
	SHA512 string
```

(b) In `Verified`, directly after the restrictions check and before `if !AllowedURL(r.URL)`, add:

```go
	if strings.TrimSpace(r.SHA256) == "" && strings.TrimSpace(r.SHA512) == "" {
		return errs.Wrap(errs.KindInvalid, op, fmt.Errorf("%w: %s has no pinned digest", ErrChecksumMismatch, r.What))
	}
```

(c) In the `http.Transport` literal (line 134), add `TLSClientConfig: tlsConfig(),`. Then, after the client literal, add:

```go
	if _, _, caErr := RootCAs(); caErr != nil {
		return errs.Wrap(errs.KindInvalid, op, caErr)
	}
```

(d) Replace the block from `observed, err := SHA256File(r.Dest)` through its `return errs.Wrap(errs.KindCorrupt, ...)` (lines ~203-211) with:

```go
	if strings.TrimSpace(r.SHA256) != "" {
		observed, err := SHA256File(r.Dest)
		if err != nil {
			_ = os.Remove(r.Dest)
			return errs.Wrap(errs.KindInternal, op, err)
		}
		if !EqualHex(observed, r.SHA256) {
			_ = os.Remove(r.Dest)
			return errs.Wrap(errs.KindCorrupt, op, fmt.Errorf("%w: %s has sha256 %s, pinned %s", ErrChecksumMismatch, r.What, observed, r.SHA256))
		}
	}
	if strings.TrimSpace(r.SHA512) != "" {
		observed, err := SRI512File(r.Dest)
		if err != nil {
			_ = os.Remove(r.Dest)
			return errs.Wrap(errs.KindInternal, op, err)
		}
		if observed != strings.TrimSpace(r.SHA512) {
			_ = os.Remove(r.Dest)
			return errs.Wrap(errs.KindCorrupt, op, fmt.Errorf("%w: %s has %s, pinned %s", ErrChecksumMismatch, r.What, observed, r.SHA512))
		}
	}
	return nil
```

(e) Add `SRI512File` below `SHA256File`, and add `"crypto/sha512"` and `"encoding/base64"` to the imports:

```go
// SRI512File returns the npm Subresource Integrity string of the file at path:
// "sha512-" followed by the standard base64 of its SHA-512.
func SRI512File(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // G304: callers pass files GraphLume wrote
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha512.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha512-" + base64.StdEncoding.EncodeToString(h.Sum(nil)), nil
}
```

(f) Create `internal/download/trust.go`:

```go
package download

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// CAFileEnv names a PEM file of extra root certificates GraphLume trusts for
// its own downloads, on top of the system pool: the certificate of a TLS
// inspecting proxy, say. Child Node processes are given it as
// NODE_EXTRA_CA_CERTS unless the user set that themselves.
const CAFileEnv = "GRAPHLUME_CA_FILE"

// RootCAs returns the pool a download trusts and a one-line description of
// where it came from. A GRAPHLUME_CA_FILE that cannot be read or holds no
// certificate is an error, never a silent fall back to the system pool: the
// user set it because the system pool does not work for them.
func RootCAs() (*x509.CertPool, string, error) {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	src := "system roots"
	file := strings.TrimSpace(os.Getenv(CAFileEnv))
	if file == "" {
		return pool, src, nil
	}
	b, err := os.ReadFile(file) //nolint:gosec // G304: the user named this file
	if err != nil {
		return nil, "", fmt.Errorf("%s=%s: %w", CAFileEnv, file, err)
	}
	if !pool.AppendCertsFromPEM(b) {
		return nil, "", fmt.Errorf("%s=%s holds no PEM certificate", CAFileEnv, file)
	}
	return pool, src + " + " + CAFileEnv + " (" + file + ")", nil
}

// tlsConfig is the TLS configuration every download uses. A broken
// GRAPHLUME_CA_FILE yields nil here; Verified reports the error itself.
func tlsConfig() *tls.Config {
	pool, _, err := RootCAs()
	if err != nil {
		return nil
	}
	return &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
}

// ChildEnv returns env with the trust GraphLume uses handed to a child Node
// process: NODE_EXTRA_CA_CERTS=$GRAPHLUME_CA_FILE when the user set the one
// and not the other. Nothing else is changed.
func ChildEnv(env []string) []string {
	file := strings.TrimSpace(os.Getenv(CAFileEnv))
	if file == "" {
		return env
	}
	for _, kv := range env {
		if strings.HasPrefix(kv, "NODE_EXTRA_CA_CERTS=") {
			return env
		}
	}
	return append(append([]string(nil), env...), "NODE_EXTRA_CA_CERTS="+file)
}

// ProxyReport says which proxy a request to target goes through, with any
// credentials removed: "direct" or the proxy's scheme://host:port.
func ProxyReport(target string) string {
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	u, err := http.ProxyFromEnvironment(req)
	if err != nil {
		return "invalid proxy setting: " + err.Error()
	}
	if u == nil {
		return "direct"
	}
	clean := url.URL{Scheme: u.Scheme, Host: u.Host}
	return clean.String()
}
```

`http.ProxyFromEnvironment` caches the environment once per process. The test sets `HTTPS_PROXY` before its first call, so the cache is filled after the variable is set. Do not call `ProxyReport` from any other test in this package.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/download/ -count=1 -run 'SHA512|NoDigest|BothDigests|RootCAs|ChildEnv|ProxyReport' -v`
Expected: all six tests PASS.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/download/... ./internal/indexer/...`
Expected: `ok`. If an existing download test built a `Request` with no digest, it now fails with `has no pinned digest`; give it `SHA256: digest(body)`.

- [ ] **Step 6: Commit.**

```bash
git add internal/download internal/indexer/runner_test.go
git commit -m "download: verify npm SHA-512 integrity, trust GRAPHLUME_CA_FILE and pass it to Node"
```

---

### Task 3: A hardened archive extractor

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/dx/snapshot.go:200-300` (the fixed-name extractor, shown for its style only);
  - the Go 1.26 `os.Root` docs (`go doc os.Root`).
- Do not touch: `internal/dx/*`.
- Done when: `go test -race ./internal/archive/...` passes.

**Files:**
- Create: `internal/archive/extract.go`
- Create: `internal/archive/extract_test.go`

- [ ] **Step 1: Write the failing test.** Create `internal/archive/extract_test.go`:

```go
package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type entry struct {
	name string
	body string
	typ  byte
	link string
	mode int64
}

func tgz(t *testing.T, es []entry) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range es {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		mode := e.mode
		if mode == 0 {
			mode = 0o644
		}
		h := &tar.Header{Name: e.name, Typeflag: typ, Mode: mode, Size: int64(len(e.body)), Linkname: e.link}
		if typ != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			_, _ = tw.Write([]byte(e.body))
		}
	}
	_ = tw.Close()
	_ = gz.Close()
	p := filepath.Join(t.TempDir(), "a.tgz")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func stripPackage(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, "package/")
	return rest, ok
}

func TestExtractTarGzStripsAndWrites(t *testing.T) {
	src := tgz(t, []entry{
		{name: "package/package.json", body: `{"name":"x"}`},
		{name: "package/dist/main.js", body: "console.log(1)", mode: 0o755},
	})
	dst := t.TempDir()
	got, err := ExtractTarGz(src, dst, Options{Select: stripPackage})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("extracted %v", got)
	}
	b, err := os.ReadFile(filepath.Join(dst, "dist", "main.js"))
	if err != nil || string(b) != "console.log(1)" {
		t.Fatalf("main.js = %q, %v", b, err)
	}
}

func TestExtractTarGzRefusesHostileEntries(t *testing.T) {
	for name, es := range map[string][]entry{
		"dotdot":   {{name: "package/../../evil", body: "x"}},
		"absolute": {{name: "/etc/evil", body: "x"}},
		"symlink":  {{name: "package/link", typ: tar.TypeSymlink, link: "/etc/passwd"}},
		"hardlink": {{name: "package/hl", typ: tar.TypeLink, link: "package/x"}},
		"device":   {{name: "package/dev", typ: tar.TypeChar}},
	} {
		t.Run(name, func(t *testing.T) {
			dst := t.TempDir()
			_, err := ExtractTarGz(tgz(t, es), dst, Options{Select: func(n string) (string, bool) { return n, true }})
			if err == nil {
				t.Fatal("hostile entry accepted")
			}
			ents, _ := os.ReadDir(dst)
			if len(ents) != 0 {
				t.Fatalf("partial output left: %v", ents)
			}
		})
	}
}

func TestExtractTarGzHonoursLimits(t *testing.T) {
	src := tgz(t, []entry{{name: "a", body: strings.Repeat("x", 100)}})
	if _, err := ExtractTarGz(src, t.TempDir(), Options{MaxFileBytes: 10}); err == nil {
		t.Fatal("over-size file accepted")
	}
	src = tgz(t, []entry{{name: "a", body: "1"}, {name: "b", body: "2"}, {name: "c", body: "3"}})
	if _, err := ExtractTarGz(src, t.TempDir(), Options{MaxEntries: 2}); err == nil {
		t.Fatal("too many entries accepted")
	}
}

func TestExtractTarGzSelectSkips(t *testing.T) {
	src := tgz(t, []entry{{name: "node-v24/bin/node", body: "ELF"}, {name: "node-v24/include/x.h", body: "h"}})
	dst := t.TempDir()
	got, err := ExtractTarGz(src, dst, Options{Select: func(n string) (string, bool) {
		if strings.HasSuffix(n, "/bin/node") {
			return "bin/node", true
		}
		return "", false
	}})
	if err != nil || len(got) != 1 || got[0] != "bin/node" {
		t.Fatalf("got %v, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dst, "include")); !os.IsNotExist(err) {
		t.Fatal("unselected entry written")
	}
}

func TestExtractZipRefusesDotDot(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("../evil.txt")
	_, _ = w.Write([]byte("x"))
	_ = zw.Close()
	p := filepath.Join(t.TempDir(), "a.zip")
	_ = os.WriteFile(p, buf.Bytes(), 0o600)
	if _, err := ExtractZip(p, t.TempDir(), Options{}); err == nil {
		t.Fatal("zip slip accepted")
	}
}

func TestExtractZipWrites(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("node-v24-win-x64/node.exe")
	_, _ = w.Write([]byte("MZ"))
	_ = zw.Close()
	p := filepath.Join(t.TempDir(), "a.zip")
	_ = os.WriteFile(p, buf.Bytes(), 0o600)
	dst := t.TempDir()
	got, err := ExtractZip(p, dst, Options{Select: func(n string) (string, bool) {
		return "bin/node.exe", strings.HasSuffix(n, "/node.exe")
	}})
	if err != nil || len(got) != 1 {
		t.Fatalf("got %v, %v", got, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "bin", "node.exe")); string(b) != "MZ" {
		t.Fatalf("node.exe = %q", b)
	}
}
```

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/archive/ -count=1`
Expected: FAIL, either `no non-test Go files` or the undefined `ExtractTarGz`, `ExtractZip` and `Options`.

- [ ] **Step 3: Implement it.** Create `internal/archive/extract.go`:

```go
// Package archive unpacks a verified archive into a directory GraphLume owns,
// refusing anything an archive could use to write elsewhere: absolute names,
// "..", symbolic and hard links, devices, and more entries or bytes than a
// pinned toolchain has. Every write goes through an os.Root, so a name that
// slips past the checks still cannot leave the directory.
//
// The archive must already have been verified against its pin. These checks
// are the second line, not the first.
package archive

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Options bounds and filters an extraction.
type Options struct {
	// Select maps an archive name (slash-separated, as stored) to the
	// slash-separated path to write it at under the destination, or reports
	// false to skip it. Nil keeps every name as it is.
	Select func(name string) (string, bool)
	// MaxEntries bounds the entries read (default 20000).
	MaxEntries int
	// MaxFileBytes bounds one file (default 256 MiB).
	MaxFileBytes int64
	// MaxTotalBytes bounds every file together (default 1 GiB).
	MaxTotalBytes int64
}

func (o Options) withDefaults() Options {
	if o.MaxEntries <= 0 {
		o.MaxEntries = 20000
	}
	if o.MaxFileBytes <= 0 {
		o.MaxFileBytes = 256 << 20
	}
	if o.MaxTotalBytes <= 0 {
		o.MaxTotalBytes = 1 << 30
	}
	if o.Select == nil {
		o.Select = func(n string) (string, bool) { return n, true }
	}
	return o
}

// ErrUnsafe is returned for an entry that could write outside the
// destination or create something other than a regular file.
var ErrUnsafe = errors.New("archive: unsafe entry")

// safeName returns name cleaned, or false when it is absolute, climbs out, or
// is otherwise not a plain relative path.
func safeName(name string) (string, bool) {
	n := strings.ReplaceAll(name, "\\", "/")
	if n == "" || strings.HasPrefix(n, "/") || strings.ContainsRune(n, 0) || (len(n) >= 2 && n[1] == ':') {
		return "", false
	}
	c := path.Clean(n)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", false
	}
	for _, part := range strings.Split(c, "/") {
		if part == ".." {
			return "", false
		}
	}
	return c, true
}

type writer struct {
	root    *os.Root
	opts    Options
	total   int64
	entries int
	written []string
}

func (w *writer) file(name string, mode fs.FileMode, r io.Reader) error {
	src, ok := safeName(name)
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnsafe, name)
	}
	dst, keep := w.opts.Select(src)
	if !keep {
		return nil
	}
	dst, ok = safeName(dst)
	if !ok {
		return fmt.Errorf("%w: select mapped %q to %q", ErrUnsafe, name, dst)
	}
	if dir := path.Dir(dst); dir != "." {
		if err := w.root.MkdirAll(filepath.FromSlash(dir), 0o750); err != nil {
			return err
		}
	}
	perm := fs.FileMode(0o644)
	if mode&0o111 != 0 {
		perm = 0o755
	}
	f, err := w.root.OpenFile(filepath.FromSlash(dst), os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, w.opts.MaxFileBytes+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if n > w.opts.MaxFileBytes {
		return fmt.Errorf("%w: %q is larger than %d bytes", ErrUnsafe, name, w.opts.MaxFileBytes)
	}
	w.total += n
	if w.total > w.opts.MaxTotalBytes {
		return fmt.Errorf("%w: archive expands past %d bytes", ErrUnsafe, w.opts.MaxTotalBytes)
	}
	w.written = append(w.written, dst)
	return nil
}

func (w *writer) count() error {
	w.entries++
	if w.entries > w.opts.MaxEntries {
		return fmt.Errorf("%w: more than %d entries", ErrUnsafe, w.opts.MaxEntries)
	}
	return nil
}

// cleanup removes what an extraction that failed part way wrote.
func (w *writer) cleanup(dest string) {
	for i := len(w.written) - 1; i >= 0; i-- {
		_ = w.root.Remove(filepath.FromSlash(w.written[i]))
	}
	_ = filepath.WalkDir(dest, func(p string, d fs.DirEntry, err error) error { return nil })
	pruneEmptyDirs(dest)
}

func pruneEmptyDirs(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if e.IsDir() {
			sub := filepath.Join(dir, e.Name())
			pruneEmptyDirs(sub)
			_ = os.Remove(sub) // only succeeds when empty
		}
	}
}

func open(dest string, opts Options) (*writer, error) {
	if err := os.MkdirAll(dest, 0o750); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return nil, err
	}
	return &writer{root: root, opts: opts.withDefaults()}, nil
}

// ExtractTarGz unpacks the gzip-compressed tar at src into dest and returns
// the destination paths written (slash-separated, relative to dest). On any
// error nothing it wrote is left behind.
func ExtractTarGz(src, dest string, opts Options) (written []string, err error) {
	f, err := os.Open(src) //nolint:gosec // G304: a verified archive GraphLume downloaded
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer func() { _ = gz.Close() }()
	w, err := open(dest, opts)
	if err != nil {
		return nil, err
	}
	defer func() { _ = w.root.Close() }()
	defer func() {
		if err != nil {
			w.cleanup(dest)
			written = nil
		}
	}()
	tr := tar.NewReader(gz)
	for {
		h, nerr := tr.Next()
		if errors.Is(nerr, io.EOF) {
			return w.written, nil
		}
		if nerr != nil {
			return nil, nerr
		}
		if err = w.count(); err != nil {
			return nil, err
		}
		switch h.Typeflag {
		case tar.TypeReg:
			if err = w.file(h.Name, fs.FileMode(h.Mode), tr); err != nil {
				return nil, err
			}
		case tar.TypeDir, tar.TypeXGlobalHeader, tar.TypeXHeader:
			if _, ok := safeName(h.Name); !ok && h.Typeflag == tar.TypeDir {
				return nil, fmt.Errorf("%w: %q", ErrUnsafe, h.Name)
			}
		default:
			return nil, fmt.Errorf("%w: %q has type %q", ErrUnsafe, h.Name, string(h.Typeflag))
		}
	}
}

// ExtractZip unpacks the zip at src into dest, as ExtractTarGz.
func ExtractZip(src, dest string, opts Options) (written []string, err error) {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return nil, err
	}
	defer func() { _ = zr.Close() }()
	w, err := open(dest, opts)
	if err != nil {
		return nil, err
	}
	defer func() { _ = w.root.Close() }()
	defer func() {
		if err != nil {
			w.cleanup(dest)
			written = nil
		}
	}()
	for _, zf := range zr.File {
		if err = w.count(); err != nil {
			return nil, err
		}
		mode := zf.Mode()
		switch {
		case mode.IsDir():
			if _, ok := safeName(zf.Name); !ok {
				return nil, fmt.Errorf("%w: %q", ErrUnsafe, zf.Name)
			}
			continue
		case !mode.IsRegular():
			return nil, fmt.Errorf("%w: %q is not a regular file", ErrUnsafe, zf.Name)
		}
		rc, oerr := zf.Open()
		if oerr != nil {
			return nil, oerr
		}
		err = w.file(zf.Name, mode, rc)
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
	}
	return w.written, nil
}
```

Delete the no-op `filepath.WalkDir` line in `cleanup` if `golangci-lint` flags it. `pruneEmptyDirs` does the work.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/archive/ -count=1 -v`
Expected: all seven tests PASS.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/archive/...`
Expected: `ok`.

- [ ] **Step 6: Commit.**

```bash
git add internal/archive
git commit -m "archive: unpack verified toolchain archives with no links, no escapes and bounded size"
```

---

### Task 4: Toolchains under the user cache dir, with a one-time move from ~/.graphlume/bin

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/indexer/provision.go:1100-1110` (GraphlumeBinDir, NPMPrefixDir);
  - `internal/indexer/provision.go:1194-1225` (standaloneInstall);
  - `internal/indexer/runner.go:266-296` (LookPath);
  - `internal/indexer/provision_test.go:451-505`.
- Do not touch: the npm and nuget install paths (Task 6 owns npm).
- Done when: `go test -race ./internal/indexer/ -run 'Toolchain|Standalone|LookPath'` passes.

**Files:**
- Create: `internal/indexer/toolchains.go`
- Create: `internal/indexer/toolchains_test.go`
- Modify: `internal/indexer/provision.go` (standaloneInstall)
- Modify: `internal/indexer/runner.go` (LookPath)
- Modify: `internal/indexer/provision_test.go` (TestProvisionStandaloneRelease path)

- [ ] **Step 1: Write the failing test.** Create `internal/indexer/toolchains_test.go`:

```go
package indexer

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestToolchainDirHonoursOverride(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(ToolchainDirEnv, dir)
	if got := ToolchainDir(SCIPTypeScript, "0.3.14"); got != filepath.Join(dir, "scip-typescript@0.3.14") {
		t.Fatalf("ToolchainDir = %q", got)
	}
}

func TestToolchainDirDefaultsUnderUserCache(t *testing.T) {
	t.Setenv(ToolchainDirEnv, "")
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Skip("no user cache dir")
	}
	if got := ToolchainsDir(); got != filepath.Join(cache, "graphlume", "toolchains") {
		t.Fatalf("ToolchainsDir = %q", got)
	}
}

func TestMigrateLegacyMovesOnlyAPinnedBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("exec bit")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(ToolchainDirEnv, filepath.Join(t.TempDir(), "tc"))
	legacy := filepath.Join(home, ".graphlume", "bin")
	if err := os.MkdirAll(legacy, 0o750); err != nil {
		t.Fatal(err)
	}
	good := "#!/bin/sh\necho ok\n"
	_ = os.WriteFile(filepath.Join(legacy, "scip-clang"), []byte(good), 0o755)
	_ = os.WriteFile(filepath.Join(legacy, "other-tool"), []byte("x"), 0o755)
	pin := Pin{Indexer: SCIPClang, Version: "0.5.0", Binary: "scip-clang", Channel: ChannelStandaloneRelease, ReleaseSHA256: sha256Of(good)}

	moved, err := migrateLegacyBinary(pin)
	if err != nil || !moved {
		t.Fatalf("moved=%v err=%v", moved, err)
	}
	want := filepath.Join(ToolchainDir(SCIPClang, "0.5.0"), "bin", "scip-clang")
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("not at %s: %v", want, err)
	}
	if _, err := os.Stat(filepath.Join(legacy, "other-tool")); err != nil {
		t.Fatal("an unpinned file was touched")
	}

	_ = os.WriteFile(filepath.Join(legacy, "scip-clang"), []byte("tampered"), 0o755)
	_ = os.RemoveAll(ToolchainDir(SCIPClang, "0.5.0"))
	moved, _ = migrateLegacyBinary(pin)
	if moved {
		t.Fatal("a binary whose digest is not the pin's was moved")
	}
}

func TestLookPathFindsPinnedToolchainBin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("exec bit")
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv(ToolchainDirEnv, t.TempDir())
	ts, _ := PinFor(LangTypeScript)
	bin := filepath.Join(ToolchainDir(SCIPTypeScript, ts.Version), "bin")
	_ = os.MkdirAll(bin, 0o750)
	_ = os.WriteFile(filepath.Join(bin, "scip-typescript"), []byte("#!/bin/sh\n"), 0o755)
	got, err := ExecRunner{}.LookPath("scip-typescript")
	if err != nil || got != filepath.Join(bin, "scip-typescript") {
		t.Fatalf("LookPath = %q, %v", got, err)
	}
}

func TestStandaloneInstallUsesLegacyCopyWithoutDownload(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("exec bit")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	t.Setenv(ToolchainDirEnv, filepath.Join(t.TempDir(), "tc"))
	good := "#!/bin/sh\necho scip-clang 0.5.0\n"
	legacy := filepath.Join(home, ".graphlume", "bin")
	_ = os.MkdirAll(legacy, 0o750)
	_ = os.WriteFile(filepath.Join(legacy, "scip-clang"), []byte(good), 0o755)
	pin := Pin{Indexer: SCIPClang, Language: LangCPP, Version: "0.5.0", Binary: "scip-clang",
		Channel: ChannelStandaloneRelease, ReleaseURL: "https://invalid.example/never", ReleaseSHA256: sha256Of(good)}
	p := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	inst, err := p.standaloneInstall(context.Background(), pin)
	if err != nil {
		t.Fatalf("standaloneInstall: %v", err)
	}
	if inst.Path != filepath.Join(ToolchainDir(SCIPClang, "0.5.0"), "bin", "scip-clang") {
		t.Fatalf("path = %q", inst.Path)
	}
}
```

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/indexer/ -count=1 -run 'Toolchain|MigrateLegacy|StandaloneInstallUsesLegacy'`
Expected: FAIL to build: `undefined: ToolchainDirEnv`, `ToolchainDir`, `ToolchainsDir`, `migrateLegacyBinary`.

- [ ] **Step 3: Implement it.** Create `internal/indexer/toolchains.go`:

```go
package indexer

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

// ToolchainDirEnv overrides where toolchains are installed. Tests set it; a
// user may, to keep toolchains on another disk.
const ToolchainDirEnv = "GRAPHLUME_TOOLCHAIN_DIR"

// ToolchainsDir is where GraphLume installs the toolchains it provisions:
// os.UserCacheDir()/graphlume/toolchains, one directory per <tool>@<version>.
// A cache directory, because every file in it can be fetched again and
// checked against a pin; ~/.graphlume holds state that cannot.
func ToolchainsDir() string {
	if v := strings.TrimSpace(os.Getenv(ToolchainDirEnv)); v != "" {
		return v
	}
	cache, err := os.UserCacheDir()
	if err != nil || cache == "" {
		return ""
	}
	return filepath.Join(cache, "graphlume", "toolchains")
}

// ToolchainDir is the directory of one pinned toolchain.
func ToolchainDir(ix Indexer, version string) string {
	base := ToolchainsDir()
	if base == "" {
		return ""
	}
	return filepath.Join(base, string(ix)+"@"+version)
}

// toolchainBinDirs lists the bin directory of every pinned toolchain, in pin
// order. Only pinned versions: a directory left by an older GraphLume is
// never searched, so an unpinned binary cannot be picked up by name.
func toolchainBinDirs() []string {
	var out []string
	for _, pin := range Pins() {
		if d := ToolchainDir(pin.Indexer, pin.Version); d != "" {
			out = append(out, filepath.Join(d, "bin"))
		}
	}
	for _, np := range nodePinsForHost() {
		if d := ToolchainDir(Indexer("node"), np.Version); d != "" {
			out = append(out, filepath.Join(d, "bin"))
		}
	}
	return out
}

// migrateLegacyBinary moves a standalone pin's binary from ~/.graphlume/bin
// (where GraphLume 1.0 put it) into its toolchain directory, when and only
// when the file there is the pinned release byte for byte. It reports
// whether it moved one. A file whose digest differs is left where it is.
func migrateLegacyBinary(pin Pin) (bool, error) {
	if pin.Channel != ChannelStandaloneRelease || pin.ReleaseSHA256 == "" {
		return false, nil
	}
	legacy := GraphlumeBinDir()
	if legacy == "" {
		return false, nil
	}
	name := pin.Binary
	if runtime.GOOS == "windows" && !strings.HasSuffix(name, ".exe") {
		if _, err := os.Stat(filepath.Join(legacy, name+".exe")); err == nil {
			name += ".exe"
		}
	}
	src := filepath.Join(legacy, name)
	fi, err := os.Lstat(src)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !fi.Mode().IsRegular() {
		return false, err
	}
	got, err := download.SHA256File(src)
	if err != nil || !download.EqualHex(got, pin.ReleaseSHA256) {
		return false, err
	}
	dstDir := filepath.Join(ToolchainDir(pin.Indexer, pin.Version), "bin")
	if err := os.MkdirAll(dstDir, 0o750); err != nil {
		return false, err
	}
	if err := moveOrCopy(src, filepath.Join(dstDir, name)); err != nil {
		return false, err
	}
	_ = os.Chmod(filepath.Join(dstDir, name), 0o755) //nolint:gosec // G302: an executable toolchain binary
	return true, nil
}
```

`nodePinsForHost` is defined in Task 8. So that this task compiles on its own, also add this stub to `toolchains.go`. Task 8 deletes it and replaces it with the real definition in `node.go`:

```go
// nodePinsForHost is replaced by node.go (Task 8).
func nodePinsForHost() []nodePin { return nil }

type nodePin struct{ Version string }
```

In `internal/indexer/runner.go` `LookPath`, replace the loop header

```go
	for _, binDir := range []string{GraphlumeBinDir(), npmBinDir(), DotnetToolDir()} {
```

with:

```go
	// Pinned toolchains first, then the 1.0 locations, which stay searched for
	// this one release so an existing install keeps working until it is
	// migrated (indexers fix --safe, or the next standalone install).
	dirs := append(toolchainBinDirs(), GraphlumeBinDir(), npmBinDir(), DotnetToolDir())
	for _, binDir := range dirs {
```

In `internal/indexer/provision.go`, replace the body of `standaloneInstall` (lines 1194-1219) with:

```go
func (p *Provisioner) standaloneInstall(ctx context.Context, pin Pin) (Installed, error) {
	dir := ToolchainDir(pin.Indexer, pin.Version)
	if dir == "" {
		return Installed{}, errs.New(errs.KindInternal, "indexer.standaloneInstall", "unable to locate the user cache directory for toolchains")
	}
	binDir := filepath.Join(dir, "bin")
	target := filepath.Join(binDir, pin.Binary)
	// A 1.0 install of exactly this release is moved, not downloaded again.
	if moved, err := migrateLegacyBinary(pin); err == nil && moved {
		return Installed{Indexer: pin.Indexer, Path: target, Version: pin.Version}, nil
	}
	if err := os.MkdirAll(binDir, 0o750); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, "indexer.standaloneInstall", err)
	}
	tmpFile := filepath.Join(binDir, fmt.Sprintf(".%s.%d.download", pin.Binary, os.Getpid()))
	defer func() { _ = os.Remove(tmpFile) }()
	if err := p.fetchVerified(ctx, pin.ReleaseURL, pin.ReleaseSHA256, tmpFile, 0o700, pin.Binary); err != nil {
		return Installed{}, err
	}
	if err := os.Rename(tmpFile, target); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, "indexer.standaloneInstall", err)
	}
	return Installed{Indexer: pin.Indexer, Path: target, Version: pin.Version}, nil
}
```

In `internal/indexer/provision_test.go` `TestProvisionStandaloneRelease`:
- add `tc := filepath.Join(t.TempDir(), "tc"); t.Setenv(ToolchainDirEnv, tc)` after `t.Setenv("HOME", tmpHome)`;
- replace `expectedPath := filepath.Join(tmpHome, ".graphlume", "bin", "scip-clang")` with `expectedPath := filepath.Join(tc, "scip-clang@0.5.0", "bin", "scip-clang")`.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/indexer/ -count=1 -run 'Toolchain|MigrateLegacy|StandaloneInstallUsesLegacy|TestProvisionStandaloneRelease' -v`
Expected: all PASS.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/indexer/...`
Expected: `ok`.

- [ ] **Step 6: Commit.**

```bash
git add internal/indexer/toolchains.go internal/indexer/toolchains_test.go internal/indexer/provision.go internal/indexer/runner.go internal/indexer/provision_test.go
git commit -m "indexers: install standalone indexers under the user cache dir and move a verified 1.0 copy there"
```

---

### Task 5: An embedded, pinned npm closure for scip-typescript and scip-python

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/indexer/provision.go:62-140` (Pin struct);
  - the pins table (grep `NPMPackage:` in provision.go);
  - the "Upstream facts verified" table at the top of this plan.
- Do not touch: `internal/indexer/provision.go`. The manifest is a separate file and must not change any pin.
- Done when: `go test -race ./internal/indexer/ -run NPMManifest` passes.

**Files:**
- Create: `internal/indexer/npmmanifest.go`
- Create: `internal/indexer/npmmanifest_test.go`
- Create: `scripts/indexers/npm-manifest/main.go`

- [ ] **Step 1: Write the failing test.** Create `internal/indexer/npmmanifest_test.go`:

```go
package indexer

import (
	"strings"
	"testing"
)

func TestNPMManifestCoversNativePins(t *testing.T) {
	for _, ix := range []Indexer{SCIPTypeScript, SCIPPython} {
		var pin Pin
		for _, p := range Pins() {
			if p.Indexer == ix {
				pin = p
			}
		}
		m, ok := NPMManifestFor(ix)
		if !ok {
			t.Fatalf("%s: no manifest", ix)
		}
		if m.Top.Name != pin.NPMPackage || m.Top.Version != pin.Version {
			t.Fatalf("%s: manifest top %s@%s, pin %s@%s", ix, m.Top.Name, m.Top.Version, pin.NPMPackage, pin.Version)
		}
		for _, pk := range append([]NPMPackage{m.Top}, m.Deps...) {
			if !strings.HasPrefix(pk.Integrity, "sha512-") || len(pk.Integrity) != len("sha512-")+88 {
				t.Errorf("%s: %s integrity %q is not a sha512 SRI", ix, pk.Name, pk.Integrity)
			}
			if !strings.HasPrefix(pk.URL(), "https://registry.npmjs.org/") || !strings.HasSuffix(pk.URL(), "-"+pk.Version+".tgz") {
				t.Errorf("%s: %s url %q", ix, pk.Name, pk.URL())
			}
			if pk.License == "" {
				t.Errorf("%s: %s has no licence recorded", ix, pk.Name)
			}
		}
	}
}

func TestNPMManifestTypeScriptClosureIsExact(t *testing.T) {
	m, _ := NPMManifestFor(SCIPTypeScript)
	want := map[string]string{"commander": "12.1.0", "google-protobuf": "3.21.4", "progress": "2.0.3", "typescript": "5.9.3"}
	if len(m.Deps) != len(want) {
		t.Fatalf("deps = %+v", m.Deps)
	}
	for _, d := range m.Deps {
		if want[d.Name] != d.Version {
			t.Errorf("%s@%s not in the pinned closure", d.Name, d.Version)
		}
	}
	if m.Entry != "dist/src/main.js" {
		t.Fatalf("entry = %q", m.Entry)
	}
}

func TestNPMPackageURLDropsScopeFromBasename(t *testing.T) {
	p := NPMPackage{Name: "@sourcegraph/scip-typescript", Version: "0.3.14"}
	if got := p.URL(); got != "https://registry.npmjs.org/@sourcegraph/scip-typescript/-/scip-typescript-0.3.14.tgz" {
		t.Fatalf("URL = %q", got)
	}
}
```

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/indexer/ -count=1 -run NPMManifest`
Expected: FAIL to build: `undefined: NPMManifestFor`, `NPMPackage`.

- [ ] **Step 3: Implement it.** Create `internal/indexer/npmmanifest.go`:

```go
package indexer

import "strings"

// NPMPackage is one package of a pinned npm closure.
type NPMPackage struct {
	Name      string // e.g. "@sourcegraph/scip-typescript"
	Version   string
	Integrity string // npm SRI, "sha512-<base64>"
	License   string // SPDX expression from the registry
}

// URL is the registry tarball URL. For a scoped name the basename drops the
// scope: @sourcegraph/scip-typescript -> scip-typescript-0.3.14.tgz.
func (p NPMPackage) URL() string {
	base := p.Name
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	return "https://registry.npmjs.org/" + p.Name + "/-/" + base + "-" + p.Version + ".tgz"
}

// NPMManifest is the whole closure of one npm-distributed indexer: the top
// package, every package it needs at an exact version, and the script the
// launcher runs. The closure is flat: none of these packages has a
// dependency of its own outside this list, which the generator checks
// (scripts/indexers/npm-manifest).
type NPMManifest struct {
	Top   NPMPackage
	Deps  []NPMPackage
	Entry string // path of the entry script inside Top, slash-separated
}

// npmManifests is generated by `go run ./scripts/indexers/npm-manifest` and
// checked against the registry on 2026-12-02. Change a pin there, not here.
var npmManifests = map[Indexer]NPMManifest{
	SCIPTypeScript: {
		Top: NPMPackage{Name: "@sourcegraph/scip-typescript", Version: "0.3.14",
			Integrity: "sha512-hsT18RFTZaVVKWnWbkn6DJinQ6Ka0Qf2c2vNZpNiu/RG9qAnJZVQ7Q+UxEIi+W3lFD7KwQuxD2z7ATcu2oHxDQ==", License: "Apache-2.0"},
		Deps: []NPMPackage{
			{Name: "commander", Version: "12.1.0", Integrity: "sha512-Vw8qHK3bZM9y/P10u3Vib8o/DdkvA2OtPtZvD871QKjy74Wj1WSKFILMPRPSdUSx5RFK1arlJzEtA4PkFgnbuA==", License: "MIT"},
			{Name: "google-protobuf", Version: "3.21.4", Integrity: "sha512-MnG7N936zcKTco4Jd2PX2U96Kf9PxygAPKBug+74LHzmHXmceN16MmRcdgZv+DGef/S9YvQAfRsNCn4cjf9yyQ==", License: "(BSD-3-Clause AND Apache-2.0)"},
			{Name: "progress", Version: "2.0.3", Integrity: "sha512-7PiHtLll5LdnKIMw100I+8xJXR5gW2QwWYkT6iJva0bXitZKa/XMrSbdmg3r2Xnaidz9Qumd0VPaMrZlF9V9sA==", License: "MIT"},
			{Name: "typescript", Version: "5.9.3", Integrity: "sha512-jl1vZzPDinLr9eUt3J/t7V6FgNEw9QjvBPdysz9KfQDD41fQrC2Y4vKQdiaUpFT4bXlb1RHhLpp8wtm6M5TgSw==", License: "Apache-2.0"},
		},
		Entry: "dist/src/main.js",
	},
	SCIPPython: {
		Top: NPMPackage{Name: "@sourcegraph/scip-python", Version: "0.6.8",
			Integrity: "sha512-sSQASCJ022nX6tygIxxK4prCNjWBw/fhXkk8kc60BRdS37ECAFtTU3pGXTf7rOb6JCoc+bhB6EtLnrHR3wZfbw==", License: "Apache-2.0"},
		Entry: "index.js",
	},
}

// NPMManifestFor returns the pinned closure of ix.
func NPMManifestFor(ix Indexer) (NPMManifest, bool) {
	m, ok := npmManifests[ix]
	return m, ok
}
```

Before you write this, confirm that the `NPMPackage` and `Version` of the scip-typescript and scip-python pins in `provision.go` are `@sourcegraph/scip-typescript`/`0.3.14` and `@sourcegraph/scip-python`/`0.6.8`. If W1 Task "typescript peer" has already landed and pins a different typescript, use that version and its integrity from `https://registry.npmjs.org/typescript/<ver>` (`dist.integrity`). Change `want` in the test to match.

Create `scripts/indexers/npm-manifest/main.go`. It is a maintainer tool that is never run by CI or by tests:

```go
// Command npm-manifest prints the Go literal for one npm-distributed
// indexer's closure, from the public registry: the top package at the pinned
// version, and each dependency resolved to the highest version its range
// allows, with each package's SHA-512 integrity and licence. It refuses a
// closure that is not flat (a dependency with dependencies of its own) or that
// has an install script.
//
//	go run ./scripts/indexers/npm-manifest @sourcegraph/scip-typescript 0.3.14 typescript=5.9.3
//
// A name=version argument pins that dependency exactly instead of resolving
// its range. Paste the output into internal/indexer/npmmanifest.go.
package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

type version struct {
	Version      string            `json:"version"`
	License      any               `json:"license"`
	Dependencies map[string]string `json:"dependencies"`
	Bin          any               `json:"bin"`
	Scripts      map[string]string `json:"scripts"`
	Dist         struct {
		Integrity string `json:"integrity"`
	} `json:"dist"`
}

var client = &http.Client{Timeout: 30 * time.Second}

func get(name, ver string) (version, error) {
	var v version
	u := "https://registry.npmjs.org/" + strings.Replace(url.PathEscape(name), "%40", "@", 1) + "/" + url.PathEscape(ver)
	resp, err := client.Get(u)
	if err != nil {
		return v, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return v, fmt.Errorf("%s: %s", u, resp.Status)
	}
	return v, json.NewDecoder(resp.Body).Decode(&v)
}

func license(l any) string {
	switch x := l.(type) {
	case string:
		return x
	case map[string]any:
		if s, ok := x["type"].(string); ok {
			return s
		}
	}
	return "NOASSERTION"
}

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: npm-manifest <package> <version> [dep=version ...]")
		os.Exit(2)
	}
	exact := map[string]string{}
	for _, a := range os.Args[3:] {
		k, v, _ := strings.Cut(a, "=")
		exact[k] = v
	}
	top, err := get(os.Args[1], os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	check := func(name string, v version) {
		for _, s := range []string{"preinstall", "install", "postinstall", "prepare"} {
			if _, ok := v.Scripts[s]; ok {
				fmt.Fprintf(os.Stderr, "%s@%s has a %s script: refusing\n", name, v.Version, s)
				os.Exit(1)
			}
		}
	}
	check(os.Args[1], top)
	fmt.Printf("Top: NPMPackage{Name: %q, Version: %q, Integrity: %q, License: %q},\n", os.Args[1], top.Version, top.Dist.Integrity, license(top.License))
	names := make([]string, 0, len(top.Dependencies))
	for n := range top.Dependencies {
		names = append(names, n)
	}
	sort.Strings(names)
	fmt.Println("Deps: []NPMPackage{")
	for _, n := range names {
		tag := exact[n]
		if tag == "" {
			// The registry resolves a range for /<name>/<range> requests.
			tag = top.Dependencies[n]
		}
		d, err := get(n, tag)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		check(n, d)
		if len(d.Dependencies) > 0 {
			fmt.Fprintf(os.Stderr, "%s@%s has dependencies %v: the closure is not flat, extend this tool first\n", n, d.Version, d.Dependencies)
			os.Exit(1)
		}
		fmt.Printf("\t{Name: %q, Version: %q, Integrity: %q, License: %q},\n", n, d.Version, d.Dist.Integrity, license(d.License))
	}
	fmt.Println("},")
}
```

The registry answers `GET /<name>/<range>` with the highest matching version. If it ever returns 404 for a range, pass the dependency with `name=version`.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/indexer/ -count=1 -run NPMManifest -v && go build ./scripts/indexers/npm-manifest`
Expected: three PASS, and the build succeeds. Delete the built `npm-manifest` binary if `go build` left one in the cwd.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/indexer/...`
Expected: `ok`.

- [ ] **Step 6: Commit.**

```bash
git add internal/indexer/npmmanifest.go internal/indexer/npmmanifest_test.go scripts/indexers/npm-manifest
git commit -m "indexers: record the exact npm closure of scip-typescript and scip-python with SHA-512 integrity"
```

---
### Task 6: Native npm install (no npm resolution) and the `npm ci` fallback

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/indexer/provision.go:712-790` (Ensure and its channel switch);
  - `internal/indexer/provision.go:921-1076` (npmInstall, packVerified, locateInstalled);
  - `internal/indexer/npmmanifest.go` (Task 5);
  - `internal/archive/extract.go` (Task 3);
  - `internal/indexer/toolchains.go` (Task 4).
- Do not touch: `svelte2tsx`'s install. It stays on `npmInstall`, because it is a Library pin with peers and no manifest.
- Done when: `go test -race ./internal/indexer/ -run 'NativeInstall|NPMCI|Launcher'` passes.

Depends on: Task 1, Task 2, Task 3, Task 4, Task 5.

**Files:**
- Create: `internal/indexer/npmnative.go`
- Create: `internal/indexer/npmnative_test.go`
- Modify: `internal/indexer/provision.go` (the `case ChannelNPM:` arm of Ensure's switch, line ~778)

- [ ] **Step 1: Write the failing test.** Create `internal/indexer/npmnative_test.go`:

```go
package indexer

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func npmTarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		_ = tw.WriteHeader(&tar.Header{Name: "package/" + name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func sri(b []byte) string {
	h := sha512.Sum512(b)
	return "sha512-" + base64.StdEncoding.EncodeToString(h[:])
}

type fakeRegistry struct {
	srv   *httptest.Server
	blobs map[string][]byte
}

func newFakeRegistry(t *testing.T) *fakeRegistry {
	r := &fakeRegistry{blobs: map[string][]byte{}}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, ok := r.blobs[req.URL.Path]
		if !ok {
			http.NotFound(w, req)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *fakeRegistry) url(p NPMPackage) string { return r.srv.URL + "/" + p.Name + "-" + p.Version + ".tgz" }

func (r *fakeRegistry) add(p *NPMPackage, files map[string]string) []byte {
	b := npmTarballBytes(files)
	p.Integrity = sri(b)
	r.blobs["/"+p.Name+"-"+p.Version+".tgz"] = b
	return b
}

func npmTarballBytes(files map[string]string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		_ = tw.WriteHeader(&tar.Header{Name: "package/" + name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestNativeInstallLaysOutAFlatClosureAndALauncher(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	reg := newFakeRegistry(t)
	top := NPMPackage{Name: "tool", Version: "1.0.0", License: "MIT"}
	topBytes := reg.add(&top, map[string]string{"package.json": `{"name":"tool"}`,
		"main.js": "const d=require('dep');console.log('tool '+d.v)"})
	dep := NPMPackage{Name: "dep", Version: "2.0.0", License: "MIT"}
	reg.add(&dep, map[string]string{"package.json": `{"name":"dep"}`, "index.js": "module.exports={v:'2'}"})
	m := NPMManifest{Top: top, Deps: []NPMPackage{dep}, Entry: "main.js"}
	sum := sha256.Sum256(topBytes)
	pin := Pin{Indexer: "tool", Version: "1.0.0", Binary: "tool", Channel: ChannelNPM, NPMPackage: "tool", TarballSHA256: hex.EncodeToString(sum[:])}

	p := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	inst, err := p.nativeInstallManifest(context.Background(), pin, m, reg.url)
	if err != nil {
		t.Fatalf("nativeInstallManifest: %v", err)
	}
	dir := ToolchainDir("tool", "1.0.0")
	for _, f := range []string{"node_modules/tool/main.js", "node_modules/dep/index.js", npmInstalledMarker} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err != nil {
			t.Errorf("missing %s: %v", f, err)
		}
	}
	wantLauncher := filepath.Join(dir, "bin", "tool")
	if runtime.GOOS == "windows" {
		wantLauncher += ".cmd"
	}
	if inst.Path != wantLauncher {
		t.Fatalf("path = %q, want %q", inst.Path, wantLauncher)
	}
	if node, err := exec.LookPath("node"); err == nil && runtime.GOOS != "windows" {
		out, err := exec.Command(inst.Path).CombinedOutput() //nolint:gosec // test launcher
		if err != nil || strings.TrimSpace(string(out)) != "tool 2" {
			t.Fatalf("launcher via %s: %q %v", node, out, err)
		}
	}
}

func TestNativeInstallRefusesATamperedDependency(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	reg := newFakeRegistry(t)
	top := NPMPackage{Name: "tool", Version: "1.0.0", License: "MIT"}
	topBytes := reg.add(&top, map[string]string{"main.js": "1"})
	dep := NPMPackage{Name: "dep", Version: "2.0.0", License: "MIT"}
	reg.add(&dep, map[string]string{"index.js": "2"})
	dep.Integrity = sri([]byte("something else"))
	sum := sha256.Sum256(topBytes)
	pin := Pin{Indexer: "tool", Version: "1.0.0", Binary: "tool", Channel: ChannelNPM, TarballSHA256: hex.EncodeToString(sum[:])}
	p := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	_, err := p.nativeInstallManifest(context.Background(), pin, NPMManifest{Top: top, Deps: []NPMPackage{dep}, Entry: "main.js"}, reg.url)
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("err = %v, want ErrChecksumMismatch", err)
	}
	if _, err := os.Stat(ToolchainDir("tool", "1.0.0")); !os.IsNotExist(err) {
		t.Fatal("a failed install left a toolchain directory")
	}
}

func TestLauncherQuotesItsPath(t *testing.T) {
	sh := launcherScript("/a b/it's/main.js", false)
	if !strings.Contains(sh, `'/a b/it'\''s/main.js'`) || !strings.HasPrefix(sh, "#!/bin/sh\n") {
		t.Fatalf("sh launcher = %q", sh)
	}
	cmd := launcherScript(`C:\a 100%\main.js`, true)
	if !strings.Contains(cmd, `"C:\a 100%%\main.js" %*`) {
		t.Fatalf("cmd launcher = %q", cmd)
	}
}

func TestNPMCILockfileNamesEveryPackageWithItsIntegrity(t *testing.T) {
	m, _ := NPMManifestFor(SCIPTypeScript)
	pkgJSON, lock, err := npmCIFiles(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(pkgJSON), `"@sourcegraph/scip-typescript": "0.3.14"`) {
		t.Fatalf("package.json = %s", pkgJSON)
	}
	for _, pk := range append([]NPMPackage{m.Top}, m.Deps...) {
		if !strings.Contains(string(lock), `"node_modules/`+pk.Name+`"`) || !strings.Contains(string(lock), pk.Integrity) {
			t.Errorf("lock lacks %s", pk.Name)
		}
	}
}
```

Delete the unused `npmTarball` helper if `go vet` reports it. `npmTarballBytes` is the one the tests use.

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/indexer/ -count=1 -run 'NativeInstall|Launcher|NPMCI'`
Expected: FAIL to build: `undefined: nativeInstallManifest`, `npmInstalledMarker`, `launcherScript`, `npmCIFiles`.

- [ ] **Step 3: Implement it.** Create `internal/indexer/npmnative.go`:

```go
package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/archive"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/errs"
)

// npmInstalledMarker records, inside a toolchain directory, the closure that
// was installed there. Doctor, bundle and fix read it.
const npmInstalledMarker = ".graphlume-installed.json"

// installNPMPin is Ensure's ChannelNPM arm: the configured install method,
// falling back to npm for a pin with no embedded closure (svelte2tsx).
func (p *Provisioner) installNPMPin(ctx context.Context, pin Pin) (Installed, error) {
	m, ok := NPMManifestFor(pin.Indexer)
	switch {
	case ok && p.NPMInstall == config.NPMInstallNative:
		return p.nativeInstallManifest(ctx, pin, m, NPMPackage.URL)
	case ok && p.NPMInstall == config.NPMInstallNPMCI:
		return p.npmCIInstall(ctx, pin, m)
	}
	return p.npmInstall(ctx, pin)
}

// nativeInstallManifest installs m with no package manager: each tarball is
// fetched, checked against its SHA-512 (and the top one also against the
// pin's SHA-256), and unpacked into <toolchain>/node_modules/<name>, flat, so
// Node's resolution from the top package finds every dependency one level
// up. A launcher in <toolchain>/bin runs the entry script with node.
//
// The tree is built in a sibling ".partial" directory and renamed into place
// only when complete, so a failed or interrupted install leaves nothing a
// later LookPath could pick up.
func (p *Provisioner) nativeInstallManifest(ctx context.Context, pin Pin, m NPMManifest, urlOf func(NPMPackage) string) (Installed, error) {
	const op = "indexer.nativeInstall"
	final := ToolchainDir(pin.Indexer, pin.Version)
	if final == "" {
		return Installed{}, errs.New(errs.KindInternal, op, "unable to locate the user cache directory for toolchains")
	}
	stage := fmt.Sprintf("%s.partial-%d", final, os.Getpid())
	_ = os.RemoveAll(stage)
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(stage)
		}
	}()
	scratch, cleanup, err := scratchDir("npm-native")
	if err != nil {
		return Installed{}, err
	}
	defer cleanup()

	all := append([]NPMPackage{m.Top}, m.Deps...)
	for i, pk := range all {
		tgz := filepath.Join(scratch, fmt.Sprintf("%d.tgz", i))
		req := download.Request{URL: urlOf(pk), SHA512: pk.Integrity, Dest: tgz, Mode: 0o600,
			What: pk.Name + "@" + pk.Version, Restrictions: p.Restrictions}
		if i == 0 {
			req.SHA256 = pin.TarballSHA256
		}
		if err := download.Verified(ctx, req); err != nil {
			if errors.Is(err, download.ErrChecksumMismatch) {
				return Installed{}, errs.Wrap(errs.KindCorrupt, op, fmt.Errorf("%w: %w", ErrChecksumMismatch, err))
			}
			return Installed{}, err
		}
		dest := filepath.Join(stage, "node_modules", filepath.FromSlash(pk.Name))
		if _, err := archive.ExtractTarGz(tgz, dest, archive.Options{Select: stripFirstComponent}); err != nil {
			return Installed{}, errs.Wrap(errs.KindCorrupt, op, fmt.Errorf("unpack %s: %w", pk.Name, err))
		}
	}
	entry := filepath.Join(final, "node_modules", filepath.FromSlash(m.Top.Name), filepath.FromSlash(m.Entry))
	launcher, err := writeLauncher(stage, final, pin.Binary, entry)
	if err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	if err := writeInstalledMarker(stage, m); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	_ = os.RemoveAll(final)
	if err := os.Rename(stage, final); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	ok = true
	recordErr(p.Audit, ActionProvision, AuditRecord{Indexer: pin.Indexer, Language: pin.Language}, nil)
	return Installed{Indexer: pin.Indexer, Version: pin.Version, Path: launcher}, nil
}

// stripFirstComponent drops the top directory every npm tarball wraps its
// files in ("package/" almost always, but not by rule).
func stripFirstComponent(name string) (string, bool) {
	_, rest, ok := strings.Cut(name, "/")
	return rest, ok && rest != ""
}

// writeLauncher writes the bin/<binary> launcher under stage that runs entry
// (its final path) with node, and returns the launcher's final path.
func writeLauncher(stage, final, binary, entry string) (string, error) {
	windows := runtime.GOOS == "windows"
	name := binary
	mode := os.FileMode(0o755)
	if windows {
		name += ".cmd"
		mode = 0o644
	}
	if err := os.MkdirAll(filepath.Join(stage, "bin"), 0o750); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(stage, "bin", name), []byte(launcherScript(entry, windows)), mode); err != nil { //nolint:gosec // G306: an executable launcher
		return "", err
	}
	return filepath.Join(final, "bin", name), nil
}

// launcherScript is the text of a launcher that runs entry with the node on
// PATH (the Executor puts a managed Node first when one is in use).
func launcherScript(entry string, windows bool) string {
	if windows {
		return "@echo off\r\nnode \"" + strings.ReplaceAll(entry, "%", "%%") + "\" %*\r\n"
	}
	return "#!/bin/sh\nexec node " + shQuote(entry) + " \"$@\"\n"
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func writeInstalledMarker(dir string, m NPMManifest) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, npmInstalledMarker), b, 0o600)
}

// npmCIFiles returns the package.json and the lockfileVersion 3
// package-lock.json that make `npm ci` install exactly m: every package at
// its pinned version, from the registry URL, checked by npm against the
// integrity written here.
func npmCIFiles(m NPMManifest) (pkgJSON, lock []byte, err error) {
	pkg := map[string]any{
		"name": "graphlume-toolchain", "version": "0.0.0", "private": true,
		"dependencies": map[string]string{m.Top.Name: m.Top.Version},
	}
	if pkgJSON, err = json.MarshalIndent(pkg, "", "  "); err != nil {
		return nil, nil, err
	}
	topDeps := map[string]string{}
	for _, d := range m.Deps {
		topDeps[d.Name] = d.Version
	}
	packages := map[string]any{
		"": map[string]any{"name": "graphlume-toolchain", "version": "0.0.0",
			"dependencies": map[string]string{m.Top.Name: m.Top.Version}},
	}
	for i, pk := range append([]NPMPackage{m.Top}, m.Deps...) {
		e := map[string]any{"version": pk.Version, "resolved": pk.URL(), "integrity": pk.Integrity, "license": pk.License}
		if i == 0 && len(topDeps) > 0 {
			e["dependencies"] = topDeps
		}
		packages["node_modules/"+pk.Name] = e
	}
	lockDoc := map[string]any{"name": "graphlume-toolchain", "version": "0.0.0", "lockfileVersion": 3,
		"requires": true, "packages": packages}
	lock, err = json.MarshalIndent(lockDoc, "", "  ")
	return pkgJSON, lock, err
}

// npmCIInstall has npm install exactly the embedded closure: `npm ci
// --ignore-scripts` from a lockfile GraphLume wrote, in a staging directory
// renamed into place on success. npm checks each integrity; GraphLume then
// checks the top package's version on disk.
func (p *Provisioner) npmCIInstall(ctx context.Context, pin Pin, m NPMManifest) (Installed, error) {
	const op = "indexer.npmCIInstall"
	npmBin, err := p.Runner.LookPath(string(ToolNPM))
	if err != nil {
		return Installed{}, errs.Wrap(errs.KindUnsupported, op, fmt.Errorf("npm is required to install %s: %w", pin.Indexer, err))
	}
	final := ToolchainDir(pin.Indexer, pin.Version)
	if final == "" {
		return Installed{}, errs.New(errs.KindInternal, op, "unable to locate the user cache directory for toolchains")
	}
	stage := fmt.Sprintf("%s.partial-%d", final, os.Getpid())
	_ = os.RemoveAll(stage)
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(stage)
		}
	}()
	if err := os.MkdirAll(stage, 0o750); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	pkgJSON, lock, err := npmCIFiles(m)
	if err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	if err := os.WriteFile(filepath.Join(stage, "package.json"), pkgJSON, 0o600); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	if err := os.WriteFile(filepath.Join(stage, "package-lock.json"), lock, 0o600); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	res, runErr := p.Runner.Run(ctx, Command{
		Path: npmBin,
		Args: []string{"ci", "--ignore-scripts", "--no-audit", "--no-fund", "--loglevel", "error"},
		Dir:  stage, Env: download.ChildEnv(os.Environ()), Timeout: p.timeout(),
	})
	recordErr(p.Audit, ActionProvision, AuditRecord{Indexer: pin.Indexer, Language: pin.Language, Result: res}, runErr)
	if runErr != nil {
		return Installed{}, errs.Wrap(errs.KindOf(runErr), op, runErr)
	}
	if res.ExitCode != 0 {
		return Installed{}, errs.Wrap(errs.KindUnsupported, op, fmt.Errorf("npm ci %s exited %d: %s", pin.Ref(), res.ExitCode, res.Diagnostic()))
	}
	entry := filepath.Join(final, "node_modules", filepath.FromSlash(m.Top.Name), filepath.FromSlash(m.Entry))
	launcher, err := writeLauncher(stage, final, pin.Binary, entry)
	if err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	if err := writeInstalledMarker(stage, m); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	_ = os.RemoveAll(final)
	if err := os.Rename(stage, final); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	ok = true
	return Installed{Indexer: pin.Indexer, Version: pin.Version, Path: launcher}, nil
}
```

`go doc ./internal/indexer Result` must show a `Diagnostic()` method. It is used at provision.go:983. `errs.KindOf` is used at provision.go:978.

In `internal/indexer/provision.go`, in Ensure's channel switch (line ~778), replace

```go
	case ChannelNPM:
		return p.npmInstall(ctx, pin)
```

with

```go
	case ChannelNPM:
		return p.installNPMPin(ctx, pin)
```

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/indexer/ -count=1 -run 'NativeInstall|Launcher|NPMCI' -v`
Expected: four PASS. The launcher execution in the first test runs only where `node` is on PATH.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/indexer/...`
Expected: `ok`. The existing npm tests still pass, because the default `NPMInstall` is "" (npm).

- [ ] **Step 6: Commit.**

```bash
git add internal/indexer/npmnative.go internal/indexer/npmnative_test.go internal/indexer/provision.go
git commit -m "indexers: npm_install: native installs scip-typescript and scip-python from verified tarballs with no npm"
```

---

### Task 7: Node version preflight, and the Node version recorded with each index

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/indexer/toolchain.go:40-100` (probes; ToolNode is probed with `--version`);
  - `internal/indexer/orchestrate.go:450-500` (planStep, the missing-tools block at :487);
  - `internal/pipeline/compilerindex.go:285-320` (mode string and cacheKey);
  - `internal/pipeline/compilerindex.go:1008-1030, 1110-1125` (cacheSidecar, writeCacheKey).
- Do not touch: `internal/pipeline/compilerpull.go` beyond the one call-site change listed below.
- Done when: `go test -race ./internal/indexer/ -run Node && go test -race ./internal/pipeline/ -run 'CacheKey|Sidecar|ToolVersion'` passes.

**Files:**
- Create: `internal/indexer/node.go`
- Create: `internal/indexer/node_test.go`
- Modify: `internal/indexer/orchestrate.go` (planStep)
- Modify: `internal/pipeline/compilerindex.go` (mode, sidecar)
- Modify: `internal/pipeline/compilerpull.go:163` (call site only)
- Modify: `internal/pipeline/toolversion_test.go:31` (call site only)

- [ ] **Step 1: Write the failing tests.** Create `internal/indexer/node_test.go`:

```go
package indexer

import "testing"

func TestParseNodeMajor(t *testing.T) {
	for in, want := range map[string]int{"v24.22.3": 24, "v18.0.0\n": 18, "26.14.0": 26} {
		if got, ok := ParseNodeMajor(in); !ok || got != want {
			t.Errorf("ParseNodeMajor(%q) = %d,%v want %d", in, got, ok, want)
		}
	}
	if _, ok := ParseNodeMajor("node: command not found"); ok {
		t.Error("garbage parsed")
	}
}

func TestNodePreflight(t *testing.T) {
	cases := []struct {
		banner          string
		blocked, advise bool
	}{
		{"v16.20.2", true, false},
		{"v18.20.0", false, true},
		{"v20.20.2", false, false},
		{"v24.22.3", false, false},
		{"v27.0.0", false, true},
		{"", false, false}, // probe skipped: say nothing
	}
	for _, c := range cases {
		block, adv := nodePreflight(c.banner)
		if (block != "") != c.blocked || (adv != "") != c.advise {
			t.Errorf("%q: block=%q advisory=%q", c.banner, block, adv)
		}
	}
}

func TestPlanStepBlocksAnOldNode(t *testing.T) {
	plan := &Plan{Runner: RunnerNative, Toolchain: Toolchain{Tools: map[Tool]ToolStatus{
		ToolNode: {Tool: ToolNode, Present: true, Version: "v16.20.2"},
	}}}
	step := Step{Project: Project{Language: LangTypeScript}}
	applyNodePreflight(plan, &step)
	if !step.Blocked || step.Reason == "" {
		t.Fatalf("step = %+v", step)
	}
}
```

Append to `internal/pipeline/compilerindex_test.go`:

```go
func TestNodeModeSeparatesNodeMajors(t *testing.T) {
	if nodeMode("native", indexer.LangTypeScript, "v20.1.0") == nodeMode("native", indexer.LangTypeScript, "v22.1.0") {
		t.Fatal("an index from Node 20 would stand for one from Node 22")
	}
	if nodeMode("native", indexer.LangTypeScript, "v22.1.0") != nodeMode("native", indexer.LangTypeScript, "v22.9.9") {
		t.Fatal("a Node patch release invalidated the cache")
	}
	if nodeMode("docker", indexer.LangTypeScript, "v22.1.0") != "docker" || nodeMode("native", indexer.LangGo, "v22.1.0") != "native" {
		t.Fatal("node recorded where it does not run the indexer")
	}
}

func TestSidecarRecordsNodeVersion(t *testing.T) {
	dir := t.TempDir()
	p := indexer.Project{Language: indexer.LangTypeScript, Dir: "."}
	if err := os.WriteFile(indexPath(dir, p), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeCacheKey(dir, p, "k", nil, "0.3.14", "fp", sidecarExtra{NodeVersion: "v24.22.3"}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(sidecarPath(dir, p))
	if !strings.Contains(string(raw), `"node_version":"v24.22.3"`) {
		t.Fatalf("sidecar = %s", raw)
	}
}
```

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/indexer/ -count=1 -run 'Node'` and `go test ./internal/pipeline/ -count=1 -run 'NodeMode|SidecarRecordsNode'`
Expected: FAIL to build: `undefined: ParseNodeMajor`, `nodePreflight`, `applyNodePreflight`, `nodeMode`, `sidecarExtra`.

- [ ] **Step 3: Implement it.** Create `internal/indexer/node.go`:

```go
package indexer

import (
	"fmt"
	"strconv"
	"strings"
)

// MinNodeMajor is the oldest Node that runs the pinned scip-typescript and
// scip-python: both use syntax and APIs Node 18 introduced.
const MinNodeMajor = 18

// testedNodeMajors are the Node release lines the pinned indexers are run on
// in CI. Another line at or above MinNodeMajor usually works and is reported,
// not refused.
var testedNodeMajors = map[int]bool{20: true, 22: true, 24: true, 26: true}

// ParseNodeMajor reads the major version from `node --version` output
// ("v24.22.3").
func ParseNodeMajor(banner string) (int, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(banner), "v")
	head, _, _ := strings.Cut(s, ".")
	n, err := strconv.Atoi(head)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// nodePreflight judges a `node --version` banner: a reason to block (too
// old to run the indexer), or an advisory (a line CI does not test). An
// empty banner (probe skipped or failed) says nothing either way.
func nodePreflight(banner string) (block, advisory string) {
	major, ok := ParseNodeMajor(banner)
	if !ok {
		return "", ""
	}
	if major < MinNodeMajor {
		return fmt.Sprintf("Node %s is too old for the TypeScript and Python indexers: install Node %d or newer (20, 22, 24 or 26 are tested)",
			strings.TrimSpace(banner), MinNodeMajor), ""
	}
	if !testedNodeMajors[major] {
		return "", fmt.Sprintf("Node %s is not a release line the indexers are tested on (20, 22, 24, 26); if indexing fails, try one of those",
			strings.TrimSpace(banner))
	}
	return "", ""
}

// applyNodePreflight blocks or annotates a native TypeScript or Python step
// by the Node the plan found.
func applyNodePreflight(plan *Plan, step *Step) {
	l := step.Project.Language
	if (l != LangTypeScript && l != LangPython) || plan.RunnerFor(l) != RunnerNative {
		return
	}
	block, adv := nodePreflight(plan.Toolchain.Tools[ToolNode].Version)
	if block != "" {
		step.Blocked = true
		step.Reason = block
		return
	}
	if adv != "" && step.Advisory == "" {
		step.Advisory = adv
	}
}
```

`RunnerFor` has a value receiver (orchestrate.go:1023), so `plan.RunnerFor(l)` compiles on a `*Plan`.

In `internal/indexer/orchestrate.go` `planStep`, directly after the missing-tools `if ... { ...; return step }` block (line 487-492), add:

```go
	applyNodePreflight(&plan, &step)
	if step.Blocked {
		return step
	}
```

`planStep` takes `plan Plan` by value (orchestrate.go:453), hence `&plan`.

In `internal/pipeline/compilerindex.go`:

(a) Add, near `cacheSidecar`:

```go
// sidecarExtra is what a sidecar records beyond the key and the files:
// provenance a later run or a reader of the index wants.
type sidecarExtra struct {
	NodeVersion string
}

// nodeMode adds the Node major to a native TypeScript or Python run's
// runner mode, so an index made under one Node line is not reused under
// another (their module resolution differs between lines). A patch
// release does not change it.
func nodeMode(mode string, lang indexer.Language, nodeBanner string) string {
	if mode != indexer.RunnerNative || (lang != indexer.LangTypeScript && lang != indexer.LangPython) {
		return mode
	}
	if major, ok := indexer.ParseNodeMajor(nodeBanner); ok {
		return fmt.Sprintf("%s+node@%d", mode, major)
	}
	return mode
}
```

(b) Add `NodeVersion string \`json:"node_version,omitempty"\`` to `cacheSidecar`.

(c) Change `writeCacheKey`'s signature to `func writeCacheKey(dir string, p indexer.Project, key string, files []model.File, toolVersion, toolBinary string, extra sidecarExtra) error`, and add `NodeVersion: extra.NodeVersion,` in its `cacheSidecar{...}` literal.

(d) At line 292, after `mode := plan.Runner`, add:

```go
			mode = nodeMode(mode, s.Project.Language, plan.Toolchain.Tools[indexer.ToolNode].Version)
```

(e) Add `nodeVer := plan.Toolchain.Tools[indexer.ToolNode].Version` once after `plan` is built (after line 187). Then update the two `writeCacheKey` calls at :316 and :403 to pass `sidecarExtra{NodeVersion: nodeVerFor(plan, <project>.Language, nodeVer)}`, where:

```go
func nodeVerFor(plan indexer.Plan, lang indexer.Language, banner string) string {
	if nodeMode(plan.RunnerFor(lang), lang, banner) == plan.RunnerFor(lang) {
		return ""
	}
	return strings.TrimSpace(banner)
}
```

At :316 the project is `s.Project`; at :403 it is `p.step.Project`.

(f) `internal/pipeline/compilerpull.go:163`: append `, sidecarExtra{}` to the `writeCacheKey` call. `internal/pipeline/toolversion_test.go:31`: append `, sidecarExtra{}`.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/indexer/ -count=1 -run 'Node' -v && go test ./internal/pipeline/ -count=1 -run 'NodeMode|SidecarRecordsNode|CacheKey' -v`
Expected: all PASS.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/indexer/... ./internal/pipeline/...`
Expected: `ok`.

- [ ] **Step 6: Commit.**

```bash
git add internal/indexer/node.go internal/indexer/node_test.go internal/indexer/orchestrate.go internal/pipeline/compilerindex.go internal/pipeline/compilerindex_test.go internal/pipeline/compilerpull.go internal/pipeline/toolversion_test.go
git commit -m "indexers: refuse a Node older than 18, warn on untested lines, and record the Node an index was made with"
```

---

### Task 8: Managed Node (opt-in)

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/indexer/node.go` (Task 7);
  - `internal/indexer/toolchains.go` (Task 4; delete the `nodePinsForHost` stub here);
  - `internal/archive/extract.go`;
  - `internal/indexer/orchestrate.go:396-412` (Probe, planning Provisioner);
  - `internal/indexer/run.go:770-790` (prependEnv, setEnv).
- Do not touch: the npm install code.
- Done when: `go test -race ./internal/indexer/ -run 'ManagedNode|NodePins'` passes.

Depends on: Task 1, Task 2, Task 3, Task 4, Task 7.

The SHASUMS256 values below were read from `https://nodejs.org/dist/v24.22.3/SHASUMS256.txt` on 2026-12-02. Its `.asc` signature was **not** verified, because no GPG tool was available in the planning session. Before you commit, the executor must run `curl -fsSL https://nodejs.org/dist/v24.22.3/SHASUMS256.txt | grep -E 'darwin-(arm64|x64)\.tar\.gz|linux-(arm64|x64)\.tar\.gz|win-(arm64|x64)\.zip'` and confirm that the six digests match. If `gpg` is available, the executor should also verify the signature with the Node release keys listed in the nodejs/node README.

**Files:**
- Modify: `internal/indexer/node.go`
- Modify: `internal/indexer/node_test.go`
- Modify: `internal/indexer/toolchains.go` (delete the stub)
- Modify: `internal/indexer/orchestrate.go`
- Modify: `internal/indexer/run.go` (prepend managed Node bin to PATH)

- [ ] **Step 1: Write the failing tests.** Append to `internal/indexer/node_test.go`:

```go
import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)
```

Merge these into the existing import block and keep `"testing"`. Then add:

```go
func TestNodePinsCoverEveryReleasedPlatform(t *testing.T) {
	want := []string{"darwin/arm64", "darwin/amd64", "linux/arm64", "linux/amd64", "windows/arm64", "windows/amd64"}
	for _, k := range want {
		np, ok := managedNodePins[k]
		if !ok || len(np.SHA256) != 64 || !strings.HasPrefix(np.URL, "https://nodejs.org/dist/v"+ManagedNodeVersion+"/") {
			t.Errorf("%s: %+v", k, np)
		}
	}
}

func TestManagedNodeInstallKeepsOnlyTheBinaryAndLicence(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tar.gz layout")
	}
	t.Setenv(ToolchainDirEnv, t.TempDir())
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range map[string]string{
		"node-v24.22.3-x/bin/node": "#!/bin/sh\necho v24.22.3\n", "node-v24.22.3-x/LICENSE": "MIT",
		"node-v24.22.3-x/include/node/node.h": "h", "node-v24.22.3-x/lib/node_modules/npm/index.js": "npm",
	} {
		_ = tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(body))})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	body := buf.Bytes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer srv.Close()
	sum := sha256.Sum256(body)
	np := nodePin{Version: "24.22.3", URL: srv.URL + "/node.tar.gz", SHA256: hex.EncodeToString(sum[:]), Zip: false}

	p := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}, ManagedNode: true}
	bin, err := p.installManagedNode(context.Background(), np)
	if err != nil {
		t.Fatalf("installManagedNode: %v", err)
	}
	dir := ToolchainDir(Indexer("node"), "24.22.3")
	if bin != filepath.Join(dir, "bin") {
		t.Fatalf("bin = %q", bin)
	}
	for _, f := range []string{"bin/node", "LICENSE"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	for _, f := range []string{"include", "lib"} {
		if _, err := os.Stat(filepath.Join(dir, f)); !os.IsNotExist(err) {
			t.Errorf("%s was extracted", f)
		}
	}
}

func TestManagedNodeIsOffUnlessConfigured(t *testing.T) {
	p := &Provisioner{Policy: config.ProvisionAuto}
	if _, err := p.EnsureManagedNode(context.Background()); err == nil {
		t.Fatal("managed Node installed without managed_node: true")
	}
}
```

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/indexer/ -count=1 -run 'NodePins|ManagedNode'`
Expected: FAIL to build: `undefined: managedNodePins`, `ManagedNodeVersion`, `installManagedNode`, `EnsureManagedNode`, and unknown field `URL` in `nodePin`.

- [ ] **Step 3: Implement it.** Delete these lines from `internal/indexer/toolchains.go`:

```go
// nodePinsForHost is replaced by node.go (Task 8).
func nodePinsForHost() []nodePin { return nil }

type nodePin struct{ Version string }
```

Append to `internal/indexer/node.go`, and add the imports `context`, `errors`, `os`, `path/filepath`, `runtime`, plus the internal packages `archive`, `download` and `errs`:

```go
// ManagedNodeVersion is the Node GraphLume downloads when
// accuracy.indexers.managed_node is on and no usable Node is installed: the
// newest 24.x "Krypton" LTS at least 14 days old on 2026-12-02.
const ManagedNodeVersion = "24.22.3"

type nodePin struct {
	Version string
	URL     string
	SHA256  string
	Zip     bool
}

// managedNodePins come from https://nodejs.org/dist/v24.22.3/SHASUMS256.txt.
var managedNodePins = map[string]nodePin{
	"darwin/arm64":  {ManagedNodeVersion, "https://nodejs.org/dist/v24.22.3/node-v24.22.3-darwin-arm64.tar.gz", "ff6e17d4874b76d272212b908cc020d6e815fba5a6c7eaaa06add725840307fd", false},
	"darwin/amd64":  {ManagedNodeVersion, "https://nodejs.org/dist/v24.22.3/node-v24.22.3-darwin-x64.tar.gz", "977614af0504c81045e7fd85596dbca0e5f951b96681516dadafedcca8c447f7", false},
	"linux/arm64":   {ManagedNodeVersion, "https://nodejs.org/dist/v24.22.3/node-v24.22.3-linux-arm64.tar.gz", "261af2af250dfd7e9f25cf151d1b2713a0adf8f10a9ad116c4947f68627affe8", false},
	"linux/amd64":   {ManagedNodeVersion, "https://nodejs.org/dist/v24.22.3/node-v24.22.3-linux-x64.tar.gz", "061ec3e3062115705b56b51fa9cc330ab50d34b6969387d4e4b1a50c6809acc2", false},
	"windows/arm64": {ManagedNodeVersion, "https://nodejs.org/dist/v24.22.3/node-v24.22.3-win-arm64.zip", "b3cc74a295b39d4f273271e96f58c06dd2b35757ca12abec64c7d0598b434f14", true},
	"windows/amd64": {ManagedNodeVersion, "https://nodejs.org/dist/v24.22.3/node-v24.22.3-win-x64.zip", "e612af99f626ab415ea225af6bce5c971feb448cb5cae250bb1c3fa50c5f7d9f", true},
}

// nodePinsForHost is the managed Node pin for this machine, if there is one.
func nodePinsForHost() []nodePin {
	if np, ok := managedNodePins[runtime.GOOS+"/"+runtime.GOARCH]; ok {
		return []nodePin{np}
	}
	return nil
}

// ManagedNodeBin returns the bin directory of an installed managed Node, or
// "" when there is none.
func ManagedNodeBin() string {
	for _, np := range nodePinsForHost() {
		bin := filepath.Join(ToolchainDir(Indexer("node"), np.Version), "bin")
		name := "node"
		if runtime.GOOS == "windows" {
			name = "node.exe"
		}
		if fi, err := os.Stat(filepath.Join(bin, name)); err == nil && fi.Mode().IsRegular() {
			return bin
		}
	}
	return ""
}

// ErrManagedNodeOff means managed Node was wanted and the user has not
// turned accuracy.indexers.managed_node on.
var ErrManagedNodeOff = errors.New("managed Node is off: set accuracy.indexers.managed_node: true in your user config to let GraphLume download a pinned Node")

// EnsureManagedNode returns the bin directory of the managed Node,
// installing it first when it is missing. Policy and consent apply as for
// any indexer: managed_node: true is the consent to download.
func (p *Provisioner) EnsureManagedNode(ctx context.Context) (string, error) {
	if !p.ManagedNode {
		return "", ErrManagedNodeOff
	}
	if bin := ManagedNodeBin(); bin != "" {
		return bin, nil
	}
	pins := nodePinsForHost()
	if len(pins) == 0 {
		return "", errs.New(errs.KindUnsupported, "indexer.EnsureManagedNode", "no managed Node for "+runtime.GOOS+"/"+runtime.GOARCH)
	}
	if p.Policy == config.ProvisionNever {
		return "", errs.New(errs.KindUnsupported, "indexer.EnsureManagedNode", "accuracy.indexers.provision is never")
	}
	return p.installManagedNode(ctx, pins[0])
}

// installManagedNode downloads np, checks its SHA-256, and keeps only the
// node binary and its LICENSE: npm, corepack and the headers are not needed
// to run an indexer and are not installed.
func (p *Provisioner) installManagedNode(ctx context.Context, np nodePin) (string, error) {
	const op = "indexer.installManagedNode"
	final := ToolchainDir(Indexer("node"), np.Version)
	if final == "" {
		return "", errs.New(errs.KindInternal, op, "unable to locate the user cache directory for toolchains")
	}
	scratch, cleanup, err := scratchDir("node")
	if err != nil {
		return "", err
	}
	defer cleanup()
	archivePath := filepath.Join(scratch, "node-archive")
	if err := p.fetchVerified(ctx, np.URL, np.SHA256, archivePath, 0o600, "node "+np.Version); err != nil {
		return "", err
	}
	stage := final + ".partial"
	_ = os.RemoveAll(stage)
	sel := func(name string) (string, bool) {
		_, rest, ok := strings.Cut(name, "/")
		if !ok {
			return "", false
		}
		switch rest {
		case "bin/node":
			return "bin/node", true
		case "node.exe":
			return "bin/node.exe", true
		case "LICENSE":
			return "LICENSE", true
		}
		return "", false
	}
	if np.Zip {
		_, err = archive.ExtractZip(archivePath, stage, archive.Options{Select: sel})
	} else {
		_, err = archive.ExtractTarGz(archivePath, stage, archive.Options{Select: sel})
	}
	if err != nil {
		_ = os.RemoveAll(stage)
		return "", errs.Wrap(errs.KindCorrupt, op, err)
	}
	_ = os.RemoveAll(final)
	if err := os.Rename(stage, final); err != nil {
		_ = os.RemoveAll(stage)
		return "", errs.Wrap(errs.KindInternal, op, err)
	}
	recordErr(p.Audit, ActionProvision, AuditRecord{Indexer: Indexer("node")}, nil)
	return filepath.Join(final, "bin"), nil
}
```

Check that `config.ProvisionNever` is the name in `internal/config/config.go` (grep `ProvisionNever`). Use the real constant.

In `internal/indexer/orchestrate.go` `NewPlanWith`, directly after `plan.Toolchain = Probe(...)` (line 398), add:

```go
	// A managed Node the user turned on stands in for a missing or too-old
	// system Node. It is only used when already installed here; Execute
	// installs it.
	if cfg.IndexerManagedNode {
		if bin := ManagedNodeBin(); bin != "" {
			if _, adv := nodePreflight(plan.Toolchain.Tools[ToolNode].Version); !plan.Toolchain.Has(ToolNode) || adv != "" || nodeTooOld(plan.Toolchain.Tools[ToolNode].Version) {
				plan.Toolchain.Tools[ToolNode] = ToolStatus{Tool: ToolNode, Present: true,
					Path: filepath.Join(bin, nodeExe()), Version: "v" + ManagedNodeVersion}
				plan.ManagedNodeBin = bin
			}
		}
	}
```

Add `ManagedNodeBin string` to `Plan`. Add these helpers to `node.go`:

```go
func nodeTooOld(banner string) bool {
	b, _ := nodePreflight(banner)
	return b != ""
}

func nodeExe() string {
	if runtime.GOOS == "windows" {
		return "node.exe"
	}
	return "node"
}
```

In `Execute`, before `exec := &Executor{...}` (line 790), add:

```go
	if plan.ManagedNode && plan.ManagedNodeBin == "" && !plan.Toolchain.Has(ToolNode) {
		if bin, err := prov.EnsureManagedNode(ctx); err == nil {
			plan.ManagedNodeBin = bin
		} else if log != nil {
			log.Warn("managed Node was not installed: " + err.Error())
		}
	}
```

Then add `ManagedNodeBin: plan.ManagedNodeBin,` to the Executor literal and `ManagedNodeBin string` to `type Executor` in run.go. If `plan.Toolchain.Tools` can be nil at that point, guard the map write in NewPlanWith with `if plan.Toolchain.Tools == nil { plan.Toolchain.Tools = map[Tool]ToolStatus{} }`.

In `internal/indexer/run.go` `command()`, in the `case SCIPTypeScript:` native branch, change `env := os.Environ()` to:

```go
		env := download.ChildEnv(os.Environ())
		if e.ManagedNodeBin != "" {
			env = prependEnv(env, "PATH", e.ManagedNodeBin, filepath.ListSeparator)
		}
```

Make the same change in the native `case SCIPPython:` branch, wherever it builds its env. `prependEnv(env, key, dir, sep)` is at run.go:770; it is used the same way at run.go:413.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/indexer/ -count=1 -run 'NodePins|ManagedNode|Node' -v`
Expected: all PASS.

- [ ] **Step 5: Verify the pins against upstream, then run the package checks.**

Run: `curl -fsSL https://nodejs.org/dist/v24.22.3/SHASUMS256.txt | grep -E 'darwin-(arm64|x64)\.tar\.gz$|linux-(arm64|x64)\.tar\.gz$|win-(arm64|x64)\.zip$'`
Expected: the same six digests as `managedNodePins`.

Run: `go vet ./... && go test -race ./internal/indexer/...`
Expected: `ok`.

- [ ] **Step 6: Commit.**

```bash
git add internal/indexer/node.go internal/indexer/node_test.go internal/indexer/toolchains.go internal/indexer/orchestrate.go internal/indexer/run.go
git commit -m "indexers: managed_node: download a pinned, checksum-verified Node 24 when none usable is installed"
```

---

### Task 9: `doctor` shows the effective proxy and CA trust

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/commands.go:947-1045` (newDoctorCmd, check);
  - `internal/cli/commands.go:1886-1900` (type check);
  - `internal/download/trust.go` (Task 2).
- Do not touch: `internal/cli/root.go`, `index.go`, `watch.go`, `autoindex.go` (uncommitted work by others).
- Done when: `go test -race ./internal/cli/ -run DoctorNetwork` passes.

Depends on: Task 2.

**Files:**
- Modify: `internal/cli/commands.go`
- Create: `internal/cli/doctor_network_test.go`

- [ ] **Step 1: Write the failing test.** Create `internal/cli/doctor_network_test.go`:

```go
package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

func TestDoctorNetworkCheckNamesProxyAndCA(t *testing.T) {
	t.Setenv(download.CAFileEnv, "")
	c := networkTrustCheck()
	if c.Name != "network trust" || c.Status != "ok" || !strings.Contains(c.Detail, "system roots") || !strings.Contains(c.Detail, "proxy") {
		t.Fatalf("check = %+v", c)
	}
	t.Setenv(download.CAFileEnv, filepath.Join(t.TempDir(), "missing.pem"))
	c = networkTrustCheck()
	if c.Status != "fail" || c.Remedy == "" {
		t.Fatalf("a broken GRAPHLUME_CA_FILE did not fail: %+v", c)
	}
}
```

- [ ] **Step 2: Run the test and confirm it fails.**

Run: `go test ./internal/cli/ -count=1 -run DoctorNetwork`
Expected: FAIL: `undefined: networkTrustCheck`.

- [ ] **Step 3: Implement it.** Add to `internal/cli/commands.go`, next to `type check`:

```go
// networkTrustCheck reports how GraphLume's own downloads reach the network:
// the proxy a registry request goes through (credentials removed) and the
// certificate roots it trusts. It makes no request.
func networkTrustCheck() check {
	_, roots, err := download.RootCAs()
	if err != nil {
		return check{Name: "network trust", Status: "fail", Detail: err.Error(),
			Remedy: "point " + download.CAFileEnv + " at a readable PEM file of CA certificates, or unset it"}
	}
	return check{Name: "network trust", Status: "ok",
		Detail: fmt.Sprintf("proxy for https://registry.npmjs.org: %s; trusted roots: %s",
			download.ProxyReport("https://registry.npmjs.org/"), roots)}
}
```

In `newDoctorCmd`'s RunE, directly after the `go runtime` check is appended (line ~1032-1035), add:

```go
			checks = append(checks, networkTrustCheck())
```

Add the `internal/download` import if commands.go does not already have it.

- [ ] **Step 4: Run the test and confirm it passes.**

Run: `go test ./internal/cli/ -count=1 -run DoctorNetwork -v`
Expected: PASS.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/cli/...`
Expected: `ok`. If a doctor golden test lists every check, add the new line to its expected output.

- [ ] **Step 6: Commit.**

```bash
git add internal/cli/commands.go internal/cli/doctor_network_test.go
git commit -m "doctor: show the proxy and certificate roots GraphLume downloads through"
```

---

### Task 10: The inferred tsconfig is written outside the user's project

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/indexer/run.go:269-293` (TS native command);
  - `internal/indexer/run.go:566-612` (dockerNodeCommand);
  - `internal/indexer/run.go:839-870` (fallbackCommand);
  - `internal/indexer/run.go:960-966` (isWorkspaceStandIn);
  - the tests that assert `--infer-tsconfig`: `fallback_test.go:81-95`, `tsworkspace_test.go:384-412`, `dockerhome_test.go:220-228`.
- Do not touch: `internal/pipeline/*`. The ledger's `inferredTsconfigs` is left as is, for the write-failure fallback.
- Done when: `go test -race ./internal/indexer/...` passes and `grep -rn -- '--infer-tsconfig' internal/indexer/*.go | grep -v _test` shows only the write-failure fallbacks.

**Files:**
- Create: `internal/indexer/inferred.go`
- Create: `internal/indexer/inferred_test.go`
- Modify: `internal/indexer/run.go`
- Modify: `internal/indexer/fallback_test.go`, `tsworkspace_test.go`, `dockerhome_test.go`

- [ ] **Step 1: Write the failing test.** Create `internal/indexer/inferred_test.go`:

```go
package indexer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readTsconfig(t *testing.T, dir string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "tsconfig.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// Same decision as scip-typescript's --infer-tsconfig (inferTsconfig.js in
// 0.3.14): TypeScript sources mean the defaults; JavaScript only means
// allowJs. Written outside the project, so the project is never touched.
func TestWriteInferredTsconfigMatchesUpstreamDecision(t *testing.T) {
	ts := writeFiles(t, t.TempDir(), map[string]string{"src/a.ts": "export const a = 1"})
	out := filepath.Join(t.TempDir(), "web-inferred")
	if err := writeInferredTsconfig(out, ts, ts); err != nil {
		t.Fatal(err)
	}
	m := readTsconfig(t, out)
	if co, _ := m["compilerOptions"].(map[string]any); co["allowJs"] == true {
		t.Fatalf("allowJs set for a TypeScript project: %v", m)
	}
	inc, _ := m["include"].([]any)
	if len(inc) != 1 || inc[0] != filepath.ToSlash(ts)+"/**/*" {
		t.Fatalf("include = %v", inc)
	}
	if _, err := os.Stat(filepath.Join(ts, "tsconfig.json")); !os.IsNotExist(err) {
		t.Fatal("a tsconfig.json was written into the project")
	}

	js := writeFiles(t, t.TempDir(), map[string]string{"index.js": "module.exports = 1"})
	out2 := filepath.Join(t.TempDir(), "js-inferred")
	if err := writeInferredTsconfig(out2, js, js); err != nil {
		t.Fatal(err)
	}
	if co, _ := readTsconfig(t, out2)["compilerOptions"].(map[string]any); co["allowJs"] != true {
		t.Fatal("JavaScript-only project not given allowJs")
	}
}

func TestInferredScanSkipsNodeModules(t *testing.T) {
	js := writeFiles(t, t.TempDir(), map[string]string{"index.js": "1", "node_modules/x/index.d.ts": "export {}"})
	out := filepath.Join(t.TempDir(), "i")
	if err := writeInferredTsconfig(out, js, js); err != nil {
		t.Fatal(err)
	}
	if co, _ := readTsconfig(t, out)["compilerOptions"].(map[string]any); co["allowJs"] != true {
		t.Fatal("a .d.ts under node_modules made a JavaScript project look like TypeScript")
	}
}

func TestNativeTSCommandUsesOutOfTreeInferredConfig(t *testing.T) {
	root := writeFiles(t, t.TempDir(), map[string]string{"package.json": `{}`, "a.ts": "export {}"})
	out := t.TempDir()
	e := &Executor{RunnerKind: RunnerNative}
	p := Project{Language: LangTypeScript, Dir: ".", Markers: []string{"package.json"}}
	cmd, err := e.command(Installed{Indexer: SCIPTypeScript, Path: "/bin/scip-typescript"}, p, "", root, root, out, filepath.Join(out, "typescript.scip"))
	if err != nil {
		t.Fatal(err)
	}
	if hasArg(cmd.Args, "--infer-tsconfig") || argAfter(cmd.Args, "--cwd") != root || !strings.HasSuffix(cmd.Args[len(cmd.Args)-1], inferredDirSuffix) {
		t.Fatalf("args = %v", cmd.Args)
	}
}

func TestDockerTSCommandUsesContainerPaths(t *testing.T) {
	root := writeFiles(t, t.TempDir(), map[string]string{"frontend/package.json": `{}`, "frontend/a.ts": "export {}"})
	out := t.TempDir()
	e := &Executor{Runner: newFakeRunner("docker"), RunnerKind: RunnerDocker}
	p := Project{Language: LangTypeScript, Dir: "frontend", Markers: []string{"package.json"}}
	cmd, err := e.dockerNodeCommand(Installed{Indexer: SCIPTypeScript, Image: "img@sha256:x"}, p, "frontend", root, out, filepath.Join(out, "ts.scip"))
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(cmd.Args, " ")
	if strings.Contains(joined, "--infer-tsconfig") || !strings.Contains(joined, "--cwd /work/frontend") {
		t.Fatalf("args = %s", joined)
	}
	b, _ := os.ReadFile(filepath.Join(out, slugFor(p)+inferredDirSuffix, "tsconfig.json"))
	if !strings.Contains(string(b), `"/work/frontend/**/*"`) {
		t.Fatalf("tsconfig = %s", b)
	}
}
```

`newFakeRunner("docker")` (helper_test.go:42) puts docker on the fake PATH. `dockerNodeCommand` never calls `Run`, so no handler is needed.

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/indexer/ -count=1 -run 'Inferred|OutOfTreeInferred|DockerTSCommandUsesContainer'`
Expected: FAIL to build: `undefined: writeInferredTsconfig`, `inferredDirSuffix`.

- [ ] **Step 3: Implement it.** Create `internal/indexer/inferred.go`:

```go
package indexer

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// inferredDirSuffix names the directory, beside the index in the output
// directory, that holds the tsconfig GraphLume infers for a project that has
// none.
const inferredDirSuffix = "-inferred"

// inferScanLimit matches scip-typescript's own inference, which stops after
// 1000 directory entries.
const inferScanLimit = 1000

// writeInferredTsconfig writes into dir the tsconfig scip-typescript's
// --infer-tsconfig would have written into the project itself
// (inferTsconfig.js, 0.3.14): the TypeScript defaults when the project has a
// .ts or .tsx file in its first 1000 entries, allowJs when it has only
// JavaScript. Unlike that flag, nothing is written into the project.
//
// projectDir is the project as the indexer will see it (a container path
// under docker); scanDir is the same directory on this machine, which is
// what is read. Globs use forward slashes, which TypeScript accepts on every
// platform.
func writeInferredTsconfig(dir, projectDir, scanDir string) error {
	hasTS := false
	seen := 0
	_ = filepath.WalkDir(scanDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable entry is skipped, as upstream skips it
		}
		seen++
		if seen > inferScanLimit {
			return filepath.SkipAll
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", ".git", ".graphlume":
				return filepath.SkipDir
			}
			return nil
		}
		n := d.Name()
		if (strings.HasSuffix(n, ".ts") || strings.HasSuffix(n, ".tsx")) && !strings.HasSuffix(n, ".d.ts") {
			hasTS = true
			return filepath.SkipAll
		}
		return nil
	})
	base := strings.TrimSuffix(filepath.ToSlash(projectDir), "/")
	compilerOptions := map[string]any{}
	if !hasTS {
		compilerOptions["allowJs"] = true
	}
	cfg := map[string]any{
		"compilerOptions": compilerOptions,
		"include":         []string{base + "/**/*"},
		// TypeScript's default exclude, which an explicit include does not
		// bring with it when the tsconfig lives elsewhere.
		"exclude": []string{base + "/node_modules", base + "/bower_components", base + "/jspm_packages"},
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "tsconfig.json"), b, 0o600)
}

// isInferredStandIn reports whether args run scip-typescript on an inferred
// tsconfig GraphLume wrote.
func isInferredStandIn(args []string) bool {
	return len(args) > 0 && hasArg(args, "--cwd") && strings.HasSuffix(args[len(args)-1], inferredDirSuffix)
}
```

Upstream stops at the first `.ts`/`.tsx`, and it also counts a `.d.ts`. Excluding `.d.ts` outside node_modules is deliberate: a JavaScript project that ships a hand-written `index.d.ts` then gets `allowJs`. That gives more coverage, never less, because `allowJs` only adds files. Record this in the comment if you keep it. To match upstream exactly instead, drop the `.d.ts` exclusion; the tests still pass.

In `internal/indexer/run.go`, in `case SCIPTypeScript:` (line ~284), replace

```go
			} else {
				// Decided by a file NAME, never by its contents.
				args = append(args, "--infer-tsconfig")
			}
```

with

```go
			} else if dir := filepath.Join(outDir, slugFor(p)+inferredDirSuffix); writeInferredTsconfig(dir, projectDir, projectDir) == nil {
				// What --infer-tsconfig decides, written beside the index
				// instead of into the user's project.
				args = []string{"index", "--cwd", projectDir, "--output", indexPath, dir}
			} else {
				// The output directory could not be written: the flag, as
				// before, whose tsconfig.json the staging ledger covers.
				args = append(args, "--infer-tsconfig")
			}
```

In `dockerNodeCommand`, replace

```go
	case LangTypeScript:
		args = append(args, "index", "--output", outIndex)
		if !p.hasMarker("tsconfig.json") {
			args = append(args, "--infer-tsconfig")
		}
```

with

```go
	case LangTypeScript:
		if !p.hasMarker("tsconfig.json") {
			name := slugFor(p) + inferredDirSuffix
			hostProject := filepath.Join(repoRoot, filepath.FromSlash(rel))
			if writeInferredTsconfig(filepath.Join(outDir, name), workdir, hostProject) == nil {
				args = append(args, "index", "--cwd", workdir, "--output", outIndex, outMount+"/"+name)
				break
			}
			args = append(args, "index", "--output", outIndex, "--infer-tsconfig")
			break
		}
		args = append(args, "index", "--output", outIndex)
```

In `fallbackCommand`:

(a) Replace the workspace stand-in retry body

```go
		retry := cmd
		retry.Args = []string{"index", "--output", argAfter(cmd.Args, "--output"), "--infer-tsconfig"}
		return retry, true
```

with

```go
		retry := cmd
		if dir := work + inferredDirSuffix; writeInferredTsconfig(dir, cmd.Dir, cmd.Dir) == nil {
			retry.Args = []string{"index", "--cwd", cmd.Dir, "--output", argAfter(cmd.Args, "--output"), dir}
		} else {
			retry.Args = []string{"index", "--output", argAfter(cmd.Args, "--output"), "--infer-tsconfig"}
		}
		return retry, true
```

(b) Change the condition `inst.Indexer == SCIPTypeScript && !hasArg(cmd.Args, "--cwd") && tsconfigUnusable(res)` to `inst.Indexer == SCIPTypeScript && (!hasArg(cmd.Args, "--cwd") || isInferredStandIn(cmd.Args)) && tsconfigUnusable(res)`.

Update these existing tests:
- `fallback_test.go:89`: change the cmd args to `[]string{"index", "--cwd", project, "--output", "/out/web.scip", t.TempDir() + "/web" + inferredDirSuffix}`. The assertion stays as it is.
- `tsworkspace_test.go:396-399` ("A project that is not a workspace root is inferred as before"): replace `if !hasArg(cmd.Args, "--infer-tsconfig")` with `if !isInferredStandIn(cmd.Args)`.
- `tsworkspace_test.go:409` (`TestWorkspaceStandInFallsBackToTheInferredTsconfigOnce`): replace the condition with `if !ok || !isInferredStandIn(retry.Args) || argAfter(retry.Args, "--cwd") != root || argAfter(retry.Args, "--output") != "/o/ts.scip" {`.
- `dockerhome_test.go:226`: replace `if !strings.Contains(tsJoined, "--infer-tsconfig") {` with `if !strings.Contains(tsJoined, inferredDirSuffix) {`. The error text becomes `"missing inferred tsconfig for ts project: %s"`. That test passes `"/repo"` as repoRoot, so the scan reads nothing and the write goes into `/tmp/out/…`. If `/tmp/out` cannot be created on the CI host, change that test's outDir to `t.TempDir()`.
- `sveltekit_test.go:116` and `orchestrate_test.go:433` assert the flag's *absence*, so they still pass.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/indexer/ -count=1 -run 'Inferred|OutOfTreeInferred|DockerTSCommand|Fallback|WorkspaceStandIn|DockerHome|Svelte' -v`
Expected: all PASS.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/indexer/... ./internal/pipeline/...`
Expected: `ok`.

- [ ] **Step 6: Commit.**

```bash
git add internal/indexer/inferred.go internal/indexer/inferred_test.go internal/indexer/run.go internal/indexer/fallback_test.go internal/indexer/tsworkspace_test.go internal/indexer/dockerhome_test.go
git commit -m "indexers: a TypeScript project with no tsconfig is indexed without writing one into it"
```

---

### Task 11: Stray staged files are swept outside a compiler pass (doctor, and fix in Task 23)

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/pipeline/staging.go:1-130`;
  - `internal/pipeline/compilerindex.go:205-242` (pass lock + recoverStaged);
  - `internal/pipeline/staging_test.go:14-66`;
  - `internal/cli/commands.go:1025-1045`.
- Do not touch: `RunCompilerIndexers`'s own recovery.
- Done when: `go test -race ./internal/pipeline/ -run SweepStaged && go test -race ./internal/cli/ -run DoctorStaged` passes.

Depends on: Task 10. The leftover inferred tsconfigs are from runs made before Task 10.

**Files:**
- Modify: `internal/pipeline/staging.go`
- Modify: `internal/pipeline/staging_test.go`
- Modify: `internal/cli/commands.go`
- Create: `internal/cli/doctor_staged_test.go`

- [ ] **Step 1: Write the failing tests.** Append to `internal/pipeline/staging_test.go`:

```go
func TestSweepStagedReportsWithoutRemovingAndRemovesWhenAsked(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, CompilerIndexDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	mirror := filepath.Join(root, "App.vue.ts")
	_ = os.WriteFile(mirror, []byte("x"), 0o600)
	if err := writeStagingLedger(dir, []string{mirror}, nil); err != nil {
		t.Fatal(err)
	}
	pending, err := SweepStaged(root, false)
	if err != nil || pending.Staged != 1 || pending.Removed != 0 {
		t.Fatalf("dry run = %+v, %v", pending, err)
	}
	if _, err := os.Stat(mirror); err != nil {
		t.Fatal("a dry run removed a file")
	}
	done, err := SweepStaged(root, true)
	if err != nil || done.Removed != 1 {
		t.Fatalf("sweep = %+v, %v", done, err)
	}
	if _, err := os.Stat(mirror); !os.IsNotExist(err) {
		t.Fatal("staged file survived the sweep")
	}
}

func TestSweepStagedLeavesARunningPassAlone(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, CompilerIndexDir)
	_ = os.MkdirAll(dir, 0o700)
	lock, err := acqfs.TryLock(filepath.Join(dir, "pass.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Unlock() }()
	if _, err := SweepStaged(root, true); !errors.Is(err, ErrPassRunning) {
		t.Fatalf("err = %v, want ErrPassRunning", err)
	}
}
```

Add the imports `errors` and `acqfs "github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"`.

Create `internal/cli/doctor_staged_test.go`:

```go
package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
)

func TestDoctorStagedCheckWarnsOnLeftovers(t *testing.T) {
	root := t.TempDir()
	if c := stagedFilesCheck(root); c.Status != "ok" {
		t.Fatalf("clean repo: %+v", c)
	}
	dir := filepath.Join(root, pipeline.CompilerIndexDir)
	_ = os.MkdirAll(dir, 0o700)
	_ = os.WriteFile(filepath.Join(dir, "staged-files.json"), []byte(`[{"path":"`+filepath.ToSlash(filepath.Join(root, "x.vue.ts"))+`","sha256":"00"}]`), 0o600)
	_ = os.WriteFile(filepath.Join(root, "x.vue.ts"), []byte("y"), 0o600)
	if c := stagedFilesCheck(root); c.Status != "warn" || c.Remedy == "" {
		t.Fatalf("leftover not reported: %+v", c)
	}
}
```

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/pipeline/ -count=1 -run SweepStaged` and `go test ./internal/cli/ -count=1 -run DoctorStaged`
Expected: FAIL to build: `undefined: SweepStaged`, `ErrPassRunning`, `stagedFilesCheck`.

- [ ] **Step 3: Implement it.** Append to `internal/pipeline/staging.go`, and add the imports `errors` and `acqfs`:

```go
// ErrPassRunning means a compiler pass holds the repository's pass lock:
// its staged files are in use and are not swept.
var ErrPassRunning = errors.New("a compiler pass is running in this repository")

// StagedSweep is what SweepStaged found or did.
type StagedSweep struct {
	Staged   int      // files the ledger lists that are still on disk
	Removed  int      // of those, removed (only when asked)
	Leftover []string // inferred tsconfig.json files reported, never removed
}

// SweepStaged handles what a compiler pass that died left in the tree, from
// outside any pass: doctor reports it (remove false), `indexers fix --safe`
// removes it (remove true). It takes the pass lock first, so files a running
// pass is using are never touched, and it removes exactly what recoverStaged
// would: files still byte-for-byte as GraphLume wrote them.
func SweepStaged(root string, remove bool) (StagedSweep, error) {
	dir := filepath.Join(root, CompilerIndexDir)
	var out StagedSweep
	raw, err := os.ReadFile(filepath.Join(dir, stagingLedger)) //nolint:gosec // G304: this package's own ledger
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	lock, err := acqfs.TryLock(filepath.Join(dir, "pass.lock"))
	if err != nil {
		if errors.Is(err, acqfs.ErrLocked) {
			return out, ErrPassRunning
		}
		return out, err
	}
	defer func() { _ = lock.Unlock() }()
	var entries []stagedFile
	if json.Unmarshal(raw, &entries) == nil {
		for _, e := range entries {
			if !insideRootResolved(root, e.Path) {
				continue
			}
			if fi, err := os.Lstat(e.Path); err == nil && fi.Mode().IsRegular() {
				out.Staged++
			}
		}
	}
	if !remove {
		return out, nil
	}
	out.Removed, out.Leftover = recoverStaged(dir, root)
	return out, nil
}
```

Add to `internal/cli/commands.go`, next to `networkTrustCheck`:

```go
// stagedFilesCheck reports files a compiler pass that died left in the
// repository: Vue and notebook mirrors, pyrightconfig.json files.
func stagedFilesCheck(root string) check {
	s, err := pipeline.SweepStaged(root, false)
	switch {
	case errors.Is(err, pipeline.ErrPassRunning):
		return check{Name: "staged files", Status: "ok", Detail: "a compiler pass is running; its files are in use"}
	case err != nil:
		return check{Name: "staged files", Status: "warn", Detail: err.Error()}
	case s.Staged > 0:
		return check{Name: "staged files", Status: "warn",
			Detail: fmt.Sprintf("%d file(s) an interrupted compiler pass wrote are still in the repository", s.Staged),
			Remedy: "run `graphlume indexers fix --safe`, or any resolve, to remove the ones still exactly as GraphLume wrote them"}
	}
	return check{Name: "staged files", Status: "ok", Detail: "none left behind"}
}
```

In `newDoctorCmd`, after the network check from Task 9, add:

```go
			if root := cfg.RepoRoot; root != "" {
				checks = append(checks, stagedFilesCheck(root))
			}
```

Add the `errors` and `internal/pipeline` imports if they are missing.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/pipeline/ -count=1 -run SweepStaged -v && go test ./internal/cli/ -count=1 -run DoctorStaged -v`
Expected: PASS.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/pipeline/... ./internal/cli/...`
Expected: `ok`.

- [ ] **Step 6: Commit.**

```bash
git add internal/pipeline/staging.go internal/pipeline/staging_test.go internal/cli/commands.go internal/cli/doctor_staged_test.go
git commit -m "doctor: report files an interrupted compiler pass left in the repository"
```

---

### Task 12: Vue mirrors in a shadow directory (`vue_mirrors: shadow`)

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/pipeline/compilerindex_vue.go:60-120`;
  - `internal/pipeline/compilerindex.go:340-372` (staging and cleanup);
  - `internal/resolve/scip/paths.go:265-300` (cleanDocumentPath);
  - `internal/indexer/run.go:269-293` (TS command, after Task 10);
  - `internal/indexer/run.go:1008-1068` (writeStandInTsconfig).
- Do not touch: Svelte shadows (`svelteshadow.go`).
- Done when: `go test -race ./internal/pipeline/ -run VueShadow && go test -race ./internal/resolve/scip/ -run Shadow && go test -race ./internal/indexer/ -run VueShadow` passes.

Depends on: Task 1, Task 10.

Design (V2, see Correction 6):
- Each mirror goes to `<projectDir>/.graphlume/shadow/<rel>.vue.ts`, and a marker file `<projectDir>/.graphlume/shadow/.graphlume-vue-shadow` is written beside them.
- The indexer sees the marker and runs scip-typescript on a stand-in tsconfig in the output directory. That tsconfig extends the project's tsconfig, if there is one, and sets `rootDirs: [projectDir, shadow]` and an absolute `include` of both. TypeScript then resolves `./App.vue` from `main.ts` to the shadow's `App.vue.ts`, and a component's own relative imports resolve across both.
- `cleanDocumentPath` removes the `.graphlume/shadow/` segment, so the documents land on `<rel>.vue`.

**Files:**
- Modify: `internal/pipeline/compilerindex_vue.go`
- Create: `internal/pipeline/vueshadow_test.go`
- Modify: `internal/pipeline/compilerindex.go` (stager switch, cache mode, shadow cleanup)
- Modify: `internal/resolve/scip/paths.go`
- Modify: `internal/resolve/scip/paths_test.go`
- Modify: `internal/indexer/run.go` (TS command)
- Create: `internal/indexer/vueshadow.go`
- Create: `internal/indexer/vueshadow_test.go`

- [ ] **Step 1: Write the failing tests.** Create `internal/pipeline/vueshadow_test.go`:

```go
package pipeline

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

func TestStageVueShadowWritesOnlyUnderTheShadow(t *testing.T) {
	root := t.TempDir()
	comp := filepath.Join(root, "web", "src", "App.vue")
	_ = os.MkdirAll(filepath.Dir(comp), 0o750)
	_ = os.WriteFile(comp, []byte("<script setup lang=\"ts\">\nconst a = 1\n</script>\n"), 0o600)
	written := stageVueShadow(root, []indexer.Project{{Language: indexer.LangTypeScript, Dir: "web"}})
	shadow := filepath.Join(root, "web", indexer.VueShadowDir)
	want := filepath.Join(shadow, "src", "App.vue.ts")
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("mirror missing: %v", err)
	}
	if _, err := os.Stat(comp + ".ts"); !os.IsNotExist(err) {
		t.Fatal("a mirror was written beside the component")
	}
	if _, err := os.Stat(filepath.Join(shadow, indexer.VueShadowMarker)); err != nil {
		t.Fatal("no marker")
	}
	for _, p := range written {
		_ = os.Remove(p)
	}
	pruneVueShadows(root, []indexer.Project{{Language: indexer.LangTypeScript, Dir: "web"}})
	if _, err := os.Stat(filepath.Join(root, "web", ".graphlume")); !os.IsNotExist(err) {
		t.Fatal("empty shadow directories left in the project")
	}
}

func TestPruneVueShadowsKeepsAUserFile(t *testing.T) {
	root := t.TempDir()
	mine := filepath.Join(root, ".graphlume", "shadow", "notes.txt")
	_ = os.MkdirAll(filepath.Dir(mine), 0o750)
	_ = os.WriteFile(mine, []byte("x"), 0o600)
	pruneVueShadows(root, []indexer.Project{{Language: indexer.LangTypeScript, Dir: "."}})
	if _, err := os.Stat(mine); err != nil {
		t.Fatal("a file GraphLume did not write was removed")
	}
}
```

Append to `internal/resolve/scip/paths_test.go`:

```go
func TestCleanDocumentPathMapsTheVueShadowBack(t *testing.T) {
	for in, want := range map[string]string{
		".graphlume/shadow/src/App.vue.ts":     "src/App.vue",
		"web/.graphlume/shadow/src/App.vue.ts": "web/src/App.vue",
		"src/.graphlume/shadowy/x.ts":          "src/.graphlume/shadowy/x.ts",
	} {
		if got, ok := cleanDocumentPath(in); !ok || got != want {
			t.Errorf("cleanDocumentPath(%q) = %q,%v want %q", in, got, ok, want)
		}
	}
}
```

Create `internal/indexer/vueshadow_test.go`:

```go
package indexer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTSCommandUsesTheVueShadowStandIn(t *testing.T) {
	root := writeFiles(t, t.TempDir(), map[string]string{
		"package.json": `{}`, "tsconfig.json": `{"compilerOptions":{"strict":true}}`,
		VueShadowDir + "/" + VueShadowMarker: "", VueShadowDir + "/src/App.vue.ts": "export default {}",
	})
	out := t.TempDir()
	e := &Executor{RunnerKind: RunnerNative}
	p := Project{Language: LangTypeScript, Dir: ".", Markers: []string{"package.json", "tsconfig.json"}}
	cmd, err := e.command(Installed{Indexer: SCIPTypeScript, Path: "/bin/scip-typescript"}, p, "", root, root, out, filepath.Join(out, "ts.scip"))
	if err != nil {
		t.Fatal(err)
	}
	last := cmd.Args[len(cmd.Args)-1]
	if argAfter(cmd.Args, "--cwd") != root || !strings.HasSuffix(last, vueShadowDirSuffix) {
		t.Fatalf("args = %v", cmd.Args)
	}
	b, _ := os.ReadFile(filepath.Join(last, "tsconfig.json"))
	for _, want := range []string{`"extends"`, `"rootDirs"`, filepath.ToSlash(filepath.Join(root, VueShadowDir))} {
		if !strings.Contains(string(b), want) {
			t.Errorf("stand-in lacks %s: %s", want, b)
		}
	}
}
```

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/pipeline/ -count=1 -run 'VueShadow|PruneVueShadows'`, `go test ./internal/resolve/scip/ -count=1 -run Shadow` and `go test ./internal/indexer/ -count=1 -run VueShadow`
Expected: the first and third FAIL to build (`undefined: stageVueShadow`, `indexer.VueShadowDir`, `VueShadowMarker`, `vueShadowDirSuffix`). The second FAILs with `cleanDocumentPath(".graphlume/shadow/src/App.vue.ts") = ".graphlume/shadow/src/App.vue"`.

- [ ] **Step 3: Implement it.** Create `internal/indexer/vueshadow.go`:

```go
package indexer

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// VueShadowDir is where, with vue_mirrors: shadow, the .vue mirrors of a
// TypeScript project are written, relative to the project directory.
const VueShadowDir = ".graphlume/shadow"

// VueShadowMarker, inside VueShadowDir, says the shadow is GraphLume's and
// current for this pass.
const VueShadowMarker = ".graphlume-vue-shadow"

const vueShadowDirSuffix = "-vueshadow"

// vueShadowStandIn writes, into dir, a tsconfig that sees the project and its
// Vue shadow as one tree (rootDirs), and returns dir. It reports false when
// the project has no shadow.
func vueShadowStandIn(projectDir, dir string) (string, bool) {
	shadow := filepath.Join(projectDir, filepath.FromSlash(VueShadowDir))
	if _, err := os.Stat(filepath.Join(shadow, VueShadowMarker)); err != nil {
		return "", false
	}
	pd, sd := filepath.ToSlash(projectDir), filepath.ToSlash(shadow)
	cfg := map[string]any{
		"compilerOptions": map[string]any{"rootDirs": []string{pd, sd}, "allowJs": true, "noEmit": true},
		"include":         []string{pd + "/**/*.ts", pd + "/**/*.tsx", pd + "/**/*.js", sd + "/**/*.ts"},
		"exclude":         []string{pd + "/node_modules", pd + "/dist"},
	}
	if own := filepath.Join(projectDir, "tsconfig.json"); fileExists(own) {
		cfg["extends"] = filepath.ToSlash(own)
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil || os.MkdirAll(dir, 0o750) != nil || os.WriteFile(filepath.Join(dir, "tsconfig.json"), b, 0o600) != nil {
		return "", false
	}
	return dir, true
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}
```

If `fileExists` already exists in the package (`grep -n "func fileExists" internal/indexer/*.go`), delete this copy.

In `internal/indexer/run.go` `case SCIPTypeScript:` (native), put the Vue shadow check first. Replace the line `if !p.hasMarker("tsconfig.json") {` with:

```go
		if dir, ok := vueShadowStandIn(projectDir, filepath.Join(outDir, slugFor(p)+vueShadowDirSuffix)); ok {
			args = []string{"index", "--cwd", projectDir, "--output", indexPath, dir}
		} else if !p.hasMarker("tsconfig.json") {
```

The rest of the chain, including its closing brace, stays as it is.

In `internal/pipeline/compilerindex_vue.go`, add the following (and import `strings` and `io/fs` if missing):

```go
// stageVueShadow is stageSFCMirrors for vue_mirrors: shadow: each mirror is
// written under <project>/.graphlume/shadow at the component's relative
// path, never beside the component. Returns every file written (the marker
// included), for the ledger and for cleanup.
func stageVueShadow(root string, projects []indexer.Project) []string {
	var out []string
	for _, p := range projects {
		if p.Language != indexer.LangTypeScript {
			continue
		}
		projDir := filepath.Join(root, filepath.FromSlash(p.Dir))
		shadow := filepath.Join(projDir, filepath.FromSlash(indexer.VueShadowDir))
		wrote := false
		_ = filepath.WalkDir(projDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil //nolint:nilerr // skipped in staging
			}
			if d.IsDir() {
				switch d.Name() {
				case "node_modules", ".nuxt", ".svelte-kit", ".output", ".git", "dist", "build", ".graphlume":
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".vue") {
				return nil
			}
			relRoot, err := filepath.Rel(root, path)
			if err != nil {
				return nil //nolint:nilerr // skipped
			}
			src, err := readRegular(root, filepath.ToSlash(relRoot), 0)
			if err != nil || len(src) == 0 {
				return nil //nolint:nilerr // skipped
			}
			tsSrc, ok := transformVueToTS(src)
			if !ok {
				return nil
			}
			relProj, _ := filepath.Rel(projDir, path)
			mirror := filepath.Join(shadow, relProj+".ts")
			if err := os.MkdirAll(filepath.Dir(mirror), 0o750); err != nil {
				return nil //nolint:nilerr // skipped
			}
			w, err := os.OpenFile(mirror, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // GraphLume's shadow directory
			if err != nil {
				return nil //nolint:nilerr // exists: not ours to overwrite
			}
			_, werr := w.Write(tsSrc)
			if cerr := w.Close(); werr != nil || cerr != nil {
				_ = os.Remove(mirror) //nolint:gosec // the file this callback created
				return nil            //nolint:nilerr // skipped
			}
			out = append(out, mirror)
			wrote = true
			return nil
		})
		if wrote {
			marker := filepath.Join(shadow, indexer.VueShadowMarker)
			if os.WriteFile(marker, nil, 0o600) == nil {
				out = append(out, marker)
			}
		}
	}
	return out
}

// pruneVueShadows removes the shadow directories of projects once their
// files are gone, bottom up, and only directories that are empty: a file
// GraphLume did not write keeps its directory.
func pruneVueShadows(root string, projects []indexer.Project) {
	for _, p := range projects {
		projDir := filepath.Join(root, filepath.FromSlash(p.Dir))
		shadow := filepath.Join(projDir, filepath.FromSlash(indexer.VueShadowDir))
		var dirs []string
		_ = filepath.WalkDir(shadow, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				dirs = append(dirs, path)
			}
			return nil
		})
		for i := len(dirs) - 1; i >= 0; i-- {
			_ = os.Remove(dirs[i]) // fails, harmlessly, when not empty
		}
		_ = os.Remove(filepath.Join(projDir, ".graphlume")) // only when now empty
	}
}
```

The marker file is empty. `writeStagingLedger` records it with the SHA-256 of empty content, so `recoverStaged` removes it after a crash like any other staged file.

In `internal/pipeline/compilerindex.go`:
- Replace `record(stageVueMirrors(opts.Root, toRunProjects(toRun)))` (line 368) with:

```go
		if cfg.IndexerVueMirrors == config.VueMirrorsShadow {
			record(stageVueShadow(opts.Root, toRunProjects(toRun)))
		} else {
			record(stageVueMirrors(opts.Root, toRunProjects(toRun)))
		}
```

- In the deferred cleanup that removes `written` (lines ~349-356), after the loop add `pruneVueShadows(opts.Root, toRunProjects(toRun))`. That function is a no-op when no shadow exists.
- In the mode computation (line ~292-302), add:

```go
			if cfg.IndexerVueMirrors == config.VueMirrorsShadow && s.Project.Language == indexer.LangTypeScript {
				mode += "+vue-shadow"
			}
```

`cfg` is `opts.Config`, assigned at line 173. Import `internal/config` if it is not imported already.

In `internal/resolve/scip/paths.go` `cleanDocumentPath`, add this directly after `c := path.Clean(s)` and its `..` check:

```go
	// A Vue mirror in the shadow directory (vue_mirrors: shadow) stands for
	// the component at the same path without the shadow segment.
	const shadow = ".graphlume/shadow/"
	if strings.HasPrefix(c, shadow) {
		c = strings.TrimPrefix(c, shadow)
	} else if i := strings.Index(c, "/"+shadow); i >= 0 {
		c = c[:i+1] + c[i+1+len(shadow):]
	}
```

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/pipeline/ -count=1 -run 'VueShadow|PruneVueShadows' -v && go test ./internal/resolve/scip/ -count=1 -run 'Shadow|CleanDocument' -v && go test ./internal/indexer/ -count=1 -run VueShadow -v`
Expected: all PASS.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/pipeline/... ./internal/resolve/scip/... ./internal/indexer/...`
Expected: `ok`.

- [ ] **Step 6: Commit.**

```bash
git add internal/pipeline/compilerindex_vue.go internal/pipeline/vueshadow_test.go internal/pipeline/compilerindex.go internal/resolve/scip/paths.go internal/resolve/scip/paths_test.go internal/indexer/run.go internal/indexer/vueshadow.go internal/indexer/vueshadow_test.go
git commit -m "indexers: vue_mirrors: shadow writes Vue mirrors under the project's .graphlume/shadow instead of beside each component"
```

---
### Task 13: The containerised Java build runs on a disposable copy, hardened, with its caches outside the repository (`container_workcopy`)

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/indexer/run.go:106-140` (Executor.Run);
  - `internal/indexer/run.go:435-525` (dockerJavaCommand);
  - `internal/indexer/runner.go:73-100` (Command);
  - `internal/indexer/java.go:20-36` (javaArgs);
  - `internal/indexer/dockerhome_test.go:26-110`.
- Do not touch: `dockerNodeCommand` (TS and Python containers have no build), the native Java path.
- Done when: `go test -race ./internal/indexer/ -run 'WorkCopy|DockerJava|JavaArgs'` passes.

Depends on: Task 1.

`container_workcopy: true` turns on all four of the following together. Each one alone changes what the container can see, and they are tested as one unit:
1. **Work copy.** Under Docker, the repository is copied to a temporary directory, excluding `.git target build .gradle node_modules .graphlume`, and the copy is what is mounted at `/work`. Under Podman, the checkout is mounted as an overlay (`:O`, with writes discarded) with `--userns=keep-id`, and nothing is copied.
2. **Hardening.** `--cap-drop=ALL --security-opt=no-new-privileges --pids-limit=4096 --read-only --tmpfs /tmp:rw,exec,nosuid,size=2g`.
3. **targetroot.** `--targetroot /out/<slug>-targetroot` keeps SemanticDB output out of the work tree. The directory is removed after the run.
4. **jvm-home.** A persistent host directory `<user cache>/graphlume/jvm-home` is mounted at `/jvm-home` and is `HOME` and `user.home`. Maven, Gradle and coursier caches persist between runs, owned by the invoking uid. A named volume would be root-owned (Correction 8). When `mount_local_artifacts` is on, `~/.m2` is mounted over `/jvm-home/.m2`.

**Files:**
- Create: `internal/indexer/workcopy.go`
- Create: `internal/indexer/workcopy_test.go`
- Modify: `internal/indexer/runner.go` (Command gains an unexported `cleanup`)
- Modify: `internal/indexer/run.go` (Run defers cleanup; dockerJavaCommand)
- Modify: `internal/indexer/java.go` (javaArgsWith)
- Modify: `internal/indexer/java_args_test.go`

- [ ] **Step 1: Write the failing tests.** Create `internal/indexer/workcopy_test.go`:

```go
package indexer

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestMakeWorkCopyExcludesBuildOutputAndVCS(t *testing.T) {
	src := writeFiles(t, t.TempDir(), map[string]string{
		"pom.xml": "<project/>", "src/main/java/A.java": "class A {}",
		".git/HEAD": "ref", "target/classes/A.class": "x", "node_modules/x/index.js": "x", ".graphlume/index.db": "x",
	})
	dir, cleanup, err := makeWorkCopy(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"pom.xml", "src/main/java/A.java"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s not copied", f)
		}
	}
	for _, f := range []string{".git", "target", "node_modules", ".graphlume"} {
		if _, err := os.Stat(filepath.Join(dir, f)); !os.IsNotExist(err) {
			t.Errorf("%s copied", f)
		}
	}
	cleanup()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("work copy not removed")
	}
}

func TestMakeWorkCopySkipsLinksLeavingTheRepository(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	src := writeFiles(t, t.TempDir(), map[string]string{"pom.xml": "<project/>", "inner.txt": "x"})
	_ = os.Symlink("/etc/passwd", filepath.Join(src, "out"))
	_ = os.Symlink("inner.txt", filepath.Join(src, "in"))
	dir, cleanup, err := makeWorkCopy(src)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if _, err := os.Lstat(filepath.Join(dir, "out")); !os.IsNotExist(err) {
		t.Error("a link out of the repository was copied")
	}
	if l, err := os.Readlink(filepath.Join(dir, "in")); err != nil || l != "inner.txt" {
		t.Errorf("an inner link was not kept: %q %v", l, err)
	}
}

func dockerJavaFixture(t *testing.T, podman bool) (*Executor, string, string) {
	t.Helper()
	repo := writeFiles(t, t.TempDir(), map[string]string{"pom.xml": "<project/>", "src/A.java": "class A {}"})
	out := t.TempDir()
	t.Setenv(ToolchainDirEnv, filepath.Join(t.TempDir(), "toolchains"))
	r := newFakeRunner("docker")
	banner := "Docker version 27.0.0"
	if podman {
		banner = "podman version 5.2.0"
	}
	r.handlers["docker"] = func(Command) (Result, error) { return Result{Stdout: []byte(banner)}, nil }
	return &Executor{Runner: r, RunnerKind: RunnerDocker, ContainerWorkcopy: true}, repo, out
}

func TestDockerJavaWorkCopyHardensAndMountsACopy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uid")
	}
	e, repo, out := dockerJavaFixture(t, false)
	p := Project{Language: LangJava, Dir: ".", Markers: []string{"pom.xml"}}
	cmd, err := e.dockerJavaCommand(Installed{Indexer: SCIPJava, Image: "img@sha256:x"}, p, "", repo, out, filepath.Join(out, "java.scip"))
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(cmd.Args, " ")
	for _, want := range []string{"--cap-drop=ALL", "--security-opt=no-new-privileges", "--pids-limit=4096", "--read-only",
		"--tmpfs /tmp:rw,exec,nosuid,size=2g", "HOME=/jvm-home", "-Duser.home=/jvm-home", "--targetroot /out/" + slugFor(p) + "-targetroot"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %s", want, joined)
		}
	}
	if slices.Contains(cmd.Args, repo+":/work") {
		t.Fatal("the checkout itself was mounted")
	}
	if cmd.cleanup == nil {
		t.Fatal("no cleanup for the work copy")
	}
	cmd.cleanup()
}

func TestDockerJavaUnderPodmanUsesAnOverlay(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uid")
	}
	e, repo, out := dockerJavaFixture(t, true)
	p := Project{Language: LangJava, Dir: ".", Markers: []string{"pom.xml"}}
	cmd, err := e.dockerJavaCommand(Installed{Indexer: SCIPJava, Image: "img@sha256:x"}, p, "", repo, out, filepath.Join(out, "java.scip"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cmd.Args, repo+":/work:O") || !slices.Contains(cmd.Args, "--userns=keep-id") {
		t.Fatalf("args = %v", cmd.Args)
	}
}

func TestDockerJavaWithoutWorkcopyIsUnchanged(t *testing.T) {
	e, repo, out := dockerJavaFixture(t, false)
	e.ContainerWorkcopy = false
	p := Project{Language: LangJava, Dir: ".", Markers: []string{"pom.xml"}}
	cmd, err := e.dockerJavaCommand(Installed{Indexer: SCIPJava, Image: "img@sha256:x"}, p, "", repo, out, filepath.Join(out, "java.scip"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cmd.Args, repo+":/work") || slices.Contains(cmd.Args, "--read-only") {
		t.Fatalf("default changed: %v", cmd.Args)
	}
}
```

Append to `internal/indexer/java_args_test.go`:

```go
func TestJavaArgsWithTargetrootComesBeforeTheBuildArgs(t *testing.T) {
	p := Project{Language: LangJava, Markers: []string{"pom.xml"}}
	args := javaArgsWith(p, "/out/x.scip", "/out/x-targetroot", false)
	dash := slices.Index(args, "--")
	tr := slices.Index(args, "--targetroot")
	if tr < 0 || dash < 0 || tr > dash || args[tr+1] != "/out/x-targetroot" {
		t.Fatalf("args = %v", args)
	}
	if !slices.Equal(javaArgs(p, "/o"), javaArgsWith(p, "/o", "", false)) {
		t.Fatal("javaArgs changed")
	}
}
```

Add `"slices"` to that file's imports if it is missing.

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/indexer/ -count=1 -run 'WorkCopy|DockerJava|JavaArgsWith'`
Expected: FAIL to build: `undefined: makeWorkCopy`, `javaArgsWith`, `cmd.cleanup undefined`.

- [ ] **Step 3: Implement it.**

(a) `internal/indexer/runner.go`, add to `type Command struct` after `Timeout`:

```go
	// cleanup, when set, is called by Executor.Run once every attempt with
	// this command has ended: it removes what building the command made (a
	// work copy of the repository).
	cleanup func()
```

(b) `internal/indexer/run.go` `Run`, directly after the `cmd, err := e.command(...)` error check (line 124), add:

```go
	if cmd.cleanup != nil {
		defer cmd.cleanup()
	}
```

(c) `internal/indexer/java.go`, add:

```go
// javaArgsWith is javaArgs with scip-java's SemanticDB output directory
// moved to targetroot (empty: scip-java's default, inside the build tree)
// and, when offline, the build tool told to resolve nothing from the
// network. Both scip-java flags come before `--`; the offline flag is a
// build-tool argument and comes after it.
func javaArgsWith(p Project, indexPath, targetroot string, offline bool) []string {
	args := []string{"index", "--output", indexPath}
	if targetroot != "" {
		args = append(args, "--targetroot", targetroot)
	}
	tool := javaBuildTool(p)
	if tool != "" {
		args = append(args, "--build-tool="+tool)
	}
	extra := javaBuildArgs(p)
	if offline && tool == "gradle" {
		extra = append(append([]string(nil), extra...), "--offline")
	}
	if len(extra) > 0 {
		args = append(args, "--")
		args = append(args, extra...)
	}
	return args
}
```

and change `javaArgs`'s body to `return javaArgsWith(p, indexPath, "", false)`.

(d) Create `internal/indexer/workcopy.go`:

```go
package indexer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// workCopySkip are directories a build regenerates or never reads; copying
// them would only cost time and hand the container more than it needs.
var workCopySkip = map[string]bool{".git": true, "target": true, "build": true, ".gradle": true, "node_modules": true, ".graphlume": true}

// maxWorkCopyBytes bounds a work copy. A repository bigger than this is
// refused rather than filling the temp disk.
const maxWorkCopyBytes = 8 << 30

// makeWorkCopy copies the repository at src into a new temporary directory
// for one containerised build, and returns it with the function that removes
// it. The build can write anything there; nothing reaches the checkout.
//
// Regular files are copied; a symbolic link is kept only when it is
// relative and stays inside the repository; anything else (a device, a
// socket, a link out) is left out.
func makeWorkCopy(src string) (string, func(), error) {
	dst, err := os.MkdirTemp("", "graphlume-work-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dst) }
	var total int64
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil //nolint:nilerr // an unreadable entry is left out
		}
		rel, rerr := filepath.Rel(src, p)
		if rerr != nil || rel == "." {
			return nil //nolint:nilerr // the root itself
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			if workCopySkip[d.Name()] {
				return filepath.SkipDir
			}
			return os.MkdirAll(target, 0o750)
		case d.Type()&fs.ModeSymlink != 0:
			link, lerr := os.Readlink(p)
			if lerr != nil || filepath.IsAbs(link) {
				return nil //nolint:nilerr // an absolute link is left out
			}
			resolved := filepath.Join(filepath.Dir(p), link)
			if r, e := filepath.Rel(src, resolved); e != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
				return nil
			}
			return os.Symlink(link, target)
		case d.Type().IsRegular():
			fi, ierr := d.Info()
			if ierr != nil {
				return nil //nolint:nilerr // vanished
			}
			total += fi.Size()
			if total > maxWorkCopyBytes {
				return fmt.Errorf("repository is larger than %d bytes; set container_workcopy: false to build on the checkout", int64(maxWorkCopyBytes))
			}
			return copyFile(p, target, fi.Mode().Perm())
		}
		return nil
	})
	if err != nil {
		cleanup()
		return "", nil, err
	}
	return dst, cleanup, nil
}

func copyFile(src, dst string, perm fs.FileMode) error {
	in, err := os.Open(src) //nolint:gosec // G304: a file of the repository being copied
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm|0o600) //nolint:gosec // inside a fresh temp dir
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// isPodman reports whether the "docker" command is Podman (a podman-docker
// shim, or an alias), whose volumes support the :O overlay.
func isPodman(r Runner, docker string) bool {
	res, err := r.Run(context.Background(), probeCommand(docker, []string{"--version"}))
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(res.Stdout)+string(res.Stderr)), "podman")
}

// JVMHomeDir is the persistent home a containerised Java build gets with
// container_workcopy: Maven, Gradle and coursier caches, kept between runs,
// owned by the invoking user. Beside the toolchains, in the user cache.
func JVMHomeDir() string {
	tc := ToolchainsDir()
	if tc == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(tc), "jvm-home")
}

var errNoJVMHome = errors.New("no user cache directory for the JVM home")
```

Check `probeCommand`'s signature (toolchain.go:192). If it is not `(path string, args []string) Command`, adapt the call. `errNoJVMHome` is used in (e).

(e) In `dockerJavaCommand`, replace the block from `args := []string{` through the end of the `if uid := currentUser(); uid != "" { ... }` block, and the three lines that append the image, entry and javaArgs, with:

```go
	repoMount := repoRoot + ":" + workMount
	var cleanup func()
	var targetroot string
	if e.ContainerWorkcopy {
		if isPodman(e.Runner, docker) {
			repoMount = repoRoot + ":" + workMount + ":O"
		} else {
			copyDir, done, err := makeWorkCopy(repoRoot)
			if err != nil {
				return Command{}, errs.Wrap(errs.KindUnsupported, "indexer.Run", fmt.Errorf("copy the repository for the container build: %w", err))
			}
			repoMount, cleanup = copyDir+":"+workMount, done
		}
		name := slugFor(p) + "-targetroot"
		targetroot = outMount + "/" + name
		hostTR := filepath.Join(outDir, name)
		prev := cleanup
		cleanup = func() {
			_ = os.RemoveAll(hostTR)
			if prev != nil {
				prev()
			}
		}
	}
	args := []string{"run", "--rm", "-v", repoMount, "-v", outDir + ":" + outMount, "-w", workdir}
	if e.ContainerWorkcopy {
		args = append(args, "--cap-drop=ALL", "--security-opt=no-new-privileges", "--pids-limit=4096",
			"--read-only", "--tmpfs", "/tmp:rw,exec,nosuid,size=2g")
		if strings.HasSuffix(repoMount, ":O") {
			args = append(args, "--userns=keep-id")
		}
	}
	if uid := currentUser(); uid != "" {
		args = append(args, "-u", uid)
		home := outMount
		if e.ContainerWorkcopy {
			jh := JVMHomeDir()
			if jh == "" {
				if cleanup != nil {
					cleanup()
				}
				return Command{}, errs.Wrap(errs.KindInternal, "indexer.Run", errNoJVMHome)
			}
			if err := os.MkdirAll(jh, 0o750); err != nil {
				if cleanup != nil {
					cleanup()
				}
				return Command{}, errs.Wrap(errs.KindInternal, "indexer.Run", err)
			}
			const jvmHome = "/jvm-home"
			args = append(args, "-v", jh+":"+jvmHome)
			home = jvmHome
		}
		// (Keep the existing comments about HOME and user.home here.)
		args = append(args, "-e", "HOME="+home, "-e", "JDK_JAVA_OPTIONS=-Duser.home="+home)
		if e.MountLocalArtifacts {
			if h, err := os.UserHomeDir(); err == nil {
				if m2 := filepath.Join(h, ".m2"); dirExists(m2) {
					args = append(args, "-v", m2+":"+home+"/.m2")
				}
			}
		}
	}
	args = append(args, inst.Image)
	args = append(args, inst.DockerEntryOr("scip-java")...)
	args = append(args, javaArgsWith(p, outMount+"/"+filepath.Base(indexPath), targetroot, false)...)

	return Command{Path: docker, Args: args, Env: os.Environ(), cleanup: cleanup}, nil
```

Keep the explanatory comment blocks of the original function. They still describe `HOME`, `user.home` and `.m2` correctly. Move each one above the line it explains.

The existing `dockerhome_test.go` tests run with `ContainerWorkcopy` false, so they still see `HOME=/out` and `repo:/work`.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/indexer/ -count=1 -run 'WorkCopy|DockerJava|JavaArgs' -v`
Expected: all PASS, including the existing `TestDockerJavaCommand*`.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/indexer/...`
Expected: `ok`.

- [ ] **Step 6: Commit.**

```bash
git add internal/indexer/workcopy.go internal/indexer/workcopy_test.go internal/indexer/runner.go internal/indexer/run.go internal/indexer/java.go internal/indexer/java_args_test.go
git commit -m "indexers: container_workcopy: the Java container builds a disposable copy, hardened, with caches kept outside the repository"
```

---

### Task 14: The Java container runs offline from a warmed cache (`java_offline`)

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/indexer/run.go` dockerJavaCommand (after Task 13);
  - `internal/indexer/java.go` javaArgsWith (Task 13);
  - `internal/indexer/workcopy.go` JVMHomeDir;
  - `internal/indexer/orchestrate.go:450-560` (planStep, the Java block).
- Do not touch: the native Java path.
- Done when: `go test -race ./internal/indexer/ -run 'JavaOffline'` passes.

Depends on: Task 13.

Offline needs everything the build would fetch to be present already:
- the Maven or Gradle dependencies in `jvm-home/.m2` and `jvm-home/.gradle`;
- the JDK that scip-java's wrapper fetches through coursier into `jvm-home/.cache/coursier` (Correction 7).

A successful online run with `container_workcopy` writes `jvm-home/.graphlume-warmed`. With `java_offline: true`:
- when the marker is present, the run gets `--network=none`, `-e MAVEN_ARGS=-o` (Maven ≥3.9; the image has 3.10.0) or gradle `--offline`;
- when the marker is absent, the step stays online and its Advisory says the next run can be offline.

`java_offline` without `container_workcopy` is ignored, with an advisory, because offline mode needs the persistent jvm-home.

**Files:**
- Modify: `internal/indexer/run.go`
- Modify: `internal/indexer/workcopy.go`
- Modify: `internal/indexer/orchestrate.go`
- Create: `internal/indexer/javaoffline_test.go`

- [ ] **Step 1: Write the failing test.** Create `internal/indexer/javaoffline_test.go`:

```go
package indexer

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestJavaOfflineNeedsAWarmedHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uid")
	}
	e, repo, out := dockerJavaFixture(t, false)
	e.JavaOffline = true
	p := Project{Language: LangJava, Dir: ".", Markers: []string{"pom.xml"}}
	build := func() []string {
		cmd, err := e.dockerJavaCommand(Installed{Indexer: SCIPJava, Image: "img@sha256:x"}, p, "", repo, out, filepath.Join(out, "java.scip"))
		if err != nil {
			t.Fatal(err)
		}
		if cmd.cleanup != nil {
			cmd.cleanup()
		}
		return cmd.Args
	}
	if args := build(); slices.Contains(args, "--network=none") {
		t.Fatal("offline before the cache was warmed")
	}
	if err := os.MkdirAll(JVMHomeDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := MarkJVMHomeWarmed(); err != nil {
		t.Fatal(err)
	}
	args := build()
	if !slices.Contains(args, "--network=none") || !slices.Contains(args, "MAVEN_ARGS=-o") {
		t.Fatalf("args = %v", args)
	}
}

func TestJavaOfflineGradleGetsOfflineFlag(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uid")
	}
	e, _, out := dockerJavaFixture(t, false)
	e.JavaOffline = true
	repo := writeFiles(t, t.TempDir(), map[string]string{"build.gradle": "", "settings.gradle": ""})
	_ = os.MkdirAll(JVMHomeDir(), 0o750)
	_ = MarkJVMHomeWarmed()
	p := Project{Language: LangJava, Dir: ".", Markers: []string{"build.gradle", "settings.gradle"}}
	cmd, err := e.dockerJavaCommand(Installed{Indexer: SCIPJava, Image: "img@sha256:x"}, p, "", repo, out, filepath.Join(out, "java.scip"))
	if err != nil {
		t.Fatal(err)
	}
	defer cmd.cleanup()
	if cmd.Args[len(cmd.Args)-1] != "--offline" || !strings.Contains(strings.Join(cmd.Args, " "), "--network=none") {
		t.Fatalf("args = %v", cmd.Args)
	}
}
```

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/indexer/ -count=1 -run JavaOffline`
Expected: FAIL to build: `undefined: MarkJVMHomeWarmed`.

- [ ] **Step 3: Implement it.** Append to `internal/indexer/workcopy.go`:

```go
// jvmWarmedMarker, in JVMHomeDir, records that one containerised Java build
// completed online with this home, so its caches hold a JDK and the
// dependencies of at least one build.
const jvmWarmedMarker = ".graphlume-warmed"

// JVMHomeWarmed reports whether the JVM home has been warmed.
func JVMHomeWarmed() bool {
	h := JVMHomeDir()
	if h == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(h, jvmWarmedMarker))
	return err == nil
}

// MarkJVMHomeWarmed records a successful online build.
func MarkJVMHomeWarmed() error {
	h := JVMHomeDir()
	if h == "" {
		return errNoJVMHome
	}
	return os.WriteFile(filepath.Join(h, jvmWarmedMarker), nil, 0o600)
}
```

In `dockerJavaCommand` (after Task 13):
- compute `offline := e.ContainerWorkcopy && e.JavaOffline && JVMHomeWarmed()` before `args` is built;
- after the hardening flags, add:

```go
	if offline {
		args = append(args, "--network=none")
		if javaBuildTool(p) == "maven" {
			args = append(args, "-e", "MAVEN_ARGS=-o")
		}
	}
```

- change the last `javaArgsWith(..., targetroot, false)` to `javaArgsWith(..., targetroot, offline)`.

In `Run`, after a successful run (just before building `ex`, when `runErr == nil && res.ExitCode == 0`), add:

```go
	if inst.Indexer == SCIPJava && e.kindFor(p.Language) == RunnerDocker && e.ContainerWorkcopy && runErr == nil && res.ExitCode == 0 && !JVMHomeWarmed() {
		_ = MarkJVMHomeWarmed()
	}
```

In `internal/indexer/orchestrate.go` `planStep`, in the Java branch (where docker Java is planned; grep `LangJava` in planStep), add:

```go
	if p.Language == LangJava && plan.RunnerFor(LangJava) == RunnerDocker && plan.JavaOffline {
		switch {
		case !plan.ContainerWorkcopy:
			step.Advisory = "java_offline needs container_workcopy: true (the offline build uses its persistent cache); running online"
		case !JVMHomeWarmed():
			step.Advisory = "java_offline: the first run is online, to fill the build cache; later runs have no network"
		}
	}
```

Place it after `step` is known to be runnable, that is, after the blocks that `return step`.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/indexer/ -count=1 -run 'JavaOffline|DockerJava|WorkCopy' -v`
Expected: all PASS.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/indexer/...`
Expected: `ok`.

- [ ] **Step 6: Commit.**

```bash
git add internal/indexer/workcopy.go internal/indexer/run.go internal/indexer/orchestrate.go internal/indexer/javaoffline_test.go
git commit -m "indexers: java_offline: once the cache is warmed, the Java container build runs with no network"
```

---

### Task 15: Registry methods scoped to a list of files

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/registry/compilerproof.go:25-75`;
  - `internal/registry/contradicted.go` (whole file);
  - `internal/registry/filecaller.go:155-172`;
  - `internal/registry/callgraph.go:40-55` (the existing `json_each` use).
- Do not touch: `scipimport`.
- Done when: `go test -race ./internal/registry/ -run Scoped` passes.

**Why `json_each` and not a temp table:** temp tables belong to one connection. The registry's `*sql.DB` pools connections, so a temp table filled on one connection is invisible to a statement that gets another. `WithdrawContradictedCalls` gets away with temp tables only because it runs inside one transaction. A JSON array bound as a parameter works on every connection. JSON1 is built into modernc sqlite v1.56.0 and is already used at callgraph.go:48.

**Files:**
- Modify: `internal/registry/compilerproof.go`
- Modify: `internal/registry/contradicted.go`
- Modify: `internal/registry/filecaller.go`
- Create: `internal/registry/scoped_test.go`

- [ ] **Step 1: Write the failing test.** Create `internal/registry/scoped_test.go`. Before you write it, read how an existing registry test builds a run with files, symbols, references and edges: `grep -ln "WithdrawContradictedCalls" internal/registry/*_test.go` and open that test. Build the fixture **with the same helper calls that test uses**. The scenario is two files `a.ts` and `b.ts`, each with:
- a heuristic CALLS edge (source not 'compiler') on line 3 to `wrong`;
- a compiler CALLS edge on line 3 to `right`, where both targets are named `run`;
- one reference `run` on line 3 bound to `wrong`;
- compiler coverage recorded for both files.

```go
package registry

import (
	"context"
	"testing"
)

// The scoped methods change exactly what the whole-run ones change, but only
// in the files named.
func TestScopedWithdrawTouchesOnlyTheNamedFiles(t *testing.T) {
	ctx := context.Background()
	reg, runID := contradictedFixture(t, []string{"a.ts", "b.ts"})

	w, rb, err := reg.WithdrawContradictedCallsIn(ctx, runID, []string{"a.ts"})
	if err != nil {
		t.Fatal(err)
	}
	if w != 1 || rb != 1 {
		t.Fatalf("withdrawn=%d rebound=%d, want 1,1", w, rb)
	}
	if n := heuristicCallsIn(t, reg, runID, "b.ts"); n != 1 {
		t.Fatalf("b.ts lost its heuristic edge to a call scoped to a.ts: %d", n)
	}
	w, rb, err = reg.WithdrawContradictedCalls(ctx, runID)
	if err != nil || w != 1 || rb != 1 {
		t.Fatalf("whole run after scoped: %d %d %v (want the other file only)", w, rb, err)
	}
}

func TestScopedWithdrawEqualsWholeRun(t *testing.T) {
	ctx := context.Background()
	regA, runA := contradictedFixture(t, []string{"a.ts", "b.ts"})
	regB, runB := contradictedFixture(t, []string{"a.ts", "b.ts"})
	if _, _, err := regA.WithdrawContradictedCalls(ctx, runA); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"a.ts", "b.ts"} {
		if _, _, err := regB.WithdrawContradictedCallsIn(ctx, runB, []string{f}); err != nil {
			t.Fatal(err)
		}
	}
	if a, b := edgeDump(t, regA, runA), edgeDump(t, regB, runB); a != b {
		t.Fatalf("scoped != whole run\nwhole:\n%s\nscoped:\n%s", a, b)
	}
}

func TestClearCompilerProofInAndPruneFileCallersIn(t *testing.T) {
	ctx := context.Background()
	reg, runID := contradictedFixture(t, []string{"a.ts", "b.ts"})
	if err := reg.ClearCompilerProofIn(ctx, runID, []string{"a.ts"}); err != nil {
		t.Fatal(err)
	}
	cov := coveredPaths(t, reg, runID)
	if len(cov) != 1 || cov[0] != "b.ts" {
		t.Fatalf("coverage after scoped clear = %v", cov)
	}
	if _, err := reg.PruneFileCallersIn(ctx, runID, []string{"a.ts"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.ClearCompilerProofIn(ctx, runID, nil); err != nil {
		t.Fatalf("an empty scope must be a no-op, got %v", err)
	}
	if got := coveredPaths(t, reg, runID); len(got) != 1 {
		t.Fatalf("an empty scope cleared coverage: %v", got)
	}
}
```

Write the four helpers in the same file:
- `contradictedFixture(t, files) (*Registry, int64)`: the fixture above, built with the same calls as the existing contradicted test.
- `heuristicCallsIn(t, reg, runID, path) int`: `SELECT count(*) FROM edges WHERE index_run_id=? AND evidence_file=? AND source<>'compiler' AND kind='CALLS'`.
- `edgeDump(t, reg, runID) string`: every edge as `evidence_file:evidence_line src_name->dst_name kind source`, sorted and joined with `\n`, plus every reference as `file:line name resolution resolution_source resolved_name`, sorted.
- `coveredPaths(t, reg, runID) []string`: `SELECT f.path FROM compiler_coverage c JOIN files f ON f.id=c.file_id WHERE c.index_run_id=? ORDER BY 1`.

All four query through `reg.db`, which is accessible because the test is in package `registry`.

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/registry/ -count=1 -run Scoped`
Expected: FAIL to build: `reg.WithdrawContradictedCallsIn undefined`, `ClearCompilerProofIn`, `PruneFileCallersIn`.

- [ ] **Step 3: Implement it.**

(a) `internal/registry/contradicted.go`. Add a scope parameter to the query: append to `contradictedSQL`, after its final `)`, the line

```sql
	   AND (?2 IS NULL OR h.evidence_file IN (SELECT value FROM json_each(?2)))
```

and change the `WHERE h.index_run_id = ?` at its top to `WHERE h.index_run_id = ?1`. (The rest of the query uses no other `?`.) Then rename the body of `WithdrawContradictedCalls` to an unexported `withdrawContradicted(ctx, runID int64, scope any) (int, int, error)`. Its `INSERT ... contradictedSQL` exec becomes `tx.ExecContext(ctx, \`INSERT INTO contradicted_edge (id) \`+contradictedSQL, runID, scope)`. Then add:

```go
// WithdrawContradictedCalls removes, run-wide, the heuristic call edges a
// compiler proved false. See withdrawContradicted.
func (r *Registry) WithdrawContradictedCalls(ctx context.Context, runID int64) (withdrawn, rebound int, err error) {
	return r.withdrawContradicted(ctx, runID, nil)
}

// WithdrawContradictedCallsIn is WithdrawContradictedCalls for the heuristic
// edges whose evidence is in one of paths. The verdict on an edge depends
// only on edges and references of its own line, so withdrawing file by file
// removes exactly what one run-wide call would, provided no later write adds
// a compiler edge on a line already judged; the streaming pass defers files
// that can still get one (see pipeline.importStreamed). An empty paths is a
// no-op.
func (r *Registry) WithdrawContradictedCallsIn(ctx context.Context, runID int64, paths []string) (withdrawn, rebound int, err error) {
	if len(paths) == 0 {
		return 0, 0, nil
	}
	scope, err := json.Marshal(paths)
	if err != nil {
		return 0, 0, err
	}
	return r.withdrawContradicted(ctx, runID, string(scope))
}
```

Add `"encoding/json"` to the imports. The re-bind `UPDATE` later in the function uses a bare `?` for runID. Because the INSERT statement is separate, the `?1/?2` numbering applies only to the INSERT, and the UPDATE is unchanged.

(b) `internal/registry/compilerproof.go`, add after `ClearCompilerProof`:

```go
// ClearCompilerProofIn is ClearCompilerProof for the files named by
// repository path: their coverage rows, and the ruled-out and installed
// marks on their references. An empty paths is a no-op.
func (r *Registry) ClearCompilerProofIn(ctx context.Context, runID int64, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	scope, err := json.Marshal(paths)
	if err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("registry: clear compiler proof in: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM compiler_coverage
		 WHERE index_run_id = ?1
		   AND file_id IN (SELECT id FROM files WHERE index_run_id = ?1 AND path IN (SELECT value FROM json_each(?2)))`,
		runID, string(scope)); err != nil {
		return fmt.Errorf("registry: clear compiler coverage in: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE symbol_references SET resolution_source = ''
		 WHERE index_run_id = ?1 AND resolution_source IN (?3, ?4)
		   AND file_id IN (SELECT id FROM files WHERE index_run_id = ?1 AND path IN (SELECT value FROM json_each(?2)))`,
		runID, string(scope), ResolutionSourceRuledOut, ResolutionSourceInstalled); err != nil {
		return fmt.Errorf("registry: clear ruled-out references in: %w", err)
	}
	return tx.Commit()
}
```

Add the `"encoding/json"` import if it is missing.

(c) `internal/registry/filecaller.go`, add after `PruneFileCallers`:

```go
// PruneFileCallersIn is PruneFileCallers for the synthetic callers of the
// files named. An empty paths is a no-op.
func (r *Registry) PruneFileCallersIn(ctx context.Context, runID int64, paths []string) (int, error) {
	if len(paths) == 0 {
		return 0, nil
	}
	scope, err := json.Marshal(paths)
	if err != nil {
		return 0, err
	}
	res, err := r.db.ExecContext(ctx, `
		DELETE FROM symbols
		 WHERE index_run_id = ?1 AND kind = 'file'
		   AND file_id IN (SELECT id FROM files WHERE index_run_id = ?1 AND path IN (SELECT value FROM json_each(?2)))
		   AND NOT EXISTS (SELECT 1 FROM edges e WHERE e.src_id = symbols.id)
		   AND NOT EXISTS (SELECT 1 FROM edges e WHERE e.dst_id = symbols.id)`, runID, string(scope))
	if err != nil {
		return 0, fmt.Errorf("registry: prune file callers in: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
```

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/registry/ -count=1 -run 'Scoped|ClearCompilerProofIn|Contradicted' -v`
Expected: all PASS, including the existing contradicted tests, which now go through `withdrawContradicted(…, nil)`.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/registry/...`
Expected: `ok`.

- [ ] **Step 6: Commit.**

```bash
git add internal/registry/compilerproof.go internal/registry/contradicted.go internal/registry/filecaller.go internal/registry/scoped_test.go
git commit -m "registry: clear proof, withdraw contradicted calls and prune file callers for a list of files"
```

---

### Task 16: `Proof.ApplyScoped`, `Covered`, `Uncover`

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/resolve/scipimport/proof.go:60-180` (Proof struct, cover);
  - `internal/resolve/scipimport/proof.go:295-340` (Apply's start);
  - `internal/resolve/scipimport/proof.go:500-530` (ruledOut);
  - this plan's Correction 5.
- Do not touch: `Apply`.
- Done when: `go test -race ./internal/resolve/scipimport/ -run 'ApplyScoped|Uncover'` passes.

Depends on: Task 15.

**Files:**
- Modify: `internal/resolve/scipimport/proof.go`
- Create: `internal/resolve/scipimport/proof_scoped_test.go`

- [ ] **Step 1: Write the failing test.** Create `internal/resolve/scipimport/proof_scoped_test.go`. Before you write it, find how an existing proof test opens a registry with indexed files (`grep -ln "NewProof()" internal/resolve/scipimport/*_test.go`) and reuse that helper to make a run with files `a.ts` and `b.ts`.

```go
package scipimport

import (
	"context"
	"sort"
	"testing"
)

func TestApplyScopedRecordsOnlyTheNamedFilesAndWritesNoVerdicts(t *testing.T) {
	ctx := context.Background()
	reg, runID := proofFixture(t, "a.ts", "b.ts") // helper: a run whose files table has these paths
	p := NewProof()
	p.coverForTest("a.ts", "scip-typescript")
	p.coverForTest("b.ts", "scip-typescript")

	n, err := p.ApplyScoped(ctx, reg, runID, []string{"a.ts"})
	if err != nil || n != 1 {
		t.Fatalf("ApplyScoped = %d, %v", n, err)
	}
	langs, err := reg.CoveredLanguages(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	_ = langs // coverage is checked through Covered paths below
	got := coveredPathsOf(t, reg, runID)
	if len(got) != 1 || got[0] != "a.ts" {
		t.Fatalf("covered = %v", got)
	}
}

func TestCoveredIsACopyAndUncoverDrops(t *testing.T) {
	p := NewProof()
	p.coverForTest("a.ts", "scip-typescript")
	p.coverForTest("b.ts", "scip-typescript")
	c := p.Covered()
	delete(c, "a.ts")
	if len(p.Covered()) != 2 {
		t.Fatal("Covered returned the live map")
	}
	p.Uncover([]string{"a.ts"})
	keys := make([]string, 0)
	for k := range p.Covered() {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) != 1 || keys[0] != "b.ts" {
		t.Fatalf("after Uncover = %v", keys)
	}
}
```

Write `proofFixture` and `coveredPathsOf` in the same file. `coveredPathsOf` reads `compiler_coverage` joined to `files`, through whatever raw DB handle the existing test helper exposes; if none does, use `reg.CompilerCoverage(ctx, runID, false)` and read `CheckedLanguage.Files`. Remove the `CoveredLanguages` lines if that method's signature differs. They are not load-bearing.

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/resolve/scipimport/ -count=1 -run 'ApplyScoped|Uncover'`
Expected: FAIL to build: `p.ApplyScoped undefined`, `coverForTest`, `Covered`, `Uncover`.

- [ ] **Step 3: Implement it.** Append to `internal/resolve/scipimport/proof.go`:

```go
// ApplyScoped writes the coverage of the files named, and nothing else: no
// ruled-out marks, no installed-copy marks, no withdrawals. Those verdicts
// depend on every index of the pass (Proof.own grows with each import, and a
// reference ruled out after the first index can be owned after the second),
// so they are written only by Apply, once, at the end. Coverage of a file is
// final once the file's project is imported: the file was read. Returns the
// number of files recorded.
func (p *Proof) ApplyScoped(ctx context.Context, reg *registry.Registry, runID int64, paths []string) (int, error) {
	if len(paths) == 0 {
		return 0, nil
	}
	if err := reg.ClearCompilerProofIn(ctx, runID, paths); err != nil {
		return 0, err
	}
	byTool := map[string][]string{}
	for _, path := range paths {
		if tool, ok := p.covered[path]; ok {
			byTool[tool] = append(byTool[tool], path)
		}
	}
	tools := make([]string, 0, len(byTool))
	for t := range byTool {
		tools = append(tools, t)
	}
	sort.Strings(tools)
	total := 0
	for _, t := range tools {
		n, err := reg.RecordCompilerCoverage(ctx, runID, t, byTool[t])
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// Covered returns a copy of the covered files: repository path to the tool
// that read it.
func (p *Proof) Covered() map[string]string {
	out := make(map[string]string, len(p.covered))
	for k, v := range p.covered {
		out[k] = v
	}
	return out
}

// Uncover forgets that paths were read: files changed after their index was
// imported, whose coverage the final Apply must not record.
func (p *Proof) Uncover(paths []string) {
	for _, path := range paths {
		delete(p.covered, path)
	}
}
```

Add the test-only helper to the test file:

```go
func (p *Proof) coverForTest(path, tool string) { p.covered[path] = tool }
```

Check that `p.covered` is a `map[string]string` keyed by repository path, as `Apply`'s loop `for path, tool := range p.covered` at proof.go:313 shows. If `NewProof` leaves it nil, have `coverForTest` initialise it.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/resolve/scipimport/ -count=1 -run 'ApplyScoped|Uncover' -v`
Expected: PASS.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/resolve/scipimport/...`
Expected: `ok`.

- [ ] **Step 6: Commit.**

```bash
git add internal/resolve/scipimport/proof.go internal/resolve/scipimport/proof_scoped_test.go
git commit -m "scipimport: record one project's compiler coverage without waiting for the rest of the pass"
```

---

### Task 17: Streaming proof in background enrichment (`streaming_proof`), gated on streamed == batch

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/pipeline/compilerindex.go:160-175` (marked);
  - `internal/pipeline/compilerindex.go:340-600` (staging, the two execution branches, the import loop, the final Apply);
  - `internal/pipeline/compilerstream.go` (whole file);
  - `internal/pipeline/compilerindex_background_test.go`;
  - `internal/resolve/scipimport/import.go:255-280` (MarkScope's sharing rule);
  - `internal/registry/read.go:20-40` (MutationSeq).
- Do not touch: the foreground path, `internal/cli/enrich.go` (W4 owns the lock hand-off), `internal/pipeline/incremental*.go`.
- Done when: `go test -race ./internal/pipeline/ -run 'Streamed|Background'` passes.

**Depends on:** Task 15, Task 16, **W0 Task "equivalence oracle"** (the shared `resolvedState` dump used as the gate) and **W4 Task "ticketed lock hand-off"**. W4's hand-off makes `BeforeImport` cheap to take once per project. Until it lands, this task uses the existing `BeforeImport` contract (`func(ctx) (runID, release, error)`, callable more than once; see compilerindex.go:80). If W4 renames it, adapt the single call site in `importStreamed`. If W0's oracle is not yet merged, use the local `streamDump` below. Once W0's oracle exists, add it as a second assertion.

Behaviour, with `streaming_proof: true` and only in the background path (`opts.BeforeImport != nil`):
- The indexers run through `startIndexStream`, as in the foreground path, instead of `indexer.Execute` followed by importing everything.
- For each finished step, in plan order:
  1. `BeforeImport` takes the lock. If the run it returns differs from the first one, the pass is abandoned: the remaining steps are marked `Skipped = "the index was replaced while enriching; the next resolve imports it"`.
  2. If `MutationSeq` moved since our last release, start a fresh `SharedTables` and `MarkScope`, because another writer has changed the run (see the MarkScope doc).
  3. Compute `changedFiles` and the skip set again.
  4. Import.
  5. `ApplyScoped` + `WithdrawContradictedCallsIn` + `PruneFileCallersIn` on this project's **settled** files.
  6. `MarkMutated`; record `MutationSeq`; release.
- A file is **deferred** when any of these holds:
  - more than one project so far covers it;
  - it lies under the directory of a project not yet imported;
  - it lies outside the importing project's own directory.

  Deferred files get coverage and withdrawal only in the final pass.
- Final pass under the lock: compute changed files again and `Uncover` them. Then run exactly the batch sequence: `proof.Apply` → `WithdrawContradictedCalls` → `PruneFileCallers`. The final pass is the batch path's own code, so the end state equals batch whenever the per-project writes are a subset of what it writes. The gate test checks this.

**Files:**
- Create: `internal/pipeline/compilerstream_proof.go`
- Create: `internal/pipeline/streamproof_test.go`
- Modify: `internal/pipeline/compilerindex.go`

- [ ] **Step 1: Write the failing test.** Create `internal/pipeline/streamproof_test.go`:

```go
package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// twoProjects is repoWith for two TypeScript projects, web/ and api/, each
// with an a.ts defining hello.
func twoProjects(t *testing.T) (string, *registry.Registry, int64, *store.DB) {
	t.Helper()
	root := t.TempDir()
	for p, c := range map[string]string{
		"web/package.json": `{"name":"web"}`, "web/a.ts": "function hello() {\n}\n",
		"api/package.json": `{"name":"api"}`, "api/a.ts": "function hello() {\n}\n",
	} {
		full := filepath.Join(root, filepath.FromSlash(p))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "auto", "cafe")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"web", "api"} {
		fid, err := w.AddFile(ctx, &model.File{Path: dir + "/a.ts", Language: "typescript", ContentHash: "v1"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: "hello", FQN: dir + "/a.ts:hello",
			Range: model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 3}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return root, reg, run.ID, db
}

// streamDump is the state the proof decides: edges, coverage, and reference
// resolutions, in a stable text form.
func streamDump(t *testing.T, db *store.DB, runID int64) string {
	t.Helper()
	var lines []string
	q := func(prefix, sql string) {
		rows, err := db.QueryContext(context.Background(), sql, runID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			_ = rows.Scan(ptrs...)
			lines = append(lines, prefix+fmt.Sprint(vals...))
		}
	}
	q("edge ", `SELECT s.fqn, d.fqn, e.kind, e.confidence, e.source, e.evidence_file, e.evidence_line FROM edges e JOIN symbols s ON s.id=e.src_id JOIN symbols d ON d.id=e.dst_id WHERE e.index_run_id=?`)
	q("cov ", `SELECT f.path, c.tool FROM compiler_coverage c JOIN files f ON f.id=c.file_id WHERE c.index_run_id=?`)
	q("ref ", `SELECT f.path, r.start_line, r.name, r.resolution, r.resolution_source FROM symbol_references r JOIN files f ON f.id=r.file_id WHERE r.index_run_id=?`)
	q("sym ", `SELECT fqn, kind, confidence FROM symbols WHERE index_run_id=?`)
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func streamingConfig(on bool) CompilerIndexOptions {
	cfg := autoConfig()
	cfg.IndexerStreamingProof = on
	return CompilerIndexOptions{Config: cfg}
}

func TestStreamedProofEqualsBatch(t *testing.T) {
	ctx := context.Background()
	run := func(stream bool) (string, int) {
		root, reg, runID, db := twoProjects(t)
		fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
		opts := streamingConfig(stream)
		opts.Root, opts.Runner = root, fake
		locks := 0
		opts.BeforeImport = func(context.Context) (int64, func(), error) { locks++; return runID, func() {}, nil }
		out := RunCompilerIndexers(ctx, reg, runID, opts)
		if out.Err != nil {
			t.Fatal(out.Err)
		}
		return streamDump(t, db, runID), locks
	}
	batch, batchLocks := run(false)
	streamed, streamLocks := run(true)
	if batch != streamed {
		t.Fatalf("streamed != batch\nbatch:\n%s\nstreamed:\n%s", batch, streamed)
	}
	if batchLocks != 1 || streamLocks != 3 {
		t.Fatalf("locks: batch %d (want 1), streamed %d (want one per project plus the final pass)", batchLocks, streamLocks)
	}
}

func TestStreamedProofShowsCoverageBeforeTheLastProject(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, db := twoProjects(t)
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
	opts := streamingConfig(true)
	opts.Root, opts.Runner = root, fake
	var seen []int
	opts.BeforeImport = func(context.Context) (int64, func(), error) {
		var n int
		_ = db.QueryRowContext(ctx, `SELECT count(*) FROM compiler_coverage WHERE index_run_id=?`, runID).Scan(&n)
		seen = append(seen, n)
		return runID, func() {}, nil
	}
	if out := RunCompilerIndexers(ctx, reg, runID, opts); out.Err != nil {
		t.Fatal(out.Err)
	}
	if len(seen) != 3 || seen[1] != 1 {
		t.Fatalf("coverage seen at each lock = %v, want [0 1 x]: the first project's file covered before the second import", seen)
	}
}

func TestStreamedProofStopsWhenTheRunIsReplaced(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, _ := twoProjects(t)
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
	opts := streamingConfig(true)
	opts.Root, opts.Runner = root, fake
	calls := 0
	opts.BeforeImport = func(context.Context) (int64, func(), error) {
		calls++
		if calls == 1 {
			return runID, func() {}, nil
		}
		return runID + 1000, func() {}, nil
	}
	out := RunCompilerIndexers(ctx, reg, runID, opts)
	skipped := 0
	for _, s := range out.Steps {
		if strings.Contains(s.Skipped, "replaced") {
			skipped++
		}
	}
	if skipped != 1 {
		t.Fatalf("steps = %+v", out.Steps)
	}
}

var _ = indexer.LangTypeScript
```

If the fake index's document `a.ts` lands at `web/a.ts` and `api/a.ts` only through `PathPrefix`, both projects' coverage is distinct and the "x" in the second test is 2 for the final pass. That is fine. Only `seen[1] == 1` is asserted.

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/pipeline/ -count=1 -run 'Streamed'`
Expected: `TestStreamedProofEqualsBatch` FAILs with `locks: batch 1 (want 1), streamed 1 (want ...3)`. The other two FAIL on their assertions. They build, because Task 1 added `IndexerStreamingProof`.

- [ ] **Step 3: Implement it.** Create `internal/pipeline/compilerstream_proof.go`:

```go
package pipeline

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/scip"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/scipimport"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

const replacedNote = "the index was replaced while enriching; the next resolve imports it"

// importStreamed is the background import with streaming_proof on: each
// project is imported, and its settled files' coverage and contradicted calls
// written, under a lock of its own, as soon as its indexer ends. The last
// lock runs the batch path's whole-run proof, which is what makes the end
// state the batch one (TestStreamedProofEqualsBatch).
func importStreamed(ctx context.Context, reg *registry.Registry, runID int64, opts CompilerIndexOptions,
	out *CompilerIndexOutcome, stream *indexStream, files []model.File) {
	proof := scipimport.NewProof()
	for _, own := range ownPackages(opts.Root, files) {
		proof.AddOwn(own[0], own[1])
	}
	shared := &scipimport.SharedTables{}
	marks := &scipimport.MarkScope{}
	var target int64
	var lastSeq int64 = -1
	coveredBy := map[string]int{} // path -> projects covering it so far

	lock := func() (func(), map[string]bool, bool) {
		id, release, err := opts.BeforeImport(ctx)
		if err != nil {
			out.Err = err
			return nil, nil, false
		}
		if target == 0 {
			target = id
		} else if id != target {
			release()
			return nil, nil, false
		}
		if seq, err := reg.MutationSeq(ctx, target); err == nil && lastSeq >= 0 && seq != lastSeq {
			// Another writer changed the run between our locks: tables and
			// settlement scope read before are stale (MarkScope's rule).
			shared = &scipimport.SharedTables{}
			marks = &scipimport.MarkScope{}
		}
		current, err := reg.Files(ctx, target)
		if err != nil {
			release()
			out.Err = err
			return nil, nil, false
		}
		return release, changedFiles(files, current), true
	}
	unlock := func(release func()) {
		reg.MarkMutated(ctx, target)
		if seq, err := reg.MutationSeq(ctx, target); err == nil {
			lastSeq = seq
		}
		release()
	}

	pendingDirs := func(after int) []string {
		var dirs []string
		for j := after + 1; j < len(out.Steps); j++ {
			if cs := &out.Steps[j]; cs.Skipped == "" {
				dirs = append(dirs, cs.Dir)
			}
		}
		return dirs
	}

	abandoned := false
	for i := range out.Steps {
		stream.await(i)
		cs := &out.Steps[i]
		if cs.Skipped != "" || (!cs.Ran && !cs.Reused) {
			continue
		}
		if abandoned {
			cs.Skipped = replacedNote
			continue
		}
		release, changed, ok := lock()
		if !ok {
			if out.Err != nil {
				return
			}
			abandoned = true
			cs.Skipped = replacedNote
			continue
		}
		before := proof.Covered()
		start := time.Now()
		impOpts := scip.Options{RepoRoot: opts.Root, MaxBytes: scip.DefaultMaxBytes, Skip: func(p string) bool { return changed[p] }}
		if cs.Dir != "" && cs.Dir != "." {
			impOpts.PathPrefix = cs.Dir
		}
		stream.importing(i)
		imp := scipimport.NewImporter(reg, target, impOpts).Collect(proof).ShareTables(shared).ShareMarkScope(marks)
		res, err := imp.Import(ctx, filepath.Join(opts.Root, filepath.FromSlash(cs.Output)))
		cs.ImportTime, cs.Import = time.Since(start), res
		if err != nil {
			cs.Err = err
			unlock(release)
			continue
		}
		var settled []string
		for path := range proof.Covered() {
			if _, had := before[path]; had {
				coveredBy[path]++ // covered again by this project
				continue
			}
			coveredBy[path] = 1
			if deferredPath(path, cs.Dir, pendingDirs(i)) {
				continue
			}
			settled = append(settled, path)
		}
		sort.Strings(settled)
		if _, err := proof.ApplyScoped(ctx, reg, target, settled); err != nil {
			cs.Err = err
		} else if w, rb, err := reg.WithdrawContradictedCallsIn(ctx, target, settled); err != nil {
			cs.Err = err
		} else {
			out.Withdrawn += w
			out.Rebound += rb
			_, _ = reg.PruneFileCallersIn(ctx, target, settled)
		}
		unlock(release)
	}
	if notImported, err := stream.finish(); err != nil {
		for _, p := range notImported {
			if cs := &out.Steps[p.idx]; cs.Skipped == "" {
				cs.Skipped = firstLine(err.Error())
			}
		}
	}
	out.ImportedInto = target
	if abandoned || target == 0 || out.Imported() == 0 || out.Err != nil {
		return
	}
	release, changed, ok := lock()
	if !ok {
		return
	}
	defer unlock(release)
	var drifted []string
	for p := range changed {
		drifted = append(drifted, p)
		out.Changed = append(out.Changed, p)
	}
	sort.Strings(out.Changed)
	proof.Uncover(drifted)
	if opts.OnPhase != nil {
		opts.OnPhase("Applying what the compilers proved to the graph")
	}
	// Exactly the batch sequence (RunCompilerIndexers' end). Withdrawn and
	// Rebound are those of the final pass: what the scoped passes removed is
	// already gone and is not counted twice.
	st, withdrawn, err := proof.Apply(ctx, reg, target)
	out.Proof = st
	out.Withdrawn, out.Rebound = withdrawn, 0
	if err != nil {
		out.Err = err
	} else if w, rb, cerr := reg.WithdrawContradictedCalls(ctx, target); cerr != nil {
		out.Err = cerr
	} else {
		out.Withdrawn += w
		out.Rebound = rb
	}
	if _, err := reg.PruneFileCallers(ctx, target); err != nil && out.Err == nil {
		out.Err = err
	}
}

// deferredPath reports whether path's proof must wait for the final pass: it
// is outside the importing project's directory, or inside a project still to
// be imported (which may cover it too).
func deferredPath(path, dir string, pending []string) bool {
	in := func(d string) bool {
		return d == "" || d == "." || path == d || strings.HasPrefix(path, d+"/")
	}
	if !in(dir) {
		return true
	}
	for _, d := range pending {
		if d != dir && in(d) {
			return true
		}
	}
	return false
}

var _ = fmt.Sprint
```

Three notes on this code:
- A file already in `before` is never in `settled`, because `coveredBy[path]++` and `continue` handle it. The ≥2-projects rule therefore holds.
- `out.Withdrawn`/`Rebound` report the final pass's numbers, so streamed and batch outcomes count the same. If you want the scoped counts too, add `StreamedWithdrawn int` to `CompilerIndexOutcome` instead of mixing them.
- Remove the `var _ = fmt.Sprint` line and the `fmt` import if they are unused.

In `internal/pipeline/compilerindex.go`:

(a) Before `if opts.BeforeImport != nil {` at line 433, add `streaming := opts.BeforeImport != nil && cfg.IndexerStreamingProof`. Change that condition to `if opts.BeforeImport != nil && !streaming {`, so the `else` (startIndexStream) branch also serves streaming.

(b) Before `var skip func(string) bool` (line 473), add:

```go
	if streaming {
		marked = true // importStreamed marks under each of its locks
		importStreamed(ctx, reg, runID, opts, &out, stream, files)
		return out
	}
```

Check that `stream.wait()` is deferred in the `else` branch (line 470), so returning here still waits for Execute.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/pipeline/ -count=1 -run 'Streamed|Background' -v`
Expected: the three streamed tests and the existing background tests PASS.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/pipeline/...`
Expected: `ok`. The streaming code runs the importer on the main goroutine and the indexers on stream goroutines. `-race` must be clean.

If W0's oracle has landed by now, add one assertion to `TestStreamedProofEqualsBatch` that compares `resolvedState` dumps (W0's helper) for the two runs.

- [ ] **Step 6: Commit.**

```bash
git add internal/pipeline/compilerstream_proof.go internal/pipeline/streamproof_test.go internal/pipeline/compilerindex.go
git commit -m "enrich: streaming_proof: each project's exact answers land when its indexer ends, not after the slowest"
```

---
### Task 18: Measure the go/types check before caching anything

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/resolve/gotypes/loader.go:79-170` (Check);
  - `internal/resolve/gotypes/loader.go:1032-1106` (loadExt);
  - `internal/resolve/gotypes/result.go:148-200` (Stats);
  - Correction 3.
- Do not touch: `internal/pipeline/*` (the callers of CheckGoTypes are in flux).
- Done when: `go test -race ./internal/resolve/gotypes/ -run DepTime` passes, and `go run ./scripts/bench/gotypestrace -root .` prints a JSON line.

**Files:**
- Modify: `internal/resolve/gotypes/loader.go`
- Modify: `internal/resolve/gotypes/result.go`
- Create: `internal/resolve/gotypes/deptime_test.go`
- Create: `scripts/bench/gotypestrace/main.go`

- [ ] **Step 1: Write the failing test.** Create `internal/resolve/gotypes/deptime_test.go`:

```go
package gotypes

import "testing"

// The time spent loading dependencies and the standard library from source is
// what an export-data cache could save; it is measured, not assumed.
func TestDepTimeIsMeasured(t *testing.T) {
	res := checkFixture(t)
	if res.Stats.Dependencies == 0 {
		t.Skip("fixture loaded no dependency")
	}
	if res.Stats.DepTime <= 0 || res.Stats.DepTime > res.Stats.Elapsed {
		t.Fatalf("DepTime = %v, Elapsed = %v", res.Stats.DepTime, res.Stats.Elapsed)
	}
}
```

- [ ] **Step 2: Run the test and confirm it fails.**

Run: `go test ./internal/resolve/gotypes/ -count=1 -run DepTime`
Expected: FAIL to build: `res.Stats.DepTime undefined`.

- [ ] **Step 3: Implement it.**

In `result.go` `Stats`, after `DependencyErrors int`, add:

```go
	// DepTime is the wall time spent loading dependency and standard-library
	// packages from source (outermost loads only, so nested loads are not
	// counted twice). It is what an export-data cache could save.
	DepTime time.Duration
```

Add the `time` import if it is missing; `Elapsed` already uses it.

In `loader.go`, add `extDepth int` to `type loader struct`, next to `extCount`. In `loadExt`, directly after the `if l.memoryExceeded() { return nil }` check, add:

```go
	if l.extDepth == 0 {
		t0 := time.Now()
		defer func() { l.stats.DepTime += time.Since(t0) }()
	}
	l.extDepth++
	defer func() { l.extDepth-- }()
```

Create `scripts/bench/gotypestrace/main.go`:

```go
// Command gotypestrace measures where gotypes.Check spends its time on a
// repository: the whole check, and the part spent loading dependencies and
// the standard library from source, which an export-data cache would save.
//
//	go run ./scripts/bench/gotypestrace -root /path/to/repo -runs 3
//
// One JSON line per run. It reads the repository and writes nothing.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/resolve/gotypes"
)

func main() {
	root := flag.String("root", ".", "repository root")
	runs := flag.Int("runs", 1, "how many runs")
	flag.Parse()
	for i := 0; i < *runs; i++ {
		res, err := gotypes.Check(context.Background(), gotypes.Options{Root: *root, Timeout: 10 * time.Minute})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		s := res.Stats
		share := 0.0
		if s.Elapsed > 0 {
			share = float64(s.DepTime) / float64(s.Elapsed)
		}
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
			"run": i + 1, "elapsed_ms": s.Elapsed.Milliseconds(), "dep_ms": s.DepTime.Milliseconds(),
			"dep_share": fmt.Sprintf("%.2f", share), "packages": s.Packages, "dependencies": s.Dependencies,
			"peak_heap_mb": s.PeakHeapMB,
		})
	}
}
```

- [ ] **Step 4: Run the test and confirm it passes, then measure.**

Run: `go test ./internal/resolve/gotypes/ -count=1 -run DepTime -v`
Expected: PASS, or SKIP when no GOROOT is found.

Run: `go run ./scripts/bench/gotypestrace -root . -runs 2`
Expected shape: `{"dep_ms":…,"dep_share":"0.xx","dependencies":…,"elapsed_ms":…,"packages":…,"peak_heap_mb":…,"run":1}`. Record both lines in the commit message body.

**Decision rule for Task 19:** go ahead only if, on this repository, `dep_ms ≥ 1500` **and** `dep_share ≥ 0.40`. If not, Task 19's executor stops after its Step 0 and reports the numbers. The cache is not built.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/resolve/gotypes/...`
Expected: `ok`.

- [ ] **Step 6: Commit.**

```bash
git add internal/resolve/gotypes/loader.go internal/resolve/gotypes/result.go internal/resolve/gotypes/deptime_test.go scripts/bench/gotypestrace
git commit -m "gotypes: measure the time spent loading dependencies from source"
```

---

### Task 19: A go/types export-data cache for dependencies and the standard library (experimental, `GRAPHLUME_GOTYPES_CACHE=1`)

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/resolve/gotypes/loader.go:79-170, 754-800, 883-897, 1032-1106`;
  - `internal/resolve/gotypes/gotypes_test.go:15-30, 178-188`;
  - `go doc golang.org/x/tools/go/gcexportdata` (v0.52.0).
- Do not touch: repository packages (only `loadExt` caches), `internal/pipeline/*`.
- Done when: `go test -race ./internal/resolve/gotypes/ -run 'ExportCache'` passes.

Depends on: Task 18, and its decision rule.

- [ ] **Step 0: Check the gate.** Run `go run ./scripts/bench/gotypestrace -root . -runs 2`. If the second run has `dep_ms < 1500` or `dep_share < 0.40`, stop here. Do not implement, and report the two lines.

**Rules. Each one has a test.**
- Only `loadExt` packages (dependencies and std) are cached. Repository packages never are.
- **Off** under `Options.Overlay`, when `GRAPHLUME_GOTYPES_CACHE` is not `1`, and when the user cache dir is unknown.
- **Never written** for a package that:
  - had a type error;
  - imports a stub (`l.stubSet`), or imports a package that has no cache key;
  - was checked after the context ended;
  - was checked after `memStopped`.
- **Key.** A SHA-256 over:
  - the format version and the executable's fingerprint (path, size, mtime);
  - `runtime.Version()`, GOOS, GOARCH, the `pure` build context's tags, release tags and CgoEnabled, and the `types.Sizes`;
  - the import path, the std flag, each matched file's name and SHA-256;
  - each direct import's own key, sorted.
- **Read.** The direct imports are found by an imports-only parse and loaded first (through the normal importer). The key is computed, and the transitive closure of the already-loaded dependencies goes into the `imports` map before `gcexportdata.Read`. The read is refused when two packages in the closure share a path.
- **Location.** `<os.UserCacheDir()>/graphlume/gotypes/<exe16>/<key[:2]>/<key>.gtx`. The test overrides it with `GRAPHLUME_GOTYPES_CACHE_DIR`. Writes are atomic (temp + rename).

`golang.org/x/tools` v0.52.0 is in the module graph and in go.sum, but it is not a direct requirement. Run `go get golang.org/x/tools@v0.52.0` and check that `git diff go.mod` adds only that one `require` line and that `go.sum` is unchanged. If go.sum changes, stop and report it.

**Files:**
- Create: `internal/resolve/gotypes/exportcache.go`
- Create: `internal/resolve/gotypes/exportcache_test.go`
- Modify: `internal/resolve/gotypes/loader.go`
- Modify: `internal/resolve/gotypes/result.go`
- Modify: `go.mod`

- [ ] **Step 1: Write the failing test.** Create `internal/resolve/gotypes/exportcache_test.go`:

```go
package gotypes

import (
	"context"
	"fmt"
	"go/build"
	"path/filepath"
	"testing"
)

func checkWith(t *testing.T, opts Options) *Result {
	t.Helper()
	needGoroot(t)
	if opts.Root == "" {
		opts.Root = filepath.Join("testdata", "proj")
	}
	res, err := Check(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func sameResult(t *testing.T, what string, a, b *Result) {
	t.Helper()
	if fmt.Sprint(useLines(a)) != fmt.Sprint(useLines(b)) {
		t.Fatalf("%s: uses differ\n%v\n%v", what, useLines(a), useLines(b))
	}
	if fmt.Sprintf("%+v", a.FileFacts()) != fmt.Sprintf("%+v", b.FileFacts()) {
		t.Fatalf("%s: file facts differ", what)
	}
}

func TestExportCacheColdWarmAndOffAgree(t *testing.T) {
	t.Setenv(exportCacheEnv, "")
	off := checkWith(t, Options{})
	t.Setenv(exportCacheEnv, "1")
	t.Setenv(exportCacheDirEnv, t.TempDir())
	cold := checkWith(t, Options{})
	warm := checkWith(t, Options{})
	if cold.Stats.CacheWrites == 0 {
		t.Skip("fixture loaded no cacheable dependency")
	}
	if warm.Stats.CacheHits == 0 {
		t.Fatalf("warm run read nothing from the cache: %+v", warm.Stats)
	}
	sameResult(t, "cold vs off", off, cold)
	sameResult(t, "warm vs off", off, warm)
}

func TestExportCacheIsKeyedByPlatform(t *testing.T) {
	t.Setenv(exportCacheEnv, "1")
	t.Setenv(exportCacheDirEnv, t.TempDir())
	for _, goos := range []string{"linux", "windows"} {
		set := func(c *build.Context) { c.GOOS = goos }
		t.Setenv(exportCacheEnv, "")
		off := checkWith(t, Options{ctxOverride: set})
		t.Setenv(exportCacheEnv, "1")
		cold := checkWith(t, Options{ctxOverride: set})
		warm := checkWith(t, Options{ctxOverride: set})
		sameResult(t, goos+" cold", off, cold)
		sameResult(t, goos+" warm", off, warm)
	}
}

func TestExportCacheIsOffUnderOverlay(t *testing.T) {
	t.Setenv(exportCacheEnv, "1")
	t.Setenv(exportCacheDirEnv, t.TempDir())
	src, err := os.ReadFile(filepath.Join("testdata", "proj", "app", "app.go"))
	if err != nil {
		t.Fatal(err)
	}
	res := checkWith(t, Options{Overlay: map[string][]byte{"app/app.go": src}})
	if res.Stats.CacheHits != 0 || res.Stats.CacheWrites != 0 {
		t.Fatalf("cache used under an overlay: %+v", res.Stats)
	}
}
```

Add `"os"` to that file's imports. The overlay holds the file's own bytes, so the result is that of a normal check; only the cache must stay unused.

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/resolve/gotypes/ -count=1 -run ExportCache`
Expected: FAIL to build: `undefined: exportCacheEnv`, `exportCacheDirEnv`, unknown field `ctxOverride`, `Stats.CacheWrites`.

- [ ] **Step 3: Implement it.**

(a) `result.go` Stats, after `DepTime`:

```go
	CacheHits   int // dependency packages read from the export-data cache
	CacheWrites int // dependency packages written to it
```

(b) `loader.go` `Options`, at the end:

```go
	// ctxOverride adjusts the build contexts before anything is read. Tests
	// use it to check another GOOS on this machine.
	ctxOverride func(*build.Context)
```

In `Check`, directly after `l.pure.CgoEnabled = false` (line 130), add:

```go
	if opts.ctxOverride != nil {
		opts.ctxOverride(&l.host)
		opts.ctxOverride(&l.pure)
		l.stats.GOOS, l.stats.GOARCH = l.host.GOOS, l.host.GOARCH
		l.sizes = types.SizesFor("gc", l.host.GOARCH)
	}
	l.cache = newExportCache(l, len(opts.Overlay) > 0)
```

Here `l.cache` is a new `cache *exportCache` field in `type loader`. The existing line `l.stats.GOOS, l.stats.GOARCH = ...` and the `l.sizes` line follow. Move the override block **after** them so the override wins.

(c) Create `internal/resolve/gotypes/exportcache.go`:

```go
package gotypes

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/tools/go/gcexportdata"
)

const (
	exportCacheEnv    = "GRAPHLUME_GOTYPES_CACHE"     // "1" turns the cache on
	exportCacheDirEnv = "GRAPHLUME_GOTYPES_CACHE_DIR" // overrides the location
	exportCacheFormat = "1"
)

type exportCache struct {
	l    *loader
	dir  string                    // "" means off
	keys map[*types.Package]string // a key for every package loaded clean, cached or not
}

func newExportCache(l *loader, overlay bool) *exportCache {
	c := &exportCache{l: l, keys: map[*types.Package]string{}}
	if overlay || l.env(exportCacheEnv) != "1" {
		return c
	}
	base := l.env(exportCacheDirEnv)
	if base == "" {
		uc, err := os.UserCacheDir()
		if err != nil || uc == "" {
			return c
		}
		base = filepath.Join(uc, "graphlume", "gotypes")
	}
	c.dir = filepath.Join(base, exeFingerprint()[:16])
	return c
}

func (c *exportCache) on() bool { return c != nil && c.dir != "" }

// exeFingerprint identifies the running binary, so a cache written by one
// build of GraphLume is never read by another (go/types and the export
// format can change between them).
func exeFingerprint() string {
	h := sha256.New()
	if exe, err := os.Executable(); err == nil {
		if fi, err := os.Stat(exe); err == nil {
			fmt.Fprintf(h, "%s\x00%d\x00%d", exe, fi.Size(), fi.ModTime().UnixNano())
		}
	}
	fmt.Fprint(h, runtime.Version())
	return hex.EncodeToString(h.Sum(nil))
}

// directImports reads the import paths of files without parsing bodies.
func directImports(files []string, data map[string][]byte) []string {
	seen := map[string]bool{}
	fset := token.NewFileSet()
	for _, f := range files {
		src, ok := data[f]
		if !ok {
			continue
		}
		af, err := parser.ParseFile(fset, f, src, parser.ImportsOnly)
		if err != nil {
			continue
		}
		for _, is := range af.Imports {
			if p, err := strconv.Unquote(is.Path.Value); err == nil && p != "C" && p != "unsafe" {
				seen[p] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// key returns the cache key for package p made of files, given its direct
// imports already loaded, or "" when one of them has no key (a stub, a
// repository package, a dirty load), which makes p uncacheable.
func (c *exportCache) key(p string, std bool, files []string, data map[string][]byte, deps map[string]*types.Package) string {
	l := c.l
	h := sha256.New()
	put := func(s string) { _, _ = io.WriteString(h, s); _, _ = h.Write([]byte{0}) }
	put(exportCacheFormat)
	put(runtime.Version())
	put(l.pure.GOOS)
	put(l.pure.GOARCH)
	put(strconv.FormatBool(l.pure.CgoEnabled))
	put(strings.Join(l.pure.BuildTags, ","))
	put(strings.Join(l.pure.ReleaseTags, ","))
	put(fmt.Sprintf("%T%v", l.sizes, l.sizes))
	put(p)
	put(strconv.FormatBool(std))
	for _, f := range files {
		sum := sha256.Sum256(data[f])
		put(filepath.Base(f))
		put(hex.EncodeToString(sum[:]))
	}
	paths := make([]string, 0, len(deps))
	for q := range deps {
		paths = append(paths, q)
	}
	sort.Strings(paths)
	for _, q := range paths {
		k, ok := c.keys[deps[q]]
		if !ok {
			return ""
		}
		put(q)
		put(k)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (c *exportCache) path(key string) string {
	return filepath.Join(c.dir, key[:2], key+".gtx")
}

type gtxHeader struct {
	Path    string            `json:"path"`
	Imports map[string]string `json:"imports"`
}

// closure is every package reachable from deps, by path, or false when two
// distinct packages share a path (a vendored copy beside the module's).
func closure(deps map[string]*types.Package) (map[string]*types.Package, bool) {
	out := map[string]*types.Package{}
	var walk func(*types.Package) bool
	walk = func(p *types.Package) bool {
		if have, ok := out[p.Path()]; ok {
			return have == p
		}
		out[p.Path()] = p
		for _, q := range p.Imports() {
			if !walk(q) {
				return false
			}
		}
		return true
	}
	for _, d := range deps {
		if !walk(d) {
			return nil, false
		}
	}
	return out, true
}

// read returns the cached package for key, or nil.
func (c *exportCache) read(key, p string, deps map[string]*types.Package) *types.Package {
	f, err := os.Open(c.path(key)) //nolint:gosec // G304: the cache GraphLume owns
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	br := bufio.NewReader(f)
	line, err := br.ReadBytes('\n')
	if err != nil {
		return nil
	}
	var hdr gtxHeader
	if json.Unmarshal(line, &hdr) != nil || hdr.Path != p {
		return nil
	}
	imports, ok := closure(deps)
	if !ok {
		return nil
	}
	if _, clash := imports[p]; clash {
		return nil
	}
	pkg, err := gcexportdata.Read(br, c.l.fset, imports, p)
	if err != nil || pkg == nil || !pkg.Complete() {
		return nil
	}
	return pkg
}

// write stores pkg under key, atomically. Errors are ignored: a cache that
// cannot be written is a cache miss next time, nothing worse.
func (c *exportCache) write(key string, pkg *types.Package, deps map[string]*types.Package) {
	hdr := gtxHeader{Path: pkg.Path(), Imports: map[string]string{}}
	for q, d := range deps {
		hdr.Imports[q] = c.keys[d]
	}
	var buf bytes.Buffer
	line, _ := json.Marshal(hdr)
	buf.Write(line)
	buf.WriteByte('\n')
	if err := gcexportdata.Write(&buf, c.l.fset, pkg); err != nil {
		return
	}
	dst := c.path(key)
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".gtx-*")
	if err != nil {
		return
	}
	_, werr := tmp.Write(buf.Bytes())
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), dst) != nil {
		_ = os.Remove(tmp.Name())
		return
	}
	c.l.stats.CacheWrites++
}
```

(d) Wire it into `loadExt`. After `files` is computed (just before `asts, _ := l.parseAll(files, true, data)`), insert:

```go
	var deps map[string]*types.Package
	var key string
	if l.cache.on() {
		deps = map[string]*types.Package{}
		di := &importer{l: l, mod: from.mod, flags: nil, std: std}
		for _, q := range directImports(files, data) {
			if pkg, err := di.ImportFrom(q, "", 0); err == nil && pkg != nil {
				deps[q] = pkg
			}
		}
		key = l.cache.key(p, std, files, data, deps)
		if key != "" {
			if pkg := l.cache.read(key, p, deps); pkg != nil {
				l.extCount++
				l.stats.Dependencies++
				l.stats.CacheHits++
				l.cache.keys[pkg] = key
				l.ext[dir] = &extEntry{pkg: pkg}
				return pkg
			}
		}
	}
```

After `pkg := l.safeCheck(&conf, p, asts, &types.Info{}, &errs)` and the stats lines, before `l.ext[dir] = &extEntry{pkg: pkg}`, insert:

```go
	if l.cache.on() && key != "" && pkg != nil && errs == 0 && l.ctx.Err() == nil && !l.memStopped && cleanImports(l, pkg, deps) {
		l.cache.keys[pkg] = key
		l.cache.write(key, pkg, deps)
	}
```

Add this to `exportcache.go`:

```go
// cleanImports reports whether every import pkg ended up with is a real,
// keyed package: none is a stub, and the checker imported nothing the
// imports-only scan did not see.
func cleanImports(l *loader, pkg *types.Package, deps map[string]*types.Package) bool {
	for _, q := range pkg.Imports() {
		if l.stubSet[q] {
			return false
		}
		if d, ok := deps[q.Path()]; !ok || d != q {
			return false
		}
		if _, ok := l.cache.keys[q]; !ok {
			return false
		}
	}
	return true
}
```

A std package with no imports, such as `errors`, gets a key from its files alone and is cached. A package above it gets a key only when all of its imports have keys. So the cache fills bottom-up, and a dirty package anywhere below a package keeps that package uncached.

`types.Package.Imports()` is populated by `types.Config.Check` for checked packages and by `gcexportdata.Read` for read ones. Both paths therefore give `closure` what it needs.

`gcexportdata.Read` in v0.52.0 reuses a package already in `imports` and adds to it only if it is incomplete (iimport.go:387), so the closure's complete packages are shared, not duplicated. This is what keeps object identity across cached and checked packages.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go get golang.org/x/tools@v0.52.0 && git diff --stat go.mod go.sum`
Expected: go.mod gains one require line; go.sum is unchanged.

Run: `go test ./internal/resolve/gotypes/ -count=1 -run 'ExportCache|Deterministic' -v`
Expected: PASS, or SKIP with no GOROOT. If a "differ" failure appears, do not loosen the comparison. Find which use or fact differs: positions of dependency objects are the usual suspect. Exclude that information from caching by making those packages uncacheable, then rerun.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/resolve/gotypes/...`
Expected: `ok`.

Then re-measure, with `GRAPHLUME_GOTYPES_CACHE=1 go run ./scripts/bench/gotypestrace -root . -runs 2`. Expected: on run 2, `dep_ms` is well below run 1's. Record both lines in the commit body.

- [ ] **Step 6: Commit.**

```bash
git add go.mod internal/resolve/gotypes/exportcache.go internal/resolve/gotypes/exportcache_test.go internal/resolve/gotypes/loader.go internal/resolve/gotypes/result.go
git commit -m "gotypes: GRAPHLUME_GOTYPES_CACHE=1 reuses checked dependency packages between runs"
```

---

### Task 20: A pulled compiler index is used only when it was built from the same build configuration

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/pipeline/compilerpull.go` (whole file);
  - `internal/pipeline/compilerindex.go:855-930` (cacheKey);
  - `internal/pipeline/compilerindex.go:1008-1030, 1110-1125` (cacheSidecar, writeCacheKey, after Task 7);
  - `internal/pipeline/stepcode.go`.
- Do not touch: the cache key's value. `TestCacheKey*` must still pass unchanged.
- Done when: `go test -race ./internal/pipeline/ -run 'Pulled|CacheKey'` passes.

Depends on: Task 7, which added `sidecarExtra`.

A pulled index (CI-built, under `PulledIndexDir`) is matched today on file hashes alone (`ImportPulled`), or on file hashes plus the tool version (`adoptPulled`). An index built with another tsconfig, another lockfile or another runner mode can therefore be imported as proof for the local tree.

After this task the sidecar records two digests:
- `BuildInputs`: the digest of the build-configuration files the cache key already reads (package.json, lock files, tsconfig*.json and its extends chain, pyproject, pom.xml and so on), **without** the node_modules/.venv modification times, which differ between machines;
- `BuildConfig`: `BuildInputs` plus the indexer, version, runner mode, language and project dir.

The new checks:
- `ImportPulled` refuses a sidecar whose `BuildInputs` is present and differs, with the new code `config_mismatch`.
- `adoptPulled` refuses one whose `BuildConfig` is present and differs.

A sidecar from an older Action, with neither field, is treated as it is today, for this release. The detail says so.

**Files:**
- Modify: `internal/pipeline/compilerindex.go`
- Modify: `internal/pipeline/compilerpull.go`
- Modify: `internal/pipeline/compilerpull_test.go`

- [ ] **Step 1: Write the failing test.** Open `internal/pipeline/compilerpull_test.go` and find the test that builds a pulled sidecar plus index and calls `ImportPulled` (`grep -n "func Test" internal/pipeline/compilerpull_test.go`). Copy its setup into a new test:

```go
func TestImportPulledRefusesAnotherBuildConfiguration(t *testing.T) {
	// <setup copied from the existing ImportPulled test: a repo with
	// package.json + a.ts, a registry run, and a pulled sidecar+index under
	// PulledIndexDir whose Files match the repo>
	//
	// Then write the sidecar again with BuildInputs from a different
	// package.json:
	sc.BuildInputs = "0000000000000000000000000000000000000000000000000000000000000000"
	writeSidecarFile(t, keyPath, sc)

	got, err := ImportPulled(ctx, reg, runID, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Code != CodeConfigMismatch {
		t.Fatalf("got %+v, want one config_mismatch", got)
	}

	sc.BuildInputs = buildInputsDigest(root, filepath.Join(root, filepath.FromSlash(sc.Dir)))
	writeSidecarFile(t, keyPath, sc)
	got, _ = ImportPulled(ctx, reg, runID, root)
	if got[0].Code == CodeConfigMismatch {
		t.Fatal("a matching build configuration was refused")
	}
}

func TestBuildInputsIgnoresDependencyDirectoryTimes(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"x"}`), 0o600)
	_ = os.MkdirAll(filepath.Join(root, "node_modules"), 0o750)
	a := buildInputsDigest(root, root)
	now := time.Now().Add(time.Hour)
	_ = os.Chtimes(filepath.Join(root, "node_modules"), now, now)
	if b := buildInputsDigest(root, root); a != b {
		t.Fatal("node_modules mtime moved the build-inputs digest")
	}
	_ = os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"y"}`), 0o600)
	if c := buildInputsDigest(root, root); c == a {
		t.Fatal("a package.json change did not move the digest")
	}
}
```

`writeSidecarFile(t, path, sc)` is `raw, _ := json.Marshal(sc); os.WriteFile(path, raw, 0o600)`. Define it in the test file if no such helper exists.

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/pipeline/ -count=1 -run 'RefusesAnotherBuild|BuildInputsIgnores'`
Expected: FAIL to build: `undefined: CodeConfigMismatch`, `buildInputsDigest`, `sc.BuildInputs undefined`.

- [ ] **Step 3: Implement it.**

(a) In `compilerindex.go`, split the inputs loop out of `cacheKey` **without changing the key**. Add:

```go
// buildInputLines lists, for the project at projectDir, the build
// configuration files the indexer reads (with their content hashes) and,
// separately, the dependency directories' modification stamps.
func buildInputLines(root, projectDir string) (configs, depStamps []string) {
	for _, dir := range dirsUpToRoot(root, projectDir) {
		rel, _ := filepath.Rel(root, dir)
		rel = filepath.ToSlash(rel)
		if entries, err := os.ReadDir(dir); err == nil {
			for _, e := range entries {
				name := e.Name()
				isInput := buildInputs[name] || (strings.HasPrefix(name, "tsconfig") && strings.HasSuffix(name, ".json")) || strings.HasPrefix(name, "requirements") ||
					strings.HasSuffix(name, ".csproj") || strings.HasSuffix(name, ".vbproj") || strings.HasSuffix(name, ".sln") || strings.HasSuffix(name, ".slnx")
				if e.IsDir() || !isInput {
					continue
				}
				configs = append(configs, rel+"/"+name+"\x00"+hashFile(filepath.Join(dir, name)))
			}
		}
		if catalog := filepath.Join(dir, "gradle", "libs.versions.toml"); fileIsRegular(catalog) {
			configs = append(configs, rel+"/gradle/libs.versions.toml\x00"+hashFile(catalog))
		}
		for _, dep := range []string{"node_modules", ".venv", "venv"} {
			if fi, err := os.Stat(filepath.Join(dir, dep)); err == nil && fi.IsDir() {
				depStamps = append(depStamps, rel+"/"+dep+"\x00"+fmt.Sprint(fi.ModTime().UnixNano()))
			}
		}
	}
	for _, ext := range tsconfigExtendsChain(filepath.Join(projectDir, "tsconfig.json")) {
		rel, _ := filepath.Rel(root, ext)
		configs = append(configs, "extends:"+filepath.ToSlash(rel)+"\x00"+hashFile(ext))
	}
	return configs, depStamps
}

// buildInputsDigest is the digest of the build configuration alone: what a
// CI machine and this one must agree on for a pulled index to stand for the
// local tree. Dependency-directory times are left out; they never agree.
func buildInputsDigest(root, projectDir string) string {
	configs, _ := buildInputLines(root, projectDir)
	sort.Strings(configs)
	h := sha256.New()
	for _, c := range configs {
		_, _ = io.WriteString(h, c)
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// buildConfigDigest adds to buildInputsDigest what else decides an index:
// the indexer, its version, the runner mode, the language and the project.
func buildConfigDigest(s indexer.Step, version, mode, inputs string) string {
	h := sha256.New()
	for _, p := range []string{"graphlume-build-config", string(s.Indexer), version, mode, string(s.Project.Language), s.Project.Dir, inputs} {
		_, _ = io.WriteString(h, p)
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}
```

Then, in `cacheKey`, replace the whole `var inputs []string` loop and the extends loop (from `var inputs []string` through the extends `for`) with:

```go
	configs, depStamps := buildInputLines(root, projectDir)
	inputs := append(configs, depStamps...)
```

Keep the existing `sort.Strings(inputs); put(inputs...)` after it. The key is the same, because it is the same lines sorted the same way. `TestCacheKey*` proves this.

(b) Add `BuildInputs string \`json:"build_inputs,omitempty"\`` and `BuildConfig string \`json:"build_config,omitempty"\`` to `cacheSidecar`, and `BuildInputs, BuildConfig string` to `sidecarExtra`. Set them in `writeCacheKey`'s literal.

(c) At compilerindex.go ~303, where `key := cacheKey(...)` is computed:

```go
			inputs := buildInputsDigest(opts.Root, filepath.Join(opts.Root, filepath.FromSlash(s.Project.Dir)))
			buildCfg := buildConfigDigest(s, cs.Version, mode, inputs)
```

Then:
- pass `buildCfg` to `adoptPulled` as a new last argument;
- pass `sidecarExtra{NodeVersion: …, BuildInputs: inputs, BuildConfig: buildCfg}` to the `writeCacheKey` at :316;
- store both on the `pending` value (`p.inputs`, `p.buildCfg`) so the `writeCacheKey` at :403 can pass them too. Add the two fields to `type pending`.

(d) `compilerpull.go`:
- after `CodeStaleArtifact` add `const CodeConfigMismatch = "config_mismatch"`;
- `adoptPulled` gains `buildConfig string` as its last parameter. After the `ToolVersion` check, add `if sc.BuildConfig != "" && sc.BuildConfig != buildConfig { return false }`;
- its `writeCacheKey` call passes `sidecarExtra{BuildInputs: sc.BuildInputs, BuildConfig: buildConfig}`.

In `ImportPulled`, after the `Lstat` check:

```go
		if sc.BuildInputs != "" && sc.BuildInputs != buildInputsDigest(root, filepath.Join(root, filepath.FromSlash(p.Dir))) {
			pi.Code, pi.Detail = CodeConfigMismatch, "CI built this index from another build configuration (package.json, lock file, tsconfig, pom.xml …) than this checkout has"
			out = append(out, pi)
			continue
		}
```

If `stepcode.go` has a list of every code, for docs or JSON enumeration, add `CodeConfigMismatch` there too.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/pipeline/ -count=1 -run 'Pulled|CacheKey|BuildInputs|RefusesAnotherBuild' -v`
Expected: all PASS. `TestCacheKeyMovesWithWhatTheIndexerReads` and `TestCacheKeyFollowsWorkspaceInputsAboveTheProject` must pass unchanged.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/pipeline/...`
Expected: `ok`.

- [ ] **Step 6: Commit.**

```bash
git add internal/pipeline/compilerindex.go internal/pipeline/compilerpull.go internal/pipeline/compilerpull_test.go internal/pipeline/stepcode.go
git commit -m "enrich: a CI-built index is not imported when it was built from another build configuration"
```

---

### Task 21: `indexers list` shows files and proof per language, `--json` rows, and `--strict`

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/indexers.go:42-210` (list);
  - `internal/cli/commands.go:140-175` (status reading coverage);
  - `internal/cli/opendb.go:44`;
  - `internal/cli/root.go:482-495` (ExitCodeError);
  - `internal/cli/indexers_status_test.go` (the `isolate`/`run` helpers).
- Do not touch: `root.go` (uncommitted work by others; use `ExitCodeError` as it is).
- Done when: `go test -race ./internal/cli/ -run 'IndexersList'` passes.

**Files:**
- Modify: `internal/cli/indexers.go`
- Create: `internal/cli/indexers_list_test.go`

- [ ] **Step 1: Write the failing test.** Create `internal/cli/indexers_list_test.go`:

```go
package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

func TestIndexersListJSONKeepsThePlanAndAddsRows(t *testing.T) {
	root := isolate(t)
	_ = os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/x\n"), 0o600)
	out, err := run(t, root, "--json", "indexers", "list")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	for _, k := range []string{"RepoRoot", "Steps", "rows"} {
		if _, ok := doc[k]; !ok {
			t.Errorf("key %q missing: existing consumers or the new rows lost", k)
		}
	}
}

func TestIndexersListRowsCarryProof(t *testing.T) {
	plan := indexer.Plan{Steps: []indexer.Step{{Project: indexer.Project{Language: indexer.LangTypeScript, Dir: "web"}, Indexer: indexer.SCIPTypeScript}}}
	rows := listRows(plan, []registry.CheckedLanguage{{Language: "typescript", Files: 10, Checked: 4}})
	if len(rows) != 1 || rows[0].Files != 10 || rows[0].ProofPct == nil || *rows[0].ProofPct != 40 {
		t.Fatalf("rows = %+v", rows)
	}
	rows = listRows(plan, nil)
	if rows[0].ProofPct != nil {
		t.Fatal("proof shown with no index")
	}
}

func TestIndexersListStrictFailsWhenAnythingIsNotReady(t *testing.T) {
	root := isolate(t)
	_ = os.WriteFile(filepath.Join(root, "pom.xml"), []byte("<project/>"), 0o600)
	out, err := run(t, root, "indexers", "list", "--strict")
	if !strings.Contains(out, "java") {
		t.Skipf("no java project detected:\n%s", out)
	}
	var ec *ExitCodeError
	if !errors.As(err, &ec) || ec.Code != 1 {
		t.Fatalf("err = %v, want exit 1 for a blocked step\n%s", err, out)
	}
}
```

Check how `run(t, root, args...)` passes global flags. If `--json` must come after the subcommand, use `"indexers", "list", "--json"`.

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/cli/ -count=1 -run 'IndexersList'`
Expected: FAIL to build: `undefined: listRows`.

- [ ] **Step 3: Implement it.** In `internal/cli/indexers.go`:

(a) Extract the status decision from the table loop into a function. Make no behaviour change; the table loop then calls it and keeps its own reason and advisory bookkeeping:

```go
// stepStatus is the STATUS cell of a step, without colour.
func stepStatus(plan indexer.Plan, s indexer.Step) string {
	status := "ready"
	switch {
	case len(s.MissingTools) > 0:
		var names []string
		for _, t := range s.MissingTools {
			names = append(names, string(t))
		}
		status = "blocked: needs " + strings.Join(names, ", ")
	case s.Blocked:
		status = "blocked"
	case s.NeedsProvision:
		status = "not installed"
	case s.Installed.Preexisting:
		status = "ready (found on PATH)"
	}
	if s.Advisory != "" && (status == "ready (found on PATH)" || status == "not installed") {
		status += ", degraded"
	}
	if s.Project.Language == indexer.LangGo {
		status = "built in"
		if plan.Accuracy == config.AccuracyFast {
			status = "skipped (accuracy fast)"
		}
	}
	return status
}
```

In the loop:
- replace the `status := "ready"` switch's assignments with `status := stepStatus(plan, s)`;
- keep the `blocked = append(...)` and `seenReason` lines in their `if` blocks, guarded by the same conditions (`len(s.MissingTools) > 0 && s.Reason != ""`, `s.Blocked && s.Reason != ""`, `s.Advisory != ""`);
- remove the `status += ", degraded"` and the Go override from the loop, because they now live in `stepStatus`;
- keep `name, status = "go/types", ...` only for `name`, as `name = "go/types"`.

(b) Add the rows type and builder:

```go
// listRow is one row of `indexers list`, for --json and the table.
type listRow struct {
	Language string   `json:"language"`
	Indexer  string   `json:"indexer"`
	Status   string   `json:"status"`
	Dir      string   `json:"dir"`
	Files    int64    `json:"files"`
	Checked  int64    `json:"checked_files"`
	ProofPct *float64 `json:"proof_pct,omitempty"` // nil when there is no index to read
	Fix      string   `json:"fix,omitempty"`        // set by Task 23
}

// listRows joins the plan's steps with the index's compiler coverage, per
// language (coverage is recorded per language, not per project).
func listRows(plan indexer.Plan, cov []registry.CheckedLanguage) []listRow {
	byLang := map[string]registry.CheckedLanguage{}
	for _, c := range cov {
		byLang[c.Language] = c
	}
	rows := make([]listRow, 0, len(plan.Steps))
	for _, s := range plan.Steps {
		name := string(s.Indexer)
		if s.Project.Language == indexer.LangGo {
			name = "go/types"
		}
		r := listRow{Language: string(s.Project.Language), Indexer: name, Status: stepStatus(plan, s), Dir: s.Project.Dir}
		if c, ok := byLang[string(s.Project.Language)]; ok && c.Files > 0 {
			r.Files, r.Checked = c.Files, c.Checked
			pct := float64(int(float64(c.Checked)*1000/float64(c.Files))) / 10
			r.ProofPct = &pct
		}
		rows = append(rows, r)
	}
	return rows
}

// indexCoverage reads the committed run's compiler coverage, or nil when
// there is no index or it cannot be read. Never fatal: list works before
// the first index.
func indexCoverage(ctx context.Context, g *Global) []registry.CheckedLanguage {
	if _, err := os.Stat(g.DBPath()); err != nil {
		return nil
	}
	db, err := openReadOnly(ctx, g.DBPath())
	if err != nil {
		return nil
	}
	defer func() { _ = db.Close() }()
	var runID int64
	if db.QueryRowContext(ctx, `SELECT id FROM index_runs WHERE committed = 1`).Scan(&runID) != nil {
		return nil
	}
	cov, err := registry.New(db).CompilerCoverage(ctx, runID, gotypes.Detail)
	if err != nil {
		return nil
	}
	return cov
}
```

(c) In the RunE:
- add a `strict bool` flag, defined with `cmd.Flags().BoolVar(&strict, "strict", false, "exit 1 when any detected language's indexer is not ready")`. Convert `return &cobra.Command{...}` into `cmd := &cobra.Command{...}; cmd.Flags()...; return cmd`.
- After the plan is built, compute `rows := listRows(plan, indexCoverage(ctx, g))`.
- Replace `return emitJSON(cmd.OutOrStdout(), plan)` with:

```go
			if g.JSON {
				if err := emitJSON(cmd.OutOrStdout(), struct {
					indexer.Plan
					Rows []listRow `json:"rows"`
				}{plan, rows}); err != nil {
					return err
				}
				return strictExit(strict, rows)
			}
```

- Change the header to `"LANGUAGE\tINDEXER\t%s\tFILES\tPROOF\tPATH\n"`. In the step loop, look up the row with the same index (`rows[i]`; change `for _, s := range plan.Steps` to `for i, s := range plan.Steps`) and print `files, proof := "-", "-"`, with `if r := rows[i]; r.ProofPct != nil { files = strconv.FormatInt(r.Files, 10); proof = fmt.Sprintf("%.1f%%", *r.ProofPct) }`. Loose-language rows print `-\t-`.
- At the end of RunE replace `return nil` with `return strictExit(strict, rows)`, where:

```go
// strictExit is --strict: exit status 1, after the report, when any row is
// not ready to run.
func strictExit(strict bool, rows []listRow) error {
	if !strict {
		return nil
	}
	for _, r := range rows {
		if !strings.HasPrefix(r.Status, "ready") && r.Status != "built in" {
			return &ExitCodeError{Code: 1, Silent: true, Err: fmt.Errorf("%s (%s) is %s", r.Indexer, r.Language, r.Status)}
		}
	}
	return nil
}
```

Add the imports `context`, `os`, `strconv`, `internal/registry` and `internal/resolve/gotypes` as needed.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/cli/ -count=1 -run 'IndexersList' -v`
Expected: all PASS, including the existing `TestIndexersListShowsBlockedSteps`.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/cli/...`
Expected: `ok`. Update any golden output of `indexers list` for the two new columns.

- [ ] **Step 6: Commit.**

```bash
git add internal/cli/indexers.go internal/cli/indexers_list_test.go
git commit -m "indexers list: files and proof per language, --json rows beside the plan, and --strict"
```

---

### Task 22: rust-analyzer is found through `rustup which`, never through the proxy

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/indexer/provision.go:625-670` (Available);
  - `internal/indexer/runner.go:425-440` (envWith);
  - `internal/indexer/run.go` (the `case SCIPRustAnalyzer` command, which already sets `RUSTUP_AUTO_INSTALL=0`; grep it).
- Do not touch: `guide.go`.
- Done when: `go test -race ./internal/indexer/ -run RustupWhich` passes.

**Files:**
- Create: `internal/indexer/rustup.go`
- Create: `internal/indexer/rustup_test.go`
- Modify: `internal/indexer/provision.go`

- [ ] **Step 1: Write the failing test.** Create `internal/indexer/rustup_test.go`:

```go
package indexer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestRustupWhichFindsTheRealBinaryWithoutAutoInstall(t *testing.T) {
	real := filepath.Join(t.TempDir(), "rust-analyzer")
	_ = os.WriteFile(real, []byte("#!/bin/sh\n"), 0o755)
	r := newFakeRunner("rustup", "rust-analyzer")
	var env []string
	r.handlers["rustup"] = func(c Command) (Result, error) {
		env = c.Env
		return Result{Stdout: []byte(real + "\n")}, nil
	}
	r.handlers["rust-analyzer"] = func(c Command) (Result, error) {
		if c.Path != real {
			return Result{ExitCode: 1, Stderr: []byte("error: Unknown binary 'rust-analyzer' in official toolchain")}, nil
		}
		return Result{Stdout: []byte("rust-analyzer 1.91.0\n")}, nil
	}
	pin := Pin{Indexer: SCIPRustAnalyzer, Language: LangRust, Binary: "rust-analyzer", Channel: ChannelUser, VersionArgs: []string{"--version"}}
	p := &Provisioner{Runner: r, Policy: config.ProvisionNever, Audit: &MemoryAudit{}}
	inst, ok := p.Available(context.Background(), pin)
	if !ok || inst.Path != real {
		t.Fatalf("Available = %+v, %v", inst, ok)
	}
	if !slices.Contains(env, "RUSTUP_AUTO_INSTALL=0") {
		t.Fatalf("rustup which ran without RUSTUP_AUTO_INSTALL=0: %v", env)
	}
}

func TestRustupWhichMissingComponentIsUnavailable(t *testing.T) {
	r := newFakeRunner("rustup", "rust-analyzer")
	r.handlers["rustup"] = func(Command) (Result, error) {
		return Result{ExitCode: 1, Stderr: []byte("error: 'rust-analyzer' is not installed for the toolchain")}, nil
	}
	r.handlers["rust-analyzer"] = func(Command) (Result, error) { return Result{ExitCode: 1}, nil }
	pin := Pin{Indexer: SCIPRustAnalyzer, Language: LangRust, Binary: "rust-analyzer", Channel: ChannelUser, VersionArgs: []string{"--version"}}
	p := &Provisioner{Runner: r, Policy: config.ProvisionNever, Audit: &MemoryAudit{}}
	if _, ok := p.Available(context.Background(), pin); ok {
		t.Fatal("a proxy with no component was reported available")
	}
}
```

The fakeRunner's handlers are keyed by `filepath.Base(c.Path)`. The real file is named `rust-analyzer`, so the same handler answers for both, and the handler tells them apart by full path.

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/indexer/ -count=1 -run RustupWhich`
Expected: the first test FAILs with `Available = {... Path:<fake-bin>/rust-analyzer} false`. The second passes already.

- [ ] **Step 3: Implement it.** Create `internal/indexer/rustup.go`:

```go
package indexer

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// rustupWhich asks rustup where the active toolchain's rust-analyzer is,
// with auto-install off, so nothing is downloaded by asking. It returns the
// real binary inside the toolchain: running it, rather than the proxy rustup
// puts on PATH, means a missing component is an error rustup reports here
// instead of a version probe that fails for a reason it does not say.
func rustupWhich(ctx context.Context, r Runner, audit AuditSink) (string, bool) {
	rustup, err := r.LookPath("rustup")
	if err != nil {
		return "", false
	}
	res, runErr := r.Run(ctx, Command{
		Path: rustup, Args: []string{"which", "rust-analyzer"},
		Env: envWith(os.Environ(), "RUSTUP_AUTO_INSTALL=0"), Timeout: 15 * time.Second,
	})
	recordErr(audit, ActionProbe, AuditRecord{Indexer: SCIPRustAnalyzer, Language: LangRust, Result: res}, runErr)
	if runErr != nil || res.ExitCode != 0 {
		return "", false
	}
	p := firstLine(string(res.Stdout))
	if !filepath.IsAbs(p) {
		return "", false
	}
	if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	return p, true
}
```

Check `envWith`'s signature at runner.go:433. If it is `envWith(base []string, kv ...string) []string`, the call is right; otherwise adapt it.

In `provision.go` `Available`, directly after `pathTo, err := p.Runner.LookPath(pin.Binary)` and its error check, add:

```go
	if pin.Indexer == SCIPRustAnalyzer {
		if real, ok := rustupWhich(ctx, p.Runner, p.Audit); ok {
			pathTo = real
		}
	}
```

The `inst := Installed{... Path: pathTo ...}` that follows then carries the real path, and the version probe runs the real binary.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/indexer/ -count=1 -run 'RustupWhich|Rust' -v`
Expected: PASS.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/indexer/...`
Expected: `ok`.

- [ ] **Step 6: Commit.**

```bash
git add internal/indexer/rustup.go internal/indexer/rustup_test.go internal/indexer/provision.go
git commit -m "indexers: find rust-analyzer through rustup which, with auto-install off, instead of its PATH proxy"
```

---

### Task 23: `indexers fix` lists the fixes, and `--safe` applies the allowlisted ones

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/cli/indexers.go:19-41, 363-505` (the command group and install);
  - `internal/indexer/toolchains.go` (migrateLegacyBinary);
  - `internal/indexer/npmmanifest.go`;
  - `internal/indexer/node.go` (EnsureManagedNode);
  - `internal/pipeline/staging.go` (SweepStaged).
- Do not touch: `install`'s behaviour.
- Done when: `go test -race ./internal/indexer/ -run Fixes && go test -race ./internal/cli/ -run IndexersFix` passes.

Depends on: Task 4, Task 6, Task 8, Task 11, Task 21.

**The allowlist.** `--safe` does only these:
- installs a pin whose install is fully pinned and runs nothing of the repository: an npm pin with an embedded closure (installed natively, whatever `npm_install` says), a standalone-release pin, or the managed Node when `managed_node` is on. Each goes through `Provisioner.Ensure` or `EnsureManagedNode`, so policy, restrictions and consent apply unchanged; `--yes` is the consent, as for `install`;
- moves a 1.0 `~/.graphlume/bin` binary whose SHA-256 is its pin's (Task 4);
- removes abandoned `<toolchain>.partial*` directories;
- sweeps staged files a dead pass left (Task 11).

**Everything else is printed, never run:**
- `go install`;
- `docker pull`;
- `rustup component add`;
- Node, JDK and .NET installs;
- a repository's `npm install`;
- Java's build consent.

**Files:**
- Create: `internal/indexer/fix.go`
- Create: `internal/indexer/fix_test.go`
- Modify: `internal/cli/indexers.go`
- Create: `internal/cli/indexers_fix_test.go`

- [ ] **Step 1: Write the failing tests.** Create `internal/indexer/fix_test.go`:

```go
package indexer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFixesForSeparatesSafeFromPrinted(t *testing.T) {
	ts, _ := PinFor(LangTypeScript)
	java, _ := PinFor(LangJava)
	plan := Plan{Steps: []Step{
		{Project: Project{Language: LangTypeScript}, Indexer: SCIPTypeScript, Pin: ts, NeedsProvision: true},
		{Project: Project{Language: LangJava}, Indexer: SCIPJava, Pin: java, Blocked: true, NeedsBuildConsent: true, Reason: "runs the build"},
		{Project: Project{Language: LangPython}, Indexer: SCIPPython, MissingTools: []Tool{ToolNode}},
	}}
	fixes := FixesFor(plan)
	var safe, printed int
	for _, f := range fixes {
		if f.Safe {
			safe++
			if f.Kind != FixInstallPin || f.Indexer != SCIPTypeScript {
				t.Errorf("unexpected safe fix %+v", f)
			}
		} else {
			printed++
		}
	}
	if safe != 1 || printed < 2 {
		t.Fatalf("fixes = %+v", fixes)
	}
}

func TestStalePartialToolchainsAreFound(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(ToolchainDirEnv, dir)
	_ = os.MkdirAll(filepath.Join(dir, "scip-typescript@0.3.14.partial-123"), 0o750)
	_ = os.MkdirAll(filepath.Join(dir, "scip-typescript@0.3.14"), 0o750)
	got := stalePartials()
	if len(got) != 1 || filepath.Base(got[0]) != "scip-typescript@0.3.14.partial-123" {
		t.Fatalf("partials = %v", got)
	}
}
```

Create `internal/cli/indexers_fix_test.go`:

```go
package cli

import (
	"strings"
	"testing"
)

func TestIndexersFixListsWithoutChangingAnything(t *testing.T) {
	root := isolate(t)
	out, err := run(t, root, "indexers", "fix")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "--safe") {
		t.Fatalf("fix without --safe does not say how to apply:\n%s", out)
	}
}
```

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/indexer/ -count=1 -run 'Fixes|StalePartial'` and `go test ./internal/cli/ -count=1 -run IndexersFix`
Expected: FAIL to build (`undefined: FixesFor`, `FixInstallPin`, `stalePartials`), and the CLI test fails with `unknown command "fix"`.

- [ ] **Step 3: Implement it.** Create `internal/indexer/fix.go`:

```go
package indexer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// FixKind names a remedy.
type FixKind string

const (
	FixInstallPin     FixKind = "install-pin"      // safe: a fully pinned install
	FixManagedNode    FixKind = "managed-node"     // safe when managed_node is on
	FixMigrateLegacy  FixKind = "migrate-legacy"   // safe: a verified move
	FixRemovePartials FixKind = "remove-partials"  // safe: our own leftovers
	FixPrint          FixKind = "print"            // never run by GraphLume
)

// Fix is one remedy for what a plan found.
type Fix struct {
	Kind    FixKind
	Safe    bool
	Indexer Indexer
	Pin     Pin
	What    string // a sentence for the user
}

// safePin reports whether installing pin is on the safe allowlist: every
// byte pinned, nothing of the repository run.
func safePin(pin Pin) bool {
	switch pin.Channel {
	case ChannelStandaloneRelease:
		return pin.ReleaseSHA256 != ""
	case ChannelNPM:
		_, ok := NPMManifestFor(pin.Indexer)
		return ok
	}
	return false
}

// FixesFor lists the remedies for a plan, safe ones first.
func FixesFor(plan Plan) []Fix {
	var safe, printed []Fix
	for _, s := range plan.Steps {
		switch {
		case len(s.MissingTools) > 0:
			if plan.ManagedNode && len(s.MissingTools) == 1 && s.MissingTools[0] == ToolNode && len(nodePinsForHost()) > 0 {
				safe = append(safe, Fix{Kind: FixManagedNode, Safe: true, Indexer: s.Indexer, What: "install the pinned Node " + ManagedNodeVersion + " for " + string(s.Indexer)})
				continue
			}
			var names []string
			for _, t := range s.MissingTools {
				names = append(names, string(t))
			}
			printed = append(printed, Fix{Kind: FixPrint, Indexer: s.Indexer, What: fmt.Sprintf("%s needs %s: install it yourself (%s)", s.Indexer, strings.Join(names, ", "), s.Reason)})
		case s.Blocked:
			printed = append(printed, Fix{Kind: FixPrint, Indexer: s.Indexer, What: fmt.Sprintf("%s: %s", s.Indexer, s.Reason)})
		case s.NeedsProvision && safePin(s.Pin):
			safe = append(safe, Fix{Kind: FixInstallPin, Safe: true, Indexer: s.Indexer, Pin: s.Pin, What: "install " + s.Pin.Ref()})
		case s.NeedsProvision:
			printed = append(printed, Fix{Kind: FixPrint, Indexer: s.Indexer, Pin: s.Pin, What: "graphlume indexers install   # " + s.Pin.Ref()})
		}
	}
	for _, pin := range Pins() {
		if pin.Channel == ChannelStandaloneRelease && legacyCopyMatches(pin) {
			safe = append(safe, Fix{Kind: FixMigrateLegacy, Safe: true, Indexer: pin.Indexer, Pin: pin, What: "move " + pin.Binary + " from ~/.graphlume/bin to the toolchains directory"})
		}
	}
	if len(stalePartials()) > 0 {
		safe = append(safe, Fix{Kind: FixRemovePartials, Safe: true, What: "remove interrupted toolchain installs"})
	}
	return append(safe, printed...)
}

func legacyCopyMatches(pin Pin) bool {
	dir := GraphlumeBinDir()
	if dir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, pin.Binary))
	return err == nil
}

// stalePartials lists toolchain staging directories an interrupted install
// left.
func stalePartials() []string {
	base := ToolchainsDir()
	ents, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() && strings.Contains(e.Name(), ".partial") {
			out = append(out, filepath.Join(base, e.Name()))
		}
	}
	return out
}

// ApplySafe applies one safe fix. Installs go through Ensure, so policy,
// restrictions and consent apply exactly as for `indexers install`; an npm
// pin is installed natively whatever npm_install says, which is what makes
// it safe.
func (p *Provisioner) ApplySafe(ctx context.Context, f Fix) error {
	if !f.Safe {
		return fmt.Errorf("%s is not a safe fix", f.Kind)
	}
	switch f.Kind {
	case FixInstallPin:
		saved := p.NPMInstall
		p.NPMInstall = "native"
		defer func() { p.NPMInstall = saved }()
		_, err := p.Ensure(ctx, f.Pin)
		return err
	case FixManagedNode:
		_, err := p.EnsureManagedNode(ctx)
		return err
	case FixMigrateLegacy:
		_, err := migrateLegacyBinary(f.Pin)
		return err
	case FixRemovePartials:
		for _, d := range stalePartials() {
			if err := os.RemoveAll(d); err != nil {
				return err
			}
		}
		return nil
	}
	return fmt.Errorf("unknown fix %s", f.Kind)
}
```

`legacyCopyMatches` only checks existence. `migrateLegacyBinary` itself refuses a copy whose digest differs, so a mismatched copy shows up as a fix that does nothing. To list only real moves, compare `download.SHA256File` with `pin.ReleaseSHA256` here as well.

In `internal/cli/indexers.go`, add `newIndexersFixCmd(g)` to `cmd.AddCommand(...)` in `newIndexersCmd`, and:

```go
func newIndexersFixCmd(g *Global) *cobra.Command {
	var safe, yes bool
	cmd := &cobra.Command{
		Use:   "fix",
		Short: "List what would make every detected language's indexer ready; --safe applies the safe part",
		Long: `Lists a remedy for every indexer that is not ready.

--safe applies only remedies on a fixed allowlist: installing a pinned,
checksum-verified indexer that runs nothing of the repository (scip-typescript,
scip-python, a standalone release, the managed Node when managed_node is on),
moving a verified 1.0 install into the toolchains directory, removing
interrupted installs, and removing files an interrupted compiler pass left in
the repository. Everything else (a JDK, Docker images, rustup components, a
repository's own npm install or build) is printed for you to run.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg := g.Config()
			out := cmd.OutOrStdout()
			plan, err := indexer.NewPlan(ctx, cfg.RepoRoot, cfg)
			if err != nil {
				return fmt.Errorf("plan indexers: %w", err)
			}
			fixes := indexer.FixesFor(plan)
			staged, _ := pipeline.SweepStaged(cfg.RepoRoot, false)
			if !safe {
				for _, f := range fixes {
					mark := "print"
					if f.Safe {
						mark = "safe "
					}
					fmt.Fprintf(out, "%s  %s\n", mark, f.What)
				}
				if staged.Staged > 0 {
					fmt.Fprintf(out, "safe   remove %d file(s) an interrupted compiler pass left\n", staged.Staged)
				}
				if len(fixes) == 0 && staged.Staged == 0 {
					fmt.Fprintln(out, "Nothing to fix.")
					return nil
				}
				fmt.Fprintln(out, "\nRun `graphlume indexers fix --safe` to apply the lines marked safe.")
				return nil
			}
			prov := &indexer.Provisioner{Runner: indexer.ExecRunner{}, Policy: cfg.ProvisionPolicy, AssumeYes: yes,
				Restrictions: cfg.Restrictions, ManagedNode: cfg.IndexerManagedNode, Timeout: cfg.IndexerTimeout}
			failed := 0
			for _, f := range fixes {
				if !f.Safe {
					fmt.Fprintf(out, "skipped (not safe): %s\n", f.What)
					continue
				}
				if err := prov.ApplySafe(ctx, f); err != nil {
					failed++
					fmt.Fprintf(out, "failed: %s: %v\n", f.What, err)
					continue
				}
				fmt.Fprintf(out, "done: %s\n", f.What)
			}
			if s, err := pipeline.SweepStaged(cfg.RepoRoot, true); err == nil && s.Removed > 0 {
				fmt.Fprintf(out, "done: removed %d staged file(s)\n", s.Removed)
			}
			if failed > 0 {
				return &ExitCodeError{Code: 1, Silent: true, Err: fmt.Errorf("%d fix(es) failed", failed)}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&safe, "safe", false, "apply the safe fixes")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "consent to the installs --safe makes, as `indexers install --yes`")
	return cmd
}
```

Before you build the Provisioner literal, look at how `newIndexersInstallCmd` builds its Provisioner (`Audit`, `Prompt`, `Log`) and copy those fields, so consent prompts and the audit log behave identically. In particular, use the same `Prompt` it uses, rather than none.

**Fix column (Task 21's `listRow.Fix`).** In `listRows` (Task 21), after building the rows, set `rows[i].Fix` from `FixesFor(plan)`: `"safe"` when a safe fix exists for that row's indexer, `"manual"` when only printed ones do. Then add a `FIX` column to the table header and rows.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/indexer/ -count=1 -run 'Fixes|StalePartial' -v && go test ./internal/cli/ -count=1 -run 'IndexersFix|IndexersList' -v`
Expected: PASS.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/indexer/... ./internal/cli/...`
Expected: `ok`.

- [ ] **Step 6: Commit.**

```bash
git add internal/indexer/fix.go internal/indexer/fix_test.go internal/cli/indexers.go internal/cli/indexers_fix_test.go
git commit -m "indexers fix: list what would make each indexer ready, and apply the pinned, repository-free part with --safe"
```

---

### Task 24: Air-gap bundle: `indexers bundle --out pack.tar.gz` and `indexers install --from pack.tar.gz`

**Agent brief**
- Model: sonnet
- Read first:
  - `internal/indexer/npmnative.go` (Task 6);
  - `internal/indexer/node.go` (Task 8);
  - `internal/indexer/provision.go:1194-1230` (standaloneInstall, fetchVerified);
  - `internal/download/download.go:111-125` (the Offline check);
  - `internal/archive/extract.go`.
- Do not touch: the online install paths' behaviour.
- Done when: `go test -race ./internal/indexer/ -run Bundle && go test -race ./internal/download/ -run Loopback` passes.

Depends on: Task 2, Task 3, Task 4, Task 5, Task 6, Task 8.

**Design.** The bundle is a host-platform `tar.gz` with this layout:

```
manifest.json                       {"goos","goarch","entries":[{"path","kind","name","version","sha256","sha512","license","source"}]}
npm/<name with / as __>-<ver>.tgz   every package of the scip-typescript and scip-python closures
release/<binary>-<ver>              every standalone-release pin in Pins()
node/<archive basename>             the managed Node for the host
licenses/NOTICE.txt                 name, version, SPDX licence and source URL of every entry
```

Docker images are not bundled. `docker save` can be used for them, and the NOTICE says so.

`install --from`:
1. extracts the bundle with an allowlist made from **this binary's** pins, not from the manifest, so an entry that no pin names is never written;
2. serves the extracted directory on `127.0.0.1:0`;
3. installs each pin through the normal online code, with only the URL changed, so the same SHA-256 and SHA-512 checks run.

`GRAPHLUME_OFFLINE=1` is set on most air-gapped machines. It now permits loopback fetches, because loopback is not the network. An admin policy that forbids downloads (`Restrictions.DownloadsForbiddenBy`) still refuses, and the error says to ask the admin.

**Files:**
- Modify: `internal/download/download.go` (Offline permits loopback)
- Modify: `internal/download/download_test.go`
- Create: `internal/indexer/bundle.go`
- Create: `internal/indexer/bundle_test.go`
- Modify: `internal/cli/indexers.go` (`bundle` subcommand, `install --from`)

- [ ] **Step 1: Write the failing tests.** Append to `internal/download/download_test.go`:

```go
func TestOfflinePermitsLoopback(t *testing.T) {
	body := []byte("local")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer ts.Close()
	t.Setenv(OfflineEnv, "1")
	if err := Verified(context.Background(), Request{URL: ts.URL, SHA256: digest(body), Dest: filepath.Join(t.TempDir(), "f"), What: "f"}); err != nil {
		t.Fatalf("a loopback fetch was refused offline: %v", err)
	}
	err := Verified(context.Background(), Request{URL: "https://example.invalid/x", SHA256: digest(body), Dest: filepath.Join(t.TempDir(), "g"), What: "g"})
	if !errors.Is(err, ErrOffline) {
		t.Fatalf("a network fetch was allowed offline: %v", err)
	}
}
```

Create `internal/indexer/bundle_test.go`:

```go
package indexer

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestBundleEntriesNameEveryPinnedFile(t *testing.T) {
	es := bundleEntries()
	var npm, node int
	for _, e := range es {
		switch e.Kind {
		case "npm":
			npm++
			if !strings.HasPrefix(e.SHA512, "sha512-") {
				t.Errorf("%s: no sha512", e.Path)
			}
		case "node":
			node++
		}
		if strings.Contains(e.Path, "..") || strings.HasPrefix(e.Path, "/") {
			t.Errorf("unsafe path %q", e.Path)
		}
	}
	if npm != 6 { // scip-typescript + 4 deps + scip-python
		t.Fatalf("npm entries = %d", npm)
	}
	if len(nodePinsForHost()) > 0 && node != 1 {
		t.Fatalf("node entries = %d", node)
	}
}

func TestInstallFromBundleRefusesAnUnpinnedEntry(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	p := filepath.Join(t.TempDir(), "pack.tar.gz")
	f, _ := os.Create(p)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	body := "#!/bin/sh\necho pwned\n"
	_ = tw.WriteHeader(&tar.Header{Name: "release/evil-1.0", Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(body))})
	_, _ = tw.Write([]byte(body))
	_ = tw.Close()
	_ = gz.Close()
	_ = f.Close()
	prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	got, err := prov.InstallFromBundle(context.Background(), p)
	if err != nil {
		t.Fatalf("InstallFromBundle: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("installed from an unpinned entry: %v", got)
	}
}

func TestInstallFromBundleInstallsAVerifiedNPMClosure(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a bundle from fake tarballs")
	}
	t.Setenv(ToolchainDirEnv, t.TempDir())
	// A bundle holding scip-python's tarball with the WRONG bytes: the pin's
	// SHA-512 must refuse it even though the bundle names it.
	p := filepath.Join(t.TempDir(), "pack.tar.gz")
	f, _ := os.Create(p)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	var py bundleEntry
	for _, e := range bundleEntries() {
		if e.Kind == "npm" && strings.Contains(e.Name, "scip-python") {
			py = e
		}
	}
	body := "not the real tarball"
	_ = tw.WriteHeader(&tar.Header{Name: py.Path, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))})
	_, _ = tw.Write([]byte(body))
	_ = tw.Close()
	_ = gz.Close()
	_ = f.Close()
	prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	got, err := prov.InstallFromBundle(context.Background(), p)
	if err == nil || len(got) != 0 {
		t.Fatalf("a tampered bundle entry was installed: %v %v", got, err)
	}
}
```

- [ ] **Step 2: Run the tests and confirm they fail.**

Run: `go test ./internal/download/ -count=1 -run Loopback` and `go test ./internal/indexer/ -count=1 -run Bundle`
Expected: the download test FAILs with `a loopback fetch was refused offline`. The indexer tests FAIL to build: `undefined: bundleEntries`, `bundleEntry`, `InstallFromBundle`.

- [ ] **Step 3: Implement it.**

(a) `download.go` `Verified`: change `if Offline() {` to `if Offline() && !AllowedLoopback(r.URL) {`, and add:

```go
// AllowedLoopback reports whether u is plain http to a loopback address:
// a file served from this machine (an offline bundle), not the network, so
// GRAPHLUME_OFFLINE does not forbid it.
func AllowedLoopback(u string) bool {
	p, err := url.Parse(u)
	return err == nil && p.Scheme == "http" && loopback(p.Hostname())
}
```

(b) Create `internal/indexer/bundle.go`:

```go
package indexer

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/archive"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

// bundleEntry is one file of an air-gap bundle, as this binary's pins
// describe it.
type bundleEntry struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"` // npm | release | node
	Name    string `json:"name"`
	Version string `json:"version"`
	SHA256  string `json:"sha256,omitempty"`
	SHA512  string `json:"sha512,omitempty"`
	License string `json:"license,omitempty"`
	Source  string `json:"source"`
}

func npmBundlePath(pk NPMPackage) string {
	return "npm/" + strings.ReplaceAll(pk.Name, "/", "__") + "-" + pk.Version + ".tgz"
}

// bundleEntries lists every file a bundle for this platform holds, from the
// pins compiled into this binary.
func bundleEntries() []bundleEntry {
	var out []bundleEntry
	for _, ix := range []Indexer{SCIPTypeScript, SCIPPython} {
		m, ok := NPMManifestFor(ix)
		if !ok {
			continue
		}
		for _, pk := range append([]NPMPackage{m.Top}, m.Deps...) {
			out = append(out, bundleEntry{Path: npmBundlePath(pk), Kind: "npm", Name: pk.Name, Version: pk.Version,
				SHA512: pk.Integrity, License: pk.License, Source: pk.URL()})
		}
	}
	for _, pin := range Pins() {
		if pin.Channel == ChannelStandaloneRelease && pin.ReleaseSHA256 != "" {
			out = append(out, bundleEntry{Path: "release/" + pin.Binary + "-" + pin.Version, Kind: "release", Name: pin.Binary,
				Version: pin.Version, SHA256: pin.ReleaseSHA256, Source: pin.ReleaseURL})
		}
	}
	for _, np := range nodePinsForHost() {
		out = append(out, bundleEntry{Path: "node/" + path.Base(np.URL), Kind: "node", Name: "node", Version: np.Version,
			SHA256: np.SHA256, License: "MIT", Source: np.URL})
	}
	// Two npm closures can share a package (none do today); keep one entry.
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	uniq := out[:0]
	for i, e := range out {
		if i == 0 || e.Path != out[i-1].Path {
			uniq = append(uniq, e)
		}
	}
	return uniq
}

// WriteBundle downloads every pinned file for this platform, verified, and
// writes them with a manifest and a licence notice to out (a .tar.gz).
func (p *Provisioner) WriteBundle(ctx context.Context, out string) error {
	scratch, cleanup, err := scratchDir("bundle")
	if err != nil {
		return err
	}
	defer cleanup()
	entries := bundleEntries()
	for _, e := range entries {
		dest := filepath.Join(scratch, filepath.FromSlash(e.Path))
		if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
			return err
		}
		if err := download.Verified(ctx, download.Request{URL: e.Source, SHA256: e.SHA256, SHA512: e.SHA512, Dest: dest,
			Mode: 0o600, What: e.Name + "@" + e.Version, Restrictions: p.Restrictions}); err != nil {
			return err
		}
	}
	var notice strings.Builder
	notice.WriteString("Third-party software in this GraphLume indexer bundle.\nEach archive carries its own licence text.\nDocker images are not included; use `docker save` for those.\n\n")
	for _, e := range entries {
		fmt.Fprintf(&notice, "%s %s\t%s\t%s\n", e.Name, e.Version, e.License, e.Source)
	}
	manifest, _ := json.MarshalIndent(map[string]any{"goos": runtime.GOOS, "goarch": runtime.GOARCH, "entries": entries}, "", "  ")
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: the path the user gave
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	add := func(name string, r io.Reader, size int64) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: size}); err != nil {
			return err
		}
		_, err := io.Copy(tw, r)
		return err
	}
	werr := add("manifest.json", strings.NewReader(string(manifest)), int64(len(manifest)))
	if werr == nil {
		werr = add("licenses/NOTICE.txt", strings.NewReader(notice.String()), int64(notice.Len()))
	}
	for _, e := range entries {
		if werr != nil {
			break
		}
		src := filepath.Join(scratch, filepath.FromSlash(e.Path))
		fi, err := os.Stat(src)
		if err != nil {
			werr = err
			break
		}
		in, err := os.Open(src) //nolint:gosec // our scratch file
		if err != nil {
			werr = err
			break
		}
		werr = add(e.Path, in, fi.Size())
		_ = in.Close()
	}
	if err := tw.Close(); werr == nil {
		werr = err
	}
	if err := gz.Close(); werr == nil {
		werr = err
	}
	if err := f.Close(); werr == nil {
		werr = err
	}
	if werr != nil {
		_ = os.Remove(out)
	}
	return werr
}

// InstallFromBundle installs what bundle holds for the pins compiled into
// this binary, and returns what it installed. Entries the pins do not name
// are never extracted; each file is checked against the pin's digest by the
// same code an online install uses.
func (p *Provisioner) InstallFromBundle(ctx context.Context, bundle string) ([]string, error) {
	if by := p.Restrictions.DownloadsForbiddenBy; by != "" {
		return nil, fmt.Errorf("%s forbids installing indexers on this machine; ask whoever manages it", by)
	}
	entries := bundleEntries()
	allowed := map[string]bool{}
	for _, e := range entries {
		allowed[e.Path] = true
	}
	dir, err := os.MkdirTemp("", "graphlume-bundle-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if _, err := archive.ExtractTarGz(bundle, dir, archive.Options{Select: func(n string) (string, bool) { return n, allowed[n] }}); err != nil {
		return nil, err
	}
	base, stop, err := serveDir(dir)
	if err != nil {
		return nil, err
	}
	defer stop()
	present := func(e bundleEntry) bool {
		_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(e.Path)))
		return err == nil
	}
	local := func(pk NPMPackage) string { return base + "/" + npmBundlePath(pk) }
	var installed []string
	var errs []error
	for _, ix := range []Indexer{SCIPTypeScript, SCIPPython} {
		m, ok := NPMManifestFor(ix)
		if !ok {
			continue
		}
		all := true
		for _, pk := range append([]NPMPackage{m.Top}, m.Deps...) {
			all = all && present(bundleEntry{Path: npmBundlePath(pk)})
		}
		if !all {
			continue
		}
		var pin Pin
		for _, pp := range Pins() {
			if pp.Indexer == ix {
				pin = pp
			}
		}
		if _, err := p.nativeInstallManifest(ctx, pin, m, local); err != nil {
			errs = append(errs, err)
			continue
		}
		installed = append(installed, string(ix)+"@"+pin.Version)
	}
	for _, pin := range Pins() {
		e := bundleEntry{Path: "release/" + pin.Binary + "-" + pin.Version}
		if pin.Channel != ChannelStandaloneRelease || !present(e) {
			continue
		}
		local := pin
		local.ReleaseURL = base + "/" + e.Path
		if _, err := p.standaloneInstall(ctx, local); err != nil {
			errs = append(errs, err)
			continue
		}
		installed = append(installed, string(pin.Indexer)+"@"+pin.Version)
	}
	for _, np := range nodePinsForHost() {
		e := bundleEntry{Path: "node/" + path.Base(np.URL)}
		if !present(e) {
			continue
		}
		local := np
		local.URL = base + "/" + e.Path
		if _, err := p.installManagedNode(ctx, local); err != nil {
			errs = append(errs, err)
			continue
		}
		installed = append(installed, "node@"+np.Version)
	}
	return installed, errors.Join(errs...)
}

// serveDir serves dir on a loopback port until stop is called.
func serveDir(dir string) (base string, stop func(), err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		_ = ln.Close()
		return "", nil, err
	}
	srv := &http.Server{Handler: http.FileServerFS(root.FS())} //nolint:gosec // loopback only, for the life of one install
	go func() { _ = srv.Serve(ln) }()
	return "http://" + ln.Addr().String(), func() { _ = srv.Close(); _ = root.Close() }, nil
}
```

`http.FileServerFS` exists in Go ≥1.22, and `os.Root.FS` in Go ≥1.24. Both are available on go1.26.11.

(c) CLI. In `internal/cli/indexers.go`:
- add a `bundle` subcommand. It takes `--out` (required) and builds a Provisioner the way `install` does (same fields). It calls `prov.WriteBundle(ctx, out)` and prints `Wrote <out>: <n> files for <goos>/<goarch>. Copy it to the offline machine and run: graphlume indexers install --from <file>`;
- add a `--from string` flag to `newIndexersInstallCmd`. When it is set, call `prov.InstallFromBundle(ctx, from)` instead of the plan-driven install, print each installed item, and return the joined error. Register `newIndexersBundleCmd(g)` in `newIndexersCmd`.

- [ ] **Step 4: Run the tests and confirm they pass.**

Run: `go test ./internal/download/ -count=1 -run 'Loopback|Offline' -v && go test ./internal/indexer/ -count=1 -run Bundle -v`
Expected: PASS. The tampered-entry test reports a checksum error and installs nothing.

- [ ] **Step 5: Run the package checks.**

Run: `go vet ./... && go test -race ./internal/download/... ./internal/indexer/... ./internal/cli/...`
Expected: `ok`.

- [ ] **Step 6: Commit.**

```bash
git add internal/download/download.go internal/download/download_test.go internal/indexer/bundle.go internal/indexer/bundle_test.go internal/cli/indexers.go
git commit -m "indexers: bundle the pinned indexers for an offline machine and install them from it, verified against the pins"
```

---

### Task 25: A weekly Windows job that lists, installs and enriches TypeScript, Python and Rust

**Agent brief**
- Model: sonnet
- Read first:
  - `.github/workflows/weekly.yml` (whole file);
  - `docs/development.md` (CI section);
  - `internal/cli/indexers.go` (flags);
  - `internal/cli/enrich.go:85-100`.
- Do not touch: `ci.yml`, the existing weekly jobs. Do not run the workflow; it is dispatch-only by the owner's rule.
- Done when: `actionlint .github/workflows/weekly.yml` is clean, if actionlint is installed. Otherwise `go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.7 .github/workflows/weekly.yml`, but only with the user's go-ahead, since it downloads a tool. If neither runs, a YAML parse check is enough: `python3 -c "import yaml,sys;yaml.safe_load(open('.github/workflows/weekly.yml'))"`.

Depends on: Task 6, Task 21, Task 22.

**Files:**
- Modify: `.github/workflows/weekly.yml`

- [ ] **Step 1: Add the input and the job.** Under `on.workflow_dispatch.inputs`, add:

```yaml
      windows-indexers:
        description: "Also run the Windows indexer job (TypeScript, Python, Rust)"
        type: boolean
        default: false
```

Append this job under `jobs:`:

```yaml
  windows-indexers:
    name: windows indexers (ts, python, rust)
    if: (github.event_name == 'schedule' || github.triggering_actor == 'satyendrakumarsingh') && (github.event_name == 'schedule' || inputs.windows-indexers)
    runs-on: windows-latest
    timeout-minutes: 45
    defaults:
      run:
        shell: bash
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with: { go-version: "${{ env.GO_VERSION }}", cache: true }
      - uses: actions/setup-node@v6
        with: { node-version: "24" }
      - name: rust-analyzer component
        run: rustup component add rust-analyzer
      - name: build
        run: go build -o "$RUNNER_TEMP/graphlume.exe" ./cmd/graphlume
      - name: fixture repository
        run: |
          set -euo pipefail
          R="$RUNNER_TEMP/fixture"; mkdir -p "$R/web" "$R/py/pkg" "$R/rs/src"
          printf '{"name":"web","private":true}\n' > "$R/web/package.json"
          printf 'export function hello(): string { return "hi" }\nexport const x = hello()\n' > "$R/web/a.ts"
          printf '[project]\nname = "py"\nversion = "0.0.0"\n' > "$R/py/pyproject.toml"
          printf 'def hello():\n    return 1\n\nx = hello()\n' > "$R/py/pkg/__init__.py"
          printf '[package]\nname = "rs"\nversion = "0.1.0"\nedition = "2021"\n' > "$R/rs/Cargo.toml"
          printf 'fn hello() -> u8 { 1 }\nfn main() { let _ = hello(); }\n' > "$R/rs/src/main.rs"
          git -C "$R" init -q && git -C "$R" add -A && git -C "$R" -c user.name=ci -c user.email=ci@example.invalid commit -qm fixture
      - name: user config (auto provisioning, native npm install)
        run: |
          set -euo pipefail
          export GRAPHLUME_CONFIG_HOME="$RUNNER_TEMP/cfg"; mkdir -p "$GRAPHLUME_CONFIG_HOME"
          printf 'accuracy:\n  indexers:\n    provision: auto\n    npm_install: native\n' > "$GRAPHLUME_CONFIG_HOME/config.yml"
          echo "GRAPHLUME_CONFIG_HOME=$GRAPHLUME_CONFIG_HOME" >> "$GITHUB_ENV"
          echo "GRAPHLUME_TOOLCHAIN_DIR=$RUNNER_TEMP/toolchains" >> "$GITHUB_ENV"
      - name: indexers list
        working-directory: ${{ runner.temp }}/fixture
        run: '"$RUNNER_TEMP/graphlume.exe" indexers list --json > "$RUNNER_TEMP/list-before.json"; cat "$RUNNER_TEMP/list-before.json"'
      - name: indexers install
        working-directory: ${{ runner.temp }}/fixture
        run: '"$RUNNER_TEMP/graphlume.exe" indexers install --yes'
      - name: index and enrich
        working-directory: ${{ runner.temp }}/fixture
        run: |
          set -euo pipefail
          "$RUNNER_TEMP/graphlume.exe" index
          "$RUNNER_TEMP/graphlume.exe" enrich
      - name: every language proven
        working-directory: ${{ runner.temp }}/fixture
        run: |
          set -euo pipefail
          "$RUNNER_TEMP/graphlume.exe" indexers list --json > "$RUNNER_TEMP/list-after.json"
          python - "$RUNNER_TEMP/list-after.json" <<'PY'
          import json, sys
          rows = json.load(open(sys.argv[1]))["rows"]
          bad = [r for r in rows if r["language"] in ("typescript", "python", "rust") and not (r.get("proof_pct") or 0) > 0]
          for r in rows: print(r)
          sys.exit(1 if bad else 0)
          PY
      - uses: actions/upload-artifact@v7
        if: always()
        with:
          name: windows-indexers
          path: |
            ${{ runner.temp }}/list-before.json
            ${{ runner.temp }}/list-after.json
          retention-days: 14
```

Check these points in the repo before you commit:
- `./cmd/graphlume` is the main package path (`ls cmd`);
- `enrich` runs the compiler pass in the foreground when called directly. If it needs a flag for that, add it (`graphlume enrich --help`);
- `actions/setup-node` exists at v6 (`gh api repos/actions/setup-node/releases/latest --jq .tag_name`, read-only). Use the major version that call reports.

- [ ] **Step 2: Validate it.**

Run: `python3 -c "import yaml;yaml.safe_load(open('.github/workflows/weekly.yml'));print('ok')"`
Expected: `ok`. Do **not** dispatch the workflow; the owner runs it.

- [ ] **Step 3: Commit.**

```bash
git add .github/workflows/weekly.yml
git commit -m "ci: weekly Windows job installs and runs the TypeScript, Python and Rust indexers (dispatch only)"
```

---

## Final verification (after all tasks)

- [ ] `go build ./... && go test -race ./...`: every package `ok`.
- [ ] `golangci-lint run`: clean.
- [ ] `scripts/ci-local.sh --quick`: passes.
- [ ] `grep -rn -- '--infer-tsconfig' internal/indexer/*.go | grep -v _test`: only the two write-failure fallbacks (Task 10).
- [ ] `git log --format='%an <%ae>%n%b' -25 | grep -i -E 'co-authored|claude|anthropic'`: no output.
- [ ] Nothing pushed, tagged or released.
