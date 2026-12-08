package builtin

import (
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
	other.SHA256 = "00" + pin.SHA256[2:]
	if Has(other) {
		t.Fatal("the built-in model was offered for a pin with another SHA-256")
	}
	if !Has(pin) {
		t.Fatal("asking for another pin first changed the answer for the real one")
	}
}
