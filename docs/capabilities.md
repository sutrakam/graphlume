# Capabilities by task

Every GraphLume command, grouped by the job it does, with the MCP tool that
serves the same answer. The [README](../README.md#features) has the
summary; the [CLI reference](CLI.md) has every flag.

Six pillars:

| Pillar | What it answers | Key commands |
|---|---|---|
| **Understand the code** | Who calls this, what it calls, how A reaches B, where to start reading | `callers` `references` `explore` `path` `tour` |
| **Change it safely** | What a change breaks, which tests to run, what a finished change broke and which tests to run | `scope` `impact` `pr-impact` `plan-change` `rename` `compile` → `verify` `handoff` |
| **See the whole system** | Routes, tables, events, config and deployments, and links across repositories | `api` `db` `events` `infra` `system` `trace` |
| **Govern and secure** | Architecture and policy as failing checks, blind spots, owners, dependencies, licences, vulnerabilities, SBOM | `arch` `policy` `ci check` `blindspots` `owners` `vulns` `sbom` `stats` |
| **Bounded context** | The files, symbols and tests a task touches, within a token budget you set | `context` `scope` `pack` `outline` `minimize-diff` `serve --profile compact` |
| **Keep it current, share it** | A fresh index as you edit, a CI-built index, a team server, graph exports and generated docs | `watch` `hooks install` `index pull` `snapshot` `serve --http` `docs` |

## 1. Understand the code

Find any symbol and see how it connects, without reading files end to end.

| Command | Answers |
|---|---|
| `search`, `symbol` | Where is it defined? Full-text and exact-name lookup |
| `semantic enable` | Where is the code that does X, when no name says so? Opt-in, local, off by default; a hit is a place to start, never a proof |
| `callers`, `callees`, `references` | Who calls this, what does it call, and where is it used, each with `file:line` and a confidence |
| `why` | Why the index links A to B: each recorded edge with its kind, confidence, what produced it and the `file:line` that justifies it |
| `trace-lookup` | Which indexed definitions a pasted stack trace (Go, Java/Kotlin, Python, V8) runs through |
| `query` | One read-only `SELECT` against the index, for questions no command asks |
| `implementations` | What implements or extends this type, and what it implements |
| `explore` | Definition, callers, callees and routes for one symbol in a single call |
| `path` | How does A reach B, hop by hop |
| `outline` | A file's structure without the function bodies |
| `tour`, `communities` | Where to start reading, and which files form a module |
| `mentions` | Which documents name a symbol, and which symbols a document names |

## 2. Change it safely

Know what a change touches before it is made, and check it after.

| Command | Answers |
|---|---|
| `impact`, `pr-impact` | What does this range of commits or pull request put at risk: changed symbols, their dependents and the tests that cover them |
| `plan-change` | An ordered refactoring plan: callers to update, risk score and the tests to run before and after |
| `rename`, `move` | Rename a symbol or move a Go declaration, editing only sites GraphLume can defend; a dry run by default, and `--apply` builds the changed Go packages again and undoes the edit if one breaks |
| `tests`, `coverage import` | Which tests reach a symbol, and what your coverage reports say about it (Go, LCOV, Cobertura, JaCoCo) |
| `compile` → `verify` | Turn a one-line request into an explicit task contract, then check the finished change against it: scope, rules and blast radius |
| `diff` | What changed in the code's facts between two indexed runs |
| `scope` | Before you code: the entry files for a task, the tests to run (strongest evidence first) and the files not to open in full |
| `handoff` | After you code: the working tree's changed definitions, their callers and the tests to run, within `--budget`. It maps lines onto definitions only when the index holds the content of the revision it diffs against, and otherwise lists files and says so |

Three more tools are MCP-only, for an agent's edit loop: `skeleton` (a file's signatures with the bodies pruned, with the reduction it measured), `precheck` (a syntax check of Go code an agent is about to write, before it touches the disk; other languages come back unverified, never passed) and `taint` (call paths from entry points to sensitive calls such as SQL and process execution, as leads to inspect: never `exact`).

