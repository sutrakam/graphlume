-- 0051_route_guards: what runs before a route's handler, per route.
--
-- Middleware, guards, filters, hooks and interceptors are attached to a route
-- by a declaration that is rarely on the route's own line: a before_action in
-- the controller or its superclass, an app.use() above the mount, a group's
-- RequireAuthorization(), a pipe_through in the router scope, a settings
-- default. The pass that reads them (pipeline.LinkRouteGuards) sees the whole
-- run and writes one row per route and guard, in the order they run.
--
-- A guard from an installed package (cors(), [Authorize], IsAuthenticated)
-- has no definition in the repository, so it is a row and not an edge: the
-- row keeps the declaration as written and where it is. A guard that is a
-- definition of the repository also has guard_id, and the pass writes an
-- EXPOSES edge to it, so callers and impact reach the routes it guards.
--
-- The pass replaces a run's rows each time it runs. A route whose file is
-- parsed again loses its rows with its symbol, and the next pass puts them
-- back.
CREATE TABLE route_guards (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    endpoint_id  INTEGER NOT NULL REFERENCES symbols(id) ON DELETE CASCADE,
    -- The guard's place in the order the framework runs them, from 0.
    ord          INTEGER NOT NULL,
    -- route | controller | group | global: where it is declared.
    scope        TEXT    NOT NULL,
    -- The name the declaration gives the guard (authenticate_user!,
    -- AuthMiddleware, IsAuthenticated) and the declaration as written.
    name         TEXT    NOT NULL,
    written      TEXT    NOT NULL DEFAULT '',
    -- Where the declaration is.
    file_path    TEXT    NOT NULL,
    line         INTEGER NOT NULL,
    -- high for a declaration read in the file it applies in, medium for one
    -- followed through an alias, a path pattern or another function. Never
    -- exact: nothing here is compiler-proven.
    confidence   TEXT    NOT NULL CHECK (confidence IN ('high', 'medium', 'low')),
    -- The definition that runs, when the repository has it.
    guard_id     INTEGER REFERENCES symbols(id) ON DELETE SET NULL
);
CREATE INDEX idx_route_guards_endpoint ON route_guards (endpoint_id, ord);
CREATE INDEX idx_route_guards_run ON route_guards (index_run_id);
CREATE INDEX idx_route_guards_guard ON route_guards (guard_id);
