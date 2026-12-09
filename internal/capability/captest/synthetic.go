package captest

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// SyntheticSpec describes a generated repository-scale fixture.
//
// The shape matters more than the totals. A uniform out-degree makes a depth-3
// walk touch a couple of hundred nodes and benchmarks nothing; real call graphs
// are hub-heavy, and it is landing on a hub — a logging helper, an error
// constructor — that turns a cheap impact query into an expensive one. The
// defaults mirror internal/graph's own benchmark fixture so numbers from the
// two packages are comparable.
type SyntheticSpec struct {
	// Symbols is the total symbol count. 100,000 is the measured order of
	// magnitude for a ~11k-file tree.
	Symbols int

	// LocalFan is ordinary out-edges per symbol, biased towards a nearby
	// neighbourhood the way a package is.
	LocalFan int

	// Hubs and HubFan add symbols with pathological in-degree.
	Hubs, HubFan int

	// TestEvery makes every Nth symbol a test that calls its predecessor, so
	// the test-discovery signals have something realistic to find. 0 disables.
	TestEvery int

	// Files spreads symbols over this many files (across Files/10 directories),
	// which is what the co-location signal indexes on.
	Files int

	// TextFiles and TextLines give the first TextFiles files stored text of
	// TextLines lines each, so a query that reads the full-text index (the check
	// for a function passed as a value) pays what it pays on a real tree and
	// not the nothing it pays on an index with no text. Every line names several
	// symbols, so a symbol's name occurs in many files. Zero leaves the files
	// without text, which is what every other fixture here wants.
	TextFiles, TextLines int

	// Entries adds that many routes, each exposing an ordinary function, and
	// one sink definition, sql/db.go's Exec, that every SinkEvery-th
	// function calls: the entry points and the sink a taint walk starts from
	// and looks for. Zero leaves the fixture without them.
	Entries, SinkEvery int

	// HandlerFile adds SyntheticHandlerFile: a route bound to a handler that
	// nothing else calls, which calls a helper in the same file, which calls
	// the sink and an ordinary function. It is the shape of a typical edited
	// handler file, which a diff-scoped taint walk starts from. Needs Entries
	// (for the sink).
	HandlerFile bool

	Refs Refs

	// CallRefsPerFile writes that many unresolved call references into each
	// symbol-bearing file, spread over its lines and named after symbols the
	// index holds, the way library calls and unbound method calls sit inside
	// function bodies. The per-definition read of unbound calls that made
	// context take 60 s on a 1M-reference index (audit B-1) only costs what it
	// costs with them. Zero writes none.
	CallRefsPerFile int

	// Path, when set, builds the index in that SQLite file instead of in
	// memory: what a real index is, so a benchmark gated on time measures
	// what users run. The caller owns the file and removes it.
	Path string
}

// DefaultSyntheticSpec is the 100k-symbol / ~500k-edge shape.
func DefaultSyntheticSpec() SyntheticSpec {
	return SyntheticSpec{
		Symbols:   100_000,
		LocalFan:  4,
		Hubs:      100,
		HubFan:    1000,
		TestEvery: 20,
		Files:     1000,
		Refs:      Refs{Resolved: 40_000, Ambiguous: 500, Unresolved: 5_000, Pending: 100},
	}
}

// SyntheticInfo reports what was actually built, so a benchmark can print the
// denominators rather than assume them.
type SyntheticInfo struct {
	Symbols int
	Edges   int64
	Files   int
	BuildIn time.Duration

	// TargetHub is a symbol with ~HubFan direct callers — the worst realistic
	// impact query.
	TargetHub int64
	// TargetHubName is that symbol's name, for passing to Analyze.
	TargetHubName string
	// TargetOrdinary is a symbol with an ordinary fan-in.
	TargetOrdinary     int64
	TargetOrdinaryName string
	// TargetTested is a symbol that has a conventionally-named test which also
	// calls it, so all three discovery signals have something to find.
	TargetTestedName string

	// Entries is how many routes were added, and SinkCallers how many
	// functions call the sink (see SyntheticSpec.Entries).
	Entries, SinkCallers int

	// CallRefs is how many references CallRefsPerFile wrote.
	CallRefs int
}

