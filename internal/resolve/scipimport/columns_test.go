package scipimport

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	scippb "github.com/scip-code/scip/bindings/go/scip"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/scip"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

func units16(s string) int32 { return int32(len(utf16.Encode([]rune(s)))) }

// wideCase is one UTF-16 source file: callee and caller definitions and one
// reference to callee, from inside caller, on a line with non-ASCII text.
type wideCase struct {
	tool, path, lang      string
	lines                 []string
	calleeSym, calleeName string
	calleeLine            int32
	callerSym, callerName string
	callerLine, refLine   int32
	refNeedle             string
	// unset leaves the document's position encoding out.
	unset bool
}

var tsCase = wideCase{
	tool: "scip-typescript", path: "src/app.ts", lang: "typescript",
	lines: []string{
		"export function greet(s: string) { return s }",
		"export function run() {",
		"  const s = \"héllo wörld 🌍\"; greet(s)",
		"}",
	},
	calleeSym: "scip-typescript npm example 1.0.0 src/`app.ts`/greet().", calleeName: "greet", calleeLine: 0,
	callerSym: "scip-typescript npm example 1.0.0 src/`app.ts`/run().", callerName: "run", callerLine: 1,
	refLine: 2, refNeedle: "greet(s)",
}

var javaCase = wideCase{
	tool: "scip-java", path: "src/Main.java", lang: "java",
	lines: []string{
		"class Main {",
		"  static int add(int a) { return a; }",
		"  void use() { String s = \"ñandú\"; add(1); }",
		"}",
	},
	calleeSym: "semanticdb maven . . Main#add().", calleeName: "add", calleeLine: 1,
	callerSym: "semanticdb maven . . Main#use().", callerName: "use", callerLine: 2,
	refLine: 2, refNeedle: "add(1)",
}

func (c wideCase) text() string { return strings.Join(c.lines, "\n") + "\n" }

func (c wideCase) nameRange(line int32, name string) scippb.Range {
	l := c.lines[line]
	at := units16(l[:strings.Index(l, name)])
	return rng(line, at, line, at+units16(name))
}

// refCols is the reference's start column in UTF-16 units and in bytes.
func (c wideCase) refCols() (int32, int) {
	l := c.lines[c.refLine]
	b := strings.Index(l, c.refNeedle)
	return units16(l[:b]), b
}

func (c wideCase) doc() *scippb.Document {
	last := int32(len(c.lines) - 1)
	at, _ := c.refCols()
	enc := scippb.PositionEncoding_UTF16CodeUnitOffsetFromLineStart
	if c.unset {
		enc = scippb.PositionEncoding_UnspecifiedPositionEncoding
	}
	return &scippb.Document{
		RelativePath: c.path, Language: c.lang,
		PositionEncoding: enc,
		Symbols: []*scippb.SymbolInformation{
			{Symbol: c.calleeSym, Kind: scippb.SymbolInformation_Function, DisplayName: c.calleeName},
			{Symbol: c.callerSym, Kind: scippb.SymbolInformation_Function, DisplayName: c.callerName},
		},
		Occurrences: []*scippb.Occurrence{
			def(c.calleeSym, c.nameRange(c.calleeLine, c.calleeName),
				rng(c.calleeLine, 0, c.calleeLine, units16(c.lines[c.calleeLine]))),
			def(c.callerSym, c.nameRange(c.callerLine, c.callerName),
				rng(c.callerLine, 0, last, units16(c.lines[last]))),
			ref(c.calleeSym, rng(c.refLine, at, c.refLine, at+units16(c.calleeName))),
		},
	}
}

func (c wideCase) scipFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "index.scip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	writeMessage(t, f, 1, &scippb.Metadata{
		Version:     scippb.ProtocolVersion_UnspecifiedProtocolVersion,
		ProjectRoot: "file:///build/repo",
		ToolInfo:    &scippb.ToolInfo{Name: c.tool, Version: "v0.0.0"},
	})
	writeMessage(t, f, 2, c.doc())
	return path
}

