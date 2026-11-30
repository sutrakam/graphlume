# Portal tests (`graphlume ui`)

Playwright tests for the portal the `ui` command serves (`internal/portal/assets`). Not the hidden
`studio` command: that suite is `tests/studio`.

    cd tests/portal
    npm install
    npm test                 # 1280, 1440, 1920 and 2560 wide
    npm run test:1280        # the 13-inch floor only

Global setup builds `graphlume` from this working tree into `.out/bin/`, generates the synthetic
payments-platform workspace (`internal/studio/testdata/make-workspace.sh`) plus `services/bulk`
(260 routes, 60 tables) under `.out/<run>/`, indexes it with `HOME` set to `.out/<run>/home`, and
starts `graphlume ui --foreground --port 0`. Your own `~/.graphlume` is never touched; Go's module
and build caches (`GOMODCACHE`, `GOCACHE`, `GOPATH`) stay where `go env` says they are.
`GRAPHLUME_BIN` uses another binary instead of building one. `.out/LATEST` names the last run.
