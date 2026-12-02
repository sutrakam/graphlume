package baseline

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func write(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadDiskAndRows(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "index.db")
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, q := range []string{`CREATE TABLE t (x TEXT)`, `CREATE INDEX idx_t ON t(x)`, `INSERT INTO t VALUES ('a'), ('b'), ('c')`} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	d, err := ReadDisk(ctx, db.DB, path)
	if err != nil {
		t.Fatal(err)
	}
	if d.DatabaseBytes <= 0 || d.PageSize <= 0 || d.Objects["t"] <= 0 || d.Objects["idx_t"] <= 0 {
		t.Fatalf("disk = %+v", d)
	}
	if d.WALBytes > 0 && d.CheckpointSeq == 0 && d.WALHeader == "" {
		t.Fatalf("a WAL exists but its header was not read: %+v", d)
	}
	rows, err := ReadRows(ctx, db.DB)
	if err != nil {
		t.Fatal(err)
	}
	if rows["t"] != 3 {
		t.Fatalf("rows = %v, want t: 3", rows)
	}
}

func TestReadTxStats(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 100; i++ {
		site := "registry.(*Writer).Close"
		if i > 90 {
			site = "registry.(*Registry).CommitRun"
		}
		b.WriteString(`{"site":"` + site + `","kind":"tx","ms":` + itoa(i) + `,"wal_bytes":` + itoa(i*1000) + `,"pid":1,"ok":true}` + "\n")
	}
	s, err := ReadTxStats(write(t, "tx.jsonl", b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if s.Count != 100 || s.P50MS != 50 || s.P99MS != 99 || s.MaxMS != 100 || s.WALPeakBytes != 100000 {
		t.Fatalf("stats = %+v", s)
	}
	if got := s.BySite["registry.(*Registry).CommitRun"]; got.Count != 10 || got.MaxMS != 100 {
		t.Fatalf("by site = %+v", s.BySite)
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

func TestReadTrace(t *testing.T) {
	p := write(t, "trace.json", `{"traceEvents":[
		{"name":"index","ph":"X","ts":0,"dur":2000000,"pid":1,"tid":1},
		{"name":"parse","cat":"phase","ph":"X","ts":10,"dur":500000,"pid":1,"tid":1},
		{"name":"parse","cat":"phase","ph":"X","ts":600000,"dur":250000,"pid":1,"tid":2}],"displayTimeUnit":"ms"}`)
	phases, err := ReadTrace(p)
	if err != nil {
		t.Fatal(err)
	}
	if phases["index"] != 2000 || phases["parse"] != 750 {
		t.Fatalf("phases = %v", phases)
	}
}

func TestReadEnrichLog(t *testing.T) {
	p := write(t, "enrich.log", strings.Join([]string{
		"importing go",
		"busy: another GraphLume run holds the index",
		`graphlume-lock-wait attempt=1 wait_ms=30000 outcome=busy holder="watch pid 4"`,
		`graphlume-lock-wait attempt=2 wait_ms=1200 outcome=acquired holder=""`,
		`graphlume-lock-wait attempt=4 wait_ms=30000 outcome=gave-up holder="watch pid 4"`,
	}, "\n")+"\n")
	e, err := ReadEnrichLog(p)
	if err != nil {
		t.Fatal(err)
	}
	if e.Lines != 5 || e.Busy != 1 || e.LockWaits != 3 || e.LockWaitMS != 61200 || e.GaveUp != 1 {
		t.Fatalf("enrich = %+v", e)
	}
}

func TestCompareUsesTheMedianAndFloors(t *testing.T) {
	base := Baseline{Disk: Disk{DatabaseBytes: 100 << 20}, Phases: map[string]float64{"parse": 1000, "tiny": 10}, Tx: &TxStats{P99MS: 20}}
	cur := func(db int64, parse, tiny, p99 float64) Baseline {
		return Baseline{Disk: Disk{DatabaseBytes: db}, Phases: map[string]float64{"parse": parse, "tiny": tiny}, Tx: &TxStats{P99MS: p99}}
	}
	// One slow outlier among three: the median holds.
	if r := Compare(base, []Baseline{cur(100<<20, 1000, 10, 20), cur(100<<20, 5000, 10, 20), cur(100<<20, 1050, 10, 20)}, 0.10); len(r) != 0 {
		t.Fatalf("regressions = %+v, want none", r)
	}
	// tiny tripled but stays under the 50 ms floor; parse and p99 regress.
	r := Compare(base, []Baseline{cur(101<<20, 1300, 30, 40)}, 0.10)
	var names []string
	for _, x := range r {
		names = append(names, x.Metric)
	}
	if strings.Join(names, ",") != "phases.parse,tx.p99_ms" {
		t.Fatalf("regressions = %v, want phases.parse and tx.p99_ms", names)
	}
}

func TestLoadAndWriteRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "b.json")
	b := Baseline{Version: Version, Label: "x", Disk: Disk{DatabaseBytes: 7}}
	if err := Write(p, b); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil || got.Label != "x" || got.Disk.DatabaseBytes != 7 {
		t.Fatalf("load = %+v, %v", got, err)
	}
}