// index commits a run holding the case's file, its two symbols and its text.
func (c wideCase) index(t *testing.T) (*registry.Registry, int64, map[string]int64) {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "auto", "cafe")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	fileID, err := w.AddFile(ctx, &model.File{Path: c.path, Language: c.lang, ContentHash: "h" + c.path})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, s := range []struct {
		name string
		line int32
	}{{c.calleeName, c.calleeLine}, {c.callerName, c.callerLine}} {
		sym := model.Symbol{
			FileID: fileID, Kind: model.KindFunction, Name: s.name, FQN: c.path + ":" + s.name,
			Range:      model.Range{Start: model.Position{Line: int(s.line) + 1}, End: model.Position{Line: int(s.line) + 1}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		}
		id, err := w.AddSymbol(ctx, &sym)
		if err != nil {
			t.Fatal(err)
		}
		ids[s.name] = id
	}
	if err := w.IndexFileText(ctx, fileID, c.path, c.text()); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return reg, run.ID, ids
}

// TestImportConvertsUTF16ColumnsFromTheStoredText: TypeScript and Java
// indexers count columns in UTF-16 units; the parser's references, which the
// CALLS join and the proof compare against, count bytes. On a line with
// non-ASCII text before the reference they differ, and the edge must carry
// the byte column.
func TestImportConvertsUTF16ColumnsFromTheStoredText(t *testing.T) {
	// scip-java and scip-dotnet leave the encoding out, and count as the others.
	unsetJava, unsetDotnet := javaCase, javaCase
	unsetJava.unset, unsetDotnet.unset = true, true
	unsetDotnet.tool = "scip-dotnet"
	for _, c := range []wideCase{tsCase, javaCase, unsetJava, unsetDotnet} {
		t.Run(fmt.Sprintf("%s unset=%v", c.tool, c.unset), func(t *testing.T) {
			reg, runID, ids := c.index(t)
			res, err := NewImporter(reg, runID, scip.Options{RepoRoot: "/build/repo"}).
				Import(context.Background(), c.scipFile(t))
			if err != nil {
				t.Fatal(err)
			}
			got := edgeAt(t, reg, runID, ids[c.callerName], ids[c.calleeName])
			u, b := c.refCols()
			if got.Evidence.Range.Start.Col != b {
				t.Errorf("evidence column %d, want byte column %d (UTF-16 column %d)\n%s",
					got.Evidence.Range.Start.Col, b, u, res.Summary())
			}
			if got.Confidence != model.ConfidenceExact {
				t.Errorf("edge is %q, want exact", got.Confidence)
			}
		})
	}
}

// TestImportReadsEachFileTextOnce: an import streams the index twice, and only
// the second pass keeps anything a column reaches (the first joins definitions
// by line). The text behind the conversion is read once per file, in the pass
// that uses it, and the report still says the document was converted.
func TestImportReadsEachFileTextOnce(t *testing.T) {
	c := tsCase
	reg, runID, ids := c.index(t)
	reads := map[string]int{}
	text := func(p string) (string, bool) {
		reads[p]++
		s, ok, err := reg.FileText(context.Background(), runID, p)
		return s, ok && err == nil
	}
	res, err := NewImporter(reg, runID, scip.Options{RepoRoot: "/build/repo", Text: text}).
		Import(context.Background(), c.scipFile(t))
	if err != nil {
		t.Fatal(err)
	}
	if reads[c.path] != 1 {
		t.Errorf("text of %s read %d times, want once", c.path, reads[c.path])
	}
	if _, b := c.refCols(); edgeAt(t, reg, runID, ids[c.callerName], ids[c.calleeName]).Evidence.Range.Start.Col != b {
		t.Errorf("evidence column is not the byte column %d", b)
	}
	if res.Ingest.ColumnsConverted != 1 || res.Ingest.ColumnsUnconverted != 0 {
		t.Errorf("report: %d converted, %d unconverted; want 1 and 0",
			res.Ingest.ColumnsConverted, res.Ingest.ColumnsUnconverted)
	}
}
