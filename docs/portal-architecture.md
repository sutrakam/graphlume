# Portal architecture

This note is for contributors changing `graphlume ui`. For what the portal
shows and how to use it, read the [portal guide](guides/portal-guide.md).

## One data path

The portal has no data routes of its own for anything a tool answers. The
browser page calls the REST surface, which calls the MCP tools in-process, so a
page and an agent asking the same question get the same answer from the same
code.

```
browser page  (internal/portal/assets: index.html, app.js, map.js, pages.js, app.css)
      │  POST /api/v1/tools/{name}
internal/portal   guard: loopback Host, same Origin, Content-Security-Policy
      │  forwards /api/v1 in-process
internal/restapi  /api/v1/tools and /api/v1/tools/{name}
      │
internal/mcp      the tools agents call (overview, symbol, explore, graph, ...)
      │
.graphlume/index.db, opened read-only
```

`internal/portal/portal.go` serves only the embedded assets and forwards
`/api/v1` to the REST handler. A page that needs a figure the tools do not
return asks for it through the read-only `graph` tool rather than through a new
route.

What no agent asks has a read-only `GET` route instead, which the hub gives the
REST handler (`restapi.Info`): settings, savings, the command list and the
reports. The reports run the command itself in this process
(`internal/cli/portal_reports.go`), with the command, its subcommand and its
flags fixed there and only values taken from the address. The command list is
built from the command tree (`internal/cli/portal_commands.go`);
`TestEveryCommandHasAPlaceInThePortal` fails when a command is added without
saying which page answers it or when to run it.

`pages.js` draws those pages with the parts `app.js` hands it. It imports
nothing: each asset is served under a name that holds its own hash, so two that
import each other could not be named.

## The hub

`graphlume ui` serves the portal from a hub (`internal/uihub`): one process
that holds every attached index and serves each under `/p/<id>/`.

```
GET  /p/<id>/…              the embedded page (portal.Assets), for any id
GET  /p/<id>/api/v1/revision   answer-state token from stats and HEAD, opens no runtime; the page's freshness poll (session)
GET  /p/<id>/api/v1/source?path&from&to   numbered lines of one file from the index's stored (redacted) text, never the working copy; opens no runtime (session)
GET  /p/<id>/api/v1/config    the settings in force and what set each one (session)
GET  /p/<id>/api/v1/savings?days   what the local ledgers say was kept out of context (session)
GET  /p/<id>/api/v1/commands  every command from the CLI's own help, with the page that answers it or when to use it (session)
GET  /p/<id>/api/v1/reports/<name>?…   languages, indexers, notes or compat: the JSON of the read-only command behind it; `422` with the command's own reason when it refuses, `404` for any other name (session)
*    /p/<id>/api/v1/…       that project's runtime: the REST handler above (session)
GET  /api/v1/hub            health: name, hub: true, version, pid, authorised (never the token)
GET  /login?code=…          trades a one-time code for the session cookie
GET  /api/v1/hub/projects   registry joined with hub.json, fresh each time (session)
GET  /api/v1/hub/search?q&limit   the search tool asked of the attached projects, at most six at a time through the runtime pool and no more than the pool keeps open (open ones first; the rest are named with code not_searched), merged by reciprocal rank fusion (k=60); each project's count, truncated, index_status and notes, or its refusal code, under projects; truncated when any project's answer was or any project was not searched (session)
POST|DELETE /api/v1/hub/projects/{id}   attach / detach (token required)
POST /api/v1/hub/clean/plan             preview what a cleanup would remove (token required; 404 when cleanup is off)
POST /api/v1/hub/clean/apply            remove what the preview listed (token required; 404 when cleanup is off)
POST /api/v1/hub/projects/{id}/enrich   start that project's own `graphlume enrich` (token required; 404 when enrich is off)
POST /api/v1/hub/stop                   answer 202, then end the hub process (token required; 404 when the hub cannot stop)
*    /api/v1/…              the project the hub was started for (pre-hub URLs; session)
```

- **Catalog** (`catalog.go`) joins `~/.graphlume/registry.json` (what exists)
  with `~/.graphlume/hub.json` (what is attached). `Live` caches it on the two
  files' stamps, so a request costs two `stat` calls; both files are replaced
  by rename on every write, so a change is never missed or half-read.
