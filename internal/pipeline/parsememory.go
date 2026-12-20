package pipeline

import (
	"context"
	"fmt"
	"sync/atomic"

	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ParseBytesPerSourceByte is the process memory one parse costs per byte of
// its source: the syntax tree, the parser's arenas and the extraction over
// them. MEASURED with gotreesitter v0.59.0, a 7.9 MB Go file of small
// functions took the Go heap to 1,090 MB while it parsed (138 bytes a byte);
// admissionWeight's note has 150 from v0.57.0. The larger is used.
const ParseBytesPerSourceByte = 150

// parseMemoryAllowance is the most memory one parse may take, in bytes, or 0
// for no bound. It is set while an explicit memory limit is in force
// (SetParseMemoryAllowance).
var parseMemoryAllowance atomic.Int64

// parseMemoryLimit is the whole-process limit parseMemoryAllowance was derived
// from, for the reason recorded on a file the allowance refused.
var parseMemoryLimit atomic.Int64

// SetParseMemoryAllowance bounds the memory of one parse under the process
// memory limit limit (an explicit --memory-limit, GRAPHLUME_MEMORY_LIMIT or
// GOMEMLIMIT), of which goHeap is the Go heap's share: a file whose parse
// would take more than what goHeap leaves past WorkerMemoryBase (and at least
// half of goHeap) is not parsed whole. 0 removes the bound.
//
// A soft limit cannot hold a parse to it: the tree of one file is live until
// the file is extracted, and a 10 MB file took over a gigabyte however hard
// the collector worked (CLI end-to-end IN-D3). The default limit does not set
// this: it is sized for speed, and a repository that raised
// index.max_file_bytes asked for its large files to be parsed.
func SetParseMemoryAllowance(limit, goHeap int64) {
	if limit <= 0 || goHeap <= 0 {
		parseMemoryAllowance.Store(0)
		parseMemoryLimit.Store(0)
		return
	}
	parseMemoryAllowance.Store(max(goHeap-WorkerMemoryBase, goHeap/2))
	parseMemoryLimit.Store(limit)
}

// ParseMemoryAllowance is the most memory one parse may take now, in bytes,
// or 0 for no bound.
func ParseMemoryAllowance() int64 { return parseMemoryAllowance.Load() }

// overParseMemory reports whether a file of size bytes would take more than
// the parse memory allowance, with the allowance.
func overParseMemory(size int64) (allowance int64, over bool) {
	allowance = parseMemoryAllowance.Load()
	return allowance, allowance > 0 && size > allowance/ParseBytesPerSourceByte
}

// markOverParseMemory records a file whose parse would take more memory than
// the memory limit leaves one parse: not parsed whole, its text kept for
// search, as markOversized records a file over the size limit. A C or C++ file
// is parsed in pieces each within the allowance; any other file has its
// definitions read by a line scan. The limit is a setting of the run, so the
// reason says the result can differ between runs and a later index reads the
// file again.
func markOverParseMemory(ctx context.Context, facts *FileFacts, src []byte, allowance int64, p parse.Parser) *parse.Result {
	size := facts.File.SizeBytes
	if size <= 0 {
		size = int64(len(src))
	}
	why := fmt.Sprintf("%d bytes, about %d MiB to parse, over the %d MiB one parse may take under the %d MiB memory limit (--memory-limit; %s)",
		size, size*ParseBytesPerSourceByte>>20, allowance>>20, parseMemoryLimit.Load()>>20, model.ParseNoteRunDependent)
	facts.File.ParseStatus = string(parse.StatusSkipped)
	facts.Content = src
	if res, n, ok := parse.ParsePieces(ctx, p, facts.File.Path, src, int(allowance/ParseBytesPerSourceByte)); ok {
		facts.File.ParseError = model.FormatParseError(model.ParseReasonOversized,
			fmt.Sprintf("%s: text is searchable and the file was parsed in %d pieces cut at top-level boundaries", why, n))
		facts.Symbols = res.Symbols
		facts.References = res.References
		facts.Imports = res.Imports
		return res
	}
	facts.File.ParseError = model.FormatParseError(model.ParseReasonOversized,
		why+": text is searchable and definitions are read by a line scan, not a parse")
	facts.Symbols = parse.ScanDefinitions(facts.File.Path, facts.File.Language, src)
	return &parse.Result{Symbols: facts.Symbols}
}
