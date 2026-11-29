# GraphLume UI hub: one portal for every index

Date: 2026-11-29 · Status: approved design · Branch: `feat/ui-hub`

## Problem

`graphlume ui` serves one repository's index on a fixed port (7777). Run it
in a second repository and it fails with "port 7777 is already in use"; run it
in the same repository twice and it fails the same way. Each portal is its own
process (about 49 MB RSS measured on a tiny index), so ten repositories means
ten processes and ten ports to remember. `ui -d --port 0` prints
`http://127.0.0.1:<auto>/` and `ps` records `:0`, so the real URL is lost.

## Goal

One local portal (the **hub**) serves every attached index on one port. Any
`graphlume ui`, in any repository and any terminal, joins it. The user picks
the index in the page and manages which indexes are attached from the page or
the CLI.

Non-goals: cross-repository (federation) views; registering a repository,
building or deleting an index from the page.

## Behaviour

### CLI

| Command | Does |
|---|---|
| `graphlume ui [port]` | Find the hub; start it in the background if none. Attach this repository. Print `http://127.0.0.1:<port>/p/<id>/` (and open it with `--open`). Return to the shell. |
| `graphlume ui --foreground` | Serve the hub in this terminal (Ctrl+C stops it). Debugging and service managers. |
| `graphlume ui projects` (alias `ls`) | Table of every registered project: ID, NAME, HUB (attached/available), STATUS (indexed / not indexed / path missing), LAST INDEXED, LANGS, PATH. `--attached`, `--available`, `--json`. |
| `graphlume ui attach [id\|path\|name]` | Attach a registered, indexed project. No argument at a terminal: numbered picker; no terminal: print the list, exit non-zero. |
| `graphlume ui detach <id\|path\|name>` | Detach (index and registry untouched). |
| `graphlume ui stop` | Stop the hub; first lists the attached projects. |
| `graphlume ui export` | Unchanged. |

A repository with an index but no registry entry (indexed before the
registry existed) is registered by `ui` before it is attached.

`-d/--background` stays accepted and is now the default behaviour (a no-op).
`--print-url` prints the project's hub URL without starting anything.

**Argument resolution** (attach/detach): exact ID → path (canonicalised,
`multirepo.FindProjectByPath`) → name. A name is untrusted repository content,
so a name matching more than one project is refused with the matching IDs
listed. An unknown value lists the closest IDs and points to `ui projects`.

**Finding the hub.** Read procreg for a `ui` entry with a live PID, then
`GET http://<addr>/api/v1/hub` and require `name == "GraphLume"` and
`hub == true`. If the port is held by something else, print today's
`portInUseGuidance`. If the hub's version differs from this binary's, warn
and print `graphlume ui stop && graphlume ui`; never restart it silently.

