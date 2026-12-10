package fs

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// TestWalkLeavesDataDumpsOut (U-11): an export of rows, and a data file over
// the size limit, are data, not code. Read, they were refused as too large or
// parsed into syntax errors; now the walk skips them as data_dump. Schema
// (CREATE first) and a small seed stay indexed, and code over the limit is
// still too_large. index.include_data_dumps turns the rule off.
func TestWalkLeavesDataDumpsOut(t *testing.T) {
	t.Parallel()
	rows := strings.Repeat("INSERT INTO payments VALUES (1, 'a');\n", 40)
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"db/export.sql":         rows,
		"db/migrations/001.sql": "CREATE TABLE payments (id bigint PRIMARY KEY);\n" + rows,
		"db/seed.sql":           strings.Repeat("INSERT INTO currencies VALUES ('EUR');\n", 3),
		"data/big.csv":          strings.Repeat("1,2,3\n", 1000),
		"data/small.csv":        "1,2,3\n",
		"src/big.go":            "package src\n" + strings.Repeat("// x\n", 1000),
	})
	check := func(t *testing.T, got []Discovered, want map[string]string) {
		t.Helper()
		for p, reason := range want {
			d, ok := lookup(got, p)
			if !ok {
				t.Errorf("%s: not discovered", p)
				continue
			}
			if d.SkipReason != reason || d.Skipped != (reason != "") {
				t.Errorf("%s: skipped=%v reason=%q, want reason %q", p, d.Skipped, d.SkipReason, reason)
			}
		}
	}
	check(t, walkTree(t, root, minimalCfg(), WithMaxFileSize(4096), WithScanBound(1)), map[string]string{
		"db/export.sql":         SkipDataDump,
		"db/migrations/001.sql": "",
		"db/seed.sql":           "",
		"data/big.csv":          SkipDataDump,
		"data/small.csv":        "",
		"src/big.go":            SkipTooLarge,
	})
	cfg := minimalCfg()
	cfg.IncludeDataDumps = true
	check(t, walkTree(t, root, cfg, WithMaxFileSize(4096), WithScanBound(1)), map[string]string{
		"db/export.sql": "",
		"data/big.csv":  SkipTooLarge,
	})
}

// TestTrustedWalkFollowsIncludeDataDumps: index.include_data_dumps decides
// on every pass, not only when a file changes. An export the index holds with
// a hash (indexed while the setting was on, or before the rule existed) is
// skipped as data_dump once the setting is off, though its size and times
// match the record; and an export recorded as data_dump is read and hashed
// once the setting is on. A schema file is still left unread.
func TestTrustedWalkFollowsIncludeDataDumps(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"db/export.sql":         strings.Repeat("INSERT INTO payments VALUES (1, 'a');\n", 40),
		"db/migrations/001.sql": "CREATE TABLE payments (id bigint PRIMARY KEY);\n",
	})
	// The earlier pass is taken to begin after the window, so every time
	// the tree has now is settled and nothing needs to wait.
	verified := time.Now().Unix() + RacyWindowSeconds + 1
	on := minimalCfg()
	on.IncludeDataDumps = true

	trusting := func(t *testing.T, cfg config.Config, trust *Trust) map[string]Discovered {
		t.Helper()
		w, err := NewWalker(root, cfg)
		if err != nil {
			t.Fatal(err)
		}
		got, err := w.WalkTrusting(context.Background(), trust)
		if err != nil {
			t.Fatal(err)
		}
		return byPath(got)
	}

	t.Run("turned off", func(t *testing.T) {
		t.Parallel()
		trust := trustFrom(walkTree(t, root, on), verified)
		if k := trust.Files["db/export.sql"]; k.ContentHash == "" {
			t.Fatalf("db/export.sql with the setting on: %+v, want a hash", k)
		}
		got := trusting(t, minimalCfg(), trust)
		if d := got["db/export.sql"]; !d.Skipped || d.SkipReason != SkipDataDump || d.ContentHash != "" {
			t.Errorf("db/export.sql: skipped=%v reason=%q hash=%q; an unchanged export the index holds must be skipped as data_dump once the setting is off",
				d.Skipped, d.SkipReason, d.ContentHash)
		}
		if d := got["db/migrations/001.sql"]; !d.Unread || d.Skipped {
			t.Errorf("db/migrations/001.sql: %+v; an unchanged schema file must stay trusted", d)
		}
	})

	t.Run("turned on", func(t *testing.T) {
		t.Parallel()
		trust := trustFrom(walkTree(t, root, minimalCfg()), verified)
		if k := trust.Files["db/export.sql"]; k.SkipReason != SkipDataDump {
			t.Fatalf("db/export.sql with the setting off: %+v, want data_dump", k)
		}
		got := trusting(t, on, trust)
		if d := got["db/export.sql"]; d.Skipped || d.ContentHash == "" {
			t.Errorf("db/export.sql: skipped=%v reason=%q hash=%q; an unchanged export recorded as data_dump must be indexed once the setting is on",
				d.Skipped, d.SkipReason, d.ContentHash)
		}
	})
}

func TestHeadIsRows(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, head string
		want       bool
	}{
		{"inserts", strings.Repeat("insert into t values (1);\n", 20), true},
		{"multi-line values", "INSERT INTO t VALUES\n" + strings.Repeat("(1, 'a'),\n", 25), true},
		{"copy block", "COPY t (id) FROM stdin;\n" + strings.Repeat("1\tx\n", 25) + "\\.\n", true},
		{"schema first", "CREATE TABLE t (id int);\n" + strings.Repeat("INSERT INTO t VALUES (1);\n", 50), false},
		{"alter", "ALTER TABLE t ADD c int;\n" + strings.Repeat("INSERT INTO t VALUES (1);\n", 50), false},
		{"few rows", strings.Repeat("INSERT INTO t VALUES (1);\n", 19), false},
		{"empty", "", false},
	} {
		if got := headIsRows([]byte(c.head)); got != c.want {
			t.Errorf("%s: headIsRows = %v, want %v", c.name, got, c.want)
		}
	}
}
