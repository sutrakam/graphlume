// Package builtin holds the semantic search model a release binary carries.
//
// Release builds compile with -tags embedmodel after
// scripts/release/build-model.sh has placed the pinned asset beside this
// file; such a binary needs no download to turn semantic search on. A build
// without the tag (go install, a development build) carries no model and
// downloads it on consent, as before. The asset is never committed: it is
// rebuilt from the pinned upstream commit and checked against its pin.
package builtin

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"

	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

var (
	sumOnce sync.Once
	sum     string
)

// Asset returns the model built into this binary when it is pin's asset:
// the same name, size and SHA-256 (the hash is taken once). It is false for
// a build without the model and for a pin the built-in bytes are not.
func Asset(pin semantic.Pin) ([]byte, bool) {
	if len(asset) == 0 || pin.AssetName != assetName || int64(len(asset)) != pin.Size {
		return nil, false
	}
	sumOnce.Do(func() {
		s := sha256.Sum256(asset)
		sum = hex.EncodeToString(s[:])
	})
	if sum != pin.SHA256 {
		return nil, false
	}
	return asset, true
}

// Has reports whether this binary carries pin's model.
func Has(pin semantic.Pin) bool {
	_, ok := Asset(pin)
	return ok
}

// Name is the asset this binary carries, empty when it carries none.
func Name() string {
	if len(asset) == 0 {
		return ""
	}
	return assetName
}
