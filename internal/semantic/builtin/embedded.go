//go:build embedmodel

package builtin

import _ "embed" // the pinned model asset

// assetName is the pinned asset compiled in; registry.go pins its bytes.
const assetName = "blink-code-16m-int8.glsm"

//go:embed blink-code-16m-int8.glsm
var asset []byte
