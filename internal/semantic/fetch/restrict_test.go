package fetch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

func restricted(t *testing.T, layers ...security.Layer) security.Restrictions {
	t.Helper()
	r, rejected := security.Merge(layers...)
	if len(rejected) != 0 {
		t.Fatalf("test layers rejected: %+v", rejected)
	}
	return r
}

func no() *bool { f := false; return &f }

// TestRestrictionsGateEveryModelSource: a restriction is checked before
// anything is fetched, copied or loaded, whatever consent was given.
func TestRestrictionsGateEveryModelSource(t *testing.T) {
	body := asset(4096)
	pin := pinFor(body)
	srv := newServer(t, pin.AssetName, body)
	e := newEnv(t)
	ctx := context.Background()

	cases := []struct {
		name  string
		r     security.Restrictions
		yes   Ask
		label string
	}{
		{"downloads forbidden", restricted(t, security.Layer{Name: "policy P", AllowNetworkDownloads: no()}), Ask{AssumeYes: true}, "policy P"},
		{"downloads forbidden, explicit", restricted(t, security.Layer{Name: "policy P", AllowNetworkDownloads: no()}), Ask{Explicit: true}, "policy P"},
		{"host not allowed", restricted(t, security.Layer{Name: "policy P", AllowedModelHosts: []string{"mirror.corp.example"}}), Ask{AssumeYes: true}, "allowed_model_hosts"},
		{"digest not allowed", restricted(t, security.Layer{Name: "policy P", AllowedModelSHA256: []string{strings.Repeat("0", 64)}}), Ask{AssumeYes: true}, "allowed_model_sha256"},
	}
	for _, c := range cases {
		o := e.opts(pin, srv.URL)
		o.Restrictions = c.r
		asked := false
		c.yes.Interactive = true
		c.yes.Prompt = func(context.Context, Offer) (bool, error) { asked = true; return true, nil }
		_, err := Enable(ctx, c.yes, o)
		if !errors.Is(err, security.ErrRestricted) || !strings.Contains(err.Error(), c.label) {
			t.Errorf("%s: Enable err = %v, want a restriction naming %q", c.name, err, c.label)
		}
		if asked {
			t.Errorf("%s: the person was asked to approve a download that cannot happen", c.name)
		}
		if _, err := Ensure(ctx, o); !errors.Is(err, security.ErrRestricted) {
			t.Errorf("%s: Ensure err = %v, want a restriction", c.name, err)
		}
	}
	if n := srv.requests(); n != 0 {
		t.Fatalf("%d request(s) made under a restriction", n)
	}
	if e.consent(t).Enabled {
		t.Fatal("consent recorded under a restriction")
	}

	// An allowed digest from an allowed host downloads as before.
	o := e.opts(pin, srv.URL)
	o.Restrictions = restricted(t, security.Layer{Name: "policy P",
		AllowedModelSHA256: []string{strings.ToUpper(pin.SHA256)}, AllowedModelHosts: []string{"127.0.0.1"}})
	if _, err := Enable(ctx, Ask{AssumeYes: true}, o); err != nil {
		t.Fatalf("an allowed model from an allowed host: %v", err)
	}

	// With the model cached, forbidding downloads changes nothing: no
	// network is needed. A digest the policy does not allow is refused
	// even from the cache, and so is a pre-seeded --model-dir copy.
	o.Restrictions = restricted(t, security.Layer{Name: "policy P", AllowNetworkDownloads: no()})
	if out, err := Enable(ctx, Ask{}, o); err != nil || !out.Enabled {
		t.Errorf("cached model with downloads forbidden: %+v, %v; want it used", out, err)
	}
	notAllowed := restricted(t, security.Layer{Name: "policy P", AllowedModelSHA256: []string{strings.Repeat("0", 64)}})
	o.Restrictions = notAllowed
	if _, err := Ensure(ctx, o); !errors.Is(err, security.ErrRestricted) {
		t.Errorf("cached model whose digest the policy does not allow: %v", err)
	}
	seed := t.TempDir()
	if err := os.WriteFile(filepath.Join(seed, pin.AssetName), body, 0o600); err != nil {
		t.Fatal(err)
	}
	o.ModelDir = seed
	if _, err := Ensure(ctx, o); !errors.Is(err, security.ErrRestricted) {
		t.Errorf("--model-dir copy whose digest the policy does not allow: %v", err)
	}
	if err := Permitted(notAllowed, pin); !errors.Is(err, security.ErrRestricted) {
		t.Errorf("Permitted = %v, want the runtime to refuse the model too", err)
	}
	if n := srv.requests(); n != 1 {
		t.Errorf("%d requests, want exactly the one allowed download", n)
	}
}