- **Runtimes** (`runtimes.go`) build a project's API on first use (the
  single-project portal's stack, from that project's own config), share one
  build between concurrent first requests, keep at most six open (least
  recently used closed first), close one idle for 15 minutes, never close
  one serving a request, and rebuild when the index file is replaced. The
  semantic model is shared between projects with the same consent.
- **Writes** are attach and detach, the cleanup plan and apply routes, and the enrich start; every one needs the hub token (a missing or wrong token answers `403`) and passes the same `portal.Guard` checks as a read. Attach and detach go through
  `multirepo.MutateHubState` under `hub.lock`, the same lock-and-rename the
  registry uses. The CLI's `ui attach` and `ui detach` use it too; the hub
  re-checks `hub.json` every two seconds and closes a detached project's
  runtime.
- **Joining.** `graphlume ui` probes the port's `/api/v1/hub`: a hub is
  joined, a free port gets a hub started in the background
  (`ui --foreground`, output in `~/.graphlume/hub.log`), anything else gets
  the port-in-use guidance. The hub records its bound address in procreg.
- **The token and the session.** Every route that answers with project
  data, and every write, needs the per-start hub token: in
  `X-GraphLume-Hub-Token` (a script), or as the `graphlume_hub` session
  cookie together with the page key in `X-GraphLume-Page-Key` (a browser;
  see `internal/pagekey` for why the cookie is not enough). Only health and the page's static files answer
  without it; `/` without a session serves the page rather than naming a
  project to redirect to. The token is never returned by a route: the hub
  writes it to a 0600 file beside its procreg entry, and `graphlume ui`
  (starting or joining the hub) prints the page URL with `?hub_token=…`. A
  GET carrying `?hub_token=` is answered by `login` (`session.go`): it sets
  the cookie (an HMAC keyed by the token; HttpOnly, `SameSite=Strict`,
  `Path=/`) and answers with a page that keeps the page key and goes on to
  the same address without the token. `--open`
  never puts the token in the browser's arguments: it writes a one-time
  code to `~/.graphlume/hub-login/<code>` (0600, accepted once within 60 s)
  and opens `/login?code=…&next=<page>`. Health's `authorised` says whether
  the request carries the token or the session. See
  [security](security.md#the-portal-hub).
- **Holding a project.** A cleanup from the Indexes page takes
  `Runtimes.Hold` on each project before deleting files: the runtime is
  closed, a build in flight finishes and is closed (a detach or cleanup that
  lands during a build no longer leaves the index open), and a page request
  meanwhile answers `503` with `code: cleaning` instead of reopening the
  index.
- **Prefixes.** A project's API under `/p/<id>/api/v1` names its links and
  its OpenAPI `servers` under `/p/<id>`, not the home project's `/api/v1`.

The page's API base is relative (`api/v1`), so the same assets ask the index
of the path they were loaded from; the hub routes (`/api/v1/hub…`) are
absolute.

## Security

The portal shows the structure of a private codebase and has no login, so:

- the `Host` header must name this machine (defeats DNS rebinding);
- a request with an `Origin` must carry the server's own origin;
- the Content-Security-Policy is
  `default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'`,
  so the page cannot load or send anything elsewhere and cannot run inline
  script or style;
- asset routes answer `GET` and `HEAD` only, and every response is
  `Cache-Control: no-store`.

`internal/portal/portal_test.go` checks each of these, and also that every
address the page links to is routed, that the page calls only tools the server
registers, that every colour is a defined token, and that both themes meet
contrast.

## The graph views

The Pipeline, Radial, Cluster and Sequence views in `map.js`
(`renderPipeline`, `renderRadial`, `renderCluster`, `renderSequence`) are drawn
from the answers of the `graph` tool for the directory being viewed. Each view
says what it left out (for example a cap on routes or on relationships per hop)
and shows an empty state that says why when the index has nothing to draw.

## The console

The console drawer (`runTerminalCmd` in `app.js`) maps a short command to one
tool call: `status` and `doctor` to `overview`, `endpoints`, `tables`,
`symbol`, `explore`, `callers`, `callees`, `impact`, `outline`, `context` to the
tools of those names, and `query <SQL>` to `graph`. `index` and `reindex` are
refused with the shell command to run instead, because the portal reads the
index and never builds it; `refresh` re-reads the index state. `help` lists the
commands.

## Checking a change

```bash
go test ./internal/portal/...
graphlume ui --project /path/to/repository
```

## Outdated indexes

The hub and `serve` do **not** migrate an outdated index on their own. They answer with the fix. Reasons:

1. `internal/cli/opendb.go` already sets the rule: "'graphlume migrate' stays the one place an upgrade happens". Long-running processes open the index read-only by design (`openReadOnly`), so a query never mutates the user's index.
2. Migration is one-way. After it, any other graphlume still on an older release refuses the index with `ErrSchemaNewer`. That could be a CI job, a pinned plugin or a second install. Doing this silently from a browser tab strands those binaries without the user deciding it.
3. Other processes (watch, git hooks, an MCP `serve`) may hold the index. `migrate` takes the index lock in the foreground, where a failure is visible.
4. The cost of asking is one command that takes under a second. So the gain from auto-migrating is small and the risk is not.

### Contract consumed by the portal

Any project API call through the hub (`/p/{id}/api/v1/...` and the legacy `/api/v1/...` home-project routes) that cannot be served for one of these reasons answers:

```http
HTTP/1.1 409 Conflict
Content-Type: application/json

{"error":"<message>","code":"schema_outdated","fix":"graphlume migrate","project":"<id>","schema":{"have":5,"want":6}}
```

```http
HTTP/1.1 409 Conflict
Content-Type: application/json

{"error":"<message>","code":"no_index","fix":"graphlume index","project":"<id>"}
```

- `schema_outdated`: the project's index is older than this build. `schema.have` is the index's version and `schema.want` is this build's (integers). The portal reads the numbers and does not hard-code them.
- `no_index`: the project is attached but has no index (deleted, or never built). It has the same keys with `code` and `fix` changed. It has no `schema` member, because there is no schema to report. An index deleted after the hub first read the project is answered the same way.
- `index_corrupt`: SQLite cannot read the project's index. `fix` is `graphlume init && graphlume index` (`init` moves the damaged file aside as a backup). Same keys as `no_index`.
- `path_missing`: the project's directory was moved or deleted (looked at again on every request, since the catalog's status is cached). `fix` is `graphlume ui detach <id>`, with the ID quoted for a shell when it needs to be. Same keys as `no_index`.
- `schema_newer` (the index is newer than this build) uses the same shape with `"code":"schema_newer"` and a sentence in `fix`, because no command of this build repairs it. The portal shows it through its generic error path.
- The hub sends no other keys in these bodies: no `path`, `status`, `found` or `wanted`.
- The code stays at the top level. The browser also accepts it nested under `error` (`{"error":{"code":…}}`), because that is how `/api/v1/tools/*` reports tool errors.
- The portal shows one banner per project and stops calling that project's tools until Refresh. A retry after `graphlume migrate` succeeds without restarting the hub, because a failed runtime build is not cached.
- Any other failure to open a project's index is `500` with `code: index_open_failed` (it was a `502` with no code). A project that is not attached is `404` with `detached: true`: `code: detached`, `registered: true` and an `attach` command (quoted for a shell) for a registered project, and `code: unknown_project`, `registered: false` and no `attach` for an ID the registry does not have.
- A handler that panics after its answer started has the response aborted rather than an error appended to a partial body.
- The page keys the answers it keeps across pages on the `X-Graphlume-Revision` header of the server's answer cache (the index file, its write-ahead log, the project configuration and HEAD), so an incremental `graphlume index`, which keeps the index revision, still refreshes them.
- Every other hub error keeps its current shape.

## Studio under the hub

The hub also serves Studio, read-only, at `/p/<id>/studio/`. It is the project's own runtime that answers (a second route inside the runtime handler), so Studio uses the hub's token and session cookie, the same 409 answers and the same runtime pool. Studio stays an unexported in-tree package; it is not part of the public export.
