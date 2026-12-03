# Changelog

All notable changes to GraphLume are recorded here.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and
this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [1.1.0] - 2026-11-30

Everything since 1.0.0, in one release. It adds opt-in local semantic search,
pinned dependency indexing (`deps.db`), OS-level enterprise policy locks, MCP
`2026-07-28` stateless protocol alignment, cross-service and protocol tracking
(HTTP clients, gateways, gRPC, GraphQL, WebSocket, MCP, MQTT, Redis/NATS, and
ORM models across files), agent session and verification tools, background
compiler proof (`enrich`) and CI SCIP artifact pull, and security hardening
across indexing, secret masking, audit logs, instruction files, and advisory
freshness gates.

- `accuracy.calibrated_tiers` (off by default): resolver tiers measured per language and rule against compiler truth on a pinned public corpus. The first table (corpus `233f331fd796`, 2026-12-03) is measured on 15 repositories (Go, TypeScript, Python): 66 cells, 10 calibrated (for example Go `stated_type` and `same_file` stay high with a cluster lower bound of 0.96 or more; Python `imported_by_name` drops to low at 0.40), 36 held, 20 uncalibrated (capped at medium). Java is held: its compiler indexer runs the repository's build, which the run did not allow.
- A CI-built compiler index is imported or adopted only when it was built from the same build configuration (package.json, lock file, tsconfig, pom.xml); otherwise `scip pull` reports `config_mismatch`.

### Storage
- User-config `storage:` block, all off by default and never read from a repository's `.graphlume.yml`: `ofd_locking` (Linux Open File Description locks; env `GRAPHLUME_SQLITE_OFD_LOCK` wins), `fdatasync` (commit with `fdatasync(2)` on Linux, FreeBSD, illumos, NetBSD; env `GRAPHLUME_SQLITE_FDATASYNC` wins), `checkpoint_fullfsync` (macOS `F_FULLFSYNC` at each WAL checkpoint).
- `storage.resolve_before_publish` (`false`): `index` binds references before publishing the revision, so no reader sees it unbound; `watch` does so on its bulk pass regardless.
- `storage.bulk_checkpoint` (`auto` | `deferred`): `deferred` turns automatic WAL checkpoints off during a first build and checkpoints once, truncating the WAL, when its indexes are built.
- `storage.publish` (`atomic` | `flip`): `flip` only switches the current revision when publishing and removes the previous one afterwards in transactions of about 200 ms.
- `storage.batch_max_age` (duration, e.g. `250ms`; unset = off): a write batch also commits once it has been open that long.
- `storage.file_text` (`inline` | `compressed`): `compressed` keeps each file's text once, compressed, with `files_fts` holding no copy (about a quarter smaller on source code). The conversion happens on the next `graphlume index` and is one-way. Schema is v18.
- The WAL no longer grows without bound under back-to-back readers: a guard runs a `RESTART` checkpoint when `-wal` passes 16 MiB (3.7 GB before in a 20 s soak with four readers; about 17 MiB now; the asserted bound is 128 MiB).

### Security
- **Incremental indexing & FIFOs:** Incremental indexing, `watch`, and edit-check refreshes refuse symlinks pointing outside the repository and skip non-regular files (FIFOs, devices) without opening or blocking on them.
- **Prompt framing isolation:** Repository comments (`markedComments`), docstrings, and string literals are rendered under `SOURCE EVIDENCE` only and never inside `SYSTEM METADATA`.
- **Secret values & secret-bearing paths:** Terraform/HCL value literals (`default`, `locals`, `user_data`, Lambda/ECS/Kubernetes env values) are masked before indexing and on every output (`search`, `context`, `explore`, `outline`, `skeleton`, `dryrun`). `*.tfstate` and `*.tfstate.backup` are suppressed whole. CLI `outline` and MCP `outline`/`skeleton` suppress secret-bearing files (`secrets/`, `credentials`, `.env`, `.tfstate`) in full. `graphlume export` omits symbols and edges from secret-bearing files by default unless `--include-secret-paths` is passed (names only, never values).
- **Safe instruction-file & MCP config writes:** `init --rules`, `install`, and `clean` never write through symlinked or hard-linked instruction files (`CLAUDE.md`, `.cursorrules`, etc.), skip read-only or oversized files without aborting, and preserve custom repository briefs. `install` and `clean` update symlinked user-level MCP configs (e.g. `~/.claude.json`) atomically in the target directory while preserving both the symlink and file permissions.
- **Fail-closed vulnerability checks:** `graphlume vulns --fail-on` judges advisory data freshness and completeness, refusing missing, unverified, or stale advisory directories with exit code 2 instead of silently passing.
- **Audit log privacy:** `audit.jsonl` records only declared tool names and top-level argument shapes/types plus a per-user salted SHA-256 (`audit.salt`), never raw arguments or client-invented tool/argument keys; `--purge-args` scrubs legacy logs and undeclared names.
- **Owner email redaction:** `graphlume owners`, `owners --json`, and MCP `owners` redact author email addresses unless `--show-emails` is explicitly passed.
- **Safe test-command quoting:** the run commands `graphlume tests` and the MCP `tests` tool print quote a working directory with shell metacharacters (`cd <quoted-dir> && <cmd>`).

### Claude Code hook
- The Read guard's outline opens with the range of the definition GraphLume last named in that file, and a second whole-file Read of the same file goes through.
- Claude Code hook, experimental and off by default: `read_rewrite = "targeted"` in `.graphlume/pipeline.toml` narrows a long Read to the definition GraphLume just named, and refuses a whole-file Write of that file until it has been read in full.

### Semantic search (opt-in)
- `graphlume semantic enable|disable|status` turn on, turn off and inspect local by-meaning search. It is off until you say yes: a terminal answer, `--yes`, `init --semantic`, or `semantic enable`. The one network access is a download of a small pinned model, verified against a SHA-256 compiled into the binary; `GRAPHLUME_OFFLINE=1` forbids it, `--model-dir` installs a copy, `GRAPHLUME_MODEL_MIRROR` points at your own server.
- `init --all` ends with the offer (a question at a terminal, `--yes` to accept without one, otherwise a line saying how); `--semantic` and `--no-semantic` decide it directly. A model that fails its checksum is never kept: `--semantic` exits non-zero, `--all` warns and carries on.
- Consent lives in your user config, never the repository; a `.graphlume.yml` `semantic:` key is ignored with a warning and no MCP tool can enable it.
- A semantic hit is a discovery mode (`semantic_seed`), never a confidence. `graphlume status` carries a `Semantic search:` line and `--json` a `semantic` object.
- Semantic search adds migration 0002 (`symbol_embeddings`, `semantic_meta`); `index` or `graphlume migrate` upgrades an existing index.
- The MCP `search` tool takes `mode: semantic` and `mode: hybrid`. Seeding `context` and prompt grounding from semantic hits is experimental (`semantic.experimental_context: true` in the user config, or `context --experimental-semantic`).

### Dependencies (`deps.db`) & Enterprise Governance
- **Pinned dependency indexing:** `graphlume deps warm` and on-demand `serve` index direct imports from local ecosystem caches into `deps.db` with zero network downloads. `deps lookup` shows a dependency's signatures from the version the repository pins, `deps status` and `deps prune` keep `deps.db` under `deps.max_mb` (a repository can only lower it), and the MCP `dependency` tool and context packs carry those signatures.
- **OS policy lock & monotonic restrictions:** Administrators can enforce `/etc/graphlume/policy.json` (or `%ProgramData%\GraphLume\policy.json` on Windows) for `allow_network_downloads`, `allowed_model_sha256`, `allowed_model_hosts`, `enforce_audit_redaction`, and `allow_repo_build`. Lower layers (`GRAPHLUME_OFFLINE`, user config, `.graphlume.yml`) can only tighten restrictions.
- **Doctor exit codes:** `graphlume doctor` exits 0 when checks pass or only warn, 1 on a warning under `--strict`, and 2 on a blocking failure.
- **MCP `2026-07-28` & stacktrace lookup:** `serve --http --stateless` supports stateless MCP sessions with `X-GraphLume-Session` hashing, `traceparent` correlation, and `fresh: true` source retrieval; `graphlume trace-lookup` and MCP `stacktrace` resolve Go, Java/Kotlin, Python, and V8 stack frames.

