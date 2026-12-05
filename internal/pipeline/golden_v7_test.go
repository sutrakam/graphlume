package pipeline

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

const goldenV7Dir = "testdata/golden/v7"

// goldenV7Tree is every language of mixTree plus the go/types module and a
// configuration key and table access, so the side tables have rows.
var goldenV7Tree = func() map[string]string {
	t := map[string]string{}
	for k, v := range mixTree {
		t[k] = v
	}
	for k, v := range goTypesFiles {
		t[k] = v
	}
	t["p/store.go"] = "package p\n\nimport \"os\"\n\nfunc Load() string {\n\tdb.Query(\"SELECT id FROM orders\")\n\treturn os.Getenv(\"ORDERS_URL\")\n}\n"
	t["db/schema.sql"] = "CREATE TABLE orders (id INTEGER PRIMARY KEY, total INTEGER);\n"
	return t
}()

type goldenManifest struct {
	SchemaVersion  int               `json:"schema_version"`
	RunID          int64             `json:"run_id"`
	RegistryDigest string            `json:"registry_digest"`
	OracleSections map[string]string `json:"oracle_sections"`
}

func goldenCoreOpts() registry.OracleOptions {
	_, derived := registry.OracleSectionNames()
	skip := map[string]bool{}
	for _, s := range derived {
		skip[s] = true
	}
	return registry.OracleOptions{SkipSections: skip}
}

