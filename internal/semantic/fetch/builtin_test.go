//go:build embedmodel

package fetch

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

// A binary that carries the model turns semantic search on without a
// question and without the network, even with no terminal and no --yes, and
// even offline; --no-semantic and the machine's allow-list still win.
func TestBuiltinModelEnablesWithoutAskingOrDialling(t *testing.T) {
	e := newEnv(t)
	pin, ok := semantic.LookupPin(semantic.DefaultModelID)
	if !ok {
		t.Fatal("no default pin")
	}
	srv := newServer(t, pin.AssetName, nil)
	t.Setenv(download.OfflineEnv, "1")

	if out, err := Enable(context.Background(), Ask{Decline: true}, e.opts(pin, srv.URL)); err != nil || out.Enabled {
		t.Fatalf("--no-semantic with a built-in model: %+v, %v", out, err)
	}

	denied := e.opts(pin, srv.URL)
	denied.Restrictions = security.Restrictions{ModelSHA256: security.AllowList{Restricted: true, Values: []string{strings.Repeat("0", 64)}, By: "test"}}
	if _, err := Enable(context.Background(), Ask{}, denied); err == nil {
		t.Fatal("an allow-list that leaves the built-in model out did not refuse it")
	}

	asked := 0
	ask := Ask{Interactive: true, Prompt: func(context.Context, Offer) (bool, error) { asked++; return false, nil }}
	out, err := Enable(context.Background(), ask, e.opts(pin, srv.URL))
	if err != nil || !out.Enabled || out.Result.Source != SourceBuiltin || out.Result.Path != "" {
		t.Fatalf("built-in model: %+v, %v", out, err)
	}
	if asked != 0 || srv.requests() != 0 {
		t.Fatalf("asked %d times and made %d requests; want none", asked, srv.requests())
	}
	c := e.consent(t)
	if !c.Covers(pin.ModelID, pin.SHA256) {
		t.Fatalf("consent not recorded: %+v", c)
	}

	m, path, err := Open(c, pin, e.cache)
	if err != nil || m == nil || path != "" {
		t.Fatalf("Open with a built-in model: model %v, path %q, err %v", m != nil, path, err)
	}
}
