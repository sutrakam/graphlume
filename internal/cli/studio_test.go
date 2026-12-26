package cli

import (
	"net/http"
	"testing"

	"github.com/sutrakam/graphlume/internal/studio"
)

func init() {
	secretRouteServers["studio"] = func(api http.Handler) http.Handler {
		return studio.Handler(api, studio.Options{Version: "test"})
	}
}

// `studio --addr :7000` once listened on every interface while saying
// "loopback only": an empty host is loopback to read, not to bind.
func TestStudioListenAddrStaysOnLoopback(t *testing.T) {
	t.Parallel()
	for addr, want := range map[string]string{
		":7000":          "127.0.0.1:7000",
		":0":             "127.0.0.1:0",
		"127.0.0.1:7000": "127.0.0.1:7000",
		"[::1]:7000":     "[::1]:7000",
		"localhost:7000": "localhost:7000",
	} {
		_, got, err := studioListenAddr(addr)
		if err != nil || got != want {
			t.Errorf("studioListenAddr(%q) = %q, %v; want %q", addr, got, err, want)
		}
	}
	for _, addr := range []string{"0.0.0.0:7000", "[::]:7000", "10.0.0.5:7000", "7000"} {
		if _, got, err := studioListenAddr(addr); err == nil {
			t.Errorf("studioListenAddr(%q) = %q, want an error", addr, got)
		}
	}
}

// Studio is read-only whatever allow_edits says.
func TestStudioWritesNothing(t *testing.T) {
	g, _ := editsAllowed(t)
	h, closeStudio, err := newStudio(t.Context(), g, false)
	if err != nil {
		t.Fatal(err)
	}
	defer closeStudio()
	refusesToRename(t, h)
}