## 3. See the whole system

Follow a change past the function boundary into routes, data, events and deployments.

| Command | Answers |
|---|---|
| `api` | Which endpoints this service exposes (HTTP, gRPC, GraphQL, WebSocket and MCP tools), and the handler behind each, for the frameworks `graphlume api` lists (Spring, Express, FastAPI, Rails, Sinatra, Grape, Play, Koa, hapi, Vapor and more) |
| `db` | Which code reads and writes each database table, through raw SQL (including MyBatis XML mappers and sqlc query files) and through ORM models and query builders (SQLAlchemy, GORM, JPA, Prisma, Django, EF Core, TypeORM, ActiveRecord, Eloquent, Sequelize, Drizzle, Mongoose, Ent, Knex, Kysely, Doctrine, Diesel, SeaORM, Ecto and Exposed; SQLAlchemy models are resolved across files) |
| `events` | Which topics the code publishes to or consumes from: Kafka, RabbitMQ, SQS, SNS, Pub/Sub, ActiveMQ, MQTT, Redis, NATS, Socket.IO, Celery, BullMQ, Temporal |
| `config` | Where each configuration key is declared and what reads it |
| `infra` | The services, ports and settings in Dockerfiles, Compose, Kubernetes, Helm, Terraform and CloudFormation, and the jobs of GitHub and GitLab CI pipelines |
| `system`, `workspace` | Callers, impact and broken HTTP contracts across several repositories and services |
| `trace` | Which indexed code an exported OpenTelemetry or Jaeger trace actually reached |

**Requests followed across services.** An outbound call is joined to the route that answers it, so an agent can follow a request from a client in one service, through a gateway, into a handler and down to the table it writes. Every join says how sure it is and why; a call that matches no route is shown as unbound, never guessed.

| Protocol | Calls read from | Joined to |
|---|---|---|
| **HTTP** | Python (`requests`, `httpx`, `aiohttp`, `urllib`), Java and Kotlin (`RestTemplate`, `WebClient`, OpenFeign, Ktor, the JDK client), C# (`HttpClient`), Ruby (HTTParty, Faraday, `Net::HTTP`), PHP (Guzzle, Laravel `Http`, curl), Rust (`reqwest`, `ureq`), Go and JavaScript (`net/http`, `fetch`, `axios`, `got`, `undici`) | Routes from the frameworks `graphlume api` lists. A URL built from a base and a path is matched by its path |
| **Gateway tables** | A Go gateway's prefix table (`{Prefix: "/api/users", ServiceName: "user-service"}`) | Every route under that prefix that the named service declares |
| **gRPC** | Generated stubs in Go, Python, Java and C# | A `.proto` service's methods, bound to the method that implements each |
| **GraphQL** | Client operations (`gql` tags, `graphql()` calls, `.graphql` documents) | Resolvers in NestJS, Spring, gqlgen, Strawberry, Graphene, Ariadne and Apollo-style maps |
| **WebSocket** | `new WebSocket(...)`, `websockets.connect`, Go `Dial`, Java and C# clients | FastAPI/Starlette, Spring, NestJS, Ktor, Vapor and Node `ws` endpoints |
| **MCP** | `call_tool`, `callTool`, `CallTool` with a literal name | Tools a server registers (Python, TypeScript, Go and Java SDKs) |
| **Messaging** | `publish`, `subscribe` and their equivalents | Topics, channels and subjects for MQTT, Redis, NATS and the brokers `events` lists |

## 4. Govern and secure

Turn architecture and policy into checks that fail a build, and see the supply chain.