func sealManifest(t *testing.T, h *harness, version int, path string) {
	t.Helper()
	rd, err := h.reg.RegistryDigest(context.Background(), h.runID)
	if err != nil {
		t.Fatal(err)
	}
	m := goldenManifest{SchemaVersion: version, RunID: h.runID, RegistryDigest: rd, OracleSections: h.oracle(goldenCoreOpts()).Sections}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(b, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func vacuumInto(t *testing.T, h *harness, path string) {
	t.Helper()
	_ = os.Remove(path)
	if _, err := h.db.ExecContext(context.Background(), `VACUUM INTO ?`, path); err != nil {
		t.Fatal(err)
	}
}

// TestGoldenV7Generate writes the fixtures. It refuses unless the schema is
// still v7: a fixture written by a later schema would not test migrating
// from v7.
func TestGoldenV7Generate(t *testing.T) {
	if os.Getenv("GRAPHLUME_UPDATE_GOLDEN") != "1" {
		t.Skip("set GRAPHLUME_UPDATE_GOLDEN=1 to write the v7 fixtures")
	}
	latest, err := store.LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	if latest != 7 {
		t.Skipf("schema is v%d; the v7 fixtures can only be written by a v7 build (reseal runs in TestGoldenV7MigratesForward)", latest)
	}
	if err := os.MkdirAll(goldenV7Dir, 0o750); err != nil {
		t.Fatal(err)
	}
	mixed := oracleFull(t, goldenV7Tree, false)
	vacuumInto(t, mixed, filepath.Join(goldenV7Dir, "mixed.db"))
	sealManifest(t, mixed, 7, filepath.Join(goldenV7Dir, "mixed.json"))

	start := applyOps(goldenV7Tree, []equivOp{removeOp("p/store.go"), removeOp("java/Impl.java")})
	inc := oracleFull(t, start, false)
	inc.refreshTo(start, goldenV7Tree, false, nil)
	vacuumInto(t, inc, filepath.Join(goldenV7Dir, "incremental.db"))
	sealManifest(t, inc, 7, filepath.Join(goldenV7Dir, "incremental.json"))
}

func copyGoldenFile(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from) //nolint:gosec // G304: a fixed testdata name
	if err != nil {
		t.Fatalf("%v: generate the fixtures with GRAPHLUME_UPDATE_GOLDEN=1 go test -run TestGoldenV7Generate on a v7 build", err)
	}
	defer func() { _ = in.Close() }()
	out, err := os.Create(to) //nolint:gosec // G304: a test temp path
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestGoldenV7MigratesForward(t *testing.T) {
	for _, name := range []string{"mixed", "incremental"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			var want goldenManifest
			b, err := os.ReadFile(filepath.Join(goldenV7Dir, name+".json")) //nolint:gosec // G304: a fixed testdata name
			if err != nil {
				t.Fatalf("%v: generate the fixtures first", err)
			}
			if err := json.Unmarshal(b, &want); err != nil {
				t.Fatal(err)
			}
			dbPath := filepath.Join(t.TempDir(), "index.db")
			copyGoldenFile(t, filepath.Join(goldenV7Dir, name+".db"), dbPath)
			root := t.TempDir()
			writeTree(t, root, goldenV7Tree)

			raw, err := store.Open(ctx, store.Options{Path: dbPath})
			if err != nil {
				t.Fatal(err)
			}
			if v, err := store.SchemaVersion(ctx, raw.DB); err != nil || v != 7 {
				t.Fatalf("fixture schema = %d, %v; want 7", v, err)
			}
			// The digest is seeded with the module path, which the public
			// export renames, so the v7 index's digest is taken here, by this
			// build, rather than read from the fixture written by another.
			before, err := registry.New(raw).RegistryDigest(ctx, want.RunID)
			if err != nil {
				t.Fatalf("digest of the v7 index: %v", err)
			}
			_ = raw.Close()

			h := openAt(t, dbPath, root) // migrates to the current schema
			h.runID = want.RunID
			var ic string
			if err := h.db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&ic); err != nil || ic != "ok" {
				t.Fatalf("integrity_check after migrating = %q, %v", ic, err)
			}
			var fk int
			if err := h.db.QueryRowContext(ctx, `SELECT count(*) FROM pragma_foreign_key_check`).Scan(&fk); err != nil || fk != 0 {
				t.Fatalf("foreign key violations after migrating = %d, %v", fk, err)
			}
			rd, err := h.reg.RegistryDigest(ctx, h.runID)
			if err != nil || rd != before {
				t.Fatalf("registry digest after migrating = %s, %v; the v7 index had %s", rd, err, before)
			}
			got := h.oracle(goldenCoreOpts())
			latest, _ := store.LatestVersion()
			if os.Getenv("GRAPHLUME_UPDATE_GOLDEN") == "1" && latest > 7 {
				sealManifest(t, h, 7, filepath.Join(goldenV7Dir, name+".json"))
				t.Logf("resealed %s.json against schema v%d", name, latest)
				return
			}
			for section, d := range want.OracleSections {
				if got.Sections[section] != d {
					t.Errorf("section %s changed by migrating: rows now\n%v", section, h.oracleRows(section, registry.OracleOptions{}))
				}
			}

			changes, err := DiffWith(ctx, h.reg, h.runID, h.walker, harnessBuild, DiffOptions{Rehash: true})
			if err != nil {
				t.Fatal(err)
			}
			// A v7 index recorded no extractor version, so every parsed file is
			// re-parsed once (Modified); nothing may read as added or deleted.
			for _, ch := range changes {
				if ch.Kind == ChangeAdded || ch.Kind == ChangeDeleted {
					t.Errorf("after migrating, the unchanged tree reads as %v: %s", ch.Kind, ch.Path)
				}
			}
			if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{RunningAs: harnessBuild, Root: root, Rehash: true}); err != nil {
				t.Fatalf("refresh after migrating: %v", err)
			}
			changes, err = DiffWith(ctx, h.reg, h.runID, h.walker, harnessBuild, DiffOptions{Rehash: true})
			if err != nil {
				t.Fatal(err)
			}
			for _, ch := range changes {
				if ch.Kind != ChangeSame {
					t.Errorf("after one refresh, the unchanged tree reads as changed: %s (%v)", ch.Path, ch.Kind)
				}
			}
		})
	}
}