// BuildSynthetic generates a repository-scale fixture and returns Deps over the
// real registry and graph.
//
// Rows go in with direct SQL, indexes dropped for the load and rebuilt exactly
// as migration 0001 defines them. Maintaining three indexes across 500k inserts
// triples the cost of a fixture nobody is measuring, and the recreated indexes
// are byte-identical, so the queries under benchmark see the production schema.
func BuildSynthetic(tb testing.TB, spec SyntheticSpec) (capability.Deps, int64, SyntheticInfo) {
	tb.Helper()
	ctx := context.Background()
	start := time.Now()

	if spec.Files <= 0 {
		spec.Files = 1000
	}

	var db *store.DB
	var err error
	if spec.Path == "" {
		db, err = store.OpenMemory(ctx)
	} else {
		db, err = store.Open(ctx, store.Options{Path: spec.Path})
		if err == nil {
			if _, err = store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
				_ = db.Close()
			}
		}
	}
	if err != nil {
		tb.Fatalf("open store: %v", err)
	}
	// Deliberately NO tb.Cleanup(db.Close). This fixture costs ~10s to build,
	// so callers share one via sync.Once across every benchmark in a package —
	// and a cleanup registered on whichever *testing.B happened to be first
	// would close the database out from under all the later ones. An in-memory
	// store is reclaimed when the test binary exits; an on-disk one's file is
	// the caller's to remove (see Path).

	res, err := db.Writer().ExecContext(ctx,
		`INSERT INTO index_runs (status, committed, started_unix) VALUES ('ready', 1, 0)`)
	if err != nil {
		tb.Fatalf("insert run: %v", err)
	}
	runID, err := res.LastInsertId()
	if err != nil {
		tb.Fatalf("run id: %v", err)
	}

	paths := make([]string, spec.Files+1, spec.Files+2)
	// The reference rows need a file to hang off; it is not part of the
	// symbol-bearing file set.
	paths[spec.Files] = "refs.go"
	if spec.Entries > 0 {
		paths = append(paths, syntheticSinkFile)
		if spec.HandlerFile {
			paths = append(paths, SyntheticHandlerFile)
		}
	}
	for i := 0; i < spec.Files; i++ {
		// One directory per ten files, and every tenth file a test file, so
		// InDir and the sibling-test check both operate on realistic fan-out.
		if i%10 == 9 {
			paths[i] = fmt.Sprintf("pkg%d/file%d_test.go", i/10, i)
		} else {
			paths[i] = fmt.Sprintf("pkg%d/file%d.go", i/10, i)
		}
	}
	fileIDs := insertFiles(tb, db, runID, paths, nil)

	dropEdgeIndexes(tb, db)

	info := SyntheticInfo{Files: spec.Files}
	bulk(tb, db, `
		INSERT INTO symbols (id, index_run_id, file_id, kind, name, fqn,
		                     start_line, exported, confidence, source)
		VALUES (?,?,?,'function',?,?,?,?,'high','source_code')`,
		func(emit func(...any)) {
			for i := 1; i <= spec.Symbols; i++ {
				name := fmt.Sprintf("sym%d", i)
				fileIdx := i % spec.Files
				if spec.TestEvery > 0 && i%spec.TestEvery == 0 && i > 1 {
					name = fmt.Sprintf("TestSym%d", i-1)
					// Force test symbols into the test files.
					fileIdx = (i % (spec.Files / 10)) * 10 % spec.Files
					if fileIdx%10 != 9 {
						fileIdx += 9 - fileIdx%10
					}
					if fileIdx >= spec.Files {
						fileIdx = spec.Files - 1
					}
				}
				exported := 0
				if i%7 == 0 {
					exported = 1
				}
				path := paths[fileIdx]
				emit(i, runID, fileIDs[path], name, path+"#"+name, i%1000, exported)
			}
		})
	info.Symbols = spec.Symbols

	// #nosec G404 -- deterministic fixture generation, not security.
	rng := rand.New(rand.NewSource(20260816))
	confidences := []model.Confidence{
		model.ConfidenceHigh, model.ConfidenceHigh,
		model.ConfidenceMedium, model.ConfidenceLow,
	}
	kinds := []model.EdgeKind{
		model.EdgeCalls, model.EdgeCalls, model.EdgeReferences, model.EdgeContains,
	}

	line := 0
	bulk(tb, db, `
		INSERT INTO edges (index_run_id, src_id, dst_id, kind_id, confidence,
		                   evidence_file_id, evidence_path, evidence_line, evidence_col, source_id)
		VALUES (?1,?2,?3,`+store.KindID("?4")+`,?5,`+store.EvidenceFileID("?1", "'bench.go'")+`,
		        `+store.EvidencePath("?1", "'bench.go'")+`,?6,0,`+store.SourceID("'source_code'")+`)`,
		func(emit func(...any)) {
			for src := 1; src <= spec.Symbols; src++ {
				for k := 0; k < spec.LocalFan; k++ {
					var dst int
					if k == spec.LocalFan-1 {
						dst = rng.Intn(spec.Symbols) + 1
					} else {
						// Locality: most calls stay inside a ~200-symbol
						// neighbourhood, the way a package does.
						dst = src - 100 + rng.Intn(200)
						if dst < 1 || dst > spec.Symbols {
							dst = rng.Intn(spec.Symbols) + 1
						}
					}
					if dst == src {
						continue
					}
					line++
					emit(runID, src, dst, string(kinds[line%len(kinds)]),
						string(confidences[line%len(confidences)]), line)
				}
				// A test symbol calls the symbol it is named after, so the
				// graph signal has a real chain to follow.
				if spec.TestEvery > 0 && src%spec.TestEvery == 0 && src > 1 {
					line++
					emit(runID, src, src-1, string(model.EdgeCalls), string(model.ConfidenceHigh), line)
				}
			}
			for h := 1; h <= spec.Hubs; h++ {
				// +1 so a hub id is never a multiple of TestEvery: the hub is
				// meant to be ordinary production code with a huge fan-in, not
				// a test.
				hub := (h-1)*(spec.Symbols/spec.Hubs) + 1
				for j := 0; j < spec.HubFan; j++ {
					src := rng.Intn(spec.Symbols) + 1
					if src == hub {
						continue
					}
					line++
					emit(runID, src, hub, string(model.EdgeCalls), string(model.ConfidenceHigh), line)
				}
			}
		})

	info.Entries, info.SinkCallers = seedEntries(tb, db, runID, spec, paths, fileIDs)

	createEdgeIndexes(tb, db)
	seedRefs(tb, db, runID, fileIDs["refs.go"], spec.Refs)
	info.CallRefs = seedCallRefs(tb, db, runID, spec, paths, fileIDs)
	seedText(tb, db, spec, paths, fileIDs)

	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM edges_v WHERE index_run_id = ?`, runID).Scan(&info.Edges); err != nil {
		tb.Fatalf("count edges: %v", err)
	}

	// Published as an index is: the rows went in under a run already marked
	// committed, so the file_rollup_* triggers recorded every file as touched
	// and nothing summed them. A real index sums its rollups (and the
	// dependency summaries kept with them) before a reader sees it, and a
	// benchmark of a reader must see the same.
	reg := registry.New(db)
	if err := reg.RefreshFileRollup(ctx, runID); err != nil {
		tb.Fatalf("sum the file rollups: %v", err)
	}

	// Pick the reporting targets by construction rather than by search, so the
	// benchmark measures the same shape on every run.
	info.TargetHub = int64(spec.Symbols/spec.Hubs) + 1 // h=2
	info.TargetHubName = fmt.Sprintf("sym%d", info.TargetHub)
	info.TargetOrdinary = 4242
	info.TargetOrdinaryName = "sym4242"
	if spec.TestEvery > 0 {
		info.TargetTestedName = fmt.Sprintf("sym%d", spec.TestEvery*3-1)
	}
	info.BuildIn = time.Since(start)

	tb.Logf("synthetic fixture: %d symbols, %d edges, %d files, built in %s",
		info.Symbols, info.Edges, info.Files, info.BuildIn.Round(time.Millisecond))
	return capability.NewDeps(reg, graph.New(db)), runID, info
}

// SyntheticHandlerFile is the file SyntheticSpec.HandlerFile adds.
const SyntheticHandlerFile = "svc/orders.go"

// syntheticSinkFile holds the sink definition. Taint's default rules name
// db.Exec, which a definition answers to as "<directory>.<name>", so the
// file sits in directory db.
const syntheticSinkFile = "db/sql.go"

// seedCallRefs writes spec.CallRefsPerFile unresolved call references into
// each symbol-bearing file (see SyntheticSpec.CallRefsPerFile) and returns how
// many it wrote.
func seedCallRefs(tb testing.TB, db *store.DB, runID int64, spec SyntheticSpec, paths []string, fileIDs map[string]int64) int {
	tb.Helper()
	if spec.CallRefsPerFile <= 0 {
		return 0
	}
	n := 0
	bulk(tb, db, `
		INSERT INTO symbol_references (index_run_id, file_id, name, kind, start_line, end_line, resolution)
		VALUES (?,?,?, 'reference.call', ?, ?, 'unresolved')`,
		func(emit func(...any)) {
			for f := 0; f < spec.Files; f++ {
				for j := 0; j < spec.CallRefsPerFile; j++ {
					line := 1 + (j*7)%999
					emit(runID, fileIDs[paths[f]], fmt.Sprintf("sym%d", 1+(f*31+j*17)%spec.Symbols), line, line)
					n++
				}
			}
		})
	return n
}

// seedEntries adds spec.Entries routes, each exposing the function spread
// evenly through the symbol ids, and the sink Exec in syntheticSinkFile,
// called by every spec.SinkEvery-th function. It returns how many routes
// and how many sink callers it wrote.
func seedEntries(tb testing.TB, db *store.DB, runID int64, spec SyntheticSpec, paths []string, fileIDs map[string]int64) (int, int) {
	tb.Helper()
	if spec.Entries <= 0 {
		return 0, 0
	}
	sinkID := spec.Symbols + spec.Entries + 1
	bulk(tb, db, `
		INSERT INTO symbols (id, index_run_id, file_id, kind, name, fqn,
		                     start_line, end_line, exported, confidence, source)
		VALUES (?,?,?,?,?,?,?,?,1,'high','source_code')`,
		func(emit func(...any)) {
			for e := 1; e <= spec.Entries; e++ {
				path := paths[e%spec.Files]
				name := fmt.Sprintf("GET /r%d", e)
				emit(spec.Symbols+e, runID, fileIDs[path], string(model.KindEndpoint), name, path+"#"+name, 1, 1)
			}
			emit(sinkID, runID, fileIDs[syntheticSinkFile], string(model.KindFunction), "Exec", syntheticSinkFile+":Exec", 1, 9)
			if spec.HandlerFile {
				f := fileIDs[SyntheticHandlerFile]
				emit(sinkID+1, runID, f, string(model.KindEndpoint), "POST /orders", SyntheticHandlerFile+"#POST /orders", 1, 1)
				emit(sinkID+2, runID, f, string(model.KindFunction), "CreateOrder", SyntheticHandlerFile+":CreateOrder", 3, 12)
				emit(sinkID+3, runID, f, string(model.KindFunction), "saveOrder", SyntheticHandlerFile+":saveOrder", 14, 24)
			}
		})
	callers := 0
	bulk(tb, db, `
		INSERT INTO edges (index_run_id, src_id, dst_id, kind_id, confidence,
		                   evidence_file_id, evidence_path, evidence_line, evidence_col, source_id)
		VALUES (?1,?2,?3,`+store.KindID("?4")+`,'high',`+store.EvidenceFileID("?1", "'bench.go'")+`,
		        `+store.EvidencePath("?1", "'bench.go'")+`,1,0,`+store.SourceID("'source_code'")+`)`,
		func(emit func(...any)) {
			step := max(spec.Symbols/spec.Entries, 1)
			for e := 1; e <= spec.Entries; e++ {
				handler := min((e-1)*step+1, spec.Symbols)
				if spec.TestEvery > 0 && handler%spec.TestEvery == 0 {
					handler-- // a route exposes production code, never a test
				}
				emit(runID, spec.Symbols+e, handler, string(model.EdgeExposes))
			}
			if spec.HandlerFile {
				emit(runID, sinkID+1, sinkID+2, string(model.EdgeExposes))
				emit(runID, sinkID+2, sinkID+3, string(model.EdgeCalls))
				emit(runID, sinkID+3, sinkID, string(model.EdgeCalls))
				emit(runID, sinkID+3, 4242, string(model.EdgeCalls))
			}
			if spec.SinkEvery <= 0 {
				return
			}
			for src := spec.SinkEvery; src <= spec.Symbols; src += spec.SinkEvery {
				emit(runID, src, sinkID, string(model.EdgeCalls))
				callers++
			}
		})
	return spec.Entries, callers
}

func dropEdgeIndexes(tb testing.TB, db *store.DB) {
	tb.Helper()
	for _, name := range []string{"idx_edges_src", "idx_edges_dst"} {
		if _, err := db.Writer().ExecContext(context.Background(), "DROP INDEX "+name); err != nil {
			tb.Fatalf("drop %s: %v", name, err)
		}
	}
}

func createEdgeIndexes(tb testing.TB, db *store.DB) {
	tb.Helper()
	// Byte-identical to migration 0031. If that ever diverges, the benchmark is
	// measuring a schema production does not have.
	for _, s := range []string{
		`CREATE INDEX idx_edges_src ON edges (src_id, kind_id, index_run_id)`,
		`CREATE INDEX idx_edges_dst ON edges (dst_id, kind_id, index_run_id)`,
	} {
		if _, err := db.Writer().ExecContext(context.Background(), s); err != nil {
			tb.Fatalf("create index: %v", err)
		}
	}
}

// bulk runs one prepared statement over everything gen emits, in one
// transaction.
func bulk(tb testing.TB, db *store.DB, query string, gen func(emit func(...any))) {
	tb.Helper()
	ctx := context.Background()

	tx, err := db.BeginWrite(ctx)
	if err != nil {
		tb.Fatalf("begin: %v", err)
	}
	st, err := tx.PrepareContext(ctx, query)
	if err != nil {
		_ = tx.Rollback()
		tb.Fatalf("prepare: %v", err)
	}
	var failed error
	gen(func(args ...any) {
		if failed != nil {
			return
		}
		if _, err := st.ExecContext(ctx, args...); err != nil {
			failed = err
		}
	})
	_ = st.Close()
	if failed != nil {
		_ = tx.Rollback()
		tb.Fatalf("bulk insert: %v", failed)
	}
	if err := tx.Commit(); err != nil {
		tb.Fatalf("commit: %v", err)
	}
}

// seedText stores text for the first spec.TextFiles files: one function per
// line, calling a few others, with the names of the symbols in the fixture.
func seedText(tb testing.TB, db *store.DB, spec SyntheticSpec, paths []string, fileIDs map[string]int64) {
	tb.Helper()
	if spec.TextFiles <= 0 || spec.TextLines <= 0 {
		return
	}
	ctx := context.Background()
	for i := 0; i < min(spec.TextFiles, spec.Files); i++ {
		var b strings.Builder
		for line := 0; line < spec.TextLines; line++ {
			n := (i*spec.TextLines+line)*7%spec.Symbols + 1
			fmt.Fprintf(&b, "func sym%d() { x := sym%d(sym%d); return sym%d(x) }\n", n, n+1, n+2, (n*13)%spec.Symbols+1)
		}
		text := b.String()
		r, err := db.Writer().ExecContext(ctx, `INSERT INTO files_fts (path, content, expanded) VALUES (?,?,?)`, paths[i], text, text)
		if err != nil {
			tb.Fatalf("index text of %s: %v", paths[i], err)
		}
		rowid, err := r.LastInsertId()
		if err != nil {
			tb.Fatalf("fts rowid: %v", err)
		}
		if _, err := db.Writer().ExecContext(ctx, `INSERT INTO files_fts_map (fts_rowid, file_id) VALUES (?,?)`, rowid, fileIDs[paths[i]]); err != nil {
			tb.Fatalf("map text of %s: %v", paths[i], err)
		}
		z, n, sum := store.EncodeFileBlob(text)
		if _, err := db.Writer().ExecContext(ctx, `INSERT INTO file_blobs (file_id, zstd, raw_len, sha256) VALUES (?,?,?,?)`,
			fileIDs[paths[i]], z, n, sum); err != nil {
			tb.Fatalf("store text of %s: %v", paths[i], err)
		}
	}
}
