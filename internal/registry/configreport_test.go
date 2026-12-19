package registry

import (
	"context"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// stageConfig writes files declaring and reading configuration keys through
// the writer, then binds the reads as an index run does.
func stageConfig(t *testing.T, r *Registry, runID int64, decls map[string][]struct {
	name string
	line int
}, reads map[string][]ConfigUsage) {
	t.Helper()
	ctx := context.Background()
	w, err := r.NewWriter(ctx, runID)
	if err != nil {
		t.Fatalf("new writer: %v", err)
	}
	defer func() { _ = w.Close() }()
	for path, keys := range decls {
		fileID, err := w.AddFile(ctx, &model.File{Path: path, ContentHash: "h-" + path, ParseStatus: "ok"})
		if err != nil {
			t.Fatalf("add file: %v", err)
		}
		for _, k := range keys {
			if _, err := w.AddSymbol(ctx, &model.Symbol{
				Kind: model.KindConfiguration, Name: k.name, FQN: "config:" + k.name,
				FileID: fileID, Range: model.Range{Start: model.Position{Line: k.line}},
				Exported: true, Confidence: model.ConfidenceHigh, Source: model.SourceConfig,
			}); err != nil {
				t.Fatalf("add key: %v", err)
			}
		}
	}
	for path, us := range reads {
		fileID, err := w.AddFile(ctx, &model.File{Path: path, ContentHash: "h-" + path, ParseStatus: "ok"})
		if err != nil {
			t.Fatalf("add file: %v", err)
		}
		fn, err := w.AddSymbol(ctx, &model.Symbol{
			Kind: model.KindFunction, Name: "main", FQN: path + ":main", FileID: fileID,
			Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 100}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		})
		if err != nil {
			t.Fatalf("add func: %v", err)
		}
		for _, u := range us {
			u.SrcID = fn
			if err := w.AddConfigUsage(ctx, fileID, u); err != nil {
				t.Fatalf("add usage: %v", err)
			}
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if _, err := r.BindConfigUsages(ctx, runID); err != nil {
		t.Fatalf("bind: %v", err)
	}
}

type declSite = struct {
	name string
	line int
}

// TestConfigReportGroupsDeclarationsByKey: a key declared in several manifests
// is one key. The binder joins every read to the first declaration in
// repository order; the report used to keep only the LAST declaration's entry
// and so dropped those reads, printing "0 reader(s) ... declared and never
// read" for a key read in two languages (KAFKA_TOPIC, PRODUCT_CATALOG_SERVICE_ADDR
// in the client audit).
func TestConfigReportGroupsDeclarationsByKey(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	stageConfig(t, r, run.ID,
		map[string][]declSite{
			"a/compose.env":  {{"KAFKA_TOPIC", 3}},
			"k8s/deploy.env": {{"KAFKA_TOPIC", 7}},
			"z/values.env":   {{"KAFKA_TOPIC", 2}},
		},
		map[string][]ConfigUsage{
			"producer/producer.go": {{Key: "KAFKA_TOPIC", Mechanism: "env", Line: 22}},
			"consumer/main.kt":     {{Key: "KAFKA_TOPIC", Mechanism: "env", Line: 29}},
			"svc/app.py":           {{Key: "MISSING_KEY", Mechanism: "env", Line: 40}, {Key: "MISSING_KEY", Mechanism: "env", Line: 9}},
			"svc/other.py":         {{Key: "MISSING_KEY", Mechanism: "env", Line: 3}},
		})

	keys, err := r.ConfigReport(ctx, run.ID)
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	byName := map[string]ConfigKeyUsage{}
	for _, k := range keys {
		if _, dup := byName[k.Name]; dup {
			t.Fatalf("key %s listed twice: %+v", k.Name, keys)
		}
		byName[k.Name] = k
	}
	topic := byName["KAFKA_TOPIC"]
	if topic.Readers != 2 {
		t.Errorf("KAFKA_TOPIC readers = %d, want 2 (bound reads lost)", topic.Readers)
	}
	// The first read site rides with a declared key, so a listing can cite
	// where it is read and not only where it is declared.
	if topic.ReadPath != "consumer/main.kt" || topic.ReadLine != 29 {
		t.Errorf("KAFKA_TOPIC first read = %s:%d, want consumer/main.kt:29", topic.ReadPath, topic.ReadLine)
	}
	if len(topic.Declarations) != 3 || topic.FilePath != "a/compose.env" || topic.Line != 3 {
		t.Errorf("declarations = %+v, first %s:%d; want all three, first a/compose.env:3",
			topic.Declarations, topic.FilePath, topic.Line)
	}

	// An undeclared key's location is one real (path, line) pair: the first
	// read site, never the largest path joined to the largest line.
	missing := byName["MISSING_KEY"]
	if missing.Declared || missing.Readers != 3 {
		t.Fatalf("MISSING_KEY = %+v, want undeclared with 3 reads", missing)
	}
	if missing.ReadPath != "svc/app.py" || missing.ReadLine != 9 {
		t.Errorf("MISSING_KEY first read = %s:%d, want svc/app.py:9", missing.ReadPath, missing.ReadLine)
	}
	if missing.FilePath != "svc/app.py" || missing.Line != 9 {
		t.Errorf("MISSING_KEY site = %s:%d, want svc/app.py:9", missing.FilePath, missing.Line)
	}
	und, err := r.UndeclaredConfigReads(ctx, run.ID, 0)
	if err != nil {
		t.Fatalf("undeclared: %v", err)
	}
	if len(und) != 1 || und[0].FilePath != "svc/app.py" || und[0].Line != 9 {
		t.Errorf("undeclared = %+v, want MISSING_KEY at svc/app.py:9", und)
	}

	// The readers themselves, each with its site and enclosing symbol.
	readers, err := r.ConfigReaders(ctx, run.ID, "kafka_topic", 0)
	if err != nil {
		t.Fatalf("readers: %v", err)
	}
	if len(readers) != 2 || readers[0].FilePath != "consumer/main.kt" || readers[0].Line != 29 ||
		readers[1].FilePath != "producer/producer.go" || readers[0].Symbol != "main" || !readers[0].Bound {
		t.Errorf("readers = %+v", readers)
	}
}

// TestConfigReadConfidenceFollowsTheKeySpelling: a key written out at the read
// is high; one built from a field name or passed through a wrapper is medium,
// on the edge and in the reader list.
func TestConfigReadConfidenceFollowsTheKeySpelling(t *testing.T) {
	if got := ConfigReadConfidence("env"); got != model.ConfidenceHigh {
		t.Errorf("literal read: %s", got)
	}
	if got := ConfigReadConfidence("env-wrapper derived"); got != model.ConfidenceMedium {
		t.Errorf("derived read: %s", got)
	}
	if p, l := splitSite("a/b.go\x000000000042"); p != "a/b.go" || l != 42 {
		t.Errorf("splitSite = %s:%d", p, l)
	}
}
