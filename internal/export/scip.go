package export

import (
	"context"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/metrics"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// SCIP is the one format here that is not a graph. A SCIP index is a set of
// documents, each holding the definitions in one file and every place that file
// refers to another symbol, and a position is the whole of what an occurrence
// is. metrics.Graph carries keys and kinds, no file, no line, so the Exporter
// interface cannot express it. WriteSCIP takes the rows instead, and the
// registered exporter exists only so the format is advertised and so a caller
// that reaches it through the graph path gets a reason rather than silence.

// SCIPToolName is the indexer name written into the index metadata. It is not
// the name of any compiler tool: nothing in an export is compiler-proved, and a
// consumer that keys trust on the tool name must be able to tell.
const SCIPToolName = "graphlume-export"

// SCIPTierPrefix starts the documentation line that carries a fact's
// confidence tier. A SCIP symbol has no confidence field, so the tier travels
// as text in the one place every SCIP reader keeps: the documentation.
const SCIPTierPrefix = "graphlume confidence: "

// SCIPInput is the committed run's rows, already limited to what the caller
// decided to export (confidence floor, secret paths).
type SCIPInput struct {
	ToolVersion string
	Paths       map[int64]string // file id -> repo-relative path
	Symbols     []model.Symbol
	Edges       []model.Edge
}

// SCIPStats counts what the index holds and what it could not carry.
type SCIPStats struct {
	Documents     int
	Definitions   int
	References    int
	Relationships int
	Dropped       int // edges with an end that has no definition in the export
}

type scipExporter struct{}

func (scipExporter) Format() Format { return FormatSCIP }

func (scipExporter) Lossy() string {
	return "definition name ranges are approximated by the start of the definition, symbol identifiers are GraphLume's own (path, name and line), and every edge becomes a reference occurrence or an implementation relationship with its kind and confidence tier written as documentation; a SCIP reader treats all of it as claims by the exporting tool, not as compiler proof"
}

func (scipExporter) Write(context.Context, io.Writer, metrics.Graph) error {
	return fmt.Errorf("the scip format needs file positions, which a graph does not carry; use WriteSCIP")
}

func (scipExporter) Counts(g metrics.Graph) (int, int) { return g.Order(), len(g.Edges()) }

// SCIPSymbol is the symbol string for one definition. Path, name and start line
// are what GraphLume's schema calls unique (UNIQUE(run, fqn, file, start_line)),
// so two definitions never share a string.
func SCIPSymbol(path string, s model.Symbol) string {
	id := fmt.Sprintf("%s:%s@L%d", path, s.Name, s.Range.Start.Line)
	return "graphlume . . . `" + strings.ReplaceAll(id, "`", "``") + "`."
}

type scipDoc struct {
	path string
	lang string
	syms []*scippb.SymbolInformation
	occs []*scippb.Occurrence
	rels map[string]*scippb.SymbolInformation
}

// WriteSCIP writes in as a SCIP index, one document at a time.
func WriteSCIP(ctx context.Context, w io.Writer, in SCIPInput) (SCIPStats, error) {
	var st SCIPStats
	byID := make(map[int64]*model.Symbol, len(in.Symbols))
	sym := make(map[int64]string, len(in.Symbols))
	docs := map[string]*scipDoc{}
	docOf := func(path string) *scipDoc {
		d := docs[path]
		if d == nil {
			d = &scipDoc{path: path, rels: map[string]*scippb.SymbolInformation{}}
			docs[path] = d
		}
		return d
	}

	for i := range in.Symbols {
		s := &in.Symbols[i]
		path, ok := in.Paths[s.FileID]
		if !ok || s.Kind == model.KindFile || s.Range.Start.Line < 1 {
			continue
		}
		byID[s.ID] = s
		str := SCIPSymbol(path, *s)
		sym[s.ID] = str

		d := docOf(path)
		var docLines []string
		if s.Doc != "" {
			docLines = append(docLines, s.Doc)
		}
		docLines = append(docLines, SCIPTierPrefix+string(s.Confidence), "kind: "+string(s.Kind))
		info := &scippb.SymbolInformation{Symbol: str, DisplayName: s.Name, Documentation: docLines}
		if s.Signature != "" {
			info.SignatureDocumentation = &scippb.Signature{Text: s.Signature}
		}
		d.syms = append(d.syms, info)
		d.rels[str] = info

		def := &scippb.Occurrence{Symbol: str, SymbolRoles: int32(scippb.SymbolRole_Definition)}
		l, c := scipInt(s.Range.Start.Line-1), scipInt(max(s.Range.Start.Col, 0))
		nameEnd := scipInt(max(s.Range.Start.Col, 0) + len(s.Name))
		def.SetSourceRange(scippb.Range{
			Start: scippb.Position{Line: l, Character: c},
			End:   scippb.Position{Line: l, Character: nameEnd},
		})
		el, ec := scipInt(max(s.Range.End.Line-1, int(l))), scipInt(max(s.Range.End.Col, 0))
		if el == l && ec < nameEnd {
			ec = nameEnd
		}
		def.SetEnclosingSourceRange(scippb.Range{
			Start: scippb.Position{Line: l, Character: c},
			End:   scippb.Position{Line: el, Character: ec},
		})
		d.occs = append(d.occs, def)
		st.Definitions++
	}

	fileIDs := make(map[int64]bool)
	for i := range in.Symbols {
		if in.Symbols[i].Kind == model.KindFile {
			fileIDs[in.Symbols[i].ID] = true
		}
	}
	for _, e := range in.Edges {
		src, okSrc := symbolOrFile(byID, fileIDs, e.SrcID)
		dst, okDst := byID[e.DstID]
		if !okSrc || !okDst {
			st.Dropped++
			continue
		}
		dstStr := sym[dst.ID]
		if e.Kind == model.EdgeImplements && src != nil {
			info := docs[in.Paths[src.FileID]].rels[sym[src.ID]]
			info.Relationships = append(info.Relationships, &scippb.Relationship{
				Symbol: dstStr, IsImplementation: true,
			})
			st.Relationships++
			continue
		}
		path := e.Evidence.FilePath
		line := e.Evidence.Range.Start.Line
		col := max(e.Evidence.Range.Start.Col, 0)
		if src != nil {
			if path == "" {
				path = in.Paths[src.FileID]
			}
			if line < 1 {
				line = src.Range.Start.Line
			}
		}
		if path == "" || line < 1 {
			st.Dropped++
			continue
		}
		role := int32(scippb.SymbolRole_ReadAccess)
		if e.Kind == model.EdgeImports {
			role = int32(scippb.SymbolRole_Import)
		}
		occ := &scippb.Occurrence{
			Symbol:      dstStr,
			SymbolRoles: role,
			OverrideDocumentation: []string{
				"graphlume edge: " + strings.ToLower(string(e.Kind)),
				SCIPTierPrefix + string(e.Confidence),
			},
		}
		occ.SetSourceRange(scippb.Range{
			Start: scippb.Position{Line: scipInt(line - 1), Character: scipInt(col)},
			End:   scippb.Position{Line: scipInt(line - 1), Character: scipInt(col + max(len(dst.Name), 1))},
		})
		d := docOf(path)
		d.occs = append(d.occs, occ)
		st.References++
	}

	paths := make([]string, 0, len(docs))
	for p := range docs {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	if err := writeSCIPMessage(w, 1, &scippb.Metadata{
		Version:              scippb.ProtocolVersion_UnspecifiedProtocolVersion,
		ProjectRoot:          "file:///graphlume-export",
		ToolInfo:             &scippb.ToolInfo{Name: SCIPToolName, Version: in.ToolVersion},
		TextDocumentEncoding: scippb.TextEncoding_UTF8,
	}); err != nil {
		return st, err
	}
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return st, fmt.Errorf("writing scip documents: %w", err)
		}
		d := docs[p]
		sort.SliceStable(d.occs, func(i, j int) bool {
			a, _ := d.occs[i].SourceRange()
			b, _ := d.occs[j].SourceRange()
			if a.Start.Line != b.Start.Line {
				return a.Start.Line < b.Start.Line
			}
			return a.Start.Character < b.Start.Character
		})
		sort.SliceStable(d.syms, func(i, j int) bool { return d.syms[i].Symbol < d.syms[j].Symbol })
		doc := &scippb.Document{
			RelativePath:     p,
			PositionEncoding: scippb.PositionEncoding_UTF8CodeUnitOffsetFromLineStart,
			Symbols:          d.syms,
			Occurrences:      d.occs,
		}
		if err := writeSCIPMessage(w, 2, doc); err != nil {
			return st, err
		}
		st.Documents++
	}
	return st, nil
}