### Requests followed across services and data
- **Requests followed across services.** Outbound HTTP calls are now read from Python (`requests`, `httpx`, `aiohttp`, and the standard library's `urllib` and `http.client`), Java and Kotlin (`RestTemplate`, `WebClient`, OpenFeign clients, Ktor, and the JDK's `java.net.http.HttpClient` and `HttpURLConnection`), C# (`HttpClient`, `WebClient`, `WebRequest`), Ruby (HTTParty, Faraday, `Net::HTTP`), PHP (Guzzle, Laravel `Http`, curl, `file_get_contents` of a URL), Rust (`reqwest`, `ureq`, `http`) and Node's own `http`/`https` with got, ky, superagent, needle and undici, as well as Go and JavaScript `fetch`/`axios`. Where a request states its verb on a later line (`.POST(...)`, `setRequestMethod("PUT")`, `CURLOPT_CUSTOMREQUEST`) it is read from there. A URL built from a base and a path (`f"{settings.USER_SERVICE_URL}/api/users/{uid}"`, `baseUrl + "/api/users/" + id`, `$"{_base}/api/users/{id}"`) is matched by its path. Calls are attributed to the function that makes them from the parsed symbols, in every language. Calls in test files are not counted as dependencies.
- Outbound HTTP calls are no longer registered as routes (axios, `http.Post`, any URL, a `@FeignClient` interface's mappings), which had left real client calls unbound between two candidate routes. `"/api/users/" + id` is `/api/users/{p}` in Java, Python, C#, Ruby, PHP and Rust, not the list route; a client held in a short variable is found by what it is bound to (`requests.Session()`, `aiohttp.ClientSession() as s`, `reqwest::Client::new()`, `new \GuzzleHttp\Client()`); a C# `HttpClient` is no longer a gRPC stub.
- Several registrations on one line are several routes (echo, axum chains), and gorilla's `.Methods("GET", "PUT")` is a route per verb. Apollo resolver maps are read on one line and inline in the server's options, a NestJS resolver with the method on the decorator's line is read, and an arrow resolver's handler is left undetermined instead of bound to a same-named method elsewhere.
- **gRPC.** A `.proto` service's methods are routes (`RPC /UserService/GetUser`), bound to the method that implements each one, and calls through generated stubs in Go, Python, Java and C# (`NewUserServiceClient(conn)`, `UserServiceStub(channel)`, `UserServiceGrpc.newBlockingStub(ch)`, `new UserService.UserServiceClient(ch)`) are joined to them like HTTP calls.
- **GraphQL.** Resolvers are routes (`QUERY /graphql/getUser`, `MUTATION /graphql/createUser`) bound to the resolver that runs them — NestJS `@Query`/`@Mutation`, Spring `@QueryMapping`/`@MutationMapping`, gqlgen, Strawberry, Graphene, Ariadne and Apollo-style resolver maps — and the root fields a client operation selects (`gql` tags, `graphql()` calls, `.graphql` documents) are calls joined to them.
- **WebSocket.** Endpoints are routes (`WS /ws/tasks/{id}`): FastAPI/Starlette `@websocket`, Spring `@ServerEndpoint` and `addHandler`, NestJS `@WebSocketGateway`, Node `ws` servers. Connections (`new WebSocket(...)`, `websockets.connect`, Go `Dial`, Java and C# clients) are calls to them; socket.io and NestJS gateway messages are events (`emit` publishes, `on`/`@SubscribeMessage` consumes).
- **MCP.** Tools a Model Context Protocol server registers are routes (`TOOL /mcp/tools/restart_service`) bound to the function that implements each (Python `@mcp.tool()`, the TypeScript SDK's `server.tool`/`registerTool`, Go `AddTool`, the Java SDK's `Tool`), and `call_tool`/`callTool`/`CallTool` with a literal name is a call to it, so an agent's tool call is followed into the code behind it.
- **MQTT.** Paho (Go, Python, Java) and mqtt.js `publish`/`subscribe`, topics kept with their `/` levels and `+`/`#` wildcards.
- The `endpoints` tool's `method` filter takes these kinds too (`RPC`, `QUERY`, `WS`, `TOOL`), and Studio shows them as routes.
- **Redis and NATS messaging.** Redis pub/sub channels and streams (`publish`/`subscribe`, `xadd`/`xreadgroup`, Spring's `convertAndSend` and `ChannelTopic`) and NATS subjects (`Publish`, `Subscribe`, `QueueSubscribe`) are read as event publications and subscriptions, alongside Kafka, RabbitMQ, SQS/SNS, Pub/Sub, ActiveMQ, Celery, BullMQ and Temporal.
- Events: pika's default exchange, a `KafkaTemplate` field of any name, a module-level `KafkaConsumer`, and the AWS SDK v3 SQS/SNS commands are read; a topic published or subscribed at a file's top level has that file as its producer or consumer; the `events` banner lists every broker it covers.
- **Gateway route tables.** A Go gateway's prefix table (`{Prefix: "/api/users", ServiceName: "user-service"}`, or a base URL such as `cfg.UserServiceURL`) links the gateway to every route under that prefix that the named service declares, so a request is followed from the gateway into the service that answers it. A prefix whose service declares no matching route here is reported as unbound, never guessed.
- An ORM write through a variable reused across functions (`row = User(...)` in one, `row = Request(...)` in another, then `db.add(row)`) was put against whichever model the file bound last, a wrong table. SQLAlchemy, GORM and JPA now read each use against the variable's nearest binding.
- SQLAlchemy reads and writes were missed in the commonest FastAPI layout. A session passed as a parameter (`db: AsyncSession`), or opened with `async with SessionLocal() as s`, was not recognised, and a model imported from another file (`from app.domain.models import User`) was dropped because its `__tablename__` is in that file. Both are now read: the model is resolved to its table across the repository through its import path, else the nearest declaring file, and left unbound when two files map it to different tables. `resolve` reports how many accesses went through such models.
- SQLAlchemy `select(...).select_from(Model)` and `.join(Model)` read that model's table.
- SQL held in a module-level constant (`_FIND_SQL = text("...")`) is credited to every function in the file that uses it, so a route reaches the table through the function that runs the query; before, only the constant did.
- SQL written in pieces — Python's implicit concatenation across lines, `"..." + "..."` in Java, JavaScript and C# — is read as one statement; read apart, the piece naming the table often did not look like SQL.
- `DELETE FROM t` with no `WHERE`, in any case, and `SELECT a FROM t` are recorded.
- A route shown in a Python docstring's usage notes is no longer indexed as a real endpoint (one was bound to a handler of the same name in another service).
- Two Go mount functions in one file declaring the same route (`MountWhatsApp` and `MountEmail`, each with `GET /`) are kept as separate endpoints; the second set was dropped.
- A call through `from app.services import mod as svc` binds in the module that import names; it bound by name to a same-named function in another service.
- Strawberry schemas assembled from mixin classes (`class ReportsMutation`) and resolvers with multi-line decorators are read.
- The portal's Pipeline and Sequence follow a call to an interface method into the methods that implement it (from Go type-checking or a compiler index).

### Session tools for agents
- Six tools join the `full` profile, which now has 52 (42 in 1.0.0; `stacktrace`, `dependency`, `upkeep` and `rundiff` are the other new ones, and a configured estate adds `estate`): `scope` (brief a task before coding), `prompt` (ground a short prompt), `handoff` (what a session changed), `skeleton` (a file's signatures with the bodies pruned), `precheck` (check content an agent is about to write, before it reaches the disk) and `taint` (call paths from entry points to dangerous calls). `scope`, `prompt` and `handoff` have commands of the same name; `skeleton`, `precheck` and `taint` are MCP tools, reached from a shell with `graphlume tool call`. None is a tool of its own in `minimal` or `standard`; `compact`'s single `graphlume` tool reaches `skeleton` and `handoff` as actions.
- `precheck` says what it checked and no more: Go content gets a syntax check (`verifier: go_syntax`; undefined names and types are not checked, so a pass means the file parses, not that it compiles) and every other language comes back `passed: null` with `reason: unverified_language`, never as a pass.
- `taint` follows `CALLS` edges from the handlers routes are bound to, and from `ServeHTTP` methods, to command-execution and SQL calls matched by qualified name, with a budget for each entry point and sanitizers cutting a path. A finding is a call path, not a proven data flow: its confidence is never above `high` (no compiler checked it, so nothing is `exact`), and calls the index could not bind are listed as blind spots.
- Prompt grounding (`graphlume prompt` and the `prompt` tool) is off until it is turned on: `prompt_grounding.enabled: true` in the user config, `--ground`, or `GRAPHLUME_PROMPT_GROUNDING=1`. The environment variable is read with or without a user config file and wins over the flags, which win over the config; a value that is not a yes or a no is refused by `prompt` and the `prompt` tool, and every other command runs as usual.
- `graphlume prompt --hook` works as a Claude Code `UserPromptSubmit` hook: it reads the hook's JSON from standard input and writes `hookSpecificOutput.additionalContext`, or `{}` when it adds nothing. It refuses a terminal at once, caps input at 1 MiB and gives up after 3 seconds of silence instead of hanging; a lookup that fails is reported on standard error (or in `--json`'s `error` field) rather than dropped. The contract is pinned by a golden test.
- A grounded prompt is laid out stable tiers first (rules and files not to read, then candidates and tests, then the stale banner and uncommitted files), sorted, so for the same index it is the same bytes whatever order the lookups returned; `cache_prefix_sha256` is the hash of its stable prefix. A candidate in a generated, vendored, lock or oversized file is named under `do_not_read` instead. Concurrent identical groundings share one lookup without one caller's cancellation failing the others. `prompt_grounding.timeout_ms` and `--timeout-ms` are bounded to 50..5000 ms. A scope matches whole path segments, test files are recognised by convention rather than by the letters "test", and only a tool written as one (backticked, after `graphlume`, or an `mcp__graphlume` id) counts as already naming a tool.
- `graphlume scope` and the `scope` tool read the task the way `context` does and list the entry files, the tests to run from the tests capability (strongest evidence first; an empty list is unresolved, not absent), and a stable block: the files not to open in full and the change hotspots among the entry files. `context` carries the files-not-to-read part of that block and `handoff` the whole of it (`stable_context`, with `prefix_sha256`), and the handoff capsule starts with it; the change hotspots are in `scope` and `handoff` only. Handoff's tests are ordered by evidence across every changed definition. `scope` and `handoff` exit 1 when the tool refuses their arguments: for `scope` a `--max-files` outside 1..50, for `handoff` an out-of-range `--budget` (0 and negatives included) or a `--base` git cannot resolve.
- Handoff maps changed lines onto indexed definitions only when the index holds, file by file, the content of the revision it diffs against. An index built or refreshed over uncommitted edits holds their line numbers though it is stamped with `HEAD`; the capsule then says `line_mapping_unaligned` and lists files only, rather than naming the wrong definition. A removed `-- comment` line (SQL, Lua, Haskell) in the diff no longer reads as a file header, and the capsule's provenance says its changed files come from the working tree.
- `handoff` maps edits the index already holds (serve's edit check, `watch`): `line_mapping` says `aligned_to_working_tree` and the capsule names the changed definitions, their callers and tests, where it named none. It works in a project below its repository's top and under a user's `diff.mnemonicPrefix`/`diff.noprefix`, a long `--goal` can no longer push every list out, the changed files read unresolved when git could not run, and the default budget is 1500 tokens (800 was below what the headings and caveats need on a large repository).
- Prompt grounding answers within its timeout and grounds on a large index: the MCP tool uses the same indexed lookups as the hook, plain words are looked up as definition names, files are searched for any subject word rather than all of them, and git shares the budget. On a 17,700-file index 189 of 200 prompts ground at p50 145 ms, p95 203 ms; before, every one fell back to the unmodified prompt at its timeout. `skeleton` and `prompt` answers name the index they read instead of revision 0, a skeleton is returned whole up to the answer's size bound, and Python bodies are counted.

### Agents and MCP
- Every graded answer's verdict carries an edit gate, `safe`, `review` or `blocked`, derived from its status, for agents to branch on before an automated edit.
- An agent whose GraphLume server starts outside any project (a desktop client in the home folder, with no workspace named) is told so, and never told to build an index there.
- The guidance GraphLume writes for agents says to check `graphlume status` before building and never to start a second index. Projects set up by an older version get it on their next `init` or `install`, with text around it untouched; `init` reports it in one line.
- A call that runs past the server's 60 s limit is `error_code: timeout`, a failure, not `cancelled` with a hint to ignore it.
- `graphlume brief` writes a repository brief (build and test commands, entry points) into the GraphLume block of `AGENTS.md`.
- `graphlume partition` groups the symbols a task will change so each group can go to its own sub-agent, and says how separable they are; the MCP prompts `partition_work` and `review_brief` use it.
- `search`, `context` and `prompt` take `expand` (CLI `--expand`): identifier names you believe the code uses, weighted below what matched literally.
- MCP resources expose the deny list and the active policy rules.
- `context`, `handoff` and `prompt` warn when a sibling worktree edits the same file, and say when a caller looks stuck.
- Paging cursors are bound to the index run they came from, and refused once it changes.
- `init --ide all` registers every detected client.

### Keeping agents and the index safe
- The audit log records a salted hash of each call's arguments and their shape (each top-level name, its JSON type and size), never the arguments, which versions before 1.1.0 wrote as sent. The salt is yours: `audit.salt`, mode 0600, beside your user configuration, so the same call hashes the same across restarts. `graphlume stats` says when a log holds the older events, and `graphlume stats --purge-args FILE` rewrites it without them (stop servers writing to the log first).
- Every tool that reads a file for a caller holds the path to the repository: an absolute path, `..`, a drive or UNC path and a symlink that leads out are refused, as are environment, key and credential files and files over `index.max_file_bytes`.
- `outline` and `skeleton` never serve a file under `.graphlume/` or `.git/`, by name or through a link: the audit log the docs keep at `.graphlume/audit.jsonl` (other sessions' ids and task text) and `.git/config` were readable by any MCP caller, over `serve --http` too.
- `graphlume snapshot pack` writes the index as one checksummed file, from a consistent copy of the database, and `graphlume snapshot pull --from FILE` installs one. The file is untrusted: its SHA-256 is required, it may hold only `index.db` and a manifest, decompression is capped, the schema version must be this build's, and `PRAGMA integrity_check` and the graph invariants must pass before the live index is swapped in, under the index lock. A corrupt or oversized file leaves the current index untouched. Pull reads a local file only; nothing is downloaded.
- `snapshot pack` holds the index lock only while it copies the database, not while it compresses the copy, so watch, the hooks and the server's writers are not held up by a large index.
- The circuit breaker in front of a language server is decided by its half-open probe alone: a slow call from before the outage could close it.
- `init` and `install` write no local path into a project's committed `.mcp.json` (or other project-scoped configs); a relative `--audit-log` is the project's. The audit log rotates at `audit.max_mb` (100 MiB by default) and keeps rotated files as `audit.max_backups` and `audit.retention_days` say (user config only; both off by default); a rename-style rotation such as logrotate's is also followed.
- `graphlume watch`'s rebuild after a branch switch (more than 200 changed paths) ran without the index's write lock, so it could write at the same time as a git hook or the server's edit check. It now takes the lock, and skips with a warning when another writer keeps it.

### Policy
- `forbid_edge` fails on every dependency from files matching `from` to files matching `to` (globs, optional `kinds`, `min_confidence` exact, high, medium or low), at the file and line that write it.
- `acyclic_packages` fails on every dependency cycle between packages in the index, with no diff needed: one violation per cycle, a shortest cycle through its first package, the same on every run.
- `max_out_degree` counts dependency edges only and matches a directory scope by whole segments; it is listed by `policy explain` and has its own SARIF rule. All three reach `policy check --format sarif` (`graphlume.policy.forbid-edge`, `.acyclic-packages`, `.max-out-degree`).
- The policy rules that read the whole graph share one joined read of it; `no_new_cycles` reads nothing when no indexed file changed, and `acyclic_packages` no longer reports cycles closed only by Go `_test.go` imports.

### Checking a change
- `graphlume verify` checks what a change did, with or without a task contract from `compile`: broken callers by confidence, new table writes and configuration keys, untested changed symbols and policy findings; its tests to run are in `--json` and the pull request comment.
- `impact --enumerate <symbol>` lists every direct site in confidence buckets, before a signature change. `plan-change --symbols` and the `impact` tool's `dry_run` check a planned edit.
- `graphlume guard` runs structural checks over changed files: weakened tests, swallowed errors and similar.
- `graphlume invariant add|approve|reject|review|list` keeps human-approved architectural invariants, delivered to agents over MCP and shown on the portal's Invariants page.

### Compiler proof in the background
- At a terminal, `resolve` and `init` finish once the graph is usable, without waiting for the compiler indexers, and `graphlume enrich` runs the compiler indexers with no lock held, importing what they prove under the index lock. Files changed meanwhile are left out and their projects run again. Foreground stays the behaviour without a terminal, in CI, in containers, on network file systems, and with `--foreground`, `GRAPHLUME_ENRICH=foreground` or `accuracy.enrichment: foreground`.
- `graphlume enrich status|wait|stop` show and control it. Agents' answers say which projects are not proven yet; the next command says once if enrichment failed or stopped.
- `enrich status` shows, per indexer, the files it covered, its peak memory and how long its import took, so why one project takes minutes is visible.
- Stable codes say why a project's compiler indexer proved nothing (`toolchain_missing`, `version_mismatch`, `missing_deps`, `compile_error`, `timeout`, `killed`, `build_consent`, `android`, `busy`, `stopped`, `no_sources`, `excluded`), in `enrich status` and `status --json`.
- `resolve` no longer goes silent while compiler indexers run: a live line (redrawn on a terminal, every 15 seconds in a log) names what is still running and for how long, counts finished runs as "k of N done", and shows the import and final counting the same way.

### Compiler indexes from CI
- `graphlume scip pull` imports the compiler indexes CI built (the Action's new `upload-scip` input) for the files unchanged since, matched by content hash. `resolve` uses CI's index instead of running the indexer when every file of a project matches. A file edited since is left out; an index with no unchanged file reports `stale_artifact`.

### Languages and indexers
- `index --workspace <name|dir>` indexes one workspace of a monorepo and the members it depends on (go.work, pnpm workspaces, Maven modules, Bazel).
- A lookup that lands in a generated file points to the source to edit. `db table` and the `tables` tool list column facts. TypeScript namespaces are recorded as containers.
- Jupyter notebooks (`.ipynb`) are indexed as the Python in their code cells, each definition at the line of the notebook that holds it. Markdown, outputs, magics (`%time`, `!pip`, `%%bash` cells) and help requests are left out. scip-python reads the same code, so calls in a notebook are proven `exact`.
- Java is indexed without Docker: scip-java 0.14.1's release (85 MB, SHA-256 pinned) runs on the JDK and Maven or Gradle already on the machine. Because that runs the repository's build, `graphlume init` asks once per repository and remembers the answer (`accuracy.indexers.repo_builds`).
- Java is offered a container for Java alone (`accuracy.indexers.containers`), only when a Docker daemon answers; otherwise setup says what to start or install. The image moves to scip-java 0.14.1: multi-arch, so it runs natively on Apple silicon, with JDK 25 (Java 18 to 25 projects were refused under the old JDK 17 image).
- A JDK, Maven or Gradle installed off PATH (JAVA_HOME, SDKMAN, Homebrew, an IDE's JDK, Android Studio's) is found and used instead of being offered for download. Android projects are recognised before any tool check and are no longer sent to install a JDK, Maven or Docker.
- Go modules whose `go.mod` asks for a newer Go than the installed one are offered a download of that Go, named with its size, instead of a `go mod download` that could only fail.
- An indexer download cut part way resumes where it stopped, up to four attempts, and the finished file is checked against its pinned SHA-256 as before.
- Svelte components get compiler proof. With the pinned svelte2tsx 0.7.63 and its peers, svelte 5.57.3 and typescript 5.9.3 (each tarball's SHA-256 checked before install), every component is converted to TypeScript for scip-typescript and every position is mapped back through svelte2tsx's source map; a position is kept only when it lands exactly on the same name, and nothing of the generated file reaches the index. Without svelte2tsx the `<script>`-only mirror is used as before. A Svelte project without a `tsconfig.json` maps `$lib` to `src/lib`. `init` offers svelte2tsx in a Svelte project and names all three packages it installs.
- scip-java runs on macOS, whose bash 3.2 its launcher cannot run: GraphLume puts a bash shim in front of scip-java's own scripts only.
- Gradle builds run on a JDK the wrapper's Gradle version supports, chosen from the installed JDKs, and build `classes` only.
- scip-ruby is installed for Apple Silicon on Apple Silicon.
- A tool's version probe that runs out of time is reported as timed out, in the plan, in setup and in `indexers list`, not as a missing tool.

### Seeing what GraphLume is doing
- `graphlume init --claude` registers a Claude Code PreToolUse hook for this project (`graphlume hook pre-tool`; other hooks are kept). A noisy command runs under `graphlume hook wrap`, which shortens its output, keeps the raw output of a failure in `.graphlume/tee` and exits with the command's code; a whole-file Read of a long indexed file is answered with its outline, and a Grep for one indexed identifier with its definitions and callers. The hook decides no permission for a command it rewrites, and leaves a command alone when wrapping it would change what your permission rules say. `.graphlume/pipeline.toml` configures it. `graphlume gain` adds up what it saved from a local ledger of hashes and byte counts, and `graphlume discover` finds what it missed in the local transcripts. `doctor` checks the setup and warns of another Bash hook; `clean --agents` takes it out. Not part of `init --all`. No network, no external program.
- `graphlume statusline` shows a Claude Code session's prompt cache in its status line: the time the cache stays warm, its hit ratio, context used, the 5-hour limit, the cause of a miss for two minutes after it, and a suggestion to hand off when a 5-minute cache is about to go cold under a context at least half full. `statusline install` and `statusline remove` edit that one setting and keep every other byte of the file; `clean --agents` takes it out too. It reads standard input only, stores nothing and sends nothing. Needs Claude Code 2.1.251 or later.
- `doctor --claude` checks how Claude Code is set up to use GraphLume: the status line, the MCP registration, the tool list's digest, and enabled plugins that keep the prompt cache warm.
- `graphlume stats --card [--svg FILE]` prints a screenshot-sized usage card, including GraphLume's own network requests from a local ledger.
- `graphlume ps` lists the servers, watchers, portals and enrichers running for the project (`--all` for every project).
- `graphlume logs [enrich|auto-index] [-n N] [--follow]` reads what background work wrote.
- `graphlume why <from> <to>` explains a recorded relationship: kind, confidence, what produced it and the file and line that justify it.
- `--trace-file <path>` on any command writes where its time went as a Chrome trace (lock waits, parsing, binding, each compiler indexer on its own lane, imports), written even when the command fails.
- `--pprof cpu|heap|block|mutex` (and `--pprof-out`) on any command writes a Go profile when it ends.
- `graphlume doctor --locks` names who holds the index and enrichment locks, with the write-ahead log's size. "Another index is running" names the holder's command and how long it has run.
- `graphlume doctor --size` reports where the space under `.graphlume` goes: each table with its indexes and row count, the write-ahead log, free pages and the compiler indexes beside the database.
- `init` and `doctor` warn when the index is on a network file system, where SQLite's write-ahead log can corrupt it.
- `graphlume stats`: loops are still detected after hundreds of distinct calls (the least recently seen is forgotten, the stdio session's empty id included), failure streaks are counted per session, latency percentiles reach 60 s and print `>60s` beyond, calls left out by `--session` are counted as such, the text shows P50/P95/P99 and the loop and streak counts, `--export csv` is real CSV, an unknown `--export` is refused, and `--since`/`--until` take `24h` or `7d`.
- Every command follows one terminal standard: a live spinner or progress line while it works, one form for success, warning and error lines, and command names highlighted at a terminal. Piped and `--json` output are unchanged.
- `resolve` ends with one summary in five sections.
- Ctrl-C stops a command cleanly: one `Stopped (Ctrl-C)` line and exit code 130, instead of a page of warnings and a `context canceled` error.
- `status` and `init` name a compiler indexer that failed, with its own error lines and a hint for the known causes (an old bash, a JDK the build does not support).
- A setup choice declined on an earlier `init` (an indexer, a toolchain, the semantic model) is offered again, with no as the default, when `init` sets up again at a terminal (`--indexers` or `--force`); a plain re-run keeps every earlier answer. `init` no longer prints the schema version and migration count.

### Serving and the portal
- `graphlume reload` makes a running `serve --tokens-file` read its tokens file again: an added token works and a removed one is refused without a restart. A file that no longer parses leaves the loaded tokens in place.
- One `graphlume ui` hub serves every index on one port: `ui attach`, `detach`, `projects` and `stop`, a project selector and an Indexes page. `ui export` writes one view as a single HTML or SVG file.
- `graphlume ui --open` opens the portal in the default browser. `GRAPHLUME_UI_PORT` sets its default port; `--port` still wins.
- The portal's Pipeline, Radial, Cluster and Sequence views drew a fixed sample of one demo repository (its routes, handlers and tables) whenever a query came back empty, and fixed nodes even when it did not. They now draw only the index: Pipeline and Sequence follow each route through its handler to the tables it reaches first (up to 12 calls deep, crossing services only where an HTTP call matches a declared route, and showing in amber the HTTP calls that match none); Radial centres on the selected or most-used definition; Cluster shows the largest parts with their most-used definitions and the relationships between them. Nothing to draw is said, never filled in.
- Portal: breadcrumbs, the command palette and the number keys reach every view; the console's `refresh` reports the index's real revision and status (it failed every time); failures on the blind spots, SQL and directory panels are shown as failures, not as empty answers; no panel invents a confidence, a count, a verb, a status or a handler the index did not give.
- Studio: the help sheet lists the six graph views and the search and scope shortcuts, and the palette reaches Help, First-run setup and Admin.
- A long-running `serve` or `ui` answered `impact`, `path` and other traversals from the edges it loaded at start: its in-memory graph was cached per run, on the belief that a committed run never changes, but `resolve` and incremental indexing write it in place. The graph now reloads whenever a run changes.
- **Portal parity pages:** Policy & CI (the policy check, architecture crossings, the declared rules, a SARIF command; an Architecture overlay on the map), Dependencies (declared and imported packages, advisories you supply, licences, the SBOM), Estate (links, callers and dependants across repositories, and how to configure one), a task brief on the Refactor Planner (`scope`), the handoff capsule on Agents, an Owners tab (`owners`, the file's bus factor), a reading order on Home (`tour`), "why?" links to the route that explains a caller, callee or map edge, and what changed between runs on Index Health. The Config page reads the `config` tool (paged, filtered by state) instead of raw SQL.
- **Brand:** GraphLume follows the Sutrakam kit. `docs/brand/` holds the mark, wordmark, lockups, app icon and cards as SVG, generated by `scripts/brand/generate.py`; the portal, Studio, both favicons, the README badge and the docs diagrams use its teal mark and colours in both themes, with a test that holds them to the kit.
- **Portal header and navigation:** every header control is 32px on one centre line with SVG icons, the logo sits over the navigation icons, from 1440 to 1599px the index chip shows only its dot so the search keeps its placeholder, the navigation rows share one height, and the map's rail shows one-word labels with the full name as the link's name and tooltip.
- **`upkeep` and `rundiff` tools (full profile):** `upkeep` says how far compiler proof has got, whether git hooks or `graphlume watch` keep the index current, whether Claude Code is registered, and whether the estate file can be read; the portal shows it in the header, on Index Health and on Agents. `rundiff` is `graphlume diff` between two runs of the index.

### Performance
- Indexing a minified or one-line file is no longer quadratic: each definition on the shared line copied the whole line into the search index. A 658 KB one-line file of 20,000 functions indexes in about 7 s.
- An edit on a large index refreshes faster: the router-mount passes run only when a changed file declares or mounts a route (they ran twice on every `.py`/`.js` edit), and the binding figures are summed concurrently.
- `taint` runs one analysis at a time per server and reuses its last report while the index is unchanged: on a 17,700-file index the first call took 3.6 s and a repeat 5 to 6 ms.
- `graphlume stats` decodes the log on several cores: 0.46 s for 100,000 lines (0.65 s with every line in its own session), at about 52 MB.
- `taint` no longer copies the whole path for every node it queues: on a 100,000-symbol index a change reaching most of the graph allocates 634 MB per run instead of 9.2 GB (the whole index 521 MB), and a diff-scoped check stays near 14 ms.
- The whole-graph policy rules read summaries the index keeps (schema v6) instead of every edge: on a 100,000-symbol index on disk each rule took about 1 s and now takes under 11 ms, and all four together 21 ms. The summaries follow every write; when they are behind, the rules read the edges as before and give the same answer. Refreshing one changed file on that index went from 1.0 s to 77 ms, and the full summary sum from 4.3 s to 1.2 s.
- `resolve` imports each compiler index as soon as its indexer finishes, settles compiler proof only in the files an import wrote, and upgrades edges a batch at a time: cal.com (9,000 files) resolves in 65 s instead of 125 s, opentelemetry-go in 25 s instead of 33 s.
- Indexing no longer stops every thread thousands of times per large file (the parser library's process-wide memory check, now off unless `GOT_PARSE_MEMORY_HARD_CEILING_MB` is set), and one writer stores parsed files in batches while the workers keep parsing: opentelemetry-go indexes in 10 s instead of 18 s, cal.com in 18.5 s instead of 26.4 s. Peak memory while indexing is about 7% higher.

### Installing
- npm: `npm install -g @sutrakam/graphlume`, or `npx -y @sutrakam/graphlume serve` as an MCP server. The package is a small launcher with no install script; npm installs the one platform package (`darwin-arm64`, `darwin-x64`, `linux-arm64`, `linux-x64`, `win32-x64`) holding the release binary byte for byte. Every release builds the packages and installs them offline as a test, and publishes them when the npm token is configured.
- Homebrew: the formula picks the archive with `on_arm` and `on_intel`, installs bash, zsh and fish completions, checks the installed version in its test, and has a `livecheck`.
- `install.sh` resumes a download that drops partway (`curl -C -`, up to four attempts) and stops at once on a missing tag or asset; it reads the latest tag from github.com's redirect instead of the rate-limited API. `install.ps1` retries a failed download, turns off the progress bar that slowed Windows PowerShell 5.1 downloads, enables TLS 1.2 on older .NET, matches the archive name exactly in `SHA256SUMS`, and adds its directory to `PATH` only when that exact entry is missing.
- A binary from `go install github.com/sutrakam/graphlume/cmd/graphlume@v1.1.0` reports `v1.1.0` instead of `dev`.
- The container image's creation date and `org.opencontainers.image.created` label are the commit's time, so two builds of one tag carry the same metadata.
- More ways to install: PyPI wheels, Debian and RPM packages (signed when a key is configured), an AUR `PKGBUILD`, a Nix flake, an aqua registry entry, a Docker MCP server definition and the VS Code Marketplace and Open VSX extension, all built by the release workflow; the registries that need a token publish when it is configured.
- The offers to install the .NET SDK or a JDK through Homebrew say that Homebrew runs the system installer for it, which asks for your administrator password.

### Changed (breaking for JSON readers)
- **CLI JSON keys are snake_case.** `symbol`, `callers`, `callees`, `api`, `db` and `config` emitted Go field names (`FilePath`, `SrcID`, `StartLine`) beside `index_revision`. They now use `file_path`, `src_id`, `start_line` and so on, the names MCP answers already use.
- **`api`, `db` and `config` page at 50 rows.** JSON carries `total`, `truncated` and `page` (`offset`, `limit`, `returned`, `next_offset`, as MCP pages do); tables name the next `--offset`. `--limit 0` returns every row. On a large repository `config --json` was 16.8 MB.
- **`impact --json` groups the changed symbols by file (format `impact-summary/2`).** The flat `seeds` array is gone from the default answer: `files` lists each changed file once (`path`, `change_kind`, `indexed_path` only for a rename, `unreached`) with its changed symbols riskiest first (`id`, `name` without the path, `direct`, `indirect`, `risk_level`, `risk_score`). Symbols that reach nothing are counted in `unreached`, not listed. The list stops near 24 KB and says so (`seeds_total`, `seeds_shown`, `seeds_unreached`, `seeds_truncated`, `seeds_next_offset`); `--offset` and `--limit` page it, and `--limit 0` lists every one. `impacted` is capped with `impacted_total`. `--detail` keeps every seed's full report. `report pr --impact` reads all three forms, files saved before included. On a 470-symbol diff (200 analysed) the answer went from 165 KB to 53 KB as printed, about 41k to 13k tokens. The GitHub Action and the example gate workflow pass `--limit 0`, so the PR comment counts every symbol reached, not the first 200.
- **`doctor` exits 0 when checks only warn.** `--strict` makes a warning exit 1, for CI gates. Plain output ends with a summary line.
- **`symbol` exits 1 when no definition has the name**, as `callers` and `callees` do. `--fuzzy` with no match still exits 0.

### Fixed
- **Portal recents per project:** "Pick up where you left off" lists only the project on screen; before, every project the hub served shared one list.
- **Portal and estates:** a project whose estate file cannot be read is served without the estate tool, and its Estate page says why, instead of every page answering 502.
- **Portal layout:** The console dock takes its own room, so the map's zoom, fit and overview controls and the side rail's footer are never under it. Below 1440px the header buttons become icons and the search keeps at least 280px. Data pages widen to 1800px on large screens; the home question cards never leave orphans; table places show `file:line` whole.
- **Portal lists:** HTTP Endpoints and Database Tables say "Showing 50 of N", load 200 more by offset, and filter by method, path or name, instead of silently showing the first 50.
- **Portal speed:** Answers that change only with the index (overview, coverage, inventories, rankings) are asked once per index revision and shared; the `hotspots` tool answers from the server's per-revision ranking cache.
- **Portal errors and console:** A failed section offers Retry and suggests a command only when the server named the cause; an index that needs `graphlume migrate` (or was built by a newer GraphLume) gets one banner. The console copies, clears, cancels with Esc, times a running command, links `file:line`, folds metadata, and says "Not found" instead of a green tick. Symbol tabs offer the map's four confidence levels and count call sites and callers apart.
- An MCP session on the `full` profile that started before the index existed never listed the report tools (`policy`, `arch`, `deps`, `events`, `vulns` and others), even after the index was built. The tool list is now the same with and without an index, and the start-up text no longer names the project's path.
- `impact`'s co-changed companions ignore commits touching more than 30 files, as `hotspots` already did: one formatter commit made every file a companion of the change.
- `resolve` no longer freezes on a FIFO named `*.go`: the Go type check opened every `*.go` entry with a blocking open that no deadline could interrupt. Only regular files are read, and `outline` refuses anything that is not one.
- Version probes of the installed tools and indexers run offline and outside the project: `scip-go --version` in a module wanting a newer Go tried to download that toolchain and stalled every resolve for 10 s.
- `blindspots` no longer reports Markdown mentions as unbound calls, fills each category to the limit, and sets `completeness.truncated` when one was cut.
- The first `resolve` of an index reports the same reference figures as every later one.
- A broken `config.yml` or `.graphlume.yml` no longer stops `status`, `doctor` and `policy explain`; `doctor` names the file.
- A corrupt index names plain `graphlume init` (then `index`) as the repair, not the onboarding wizard `init --all`.
- `scope` no longer counts a test class's fields as tests to run; `bench` says why a case failed on its token budget; `ui --print-url` refuses a non-loopback host as starting it does; `licenses` outside a Go module names `licenses --json` instead of relaying `go list`.
- `resolve` gives the same answer on every run, and an incremental index the same answer as a full one. Files are stored in path order whatever thread parses them first, and a choice between same-named definitions goes by file path and position, never by internal id. A Go method declared once per build tag (`FileLock.Unlock` in `flock_unix.go` and `flock_windows.go`) is now always the first by path, and a function naming two SQL constants for one table always cites the first.
- An incremental index keeps other files' publish and consume edges for an event topic when the file holding the topic is edited or deleted.
- `policy check --json` printed text when the repository had no `policy:` block.
- `doctor` printed "at and 28 more" under a check with a cut list.
- `status` no longer waits for the working-tree comparison: it runs beside the other reads and, past 1.5 s, is reported as not measured (3.6 s → 2.8 s on a 32,626-file repository).
- `ui attach` said "No hub is running" when a hub served on a port other than the configured one.
- `tool list` refused to run before the project was indexed, and its total counted only name, description and input schema; it now also reports the tokens `tools/list` sends (`total_wire_tokens`).
- `ui projects` showed `LANGS —` for every repository.
- `handoff --json` differed between runs in `provenance.age_seconds`; the field is dropped from the CLI answer (`last_resolve_at` remains).

### Changed
- MCP: one default profile, `minimal`, for `serve`, `install`, `init` and `setup` (`init` wrote `compact` and `setup` wrote `standard`); pass `--profile` or set `mcp.profile` to choose another. `stats` now reports `compact` instead of calling it `minimal`.
- `outline`'s help and the `skeleton` tool no longer promise a 70-95% token reduction. Each answer reports the reduction it measured; formats they cannot prune, such as Markdown and YAML, come back unchanged.
- Pinned indexers: scip-go v0.2.10, scip-python 0.6.8 (tarball SHA-256 recorded; SHA-512 and SHA-1 checked against the npm registry), scip-java 0.14.1.
- Dependencies: go-git v5.19.3, the MCP Go SDK v1.8.0 (transport hardening), OpenTelemetry exporters v1.47.0, x/net v0.63.0, ProtonMail/go-crypto v1.5.2, circl v1.6.5; the release workflow's cosign-installer v4.1.4, pinned by commit. govulncheck reports no vulnerabilities.
- The index summary prints one symbol count and human-readable durations; data files over the size limit get `index.exclude` advice, and an oversized binary is reported as binary.
- The `endpoints` tool's `method` filter, `graphlume api` and Studio show routes of every protocol, not only HTTP.
- The index schema is v7 (migrations 0002 semantic vectors, 0003 generated-file sources, 0004 column facts, 0005 invariants, 0006 policy summaries, 0007 Markdown headings as kind `heading`). `graphlume migrate` upgrades an existing index in place, in about a second; read-only commands, `status` and the portal name it.

### Known limitations
Not in this release:
- `precheck` has no language server behind it: it checks Go syntax and reports every other language as unverified. Type and import errors in the code an agent is about to write are not caught.
- `taint` is a call-path check, not a data-flow analysis. By default it walks only the entry points that reach changed files (`scope: full` walks all). SQL sinks match by handle name: `db` and `tx` in Go; `cursor`, `conn`, `connection` and `session` `.execute` in Python; `sequelize.query` and `knex.raw`. The answer lists this as a blind spot.
- Prompt grounding and `context` find code by names, paths and the graph by default. Seeding them from semantic search is experimental (`semantic.experimental_context`, `context --experimental-semantic`): it has not passed the recall gate.
- Change-hotspot advisories use the last 200 commits at file level. There are no symbol-level churn, revert or architecture-decision advisories.
- Nothing here makes a network request that you did not start: there is no model endpoint, no telemetry export and no `snapshot pull` from a URL.
- `stats --purge-args` replaces the audit log, so a server still appending to the old file loses those lines.
- `snapshot pack` waits up to 30 s for a running indexer to finish, then refuses rather than copy a half-built index.
- Pinned npm packages (scip-typescript, scip-python, svelte2tsx and its peers) are checked by SHA-256 at the top level only; their own dependencies come from the npm registry by version range.
- `taint` on a change that reaches most of a 100,000-symbol index takes about 2.8 s (memory is bounded, at about 0.6 GB).

Measured limits, on a 17,700-file Python and Go monorepo:
- `handoff` after an edit is slow when the edit check is on. Twelve scripted edits took 10.7 to 34.8 s each, and one ran past the server's 60 s limit and was reported as a timeout; a call with no new edit took 3.4 to 10.2 s. Go edits cost the most, because they type-check again. `handoff` looks up callers and tests for the first 12 changed definitions only, and says so.

Not read yet, and not claimed above:
- ORM models: Django, TypeORM, Sequelize, ActiveRecord, Eloquent, Entity Framework and Exposed.
- Routes: C# MVC controllers, Rails `routes.rb` and Ktor server routes.
- A URL a Go or JavaScript call builds from a variable (`"/x/" + id`) stays a dynamic prefix at `medium`, because the remainder is not guessed; Java, Python, C#, Ruby, PHP and Rust read it as `/x/{p}`.

## [1.0.0] - 2026-11-25

First public release. GraphLume is a local code graph for AI coding agents,
served over MCP, a CLI, a REST API and a web portal.

### Indexing & accuracy
- Indexes a repository once into a local SQLite graph of definitions, calls, imports, HTTP routes, database tables, events and tests, and keeps it current with `watch`, git hooks and a working-tree check before every `serve` answer.
- Reads 206 languages in four tiers (typed, resolved, parsed, text only), listed by `graphlume languages`. The language of a file follows its content, shebang and `index.language_overrides`, not only its extension.
- Every edge carries a confidence tier: `exact` (a compiler proved it), `high`, `medium` or `low`. Only a compiler may claim `exact`; this is enforced in the code and the database schema.
- Go is type-checked out of the box. `graphlume indexers install` adds pinned SCIP compiler indexers for other languages, and `graphlume scip import` loads a `.scip` file; `resolve` also imports one found in the project or `.graphlume/`. A compiler's answer overrides a heuristic binding.
- Resolves calls by receiver type, lexical scope, named imports, arity and return types, binds renamed imports through the import that declares them, and leaves a reference unbound rather than guessing between same-named candidates.
- Records constructor calls as `INSTANTIATES` edges, Go and NestJS routes with the prefix they are served under, and test coverage imported from Go, LCOV, Cobertura and JaCoCo reports.
- Recovers from syntax errors in grammar gaps, records how each file was parsed (`ok`, `partial`, `failed`, `skipped`) and states how complete an index is.
- Every answer is graded against the coverage it rests on and says what it could not see. An ambiguous name returns a list of candidates with the `path` and `line` that select each.
- Secrets are redacted before text reaches the index. Indexing makes no network requests and runs under a memory budget, with streaming file discovery for very large repositories.
- Two indexes cannot corrupt each other: indexing, resolving, serving and watching coordinate through a lock, and a damaged or foreign index is named as such.
- The index file reclaims its own free space. `index`, `resolve` and `watch` give free pages back to the file system after a write once they reach 64 MiB and 20% of the file, in short steps that never block a reader, and then checkpoint the write-ahead log. `status` shows the free space and the auto-vacuum mode; `index.auto_compact: false` turns it off.
- Compiler indexers recover from the two most common failures on large services: a Node indexer that runs out of heap is run again with 8 GiB, and scip-python skips package discovery when a `pyproject.toml` without a `[project]` table breaks it. A TypeScript project whose `tsconfig` only points at a file its framework generates on first build (`.nuxt`, `.svelte-kit`) is indexed through a stand-in tsconfig GraphLume writes beside its own output, without running the project's build tooling.
- `graphlume init --all` (and `--indexers`, and `--index` at a terminal) walks you through the compiler indexers the project's languages need before it indexes, so the first resolve already uses them. For each language with no compiler proof it says what is missing, what would be downloaded, from where and about how big, then asks: `[Y/n]` for a small pinned, checksum-verified indexer, `[y/N]` for a toolchain (the .NET SDK, Node.js, a JDK, Maven, Gradle; installed with Homebrew on macOS, otherwise the official page is printed) and for generating a C/C++ `compile_commands.json` with the repository's own CMake, make or SCons build. Without a terminal it prints the plan and installs nothing; `--yes` accepts only the pinned indexers, and a repository build needs `--allow-repo-build`. Declined offers are remembered in the user config (`accuracy.indexers.declined`) and `graphlume indexers install --ask-again` forgets them. A failure is reported and that language is indexed without the compiler. npm-distributed indexers install into `~/.graphlume/npm` instead of npm's global prefix, so an unwritable or off-`PATH` global prefix no longer stops them.
- `graphlume indexers list` also lists languages whose code has no project, with a file count and what each needs: Python scripts without a `pyproject.toml`, and C or C++ without a `compile_commands.json`, with the command for the build system it finds (CMake, Meson, SCons, make). A C# project says the .NET SDK comes before `scip-dotnet`, and a Visual Studio solution with no C# code beneath it is no longer planned as C#.
- More compiler failures are worked around instead of lowering the proof: a `tsconfig` that extends a workspace package that is not installed, or a file a framework generates, and an inferred-tsconfig walk that stops on a dangling symbolic link, are indexed through the stand-in tsconfig. A language marker with no source files of that language (a `requirements.txt` in a Go repository) is reported as having nothing to read, not as a failed compiler. Identical "not installed" lines are printed once with a count, and a missing JVM build tool names the container route.
- TypeScript and JavaScript monorepo workspaces (pnpm, Yarn, npm) resolve cross-package imports without `npm install`: when packages are uninstalled, a stand-in tsconfig maps sibling packages (`@acme/ui`) and their export subpaths directly to their source entry points and folders.
- Cargo workspaces are indexed in a single `rust-analyzer scip` run from the workspace root covering every member crate; rust-analyzer runs safely by default with build scripts and procedural macros disabled and cargo offline, while `--allow-repo-build` enables them.
- C# compiler indexing pins `scip-dotnet` 0.2.16 with SHA-256 verification from NuGet, installed into `~/.graphlume/dotnet` as a default-yes offer when the .NET SDK is present.
- Ruby compiler indexing pins `scip-ruby` 0.5.1 with standalone SHA-256 verified binaries for macOS and Linux, indexing Ruby projects (`Gemfile`, `*.gemspec`, `Rakefile`) safely without executing repository code.
- Svelte component files are converted into line-aligned shadow TypeScript files so `scip-typescript` indexes their script blocks, and SCIP facts are mapped back to the original `.svelte` files; pins `svelte2tsx` 0.7.63.
- Guided setup offers `go mod download` when `go.mod` has dependencies to avoid stubbed imports, and `status` reports any stubbed imports. When Docker is present, setup offers containerized Java indexing (`[y/N]`) with improved diagnostics for JDK version mismatches, missing Gradle wrappers, and offline dependency resolution.
- Bare root `package.json` configurations where all JS/TS sources belong to subprojects or test tooling are skipped at the root, preventing empty project indexing failures.
- Non-interactive flags (`--yes` and `--allow-repo-build`) bypass interactive terminal prompts during guided setup, enabling reliable automated and headless execution.
- Increased Tree-sitter definition query depth ceiling from 1,500 to 10,000, allowing large C and C++ header files with thousands of declarations (e.g. OpenGL `qgl.h`, `glext.h`) to parse cleanly without hitting budget cuts.
- Optimized SCIP resolution memory retention when loading symbol tables in large multi-crate repositories.
- `scripts/compat` runs GraphLume cold on a pinned corpus of public repositories, one per stack, as a release gate.

- The number of parse workers follows the machine: half the CPUs, from 4 to 8, held lower when the soft memory limit cannot hold that many. `--workers` overrides it.

### MCP tools
- 42 tools with single-word names, in four profiles: `compact` (one front-door tool), `minimal` (8, the default for `serve`), `standard` (19) and `full` (42, plus `estate` when an estate is configured). `graphlume tool list --profile <name>` prints each.
- Understanding: `context` (a bounded pack for a task), `explore` (definition, callers, callees, routes and covering tests in one call), `overview`, `search`, `symbol`, `definition`, `references`, `callers`, `callees`, `implementations`, `outline`, `graph`.
- Change safety: `impact`, `tests`, `plan`, `diff`, `blindspots`, `rename`, `patch`, `changes`, `coverage`.
- Structure and health: `endpoints`, `tables`, `config`, `trace` (with waypoints), `deadcode`, `hotspots`, `busfactor`, `owners`, `communities`, `stats`.
- Answers are bounded and paged, report truncation, and carry `file:line` evidence.
- Editing tools check that the index is current before they write.
- Estate: `estate` (`full` profile, and `action: estate` on the front door) answers `links`, `callers` and `impact` across a multi-repository estate from `graphlume serve --estate FILE` or `estate:` in config: HTTP route, shared-table and Go function and method links with version warnings, every row naming its member, never `exact` across a repository boundary, members opened read-only and an unreadable one reported while the rest answer.

### CLI
- `graphlume accuracy --compare <file.csv> [--label <label>]` evaluates external predictions against compiler ground truth, reporting side-by-side precision, recall and F1 comparison tables and publishing them under `comparison` in `--json`.
- `scripts/compare/sample.py` samples $N$ random functions or call sites into a CSV template for fair, repeatable cross-tool evaluation.
- `graphlume setup` and `init` register the server with 40+ agents and write agent guidance; `uninstall` and `clean` remove it again and refuse to run from a home folder or an unindexed directory.
- Every command takes `--json`; `graphlume tool call <tool> key=value` runs any MCP tool from a shell.
- `rename <old> <new>` renames a symbol at its definition and every resolved reference, as a dry run by default, and exits 3 when occurrences of the old name remain. `move` moves a Go declaration to another file of the same package and fixes the imports.
- `tour` gives a reading order from the entry points; `communities` uses Leiden clustering and ranks central files by PageRank; `pack` writes the repository as one XML, Markdown or JSON prompt; `minimize-diff` strips noise from a diff.
- `sbom` writes CycloneDX 1.5 for declared dependencies, and `vulns --advisories FILE` checks them against OSV records you supply. Nothing is downloaded.
- `arch check` and `arch adr` check architecture rules and read decision records.
- `doctor` verifies an index, `index export` and `index pull` share an index built in CI, and `serve` stays alive on a project with no index and answers each call with what to do.

### Portal
- `graphlume ui` is a local, read-only, loopback-only web portal. It has six sections (Home, Map, Explore, Change, Health, Agents) and a page for each function, type, file, route and table.
- A Map workbench with six views: directories, files and functions; impact rings; a dependency matrix with cycles marked; a risk treemap; call flow from an entry point; and file communities. It also has Trace A to B, a rename plan gated on reach and tests, and Context for a task. An explorer tree beside the canvas and a status bar keep the reader oriented.
- The Map, the Matrix and the explorer read file rollups the index keeps (`file_edges`: edges summed per source file, target file, kind and confidence; `file_symbols`: definitions per file), so every level of a 27,000-file monorepo answers well within the graph tool's 3-second limit. `index`, `resolve`, `scip import` and `watch` keep them current, and the `graph` tool can query them too.
- Every figure is a call to the same tools an agent uses under `/api/v1`. Nothing is computed from data a tool did not return, and a cap on an answer is named on screen.
- Search doubles as a jump list, `?` lists every keyboard shortcut, and long pages open with an "On this page" row. The header shows the index revision and whether HEAD has moved since it was built. Light and dark themes use Google's palette and pass WCAG AA contrast, and the page loads nothing from another origin.
- A VS Code extension in `editors/vscode` shows callers, impact, tests and implementations for the symbol under the cursor, with each row's confidence tier and the tool's own caveats.

### Multi-repo
- `graphlume system` links many repositories into one graph: HTTP clients to the routes they call, and services to the tables they share. `system contracts` lists calls whose method or path matches no route.
- Go calls are stitched across repositories when one member imports a Go module another member defines. `system callers` and `system impact` walk dependents across members with the weakest confidence on each path. A link across repositories is never `exact`.
- Go method calls are followed across members too: a receiver declared as another module's type links at `high`; a typed package variable, a local initialised from a constructor of the provider's type, interface methods and methods promoted through embedding link at `medium`. Reassigned locals, untyped variables, chains, fields and third-package types are counted by reason, never guessed.
- `workspace detect` finds services in a monorepo or a folder of repos. `workspace sync` and `workspace links <service>` keep a persistent link database in `.graphlume/workspace.db` and mark a link stale when either side is re-indexed.
- The project registry keeps one entry per canonical root, writes atomically and prunes projects whose folder is gone.

### CI & policy
- `pr-impact` turns changed lines into symbols, callers and tests as a Markdown PR comment. `ci check` reports blast radius and architecture rules as Markdown or SARIF 2.1.0.
- `policy check` runs rules from a `policy:` block in `.graphlume.yml`: `max_blast_radius`, `no_new_cycles`, `architecture` and `contracts`, each with `severity: error|warning`. It exits 2 on an error-severity violation and writes text, JSON or SARIF. `policy explain` lists the rules.
- A composite GitHub Action (`action.yml`) runs index, SCIP import, PR impact, SARIF and a sticky comment, and can upload the index as the artifact `graphlume-index-<commit>`.
- `serve --http` offers MCP Streamable HTTP and a REST API with OpenAPI 3.1. `--tokens-file` accepts named tokens with a scope, an expiry and a role (`viewer`, `editor`, `admin`); a tool outside a token's scope is answered like one that does not exist, and an audit log names the token.
- `index pull` downloads the index CI built for a commit with your own `gh` login and installs it only after checking its manifest, checksum, schema and integrity.

### Packaging
- Static, CGO-free binaries for macOS (arm64, amd64, universal), Linux (amd64, arm64) and Windows (amd64), with `install.sh` and `install.ps1`. Optional cgo tree-sitter builds exist for Linux.
- A `go install` path and a static, non-root container image on GHCR, with packaging prepared for Homebrew, Scoop and winget. The release job renders the Homebrew formula from the release's `SHA256SUMS`.
- MCP bundles (`.mcpb`) for Claude Desktop, an MCP registry entry (`server.json`) and a Smithery configuration.
- Releases are signed with Sigstore and carry build provenance attestations and CycloneDX SBOMs; third-party CI actions are pinned to a commit.
- Documentation covers the CLI, the MCP tools, the REST protocols, the portal, accuracy and benchmark records, security and troubleshooting, with `llms.txt` for agents.
