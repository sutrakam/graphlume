package architecture

import (
	"os/exec"
	"strings"
	"testing"
)

// TestTheHookStaysLocal enforces the Claude Code hook's promise: nothing it
// decides with can reach the network, and it starts no program but the command
// `hook wrap` was given. It runs before every tool call of a session, so a
// dependency picked up by accident would be one nobody sees.
func TestTheHookStaysLocal(t *testing.T) {
	const base = "github.com/satyendrakumarsingh/graphlume/internal/"
	for _, pkg := range []string{"hookrouter", "hookledger", "hookindex", "compress", "tee", "discover"} {
		out, err := exec.Command("go", "list", "-deps", base+pkg).Output()
		if err != nil {
			t.Fatalf("go list -deps %s: %v", pkg, err)
		}
		for _, dep := range strings.Fields(string(out)) {
			// "net" itself comes with the SQLite driver's C library, which
			// opens no connection; a client or the downloader would.
			if dep == "net/http" || dep == "crypto/tls" || dep == base+"download" {
				t.Errorf("internal/%s depends on %q: the hook must never touch the network", pkg, dep)
			}
		}
		for _, imp := range imports(t, base+pkg) {
			if imp == "net" || strings.HasPrefix(imp, "net/") {
				t.Errorf("internal/%s imports %q: the hook must never touch the network", pkg, imp)
			}
			if imp == "os/exec" && pkg != "tee" {
				t.Errorf("internal/%s imports os/exec: only internal/tee runs a command, the one it was given", pkg)
			}
		}
	}
}
