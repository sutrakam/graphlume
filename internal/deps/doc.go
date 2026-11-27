// Package deps keeps .graphlume/deps.db: the exported signatures, kinds and
// first doc lines of the third-party packages a repository both imports and
// pins directly, read from the version it pins.
//
// It exists so that "does stripe.Charge.Capture exist, and what does it
// take?" is answered from the dependency actually in use instead of from an
// agent's memory of some other version.
//
// # What is indexed
//
// A package is a candidate only when it is imported by parsed repository
// source AND pinned as a direct dependency at one version:
//
//   - Go: a go.mod require without `// indirect`.
//   - npm: dependencies or devDependencies of the root package.json, at the
//     version it states exactly or its package-lock.json,
//     npm-shrinkwrap.json or yarn.lock resolves.
//   - Python: the root pyproject.toml or a root requirements*.txt, at an ==
//     pin or the version its poetry.lock or uv.lock resolves.
//
// An import nothing pins, a dependency pinned only as indirect (or as an npm
// peerDependency), a declaration no lockfile pins to one version, and a
// direct pin nothing imports are all left out; each Select function says why
// for the imports. Whole module caches, node_modules trees and
// site-packages are never indexed.
//
// # Never downloads
//
// The dependency's source is read where the ecosystem's own tool already put
// it: node_modules/<package> for npm (its .d.ts files first, else its entry
// point's exports), the active virtualenv's site-packages for Python (a .pyi
// stub first, else the module), and for Go the module cache, located with
// `go list -m -json` run with GOFLAGS=-mod=mod, GOPROXY=off,
// GOTOOLCHAIN=local, GOSUMDB=off, GOWORK=off and GOVCS=*:off, against a
// temporary copy of go.mod so the repository's own go.mod and go.sum are
// never rewritten. npm, pip and python are never run. A package that is not
// on disk at the pinned version is reported as not available locally, never
// fetched. Because no code path here can reach the network, there is no
// download for a policy lock to forbid; tests/architecture keeps it that way.
//
// Nothing is executed or built: files are read and handed to internal/parse.
// No function bodies are stored, only declaration lines, and the secret and
// generated-file rules the repository index follows apply here too.
//
// # Storage
//
// deps.db has its own schema version (internal/store, DepsSchemaDDL). Its
// size is capped (deps.max_mb); before a package is inserted the least
// recently used packages are evicted in the same transaction, so the cap
// holds after every commit and a failed insert evicts nothing. "Recently"
// is a tick of a monotonic counter, not a wall-clock time, so the order is
// the same on every run. A package stored at a version other than the pinned
// one is invalidated when the pin is next seen.
//
// The query path only reads: OpenReadOnly never creates, migrates or records
// an access, and a Service lookup opens nothing else. Fill and Touch are the
// only writers, through a Store from Open, which holds the deps lock until it
// is closed. A Service's lazy fills and recorded accesses run on a
// background goroutine after the lookup that asked for them has returned.
package deps
