package cli

import (
	stdctx "context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/restapi"
	"github.com/sutrakam/graphlume/internal/uihub"
)

// TestThePortalWritesNothing: allow_edits is for the user's agents. The
// page promises to be read-only, whatever it says.
func TestThePortalWritesNothing(t *testing.T) {
	g, root := editsAllowed(t)
	h, closePortal, err := portalRuntime(g)(stdctx.Background(), uihub.Project{ID: "p", Path: root})
	if err != nil {
		t.Fatal(err)
	}
	defer closePortal()
	refusesToRename(t, h)
}

// editsAllowed is an indexed project of a user who set allow_edits.
func editsAllowed(t *testing.T) (*Global, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root := isolate(t)
	conf := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", conf)
	seedIndex(t, root)
	if err := os.WriteFile(filepath.Join(conf, "config.yml"), []byte("allow_edits: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	g := &Global{Project: root, Quiet: true}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", root, "--quiet", "version"})
	cmd.SetOut(io.Discard)
	if err := g.setup(cmd); err != nil {
		t.Fatal(err)
	}
	if !g.Config().AllowEdits {
		t.Fatal("allow_edits is not on, so this proves nothing")
	}
	return g, root
}

func refusesToRename(t *testing.T, h http.Handler) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+restapi.BasePath+"/tools/rename",
		strings.NewReader(`{"name":"nothing","new_name":"other","apply":true,"plan_token":"x"}`))
	req.RemoteAddr = "127.0.0.1:5000"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "permission_denied") {
		t.Errorf("rename apply=true answered %d %s, want permission_denied", rec.Code, rec.Body)
	}
}
