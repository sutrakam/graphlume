// Package builtin holds the semantic search model a release binary carries.
//
// Release binaries carry the model (compiled with -tags embedmodel after
// scripts/release/build-model.sh has placed the pinned asset beside this
// file); other builds need `--model-dir` or `GRAPHLUME_MODEL_MIRROR`; nothing
// is downloaded by default. The asset is never committed: it is rebuilt from
// the pinned upstream commit and checked against its pin.
package builtin

import (
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

// Asset returns the model built into this binary when it is pin's asset:
// the same name, size and SHA-256. The hash compared is the constant compiled
// in beside the bytes (assetSHA256), so nothing is hashed at run time; the
// bytes are hashed against it by TestBuiltinModelDigest when the release is
// built. It is false for a build without the model and for a pin the built-in
// bytes are not.
func Asset(pin semantic.Pin) ([]byte, bool) {
	if len(asset) == 0 || pin.AssetName != assetName || int64(len(asset)) != pin.Size ||
		!strings.EqualFold(strings.TrimSpace(pin.SHA256), assetSHA256) {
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
