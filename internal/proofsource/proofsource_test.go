package proofsource

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveLoadClear(t *testing.T) {
	dir := t.TempDir()
	if _, ok := Load(dir); ok {
		t.Fatal("Load found a record in an empty directory")
	}
	rec := Record{Origin: OriginIndexPull, Repo: "acme/shop", Commit: "0123456789abcdef0123456789abcdef01234567",
		ArtifactID: 456, RunID: 123, RunPath: ".github/workflows/ci.yml", Event: "push", Branch: "main",
		Digest: "sha256:ab", Attested: true, GHVersion: "2.97.0", PulledUnix: 1}
	if err := Save(dir, rec); err != nil {
		t.Fatal(err)
	}
	got, ok := Load(dir)
	if !ok || got.RunID != 123 || !got.Attested || got.Version != version {
		t.Fatalf("Load = %+v, %v", got, ok)
	}
	if err := Clear(dir); err != nil {
		t.Fatal(err)
	}
	if _, ok := Load(dir); ok {
		t.Fatal("record outlived Clear")
	}
	if err := Clear(dir); err != nil {
		t.Fatalf("Clear of nothing: %v", err)
	}
}

func TestLoadDistrustsWhatItCannotRead(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{"garbage": "{not json", "wrong version": `{"version":99,"origin":"index-pull"}`} {
		if err := os.WriteFile(Path(dir), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, ok := Load(dir); ok {
			t.Errorf("%s: Load trusted it", name)
		}
	}
	_ = os.Remove(Path(dir))
	target := filepath.Join(t.TempDir(), "elsewhere.json")
	if err := os.WriteFile(target, []byte(`{"version":1,"origin":"index-pull","attested":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, Path(dir)); err != nil {
		t.Skip("symlinks unavailable")
	}
	if _, ok := Load(dir); ok {
		t.Error("Load followed a symbolic link")
	}
}

func TestLabelSaysWhoProvedIt(t *testing.T) {
	cases := []struct {
		rec  Record
		want string
	}{
		{Record{Origin: OriginIndexPull, Repo: "acme/shop", Commit: "0123456789abcdef0123", RunID: 123,
			RunPath: ".github/workflows/ci.yml", Event: "push", Branch: "main", Attested: true},
			"pulled from CI: an index from run 123 (.github/workflows/ci.yml, push on main) in acme/shop for commit 0123456789ab, attested"},
		{Record{Origin: OriginSCIPPull, Repo: "acme/shop", RunID: 7, Branch: "main"},
			"pulled from CI: compiler indexes from run 7 (branch main) in acme/shop, not attested"},
		{Record{Origin: OriginSnapshot, Commit: "abc"},
			"installed from a snapshot file and not checked against any CI run (pulled, unverified)"},
	}
	for _, c := range cases {
		if got := c.rec.Label(); got != c.want {
			t.Errorf("Label() =\n  %q\nwant\n  %q", got, c.want)
		}
	}
}
