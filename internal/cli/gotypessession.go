package cli

import (
	"sync"

	"github.com/satyendrakumarsingh/graphlume/internal/resolve/gotypes"
)

// goTypesSession is the process's one Go type-check session. `watch` and
// `serve` update the index after every edit, and each update that touches Go
// type-checks again; the session keeps the dependency and standard-library
// packages the first check loaded, so later checks only check the
// repository's own packages. A one-shot command makes one check and lets the
// session go with the process.
//
// One session serves every repository the process indexes: what it keeps is
// keyed by content (gotypes.Session), so two repositories share a dependency
// only where it is byte-for-byte the same package.
var goTypesSession = sync.OnceValue(gotypes.NewSession)