| Command | Answers |
|---|---|
| `arch`, `policy`, `ci check` | Does the code respect declared boundaries? Rules: `forbid_edge` (no dependency from these files to those, with a minimum confidence), `acyclic_packages` (no package cycles), `no_new_cycles`, `max_blast_radius` and `max_out_degree`. Each violation names its `file:line`; non-zero exit and SARIF on violation |
| `blindspots` | Where is the index weak: unparsed files, unresolved references, budget timeouts |
| `stats` | What agents used: calls, answer sizes, time and failures per tool from an audit log, with loops and failure streaks flagged. The log records a salted hash and the shape of each call's arguments, never the arguments |
| `dead-code`, `hotspots` | What nothing calls, and which files change most against their size |
| `owners`, `bus-factor` | Who knows the code a change lands in, and where knowledge sits with one person |
| `deps`, `licenses`, `vulns`, `sbom` | Declared dependencies and whether they are imported, their licences, advisories that affect them, and a CycloneDX SBOM |
| `arch adr` | The architecture decision records the repository keeps |

## 5. Bounded context

Give the agent exactly what a task needs, and nothing it does not.

| Command | Answers |
|---|---|
| `context` | A ranked context pack for a plain-English task, inside a token budget |
| `prompt` | What prompt grounding would add to a short prompt: candidate symbols, tests and the diff scope. **Off by default**: turn it on with `--ground`, `prompt_grounding.enabled: true` or `GRAPHLUME_PROMPT_GROUNDING=1` (which wins over both). `prompt --hook` is a Claude Code `UserPromptSubmit` hook |
| `pack` | The repository, or part of it, as one XML, Markdown or JSON prompt with secrets redacted |
| `minimize-diff` | A unified diff compressed for an agent |
| `lesson` | A local memory of what context missed, so ranking improves over time |
| `serve --profile compact` | One front-door MCP tool of about 1,470 tokens instead of the full schema |
| `init --claude` | A Claude Code hook that shortens noisy command output (the output of a failure, and any output not shown whole, is kept in `.graphlume/tee` with credentials redacted) and answers a whole-file read or an identifier grep from the index; `gain` lists what the hook shortened and `discover` what it missed. Not part of `init --all` |
| `statusline install` | Claude Code's status line shows the prompt cache: how long it stays warm, its hit ratio and context used |

Every answer is bounded and paged, so a function with 5,000 callers never floods the context.

## 6. Keep it current, share it

Fresh on your machine, shared across your team and CI.

| Command | Answers |
|---|---|
| `watch`, `hooks install` | Re-index as you edit, or after every commit, merge and checkout |
| `index export`, `index pull` | Build the index once in CI and install the verified copy for your commit. A pulled artifact must come from a successful run on your default branch that built that commit; its build attestation is checked when `gh` can (`--attestation required` to insist) |
| `snapshot pack`, `snapshot pull --from` | Pack the index into one checksummed file and install it from a local file. The file is untrusted: its checksum, contents, schema version and integrity are checked, and the live index is replaced only if every check passes |
| `serve --http`, `serve create-token` | A shared server with named, scoped, expiring tokens and an audit log |
| `enrich`, `scip pull` | Compiler proof in the background after `resolve` (`enrich status`, `wait`, `stop`), or imported from the indexes CI built (the Action's `upload-scip`) for the files unchanged since |
| `indexers list`, `fix`, `bundle` | Which languages have compiler proof and what is missing; `fix --safe` installs the pinned part, and `bundle` carries the pinned indexers to a machine with no network |
| `migrate` | Upgrade an existing index to this version's schema in place |
| `export` | The symbol graph as DOT, GraphML, SVG, CSV or JSON for Graphviz, Gephi, yEd or Cytoscape |
| `docs` | `ARCHITECTURE.md` and `CAPABILITIES.md` generated from the graph, with Mermaid diagrams |
| `doctor`, `accuracy` | Verify the index's integrity, and measure precision and recall against a compiler index. `doctor` exits 3 on a blocking failure and 0 when checks only warn (`--strict` makes a warning exit 1, for CI); `--locks`, `--size` and `--claude` look at lock holders, disk use and Claude Code's setup, and `--baseline` with `--compare-to` gates an index's size and timings in CI |
| `status` | Whether the index is ready, catching up, being built or stuck, and how much is left |
| `ps`, `logs` | Which servers, watchers, portals, enrichers and auto-index runs are running, and what background work wrote |
