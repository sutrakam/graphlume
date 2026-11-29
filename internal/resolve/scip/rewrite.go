package scip

import (
	"bufio"
	"context"
	"fmt"
	"io"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

// Editor changes an index while Rewrite copies it.
type Editor struct {
	// Document may change d in place; returning false leaves it out.
	Document func(d *scippb.Document) bool
	// External may change an external symbol in place.
	External func(si *scippb.SymbolInformation)
}

// The Index fields of scip.proto.
const (
	indexFieldMetadata        protowire.Number = 1
	indexFieldDocuments       protowire.Number = 2
	indexFieldExternalSymbols protowire.Number = 3
)

// Rewrite copies the index read from r to w one message at a time, passing
// each document and external symbol through ed. Memory is bounded by the
// largest document, as in Ingest, and Ingest's limits apply: the index is
// read through the framing check that refuses an oversized message before
// it is allocated, and a parser panic on a malformed index is an error.
//
// On an error, w may already hold part of the index: a truncated stream
// that still parses as a shorter index. The caller writes to a temporary
// file and renames it over the original only when Rewrite returns nil.
func Rewrite(ctx context.Context, r io.Reader, w io.Writer, opts Options, ed Editor) (err error) {
	if opts.MaxBytes == 0 {
		opts.MaxBytes = DefaultMaxBytes
	}
	if opts.MaxMessageBytes <= 0 {
		opts.MaxMessageBytes = DefaultMaxMessageBytes
	}
	editing := false
	defer func() {
		if p := recover(); p != nil {
			if editing {
				panic(p)
			}
			err = fmt.Errorf("scip: malformed index: recovered from %v", p)
		}
	}()
	counted := &framingReader{r: r, max: opts.MaxBytes, maxMessage: opts.MaxMessageBytes}
	in := bufio.NewReaderSize(counted, 64<<10)
	out := bufio.NewWriterSize(w, 64<<10)
	var frame []byte
	write := func(field protowire.Number, m proto.Message) error {
		b, merr := proto.Marshal(m)
		if merr != nil {
			return merr
		}
		frame = protowire.AppendTag(frame[:0], field, protowire.BytesType)
		frame = protowire.AppendBytes(frame, b)
		_, werr := out.Write(frame)
		return werr
	}
	sawMetadata := false
	v := scippb.IndexVisitor{
		VisitMetadata: func(_ context.Context, m *scippb.Metadata) error {
			sawMetadata = true
			return write(indexFieldMetadata, m)
		},
		VisitDocument: func(_ context.Context, d *scippb.Document) error {
			if !sawMetadata {
				return ErrNoMetadata
			}
			if ed.Document != nil {
				editing = true
				keep := ed.Document(d)
				editing = false
				if !keep {
					return nil
				}
			}
			return write(indexFieldDocuments, d)
		},
		VisitExternalSymbol: func(_ context.Context, si *scippb.SymbolInformation) error {
			if ed.External != nil {
				editing = true
				ed.External(si)
				editing = false
			}
			return write(indexFieldExternalSymbols, si)
		},
	}
	if perr := v.ParseStreaming(ctx, in); perr != nil {
		return fmt.Errorf("scip: rewrite after %d byte(s): %w", counted.n, perr)
	}
	if !sawMetadata {
		return ErrNoMetadata
	}
	return out.Flush()
}
