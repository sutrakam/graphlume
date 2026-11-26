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
