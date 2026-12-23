package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// seedConfigKeyInThreeManifests declares KAFKA_TOPIC in three files and reads
// it from two languages, one read through a wrapper (derived).
func seedConfigKeyInThreeManifests(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	for i, path := range []string{"a/compose.env", "k8s/deploy.env", "z/values.env"} {
		fileID, _ := w.AddFile(ctx, &model.File{Path: path, ContentHash: "h" + path, ParseStatus: "ok"})
		_, _ = w.AddSymbol(ctx, &model.Symbol{
			FileID: fileID, Kind: model.KindConfiguration, Name: "KAFKA_TOPIC", FQN: "config:KAFKA_TOPIC",
			Range:    model.Range{Start: model.Position{Line: i + 2}, End: model.Position{Line: i + 2}},
			Exported: true, Confidence: model.ConfidenceHigh, Source: model.SourceConfig,
		})
	}
	read := func(path, lang, fn string, line int, mech string) {
		fileID, _ := w.AddFile(ctx, &model.File{Path: path, Language: lang, ContentHash: "h" + path, ParseStatus: "ok"})
		id, _ := w.AddSymbol(ctx, &model.Symbol{
			FileID: fileID, Kind: model.KindFunction, Name: fn, FQN: path + "." + fn,
			Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 60}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		})
		_ = w.AddConfigUsage(ctx, fileID, registry.ConfigUsage{Key: "KAFKA_TOPIC", Mechanism: mech, SrcID: id, Line: line})
	}
	read("producer/producer.go", "go", "main", 22, "env-wrapper derived")
	read("consumer/main.kt", "kotlin", "consume", 29, "env")
	_ = w.Flush(ctx)
	_ = w.Close()
	if _, err := reg.BindConfigUsages(ctx, runID); err != nil {
		panic(err)
	}
}

// TestConfigAnswerNamesEveryReader: a key declared in three manifests and read
// in two files answers with both readers (site, symbol, confidence) and the
// other declarations, never "0 reader(s) ... declared and never read".
func TestConfigAnswerNamesEveryReader(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedConfigKeyInThreeManifests)
	text, res := answer(t, sess, "config", map[string]any{"key": "KAFKA_TOPIC"})
	if res.IsError {
		t.Fatalf("config failed:\n%s", text)
	}
	for _, want := range []string{"2 reader(s)", "a/compose.env:2", "2 other place(s)",
		"consumer/main.kt", "producer/producer.go", "consume", "k8s/deploy.env"} {
		if !strings.Contains(text, want) {
			t.Errorf("config answer lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "never read") {
		t.Errorf("config answer says never read:\n%s", text)
	}
}

// TestExploreOnAConfigKeyListsItsReaders: the default profile has no config
// tool; explore on the key's name answers who reads it.
func TestExploreOnAConfigKeyListsItsReaders(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedConfigKeyInThreeManifests)
	text, res := answer(t, sess, "explore", map[string]any{"name": "KAFKA_TOPIC"})
	if res.IsError {
		t.Fatalf("explore failed:\n%s", text)
	}
	for _, want := range []string{"config_reader", "consumer/main.kt", "producer/producer.go", "reads KAFKA_TOPIC via env"} {
		if !strings.Contains(text, want) {
			t.Errorf("explore answer lacks %q:\n%s", want, text)
		}
	}
}

// seedOrdersAccess writes two statements on table orders inside two
// functions, one assembled at run time.
func seedOrdersAccess(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	add := func(path, fn string, a registry.TableAccess) {
		fileID, _ := w.AddFile(ctx, &model.File{Path: path, Language: "go", ContentHash: "h" + path, ParseStatus: "ok"})
		id, _ := w.AddSymbol(ctx, &model.Symbol{
			FileID: fileID, Kind: model.KindFunction, Name: fn, FQN: path + "." + fn,
			Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 40}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		})
		a.SrcID = id
		_ = w.AddTableAccess(ctx, fileID, a)
	}
	add("store/orders.go", "ListOrders", registry.TableAccess{Table: "orders", Access: "READ", Verb: "SELECT", Line: 12, Certain: true})
	add("store/write.go", "SaveOrder", registry.TableAccess{Table: "orders", Access: "WRITE", Verb: "INSERT", Line: 30, Certain: false})
	_ = w.Flush(ctx)
	_ = w.Close()
}

// TestTablesAnswerNamesTheAccessors: one table asked for by name lists the
// statements that touch it, with the symbol holding each, not only counts.
func TestTablesAnswerNamesTheAccessors(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedOrdersAccess)
	text, res := answer(t, sess, "tables", map[string]any{"table": "orders"})
	if res.IsError {
		t.Fatalf("tables failed:\n%s", text)
	}
	for _, want := range []string{"ListOrders", "store/orders.go", "SaveOrder", "read (SELECT) of orders", "assembled at run time"} {
		if !strings.Contains(text, want) {
			t.Errorf("tables answer lacks %q:\n%s", want, text)
		}
	}
}

// seedUndeclaredReads reads FLASK_ONLY through Flask's app.config and
// ENV_ONLY through the environment, neither declared anywhere indexed.
func seedUndeclaredReads(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	fileID, _ := w.AddFile(ctx, &model.File{Path: "app.py", Language: "python", ContentHash: "happ", ParseStatus: "ok"})
	id, _ := w.AddSymbol(ctx, &model.Symbol{
		FileID: fileID, Kind: model.KindFunction, Name: "create", FQN: "app.py.create",
		Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 60}},
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
	})
	_ = w.AddConfigUsage(ctx, fileID, registry.ConfigUsage{Key: "FLASK_ONLY", Mechanism: "flask-config", SrcID: id, Line: 30})
	_ = w.AddConfigUsage(ctx, fileID, registry.ConfigUsage{Key: "ENV_ONLY", Mechanism: "env", SrcID: id, Line: 31})
	_ = w.Flush(ctx)
	_ = w.Close()
	if _, err := reg.BindConfigUsages(ctx, runID); err != nil {
		panic(err)
	}
}

// A key only the application's own code sets (Flask config) and whose
// setting the scan did not see is not claimed "not declared anywhere"; a key
// read from the environment with no declaration still is.
func TestConfigAbsenceClaimOnlyWhereTheIndexWouldSeeTheDeclaration(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedUndeclaredReads)
	text, _ := answer(t, sess, "config", map[string]any{"key": "FLASK_ONLY"})
	if strings.Contains(text, "not declared anywhere") || strings.Contains(text, "READ BUT NOT DECLARED") {
		t.Errorf("a Flask config read is claimed undeclared:\n%s", text)
	}
	if !strings.Contains(text, "SET IN CODE") {
		t.Errorf("the Flask config answer does not say the key is set in code:\n%s", text)
	}
	text, _ = answer(t, sess, "config", map[string]any{"key": "ENV_ONLY"})
	if !strings.Contains(text, "not declared anywhere") || !strings.Contains(text, "READ BUT NOT DECLARED") {
		t.Errorf("an environment read with no declaration lost its absence claim:\n%s", text)
	}
}
