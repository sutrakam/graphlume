package scip

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// checkModelRange reports a range no source text can have: a line before the
// first, a negative column, or an end before its start.
func checkModelRange(r model.Range) error {
	if r.Start.Line < 1 || r.End.Line < 1 {
		return fmt.Errorf("line %d..%d before line 1", r.Start.Line, r.End.Line)
	}
	if r.Start.Col < 0 || r.End.Col < 0 {
		return fmt.Errorf("negative column %d..%d", r.Start.Col, r.End.Col)
	}
	if r.End.Line < r.Start.Line || r.End.Line == r.Start.Line && r.End.Col < r.Start.Col {
		return fmt.Errorf("end %d:%d before start %d:%d", r.End.Line, r.End.Col, r.Start.Line, r.Start.Col)
	}
	return nil
}

// utf16Doc is a document whose columns count UTF-16 units over a line holding
// non-ASCII text, so the column conversion runs on it.
func utf16Doc() *scippb.Document {
	d := serviceDoc()
	d.PositionEncoding = scippb.PositionEncoding_UTF16CodeUnitOffsetFromLineStart
	d.Occurrences = append(d.Occurrences,
		ref(symUpdateStatus, rng(2, 3, 2, 9), scippb.SymbolRole_ReadAccess),
		ref(symUpdateStatus, rng(2, math.MaxInt32-1, 2, math.MaxInt32), scippb.SymbolRole_ReadAccess),
		ref(symUpdateStatus, rng(math.MaxInt32, 0, math.MaxInt32, 1), scippb.SymbolRole_ReadAccess),
		ref("local 1", rng(15, 1, 15, 2), scippb.SymbolRole_ReadAccess),
	)
	return d
}

// FuzzIngestRanges ingests arbitrary bytes as a SCIP index with every option
// that changes what is emitted turned on (sites kept, the indexed text
// supplied so UTF-16 and UTF-32 columns are converted), and checks every
// position that comes out: a symbol's range (the file anchor has none), a
// relation's evidence and a site point at a line from 1 and a column from 0,
// and no range ends before it starts.
func FuzzIngestRanges(f *testing.F) {
	const text = "package svc\n\n// héllo wörld 🎉 ok\r\nfunc (s *Service) updateStatus() {}\n"
	f.Add(indexBytes(f, metadata("file:///build/repo"), serviceDoc()), text)
	f.Add(indexBytes(f, metadata(""), handlerDoc(), ghostDoc()), "")
	f.Add(indexBytes(f, metadata("file:///build/repo"), utf16Doc()), text)
	f.Add(indexBytes(f, metadata("file:///build/repo"), utf16Doc()), "a\rb\n🎉🎉🎉\n")
	f.Add([]byte{}, "")
	f.Add([]byte{0x0a, 0x00}, "x")

	f.Fuzz(func(t *testing.T, data []byte, text string) {
		facts, _, err := Collect(context.Background(), bytes.NewReader(data), Options{
			RepoRoot:        "/build/repo",
			MaxBytes:        1 << 20,
			MaxMessageBytes: 1 << 20,
			KeepSites:       true,
			Text:            func(string) (string, bool) { return text, true },
		})
		if err != nil {
			return
		}
		for i := range facts {
			ff := &facts[i]
			for _, s := range ff.Symbols {
				if s.Kind == model.KindFile && s.Range == (model.Range{}) {
					continue // the file-scope anchor has no range
				}
				if err := checkModelRange(s.Range); err != nil {
					t.Fatalf("%s: symbol %q: %v", ff.Path, s.FQN, err)
				}
			}
			for _, r := range ff.Relations {
				if err := checkModelRange(r.Evidence.Range); err != nil {
					t.Fatalf("%s: relation %s -> %s: %v", ff.Path, r.SrcFQN, r.DstFQN, err)
				}
			}
			for _, s := range ff.Sites {
				if s.Line < 1 || s.Col < 0 || s.Len < 0 {
					t.Fatalf("%s: site %q at line %d column %d length %d", ff.Path, s.DstFQN, s.Line, s.Col, s.Len)
				}
			}
			edges, _, err := ff.Edges(nil)
			if err != nil {
				t.Fatalf("%s: Edges: %v", ff.Path, err)
			}
			for _, e := range edges {
				if err := checkModelRange(e.Evidence.Range); err != nil {
					t.Fatalf("%s: edge evidence: %v", ff.Path, err)
				}
			}
		}
	})
}
