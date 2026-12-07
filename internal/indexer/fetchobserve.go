package indexer

import (
	"context"
	"sync/atomic"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

// downloadObserver, when set, is told the URL of every download this package
// asks for, before the download package applies GRAPHLUME_OFFLINE, the
// restrictions or the test network guard. Tests of the commands that install
// indexers use it to prove that nothing was attempted.
var downloadObserver atomic.Pointer[func(url string)]

// SetDownloadObserver makes fn see every download this package attempts from
// now on, and returns the function that removes it. It exists for tests: a
// policy that forbids installs must not even reach the download layer.
func SetDownloadObserver(fn func(url string)) (restore func()) {
	prev := downloadObserver.Swap(&fn)
	return func() { downloadObserver.Store(prev) }
}

// verifiedDownload is download.Verified, with the observer told first. Every
// download in this package goes through it.
func verifiedDownload(ctx context.Context, r download.Request) error {
	if fn := downloadObserver.Load(); fn != nil && *fn != nil {
		(*fn)(r.URL)
	}
	return download.Verified(ctx, r)
}
