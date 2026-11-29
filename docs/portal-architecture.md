# Portal architecture

This note is for contributors changing `graphlume ui`. For what the portal
shows and how to use it, read the [portal guide](guides/portal-guide.md).

## One data path

The portal has no data routes of its own. The browser page calls the REST
surface, which calls the MCP tools in-process, so a page and an agent asking
the same question get the same answer from the same code.

```
browser page  (internal/portal/assets: index.html, app.js, map.js, app.css)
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

## The hub

`graphlume ui` serves the portal from a hub (`internal/uihub`): one process
that holds every attached index and serves each under `/p/<id>/`.

```
GET  /p/<id>/…              the embedded page (portal.Assets), for any id
*    /p/<id>/api/v1/…       that project's runtime: the REST handler above
GET  /api/v1/hub            health: name, hub: true, version, pid, token
GET  /api/v1/hub/projects   registry joined with hub.json, fresh each time
POST|DELETE /api/v1/hub/projects/{id}   attach / detach (token required)
*    /api/v1/…              the project the hub was started for (pre-hub URLs)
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
- **Writes** are only attach and detach, through
  `multirepo.MutateHubState` under `hub.lock`, the same lock-and-rename the
  registry uses. The CLI's `ui attach` and `ui detach` use it too; the hub
  re-checks `hub.json` every two seconds and closes a detached project's
  runtime.
- **Joining.** `graphlume ui` probes the port's `/api/v1/hub`: a hub is
  joined, a free port gets a hub started in the background
  (`ui --foreground`, output in `~/.graphlume/hub.log`), anything else gets
  the port-in-use guidance. The hub records its bound address in procreg.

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
