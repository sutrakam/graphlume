package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/pkg/model"
)

// readSource reads a discovered file the way the incremental path does:
// inside the root by handle (a directory swapped for a link after the walk
// cannot redirect it), non-blocking (a FIFO swapped in cannot hang a worker),
// and capped at the walker's size limit (a file that grew cannot be buffered
// whole).
//
// On a refusal it fills facts.File as a skip and reports ok=false; the caller
// returns outcomeSkipped. Any other error is a read failure.
func (r *Runner) readSource(facts *FileFacts, rel string, limit int64) (src []byte, ok bool, err error) {
	src, _, err = security.ReadFileContained(r.walker.Root(), rel, security.WithMaxBytes(limit))
	switch {
	case err == nil:
		return src, true, nil
	case errors.Is(err, security.ErrTooLarge):
		facts.File.ParseStatus = string(parse.StatusSkipped)
		facts.File.ParseError = parse.TooLargeError(limit+1, limit)
		facts.File.ContentHash = ""
		return nil, false, nil
	case errors.Is(err, security.ErrOutsideRoot):
		facts.File.ParseStatus = string(parse.StatusSkipped)
		facts.File.ParseError = fs.SkipSymlinkEscape
		facts.File.ContentHash = ""
		return nil, false, nil
	case errors.Is(err, security.ErrNotRegular):
		facts.File.ParseStatus = string(parse.StatusSkipped)
		facts.File.ParseError = fs.SkipIrregular
		facts.File.ContentHash = ""
		return nil, false, nil
	default:
		return nil, false, err
	}
}

// ContentHash (the same as fs.HashBytes). It is taken once per read: the
// parse cache's key reuses the sum (withContentSum).
func contentSum(src []byte) ([32]byte, string) {
	sum := sha256.Sum256(src)
	return sum, hex.EncodeToString(sum[:])
}

// adoptReadHash makes the row's hash the hash of the bytes that were parsed.
// The walk hashed the file earlier; if it changed in between, the row would
// otherwise pair new symbols with an old hash and the next incremental pass
// would trust it as unchanged. The change is counted so the run can say so.
// It returns the sum, for the parse cache's key.
func (r *Runner) adoptReadHash(facts *FileFacts, src []byte) [32]byte {
	sum, hexSum := contentSum(src)
	if facts.File.ContentHash != "" && facts.File.ContentHash != hexSum {
		r.changedDuringIndex.Add(1)
	}
	facts.File.ContentHash = hexSum
	return sum
}

// decodeText is src as the parser should see it. A UTF-16 file (byte order
// mark) is transcoded to UTF-8 and the map back to the file's own bytes is
// returned; any other file is returned as it is with a nil map. The hash is
// always of the original bytes, taken before this is called.
func decodeText(src []byte) ([]byte, *parse.OffsetMap) {
	if text, m, ok := parse.DecodeUTF16(src); ok {
		return text, m
	}
	return src, nil
}

// markOversized records a text file over the size limit: not parsed whole, its
// text kept for search. A C or C++ file is parsed in pieces cut at top-level
// boundaries (parse.ParsePieces), so its definitions and calls are read; any
// other file, or one with no such cut, has its definitions read by a line scan
// (parse.ScanDefinitions). The same on the full and the incremental path, so a
// re-indexed file cannot differ from a full index.
//
// The size reported is the file's on disk (File.SizeBytes), which is what the
// limit was checked against: src may be the decoded text of a UTF-16 file,
// shorter than the file.
func markOversized(ctx context.Context, facts *FileFacts, src []byte, limit int64, p parse.Parser) *parse.Result {
	size := facts.File.SizeBytes
	if size <= 0 {
		size = int64(len(src))
	}
	facts.File.ParseStatus = string(parse.StatusSkipped)
	facts.Content = src
	if res, n, ok := parse.ParsePieces(ctx, p, facts.File.Path, src, int(limit)); ok {
		facts.File.ParseError = model.FormatParseError(model.ParseReasonOversized, fmt.Sprintf(
			"%d bytes, over the %d byte limit (index.max_file_bytes): text is searchable and the file was parsed in %d pieces cut at top-level boundaries",
			size, limit, n))
		facts.Symbols = res.Symbols
		facts.References = res.References
		facts.Imports = res.Imports
		return res
	}
	facts.File.ParseError = model.FormatParseError(model.ParseReasonOversized, fmt.Sprintf(
		"%d bytes, over the %d byte limit (index.max_file_bytes): text is searchable and definitions are read by a line scan, not a parse",
		size, limit))
	facts.Symbols = parse.ScanDefinitions(facts.File.Path, facts.File.Language, src)
	return &parse.Result{Symbols: facts.Symbols}
}