**Starting the hub.** Spawn `graphlume ui --foreground --port <p>` detached
(today's `startDetached`), then poll the health endpoint for up to 5 s. With
port 0 the child records its real bound address in procreg, which fixes the
`<auto>` bug: the parent reads the address back from procreg/health.

### Attached set: `~/.graphlume/hub.json`

```json
{ "schema_version": 1, "updated_at": "…", "attached": ["repoA", "ledger"] }
```

- Only IDs. The global registry stays the single source of what exists; an
  attached ID absent from the registry is shown as "path missing".
- All writes go through `MutateHub(ctx, home, fn)` under a lock file, with
  write-to-temp + fsync + rename, the pattern `MutateGlobalRegistry` uses. The
  CLI and the HTTP route share it.
- First start with no file: attach only the repository `ui` was run in.
- The hub re-reads the file when its mtime/size change (checked at most once
  per second on request), so a CLI `attach` shows up in the page with no
  signalling between processes.

### Hub process

One process. `HubServer` owns:

- `registry` view (re-read on mtime change, same rule as hub.json);
- `runtimes`: per-project `projectRuntime{handler, close, dbFile os.FileInfo}`;
- a per-start random 32-byte token (hex) for write routes.

**Runtimes (performance).** A runtime is today's portal stack — the
full-profile `openAgentServer` + invoker + `restapi.Handler` — built from the
project's own config (`config.LoadWith(root)`), as `--project` would. It is:

- built lazily on the first request for that project; concurrent first
  requests share one build (singleflight);
- capped at 6 live runtimes (LRU) and closed after 15 min idle (the
  `multirepo.DefaultPoolConfig` numbers), by a janitor;
- reference counted: a runtime serving a request is never closed; eviction
  of a busy runtime is deferred to its last release;
- closed immediately on detach (deferred to last release if busy).

**Consistency.** A runtime reads its index read-only. A new committed run is
already picked up by the graph layer (run ID resolved per call; CSR keyed by
run). If the index file is replaced on disk (`os.SameFile` fails, as
`multirepo.replacedOnDisk` checks), the runtime is retired and rebuilt on the
next request. Health, version and project list are always read fresh.

**Isolation.** A runtime that fails to build (schema mismatch, damaged or
missing index) returns a JSON error for that project only; it is not cached,
so a re-index fixes it without restarting the hub. A panic in a project
handler is recovered per request and returned as 500.

### HTTP

All behind today's `portal.guard` (loopback Host, same-origin, CSP, no-store).

| Route | |
|---|---|
| `GET /` | Redirect to the most recently attached project's `/p/<id>/`, or to the Indexes page when none. |
| `GET /p/<id>/…` | The embedded page and assets (unchanged files). |
| `* /p/<id>/api/v1/…` | That project's runtime (prefix stripped). Unknown or detached ID → 404 JSON. |
| `GET /api/v1/hub` | `{name, hub: true, version, pid, address}`. |
| `GET /api/v1/hub/projects` | Registry joined with hub.json: id, name, path, status, attached, last_indexed_at, languages. |
| `POST /api/v1/hub/projects/{id}` | Attach. Requires `X-GraphLume-Hub-Token`. |
| `DELETE /api/v1/hub/projects/{id}` | Detach. Requires the token. |

The token is served to the page in `GET /api/v1/hub` only when the request is
same-origin (the guard already refuses others), and compared in constant time.
Write routes take registry IDs only, never paths, so the page can never point
the hub at an arbitrary file.

### Page

- `app.js`: `const API = 'api/v1'` (relative), so the same page works at
  `/p/<id>/` in the hub. Routing is already hash-based; assets are already
  relative.
- Header: project selector (attached projects) → navigates to `/p/<id>/`
  keeping the hash.
- New `#/indexes` view: every registered project with status and an
  Add/Remove button; not-indexed and path-missing rows show the CLI fix
  instead of a button.
- Current project detached (404 from its API): a "Detached" card with the
  re-attach command and an Add button.

## Errors

| Case | Result |
|---|---|
| Port held by a non-GraphLume process | today's guidance, exit non-zero |
| Hub did not answer within 5 s of start | error naming the log path |
| `ui` in a repository with no index | today's "run graphlume init/index" error |
| attach of not-indexed / path-missing | refused with the fix command |
| ambiguous name | refused, matching IDs listed |
| hub.json unreadable | treated as empty, warning; next write rewrites it |

## Testing

- `hubstate`: MutateHub round-trip, concurrent mutation under the lock,
  missing/corrupt file.
- argument resolution: id, path, name, ambiguous name, unknown.
- runtime cache with a fake builder: lazy build, singleflight, LRU at cap,
  idle eviction, busy runtime not closed, detach, rebuild on replaced file,
  failed build not cached.
- HTTP (`httptest`): routing and prefix stripping, 404 for detached, token
  required on writes, cross-origin refused, `/` redirect.
- CLI: second `ui` joins a running hub (in-process hub on port 0).
- Manual: two real repositories, `ui` from two terminals, RSS measured.
