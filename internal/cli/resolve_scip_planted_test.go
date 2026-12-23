package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/sutrakam/graphlume/internal/store"
)

// plantedProject is an indexed Python project whose main.py calls a.helper,
// never b.helper. Python and `--accuracy fast` keep every compiler pass out,
// so an exact edge can only come from an imported index.
func plantedProject(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	for name, src := range map[string]string{
		"a.py":    "def helper():\n    return 1\n",
		"b.py":    "def helper():\n    return 2\n",
		"main.py": "from a import helper\n\n\ndef run():\n    return helper()\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return root
}

// writePlantedSCIP writes a well-formed SCIP index that claims main.run calls
// b.helper: a binding the source does not make.
func writePlantedSCIP(t *testing.T, path string) {
	t.Helper()
	const (
		symRun    = "scip-python python repo 1.0 `main`/run()."
		symHelper = "scip-python python repo 1.0 `b`/helper()."
	)
	rng := func(sl, sc, el, ec int32) scippb.Range {
		return scippb.Range{
			Start: scippb.Position{Line: sl, Character: sc},
			End:   scippb.Position{Line: el, Character: ec},
		}
	}
	def := func(symbol string, name, body scippb.Range) *scippb.Occurrence {
		o := &scippb.Occurrence{Symbol: symbol, SymbolRoles: int32(scippb.SymbolRole_Definition)}
		o.SetSourceRange(name)
		o.SetEnclosingSourceRange(body)
		return o
	}
	call := &scippb.Occurrence{Symbol: symHelper, SymbolRoles: int32(scippb.SymbolRole_ReadAccess)}
	call.SetSourceRange(rng(4, 11, 4, 17))

	msgs := []struct {
		field protowire.Number
		m     proto.Message
	}{
		{1, &scippb.Metadata{
			ProjectRoot: "file:///build/repo",
			ToolInfo:    &scippb.ToolInfo{Name: "scip-python", Version: "0.6.6"},
		}},
		{2, &scippb.Document{
			RelativePath:     "b.py",
			Language:         "python",
			PositionEncoding: scippb.PositionEncoding_UTF8CodeUnitOffsetFromLineStart,
			Symbols: []*scippb.SymbolInformation{
				{Symbol: symHelper, Kind: scippb.SymbolInformation_Function, DisplayName: "helper"},
			},
			Occurrences: []*scippb.Occurrence{def(symHelper, rng(0, 4, 0, 10), rng(0, 0, 1, 12))},
		}},
		{2, &scippb.Document{
			RelativePath:     "main.py",
			Language:         "python",
			PositionEncoding: scippb.PositionEncoding_UTF8CodeUnitOffsetFromLineStart,
			Symbols: []*scippb.SymbolInformation{
				{Symbol: symRun, Kind: scippb.SymbolInformation_Function, DisplayName: "run"},
			},
			Occurrences: []*scippb.Occurrence{def(symRun, rng(3, 4, 3, 7), rng(3, 0, 4, 19)), call},
		}},
	}
	var buf []byte
	for _, x := range msgs {
		body, err := proto.Marshal(x.m)
		if err != nil {
			t.Fatal(err)
		}
		buf = protowire.AppendTag(buf, x.field, protowire.BytesType)
		buf = protowire.AppendVarint(buf, uint64(len(body)))
		buf = append(buf, body...)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
}

// exactEdges counts the edges the index claims a compiler proved.
func exactEdges(t *testing.T, root string) int {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM edges_v WHERE confidence = 'exact'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestResolveRefusesAPlantedSCIPIndex: an index.scip that arrives with the
// repository is a claim by whoever wrote the repository, not by a compiler
// GraphLume ran. resolve must name it, import nothing from it and leave no
// exact edge behind. Before, both locations were imported as compiler proof.
func TestResolveRefusesAPlantedSCIPIndex(t *testing.T) {
	parallelTest(t)
	for _, rel := range []string{"index.scip", filepath.Join(IndexDir, "index.scip")} {
		t.Run(rel, func(t *testing.T) {
			root := plantedProject(t)
			writePlantedSCIP(t, filepath.Join(root, rel))

			out, err := run(t, root, "resolve", "--accuracy", "fast")
			if err != nil {
				t.Fatalf("resolve: %v\n%s", err, out)
			}
			if n := exactEdges(t, root); n != 0 {
				t.Errorf("%d exact edge(s) after resolve with a planted %s, want 0\n%s", n, rel, out)
			}
			if !strings.Contains(out, "found but NOT imported") || !strings.Contains(out, "unverified") ||
				!strings.Contains(out, "index.scip") {
				t.Errorf("output does not say the index was found and refused as unverified:\n%s", out)
			}

			jsonOut, err := run(t, root, "--json", "resolve", "--accuracy", "fast")
			if err != nil {
				t.Fatalf("resolve --json: %v\n%s", err, jsonOut)
			}
			var report struct {
				SCIP struct {
					Found    bool   `json:"found"`
					Imported bool   `json:"imported"`
					Reason   string `json:"reason"`
					Path     string `json:"path"`
				} `json:"scip"`
			}
			if err := json.Unmarshal([]byte(jsonOut), &report); err != nil {
				t.Fatalf("resolve --json is not JSON: %v\n%s", err, jsonOut)
			}
			if !report.SCIP.Found || report.SCIP.Imported || report.SCIP.Reason != "unverified" ||
				!strings.HasSuffix(report.SCIP.Path, "index.scip") {
				t.Errorf("scip = %+v, want found, not imported, reason unverified", report.SCIP)
			}
			if n := exactEdges(t, root); n != 0 {
				t.Errorf("%d exact edge(s) after resolve --json, want 0", n)
			}
		})
	}
}

// TestSCIPImportOfANamedFileStillImports: naming the file is the user's own
// decision to trust it, so the explicit command imports the same index resolve
// refuses to pick up, and says that the index was taken as given.
func TestSCIPImportOfANamedFileStillImports(t *testing.T) {
	parallelTest(t)
	root := plantedProject(t)
	index := filepath.Join(root, "index.scip")
	writePlantedSCIP(t, index)
	if out, err := run(t, root, "resolve", "--accuracy", "fast"); err != nil {
		t.Fatalf("resolve: %v\n%s", err, out)
	}
	if n := exactEdges(t, root); n != 0 {
		t.Fatalf("%d exact edge(s) before the explicit import, want 0", n)
	}

	out, err := run(t, root, "scip", "import", index)
	if err != nil {
		t.Fatalf("scip import: %v\n%s", err, out)
	}
	if n := exactEdges(t, root); n == 0 {
		t.Errorf("scip import of a named file wrote no exact edge:\n%s", out)
	}
	if !strings.Contains(out, "not verified") {
		t.Errorf("scip import does not say the index was taken unverified:\n%s", out)
	}

	// A later resolve refuses the file again and keeps what was imported.
	if out, err := run(t, root, "resolve", "--accuracy", "fast"); err != nil {
		t.Fatalf("second resolve: %v\n%s", err, out)
	}
	if n := exactEdges(t, root); n == 0 {
		t.Error("resolve removed the exact edges an explicit import wrote")
	}
}

// TestResolveRefusesAStaleSCIPIndex: the index was true of the source when it
// was written (main.py imported b.helper) and the source has since changed to
// a.helper. Nothing in the file says which source it describes, so it is
// refused like any other index found in the repository.
func TestResolveRefusesAStaleSCIPIndex(t *testing.T) {
	parallelTest(t)
	root := plantedProject(t)
	mainPy := filepath.Join(root, "main.py")
	write := func(module string) {
		t.Helper()
		src := "from " + module + " import helper\n\n\ndef run():\n    return helper()\n"
		if err := os.WriteFile(mainPy, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := run(t, root, "index"); err != nil {
			t.Fatalf("index: %v\n%s", err, out)
		}
	}
	write("b")
	writePlantedSCIP(t, filepath.Join(root, "index.scip"))
	write("a")

	out, err := run(t, root, "resolve", "--accuracy", "fast")
	if err != nil {
		t.Fatalf("resolve: %v\n%s", err, out)
	}
	if n := exactEdges(t, root); n != 0 {
		t.Errorf("%d exact edge(s) from a stale index.scip, want 0\n%s", n, out)
	}
	if !strings.Contains(out, "found but NOT imported: unverified") {
		t.Errorf("output does not say the stale index was refused:\n%s", out)
	}
}
