//go:build embedmodel

package builtin

import _ "embed" // the pinned model asset

// assetName is the pinned asset compiled in; registry.go pins its bytes.
const assetName = "blink-code-16m-int8.glsm"

// assetSHA256 is the SHA-256 of the asset's bytes, compiled in beside them
// so a pin is matched on its hash as well as its name and size at no cost at
// run time: vectors are labelled with the pin's hash, so the built-in model is
// never served for a pin naming other bytes. build-model.sh checks the asset
// against the pin before it is placed, and TestBuiltinModelDigest checks the
// bytes against this constant.
const assetSHA256 = "80c31de83d69bb246dbe03d0af4cab38a87e30173530b6011ba2cfce76c7f136"

//go:embed blink-code-16m-int8.glsm
var asset []byte