// symbolOrFile resolves an edge's source: a definition, or nil for a file-level
// source (an edge from outside every definition), which has no symbol string.
func symbolOrFile(byID map[int64]*model.Symbol, fileIDs map[int64]bool, id int64) (*model.Symbol, bool) {
	if s, ok := byID[id]; ok {
		return s, true
	}
	if fileIDs[id] {
		return nil, true
	}
	return nil, false
}

func writeSCIPMessage(w io.Writer, field protowire.Number, m proto.Message) error {
	body, err := proto.Marshal(m)
	if err != nil {
		return fmt.Errorf("encoding scip message: %w", err)
	}
	hdr := protowire.AppendTag(nil, field, protowire.BytesType)
	hdr = protowire.AppendVarint(hdr, uint64(len(body)))
	if _, err := w.Write(hdr); err != nil {
		return fmt.Errorf("writing scip: %w", err)
	}
	if _, err := w.Write(body); err != nil {
		return fmt.Errorf("writing scip: %w", err)
	}
	return nil
}

// scipInt is v as a SCIP position, which is 32-bit: a line or column past
// the int32 range is pinned to its end rather than wrapped to a negative
// position.
func scipInt(v int) int32 {
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	if v < math.MinInt32 {
		return math.MinInt32
	}
	return int32(v)
}
