package scip

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"
)

func TestRewriteEditsDocumentsAndKeepsTheRest(t *testing.T) {
	idx := &scippb.Index{
		Metadata: &scippb.Metadata{ProjectRoot: "file:///repo", ToolInfo: &scippb.ToolInfo{Name: "scip-typescript", Version: "0.3.14"}},
		Documents: []*scippb.Document{
			{RelativePath: "a.ts", Language: "typescript"},
			{RelativePath: "drop.ts", Language: "typescript"},
			{RelativePath: "b.ts", Language: "typescript"},
		},
		ExternalSymbols: []*scippb.SymbolInformation{{Symbol: "npm ext 1.0.0 `x.ts`/y."}},
	}
	raw, err := proto.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err = Rewrite(context.Background(), bytes.NewReader(raw), &out, Options{}, Editor{
		Document: func(d *scippb.Document) bool {
			if d.GetRelativePath() == "drop.ts" {
				return false
			}
			d.RelativePath = "src/" + d.GetRelativePath()
			return true
		},
		External: func(si *scippb.SymbolInformation) { si.Symbol += "z." },
	})
	if err != nil {
		t.Fatal(err)
	}
	var got scippb.Index
	if err := proto.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.GetMetadata().GetToolInfo().GetName() != "scip-typescript" {
		t.Errorf("metadata %v", got.GetMetadata())
	}
	var paths []string
	for _, d := range got.GetDocuments() {
		paths = append(paths, d.GetRelativePath())
	}
	if len(paths) != 2 || paths[0] != "src/a.ts" || paths[1] != "src/b.ts" {
		t.Errorf("documents %v, want [src/a.ts src/b.ts]", paths)
	}
	if es := got.GetExternalSymbols(); len(es) != 1 || es[0].GetSymbol() != "npm ext 1.0.0 `x.ts`/y.z." {
		t.Errorf("external symbols %v", es)
	}
}

func TestRewriteRefusesAnIndexWithoutMetadata(t *testing.T) {
	raw, err := proto.Marshal(&scippb.Index{Documents: []*scippb.Document{{RelativePath: "a.ts"}}})
	if err != nil {
		t.Fatal(err)
	}
	err = Rewrite(context.Background(), bytes.NewReader(raw), &bytes.Buffer{}, Options{}, Editor{})
	if !errors.Is(err, ErrNoMetadata) {
		t.Fatalf("err = %v, want ErrNoMetadata", err)
	}
}

func TestRewriteRefusesAnOversizedMessage(t *testing.T) {
	raw, err := proto.Marshal(&scippb.Index{Metadata: &scippb.Metadata{ProjectRoot: "file:///a/very/long/project/root/path"}})
	if err != nil {
		t.Fatal(err)
	}
	err = Rewrite(context.Background(), bytes.NewReader(raw), &bytes.Buffer{}, Options{MaxMessageBytes: 16}, Editor{})
	if err == nil || !strings.Contains(err.Error(), "over the 16 byte limit") {
		t.Fatalf("err = %v; want the framing check's refusal of a message over the 16 byte limit", err)
	}
}
