package cli

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/hookrouter"
)

// A client gets a hook only when the router can read its event and write its
// answer; a client whose hook payload is not confirmed gets none.
func TestClientHooksHaveAShape(t *testing.T) {
	parallelTest(t)
	home := t.TempDir()
	for _, c := range mcpClients(home, t.TempDir()) {
		_, shaped := hookrouter.ShapeFor(clientShortName(c.Name))
		if c.Hook != nil && !shaped {
			t.Errorf("%s registers a hook, but the router has no shape for %q", c.Name, clientShortName(c.Name))
		}
		if hookPayloadDiffers[c.Name] && shaped {
			t.Errorf("%s is listed as a payload GraphLume does not read, but has a shape", c.Name)
		}
	}
	for _, name := range []string{"Claude Code", "Factory Droid"} {
		if _, ok := hookrouter.ShapeFor(clientShortName(name)); !ok {
			t.Errorf("%s has no hook shape", name)
		}
	}
}
