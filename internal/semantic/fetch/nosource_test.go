package fetch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoSourceNeverAsksOrDials: a build without the built-in model, with no
// --model-dir, no cached copy and no mirror, has nowhere to get the model.
// Nobody is asked to approve a download that cannot happen; an explicit
// request fails with ErrNoSource and says what to do; anything else skips.
func TestNoSourceNeverAsksOrDials(t *testing.T) {
	e := newEnv(t)
	body := asset(4096)
	pin := pinFor(body)
	asked := 0
	prompt := func(context.Context, Offer) (bool, error) { asked++; return true, nil }

	_, err := Enable(context.Background(), Ask{Explicit: true}, e.opts(pin, ""))
	if !errors.Is(err, ErrNoSource) {
		t.Fatalf("explicit enable with no source: %v, want ErrNoSource", err)
	}
	for _, s := range []string{"--model-dir", MirrorEnv, "release binary", pin.AssetName} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error %q does not mention %q", err, s)
		}
	}

	for _, ask := range []Ask{{}, {AssumeYes: true}, {Interactive: true, Prompt: prompt}} {
		out, err := Enable(context.Background(), ask, e.opts(pin, ""))
		if err != nil || out.Enabled || !strings.Contains(out.Skipped, "no built-in semantic model") {
			t.Fatalf("%+v with no source: %+v, %v", ask, out, err)
		}
	}
	if asked != 0 {
		t.Fatalf("asked %d times to approve a download that cannot happen", asked)
	}
	if _, err := Ensure(context.Background(), e.opts(pin, "")); !errors.Is(err, ErrNoSource) {
		t.Fatalf("Ensure with no source: %v, want ErrNoSource", err)
	}
	if c := e.consent(t); c.Covers(pin.ModelID, pin.SHA256) {
		t.Fatal("consent recorded although nothing was enabled")
	}

	// --model-dir is a source: it enables with no network.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, pin.AssetName), body, 0o600); err != nil {
		t.Fatal(err)
	}
	o := e.opts(pin, "")
	o.ModelDir = dir
	if out, err := Enable(context.Background(), Ask{Explicit: true}, o); err != nil || !out.Enabled || out.Result.Source != SourceModelDir {
		t.Fatalf("--model-dir with no mirror: %+v, %v", out, err)
	}
	// The cache is a source too, from now on.
	if out, err := Enable(context.Background(), Ask{}, e.opts(pin, "")); err != nil || !out.Enabled || out.Result.Source != SourceCache {
		t.Fatalf("cached copy with no mirror: %+v, %v", out, err)
	}
}
