package builtin

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

// A build with the model carries exactly the default pin's bytes; a build
// without it says so and offers nothing.
func TestBuiltinMatchesThePin(t *testing.T) {
	pin, ok := semantic.LookupPin(semantic.DefaultModelID)
	if !ok {
		t.Fatal("no default pin")
	}
	if Name() == "" {
		if Has(pin) {
			t.Fatal("a build without the model claims to carry it")
		}
		t.Skip("built without -tags embedmodel")
	}
	if Name() != pin.AssetName {
		t.Fatalf("built-in asset %q, default pin %q", Name(), pin.AssetName)
	}
	b, ok := Asset(pin)
	if !ok || int64(len(b)) != pin.Size {
		t.Fatalf("built-in model does not match its pin (%d bytes, pinned %d)", len(b), pin.Size)
	}
	other := pin
	other.AssetName = "other.glsm"
	if Has(other) {
		t.Fatal("the built-in model was offered for a pin with another asset name")
	}
	rehashed := pin
	rehashed.SHA256 = strings.Repeat("0", 64)
	if Has(rehashed) {
		t.Fatal("the built-in model was offered for a pin naming other bytes of the same name and size")
	}
	if !Has(pin) {
		t.Fatal("asking for another pin first changed the answer for the real one")
	}
}

// TestBuiltinModelDigest is where the embedded bytes are hashed: the check
// is here, once per build, and not on every process start.
func TestBuiltinModelDigest(t *testing.T) {
	pin, ok := semantic.LookupPin(semantic.DefaultModelID)
	if !ok {
		t.Fatal("no default pin")
	}
	if Name() == "" {
		t.Skip("built without -tags embedmodel")
	}
	s := sha256.Sum256(asset)
	if got := hex.EncodeToString(s[:]); got != pin.SHA256 || got != assetSHA256 {
		t.Fatalf("embedded model has sha256 %s, pinned %s, compiled-in constant %s", got, pin.SHA256, assetSHA256)
	}
	if int64(len(asset)) != pin.Size {
		t.Fatalf("embedded model is %d bytes, pinned %d", len(asset), pin.Size)
	}
}
