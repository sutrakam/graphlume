package parsecache

import (
	"bytes"
	"crypto/sha256"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/internal/safefile"
	"github.com/sutrakam/graphlume/pkg/model"
)

const (
	// defaultPackMax is the size a pack grows to before the next is started.
	defaultPackMax int64 = 32 << 20

	// maxSection bounds one decoded result. A file's extraction is far
	// smaller than the largest file the indexer reads; anything past this is
	// not a result this cache wrote.
	maxSection = 64 << 20

	packExt = ".glpack"
)

// One encoder and one decoder serve every cache: EncodeAll and DecodeAll are
// safe for concurrent use.
var (
	sectionEncoder, _ = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest))
	sectionDecoder, _ = zstd.NewReader(nil, zstd.WithDecoderConcurrency(0),
		zstd.WithDecoderMaxMemory(maxSection))
)

// wireResult is parse.Result as a section stores it. Err is kept as its text:
// parse.Result.Err is diagnostic text for the file's record (files.parse_error)
// and is never matched by identity.
type wireResult struct {
	Language           string
	Status             parse.Status
	Symbols            []model.Symbol
	References         []parse.Reference
	Imports            []parse.Import
	Reason             model.ParseReason
	ErrorNodes         int
	MissingTokens      int
	FirstErrorLine     int
	ParsedBytes        int
	Qualifiers         int
	MacrosMasked       int
	BranchesBlanked    int
	ConstructsMasked   int
	RecoveredByShape   int
	RecoveredByBackend int
	ClockLimit         time.Duration
	HasErr             bool
	ErrText            string
}

func toWire(r *parse.Result) wireResult {
	w := wireResult{
		Language: r.Language, Status: r.Status, Symbols: r.Symbols,
		References: r.References, Imports: r.Imports, Reason: r.Reason,
		ErrorNodes: r.ErrorNodes, MissingTokens: r.MissingTokens,
		FirstErrorLine: r.FirstErrorLine, ParsedBytes: r.ParsedBytes,
		Qualifiers: r.Qualifiers, MacrosMasked: r.MacrosMasked,
		BranchesBlanked: r.BranchesBlanked, ConstructsMasked: r.ConstructsMasked,
		RecoveredByShape: r.RecoveredByShape, RecoveredByBackend: r.RecoveredByBackend,
		ClockLimit: r.ClockLimit,
	}
	if r.Err != nil {
		w.HasErr, w.ErrText = true, r.Err.Error()
	}
	return w
}

func (w wireResult) result() *parse.Result {
	r := &parse.Result{
		Language: w.Language, Status: w.Status, Symbols: w.Symbols,
		References: w.References, Imports: w.Imports, Reason: w.Reason,
		ErrorNodes: w.ErrorNodes, MissingTokens: w.MissingTokens,
		FirstErrorLine: w.FirstErrorLine, ParsedBytes: w.ParsedBytes,
		Qualifiers: w.Qualifiers, MacrosMasked: w.MacrosMasked,
		BranchesBlanked: w.BranchesBlanked, ConstructsMasked: w.ConstructsMasked,
		RecoveredByShape: w.RecoveredByShape, RecoveredByBackend: w.RecoveredByBackend,
		ClockLimit: w.ClockLimit,
	}
	if w.HasErr {
		r.Err = errors.New(w.ErrText)
	}
	return r
}

// encodeSection is one result as its section bytes and their SHA-256.
func encodeSection(r *parse.Result) ([]byte, [32]byte, error) {
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(toWire(r)); err != nil {
		return nil, [32]byte{}, fmt.Errorf("parse cache: encode: %w", err)
	}
	if buf.Len() > maxSection {
		return nil, [32]byte{}, fmt.Errorf("parse cache: result is %d bytes, over %d", buf.Len(), maxSection)
	}
	z := sectionEncoder.EncodeAll(buf.Bytes(), nil)
	return z, sha256.Sum256(z), nil
}

// decodeSection is encodeSection's inverse. Any mismatch is an error, which a
// reader treats as a miss.
func decodeSection(z []byte, sum [32]byte) (*parse.Result, error) {
	if sha256.Sum256(z) != sum {
		return nil, errors.New("parse cache: section hash mismatch")
	}
	raw, err := sectionDecoder.DecodeAll(z, nil)
	if err != nil {
		return nil, fmt.Errorf("parse cache: decompress: %w", err)
	}
	var w wireResult
	if err := gob.NewDecoder(bytes.NewReader(raw)).Decode(&w); err != nil {
		return nil, fmt.Errorf("parse cache: decode: %w", err)
	}
	return w.result(), nil
}

func packName(n int) string { return fmt.Sprintf("pack-%06d%s", n, packExt) }

// readSection reads length bytes at off from a pack. A short read (a pack cut
// shorter than the index says) is an error.
func readSection(dir string, e entry) ([]byte, error) {
	if e.Len <= 0 || e.Len > maxSection || e.Off < 0 {
		return nil, fmt.Errorf("parse cache: section range %d+%d out of bounds", e.Off, e.Len)
	}
	f, err := safefile.OpenNoFollow(filepath.Join(dir, packName(e.Pack)), os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, e.Len)
	if _, err := f.ReadAt(buf, e.Off); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("parse cache: %s is shorter than its index says", packName(e.Pack))
		}
		return nil, err
	}
	return buf, nil
}

// packAppender appends sections to the packs, keeping the pack it writes
// open and syncing it once, when it rolls over to the next or is closed,
// rather than once a section. The caller holds the cache's lock.
type packAppender struct {
	dir  string
	n    int
	max  int64
	f    *os.File
	size int64
}

// add appends z, starting the next pack when z would take this one past
// max, and returns where it landed.
func (a *packAppender) add(z []byte) (pack int, off int64, err error) {
	if a.f != nil && a.size > 0 && a.size+int64(len(z)) > a.max {
		if err := a.close(); err != nil {
			return 0, 0, err
		}
		a.n++
	}
	if a.f == nil {
		if err := a.open(); err != nil {
			return 0, 0, err
		}
		for a.size > 0 && a.size+int64(len(z)) > a.max {
			if err := a.close(); err != nil {
				return 0, 0, err
			}
			a.n++
			if err := a.open(); err != nil {
				return 0, 0, err
			}
		}
	}
	if _, err := a.f.Write(z); err != nil {
		return 0, 0, err
	}
	off = a.size
	a.size += int64(len(z))
	return a.n, off, nil
}

func (a *packAppender) open() error {
	f, err := safefile.OpenNoFollow(filepath.Join(a.dir, packName(a.n)), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close() // the first error is the one to report
		return err
	}
	a.f, a.size = f, fi.Size()
	return nil
}

// close syncs and closes the open pack, if any.
func (a *packAppender) close() error {
	if a.f == nil {
		return nil
	}
	f := a.f
	a.f = nil
	if err := safefile.Sync(f); err != nil {
		_ = f.Close() // the first error is the one to report
		return err
	}
	return f.Close()
}
