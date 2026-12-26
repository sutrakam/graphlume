// Package pipeline wires discovery and parsing into an indexing run.
//
// It deliberately does not know how facts are stored. The Sink interface below
// is the whole contract with the persistence layer, which keeps this package
// testable without a database and lets the registry evolve independently.
//
// Naming note: this is the source-indexing pipeline. internal/indexer is a
// different thing — orchestration of external compiler-backed SCIP indexers.
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/analyze"
	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/analyze/infra"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/langdetect"
	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/pkg/model"
)

// FileFacts is everything one file contributed to the index.
type FileFacts struct {
	File model.File
	// Marked is true when the repository's .gitattributes says the file is
	// generated or vendored (linguist-generated, linguist-vendored).
	Marked     bool
	Symbols    []model.Symbol
	References []parse.Reference
	Imports    []parse.Import

	// Analysis is the API and database facts this file contributed: endpoint
	// and table nodes, the routes they expose, and the tables the file's code
	// reads or writes. Empty for the overwhelming majority of files, which
	// declare no routes and run no queries.
	Analysis analyze.Result

	// Calls are the outbound HTTP requests this file makes.
	//
	// Extracted here rather than inside analyze.File because they are not
	// resolvable facts about this file: a call names an endpoint some OTHER
	// file declares, so it is staged and bound in a second pass. Keeping it
	// beside Analysis rather than inside it keeps that difference visible at
	// the point a reader asks why one is written immediately and the other is
	// not. See migration 0001.
	Calls []api.Call

	// Infra is what a DEPLOYMENT MANIFEST declared: the services this file says
	// exist, the ports they open, the configuration key names they set, and the
	// documents inside it that could not be read.
	//
	// Kept beside Analysis rather than inside it because the two answer opposite
	// questions. analyze.Result is what this file's SOURCE does; this is what
	// the code RUNS AS, and it is produced from a file that usually has no
	// grammar at all. Nothing here holds a configuration value — see
	// internal/analyze/infra's package comment.
	Infra infra.File
	// HasInfra distinguishes "this file is a manifest that declared nothing"
	// from "this file is not a manifest". Only the first is worth a row.
	HasInfra bool

	// Content is retained only for search indexing. It is not persisted as
	// source; the registry stores an FTS row and line ranges, never a copy of
	// the repository.
	Content []byte

	// ClockLimit is the wall-clock allowance that stopped the file's parse,
	// zero when the clock did not stop it (parse.Result.ClockLimit). The
	// writer counts such stops per content; see registry.ClockStop.
	ClockLimit time.Duration

	// searchText is Content made ready for the search index by
	// RegistrySink.PrepareFile, or nil when it was not prepared.
	searchText *searchText
}

// Sink receives facts as they are produced.
//
// Implementations must be safe for concurrent use: the pipeline parses across
// many goroutines and writes as results arrive, rather than buffering an entire
// repository in memory.
type Sink interface {
	// WriteFile persists one file's facts. Returning an error aborts the run,
	// so implementations should only fail on genuine persistence problems —
	// a file that failed to parse is normal data, not an error.
	WriteFile(ctx context.Context, facts FileFacts) error
}

// CompletenessRecorder is an optional capability of a Sink: one that persists
// into a durable run can be told, once, how much of what was discovered the run
// actually covered.
//
// Optional rather than part of Sink because most sinks are test doubles with
// nothing to record it on, and widening the one interface the pipeline's
// persistence contract consists of would make every one of them implement a
// method it has no use for (docs/development.md §3, ISP).
//
// The Runner calls it exactly once, after the worker pool is joined and the
// counters are final. A sink that returns an error here fails the run: a
// shortfall the sink refused to record is a shortfall nobody will ever see.
type CompletenessRecorder interface {
	RecordCompleteness(ctx context.Context, r Reconciliation) error
}

// FilePreparer is an optional capability of a Sink: work on a file that needs
// nothing from the store, done before the file reaches WriteFile.
//
// The Runner calls PrepareFile in the parse worker that parsed the file, so
// it runs on many files at once and in parallel with the writer, which writes
// one file at a time and so bounds how fast a run can go. PrepareFile must be
// safe for concurrent use, must not touch the store, and must leave WriteFile
// writing exactly what it would have written for the unprepared file: a file
// can reach WriteFile without it (a Sink called some other way).
type FilePreparer interface {
	PrepareFile(facts *FileFacts)
}

// BatchSink is an optional capability of a Sink: it can write several files
// together, more cheaply than one at a time.
//
// WriteFiles writes files in order and must leave exactly what WriteFile
// would, called for each in turn: the same rows, the same ids, the same
// counts, and a file that cannot be persisted recorded as WriteFile records
// it. It returns how many files it wrote; when it returns an error, files[n]
// is the one that failed (as WriteFile's error would have been) and none
// after it was written.
//
// The Runner's writer hands it the files that are parsed and next in dispatch
// order, at most writeBatchFiles of them: several when the writer has fallen
// behind the workers, which is when the cost per file matters.
type BatchSink interface {
	WriteFiles(ctx context.Context, files []FileFacts) (int, error)
}

// SinkFunc adapts a function to Sink.
type SinkFunc func(ctx context.Context, facts FileFacts) error

func (f SinkFunc) WriteFile(ctx context.Context, facts FileFacts) error { return f(ctx, facts) }

// Stats summarises a run. Every number is counted, never estimated.
type Stats struct {
	FilesDiscovered int64
	// FilesIndexed counts files a syntax tree was built for: read cleanly,
	// read with syntax errors, or stopped early. FilesSkipped counts files no
	// tree was attempted for, which includes the text-only files (searchable,
	// no symbols) and the files over the size limit. The breakdown of both is
	// read back from the index: registry.ParseSummary.
	FilesIndexed  int64
	FilesSkipped  int64
	ParseFailures int64
	Symbols       int64
	References    int64
	Imports       int64
	// FilesChangedDuringIndex counts files edited between discovery and
	// parse. Each row carries the hash of what was parsed, so the next
	// incremental pass sees a later edit; a non-zero count only says the
	// build raced the editor.
	FilesChangedDuringIndex int64
	// FilesFromCache counts files whose parse result came from the parse
	// cache (Options.ParseCache) instead of a parse. They are counted in
	// FilesIndexed and FilesSkipped as a parsed file would be.
	FilesFromCache int64
	// ParseChunks counts the chunks of ParseChunkBytes of source the run
	// parsed in, and MaxChunkBytes is the source size of the largest.
	ParseChunks   int64
	MaxChunkBytes int64

	// Reconciliation proves the run covered everything it discovered, which is
	// a separate guarantee from the registry's atomic swap proving it was
	// published all-or-nothing. See reconcile.go.
	//
	// Callers that publish a run should persist Reconciliation.State and
	// surface Reconciliation.Warning() when it is non-empty.
	Reconciliation Reconciliation
}

// DefaultInFlightBytes caps the source bytes being parsed simultaneously.
//
// 32 MiB of source, not of memory. Tree-sitter trees are one to two orders of
// magnitude larger than their input, so this admits roughly a gigabyte of peak
// parse state — enough to keep every core busy on ordinary code, low enough
// that a directory of generated files cannot exhaust the machine.
//
// Chosen from measurement rather than taste: see the table in budget.go.
//
// It governs ADMISSION, not peak memory. Varying it eightfold moved peak RSS
// on spring-boot by less than run-to-run noise; see Options.MaxInFlightBytes
// for the numbers and DefaultDrainThreshold for the knob that does move it.
const DefaultInFlightBytes int64 = 32 << 20

// Default parse concurrency.
//
// The worker count is sized for memory first and CPU second. Measured on a
// 10,920-file tree:
//
//	workers   peak heap   elapsed
//	      2     1,293 MB       58s
//	      4     1,595 MB       54s
//	      8     2,502 MB       54s
//	     10     6,531 MB       44s
//
// Tree-sitter's GLR parser allocates large node arenas per file, so every
// additional worker adds to peak memory, while throughput flattens early
// because parsing is bound by memory bandwidth more than by CPU. On a corpus
// of small files the picture is gentler (docs/performance.md, "Parallelism and
// peak memory": about 40 MB of peak RSS per extra worker, and throughput still
// rising at 10), which is why the default grows with the machine instead of
// staying at one number.
const (
	// WorkersFloor is the fewest default workers on a machine with at least
	// that many CPUs: near-peak throughput on every tree measured.
	WorkersFloor = 4

	// WorkersCeiling is the most default workers, however many CPUs there
	// are. Past it the measured gain is small and the memory is not.
	WorkersCeiling = 8

	// WorkerMemoryBase is the memory a run needs before any worker is
	// counted: one worker on the 5,000-file corpus peaks at 255 MB, almost
	// all of it the graph being written and the walker's file list.
	WorkerMemoryBase int64 = 256 << 20

	// WorkerMemoryBudget is the memory set aside for each worker. Measured
	// small-file growth is about 40 MB per worker; 64 MiB leaves room for
	// the larger files a real repository mixes in, so that the soft memory
	// limit is met rather than merely aimed at.
	WorkerMemoryBudget int64 = 64 << 20
)

// DefaultWorkers is the parse concurrency a run uses when Options.Workers is
// not set, for this machine's CPUs and the given soft memory limit (see
// WorkersFor). A limit of zero or less reads the runtime's current one.
func DefaultWorkers(memoryLimit int64) int {
	if memoryLimit <= 0 {
		memoryLimit = debug.SetMemoryLimit(-1) // reads without changing it
	}
	return WorkersFor(runtime.NumCPU(), memoryLimit)
}

// WorkersFor sizes parse concurrency for cpus CPUs under a soft memory limit
// of memoryLimit bytes:
//
//	by CPU:    half the CPUs, at least WorkersFloor (or cpus, when fewer) and
//	           at most WorkersCeiling
//	by memory: (memoryLimit - WorkerMemoryBase) / WorkerMemoryBudget, at
//	           least 1
//
// and takes the smaller. A limit of zero or less, or math.MaxInt64 (the
// runtime's "no limit"), leaves only the CPU bound. At the default 768 MiB
// limit the memory bound is 8, so the CPU bound decides up to 16 CPUs.
func WorkersFor(cpus int, memoryLimit int64) int {
	if cpus < 1 {
		cpus = 1
	}
	n := cpus / 2
	if n < WorkersFloor {
		n = min(WorkersFloor, cpus)
	}
	n = min(n, WorkersCeiling)

	if memoryLimit > 0 && memoryLimit < math.MaxInt64 {
		byMemory := int((memoryLimit - WorkerMemoryBase) / WorkerMemoryBudget)
		n = min(n, max(byMemory, 1))
	}
	return n
}

// DefaultDrainThreshold is the heap size above which the pipeline starts
// returning pooled parser memory.
//
// This is the knob that actually bounds indexing's peak memory. It was 1 GiB,
// on the reasoning that a gigabyte is "comfortably above what an ordinary
// repository ever reaches" — and real repositories disproved that. Indexing
// three of them, best of three runs each:
//
//	repository            files    1 GiB      256 MiB
//	prometheus (Go)       1,262    837 MB     632 MB   -24%, +3.7% time
//	nest (TypeScript)     2,297    839 MB     502 MB   -40%, +11% time
//	spring-boot (Java)   11,851  1,279 MB     744 MB   -42%, +5.4% time
//
// A 1,262-file Go repository reaching 837 MB is not an extreme case, it is a
// small one. At 1 GiB the pool effectively never drained on any of the three,
// so the threshold was not a safety valve, it was the peak.
//
// 256 MiB buys a quarter to nearly half the memory back for single-digit to
// low-double-digit percent of the time. Peak memory is what decides whether
// indexing survives a 2 GB CI container or a laptop already running an IDE;
// a few percent of wall clock on a command that runs in seconds is not.
const DefaultDrainThreshold int64 = 256 << 20

// LargeFileDrainThreshold is the file size (256 KiB) above which a worker checks
// for pool draining immediately after parsing, so that large generated files do not
// pin hundreds of megabytes in parser arena pools until the next DrainInterval.
const LargeFileDrainThreshold int64 = 256 * 1024

// Options configures a run.
type Options struct {
	// Workers bounds parse concurrency. Zero means DefaultWorkers(MemoryLimit).
	Workers int

	// MemoryLimit is the soft memory limit the run is sized for, in bytes,
	// when Workers is zero. Zero reads the runtime's current limit.
	MemoryLimit int64

	// MaxInFlightBytes bounds the source bytes parsed simultaneously.
	// Defaults to DefaultInFlightBytes.
	//
	// It bounds admission, NOT peak memory.
	// Measured on spring-boot, best of two runs at each setting:
	// 4 MiB -> 1,347 MB, 8 MiB -> 1,305 MB, 16 MiB -> 1,377 MB,
	// 32 MiB -> 1,350 MB. An eightfold change in the budget moved peak RSS by
	// less than its own run-to-run noise, because what dominates is pooled
	// parser arenas that outlive any single file. DrainThresholdBytes is the
	// control that moves peak memory; this one keeps a single enormous file
	// from being admitted alongside everything else.
	MaxInFlightBytes int64

	// DrainThresholdBytes is the heap size above which pooled parser memory is
	// released mid-run. Defaults to DefaultDrainThreshold.
	DrainThresholdBytes int64

	// Parsers resolves a file to its parser. Defaults to parse.NewRegistry().
	Parsers parse.Registry

	// ParseCache, when set, is asked for a file's result before it is
	// parsed, and keeps what a parse yields. Nil parses every file.
	ParseCache ParseCache

	// OnProgress, when set, is called as files complete. It must be cheap and
	// safe for concurrent use.
	OnProgress func(done, total int64)

	// OnDiscovered, when set, is called once discovery has finished and
	// before any file is parsed, with the number of files found and their
	// total size in bytes. The caller may use it to tune the process for the
	// size of the run (the soft memory limit does).
	OnDiscovered func(files int, sourceBytes int64)

	// Streaming dispatches files to the workers as discovery finds them
	// instead of collecting the whole tree first. The collected list costs
	// about 237 bytes a file (measured at 100,000 files by
	// TestWalkStreamHoldsLessThanWalk: 23.7 MB held, against a 0.2 MB peak
	// streaming), so a million-file monorepo holds about 240 MB before the
	// first parse; streaming holds only what is in flight. The trade: the total is unknown until the walk ends, so
	// OnProgress receives total 0 and OnDiscovered is not called, and files
	// are dispatched in discovery order rather than path order. The index is
	// the same either way: the registry digest is computed over content in an
	// explicit order and excludes row ids (TestIndexIsDeterministic).
	Streaming bool
}

// StreamingThreshold is the previous run's file count above which
// `graphlume index` streams discovery (see Options.Streaming).
const StreamingThreshold = 200_000

// Runner executes indexing runs.
type Runner struct {
	walker  *fs.Walker
	parsers parse.Registry
	// cached is the parse cache's wrapper of parsers; nil without a cache.
	cached  *cachedParsers
	workers int
	budget  *memBudget
	// drainThreshold is the heap size above which pooled parser memory is
	// released. See maybeDrain.
	drainThreshold int64
	lastDrainCheck atomic.Int64
	onProg         func(done, total int64)
	onDiscovered   func(files int, sourceBytes int64)
	streaming      bool
	// changedDuringIndex counts files whose bytes at read time hashed
	// differently from the walk's hash: edited while the build ran.
	changedDuringIndex atomic.Int64
}

// NewRunner builds a Runner over an existing walker.
func NewRunner(walker *fs.Walker, opts Options) *Runner {
	r := &Runner{
		walker:       walker,
		parsers:      opts.Parsers,
		workers:      opts.Workers,
		onProg:       opts.OnProgress,
		onDiscovered: opts.OnDiscovered,
		streaming:    opts.Streaming,
	}
	if r.parsers == nil {
		// The walker's limit, so discovery and parsing agree on what "too
		// large" means.
		r.parsers = parse.NewRegistry(parse.WithMaxSourceBytes(int(walker.MaxFileSize())))
	}
	r.parsers, r.cached = withParseCache(r.parsers, opts.ParseCache)
	if r.workers <= 0 {
		r.workers = DefaultWorkers(opts.MemoryLimit)
	}
	r.budget = newMemBudget(opts.MaxInFlightBytes)
	r.drainThreshold = opts.DrainThresholdBytes
	if r.drainThreshold <= 0 {
		r.drainThreshold = DefaultDrainThreshold
	}
	return r
}

// ParseChunkBytes is the source a run parses before it lets every result of
// the chunk reach the sink (and the parse cache behind the parser) and closes
// the trees: parse state is held for at most one chunk, not for the run. A
// chunk ends at the first file that would take it past this size, so a chunk
// holds at most ParseChunkBytes plus one file.
const ParseChunkBytes int64 = 20 << 20

// writeWindowPerWorker is how many files per parse worker may be parsed and
// not yet written: the room the in-order writer gives the workers to run
// ahead of a file that is slow to parse (see Runner.Run).
const writeWindowPerWorker = 8

// writeBatchFiles is the most files the writer hands a BatchSink at once.
const writeBatchFiles = 32

// Workers is the parse concurrency this runner uses.
func (r *Runner) Workers() int { return r.workers }

// Run discovers, parses and emits facts for every eligible file.
//
// Failure policy: a file that cannot be read or parsed is recorded with a
// non-ok parse status and the run continues. Only context cancellation or a
// Sink error aborts. A single unparseable file in a large repository must not
// cost the entire index — spec §13.
func (r *Runner) Run(ctx context.Context, sink Sink) (Stats, error) {
	var stats Stats

	var discovered []fs.Discovered
	if !r.streaming {
		var err error
		discovered, err = r.walker.Walk(ctx)
		if err != nil {
			return stats, fmt.Errorf("discovery: %w", err)
		}
	}
	stats.FilesDiscovered = int64(len(discovered))
	if r.onDiscovered != nil && !r.streaming {
		var total int64
		for _, d := range discovered {
			if !d.Skipped {
				total += d.SizeBytes
			}
		}
		r.onDiscovered(len(discovered), total)
	}

	// Deterministic ordering. The registry digest that backs the determinism
	// gate must not depend on scheduling, so work is dispatched in a stable
	// order even though completion order varies.
	sortByPath(discovered)

	var (
		symbols, refs, imports   atomic.Int64
		indexed, skipped, failed atomic.Int64
		done                     atomic.Int64
		total                    = int64(len(discovered))
	)

	// A file to parse, numbered in the order it was dispatched.
	type job struct {
		d   fs.Discovered
		seq int64
	}
	work := make(chan job)
	var wg sync.WaitGroup

	// One error aborts the run. errOnce keeps the first, which is the
	// informative one; later failures are usually cascade noise.
	var (
		errMu  sync.Mutex
		runErr error
	)
	failRun := func(e error) {
		errMu.Lock()
		if runErr == nil {
			runErr = e
		}
		errMu.Unlock()
	}

	// Two contexts with deliberately different lifetimes.
	//
	// sinkCtx is the caller's. A Sink typically holds an open database
	// transaction that must survive past Run's return so the caller can flush
	// and commit it.
	//
	// ctx below is internal: cancelling it stops workers early when a sink
	// fails. Passing it to the Sink would be a subtle disaster — database/sql
	// rolls back a transaction as soon as the context it was created with is
	// cancelled, so `defer cancel()` would silently destroy the very rows we
	// just wrote, and the caller's Flush would fail with ErrTxDone. That bug
	// was real; this comment is what stops it coming back.
	sinkCtx := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// One writer. The workers hand each file's facts over on a buffered
	// queue and go back to parsing; the writer calls the sink one call at a
	// time, as the sink requires (SQLite has one writer, and RegistrySink
	// serialises behind a mutex). The files that are ready and next in order
	// go to a BatchSink in one call. The workers used to take turns on that
	// mutex themselves, and on a 1,600-file Go repository each spent 30% of
	// the run waiting for it.
	//
	// The writer writes the files in the order they were dispatched (by
	// path, or in the walk's order when streaming), whatever order the
	// workers finish them in. The rows of a run are numbered as they are
	// written, and those numbers order the resolver's candidates: written in
	// completion order, a symbol's id, and every choice the resolver makes
	// between two definitions of one name in different files by their ids,
	// changed from one run to the next (FileLock.Unlock, declared in
	// flock_unix.go and flock_windows.go, was bound to either).
	//
	// The window bounds how far dispatch runs ahead of the writer: a file
	// that takes long to parse holds up the writing of the files after it,
	// and those wait in memory, at most window of them, while the workers
	// parse on. A full window makes dispatch wait. A write that fails stops
	// the run: the writer cancels ctx, which stops the workers and the
	// dispatch, and drops what is still to write. On cancellation the writer
	// writes what was handed to it, as a worker that had finished a file used
	// to: in order, and once the queue is closed, the rest (which a cancelled
	// worker left gaps between) in order too.
	//
	// The queue holds the whole window, so a worker never waits to hand a
	// file over: the window alone holds dispatch back. With a queue of one
	// file per worker, a long write left every worker waiting with a parsed
	// file in hand instead of parsing the next, and the writer then waited
	// for the file it needed next (3.4 s of a 27 s index of cal.com).
	type written struct {
		facts   FileFacts
		path    string
		outcome outcome
		seq     int64
	}
	window := make(chan struct{}, r.workers*writeWindowPerWorker)
	// wroteOne is nudged after each file the sink has written, for the chunk
	// barrier in dispatch.
	wroteOne := make(chan struct{}, 1)
	queue := make(chan written, cap(window))
	writerDone := make(chan struct{})
	batcher, _ := sink.(BatchSink)
	go func() {
		defer close(writerDone)
		stopped := false
		// account counts a file the sink has written.
		account := func(w written) {
			if w.outcome == outcomeIndexed {
				indexed.Add(1)
				symbols.Add(int64(len(w.facts.Symbols)))
				// A documentation mention is written as a reference too
				// (kind documents), so it is counted with them: the printed
				// figure is the rows the index holds.
				refs.Add(int64(len(w.facts.References) + len(w.facts.Analysis.DocMentions)))
				imports.Add(int64(len(w.facts.Imports)))
			}

			n := done.Add(1)
			select {
			case wroteOne <- struct{}{}:
			default:
			}
			if r.onProg != nil {
				r.onProg(n, total)
			}
		}
		// write writes files that follow one another in dispatch order: in one
		// call to a BatchSink, or one at a time.
		var batch []FileFacts
		write := func(ws []written) {
			if stopped || len(ws) == 0 {
				return
			}
			n, err := len(ws), error(nil)
			if batcher != nil && len(ws) > 1 {
				batch = batch[:0]
				for _, w := range ws {
					batch = append(batch, w.facts)
				}
				// sinkCtx, not ctx — see the lifetime note above.
				n, err = batcher.WriteFiles(sinkCtx, batch)
				clear(batch)
			} else {
				for i, w := range ws {
					if err = sink.WriteFile(sinkCtx, w.facts); err != nil {
						n = i
						break
					}
				}
			}
			for _, w := range ws[:n] {
				account(w)
			}
			if err != nil {
				failRun(fmt.Errorf("persist %s: %w", ws[n].path, err))
				cancel()
				stopped = true
			}
		}
		held := map[int64]written{}
		var next int64
		ready := make([]written, 0, writeBatchFiles)
		for w := range queue {
			held[w.seq] = w
			// Take what else has arrived, so that one batch can carry it.
		drain:
			for {
				select {
				case w, ok := <-queue:
					if !ok {
						break drain
					}
					held[w.seq] = w
				default:
					break drain
				}
			}
			for {
				for len(ready) < writeBatchFiles {
					x, ok := held[next]
					if !ok {
						break
					}
					delete(held, next)
					next++
					ready = append(ready, x)
				}
				if len(ready) == 0 {
					break
				}
				write(ready)
				for range ready {
					<-window
				}
				clear(ready)
				ready = ready[:0]
			}
		}
		rest := make([]int64, 0, len(held))
		for seq := range held {
			rest = append(rest, seq)
		}
		sort.Slice(rest, func(i, j int) bool { return rest[i] < rest[j] })
		for _, seq := range rest {
			write([]written{held[seq]})
		}
	}()

	// dispatch hands a file to the workers once the window has room. False
	// when the run was stopped first.
	var seq, chunkBytes int64
	// endChunk waits until every file dispatched so far is written, then
	// closes the trees the chunk left in the parsers' pools.
	//
	// The writer nudges wroteOne after each file; the poll is a safety net,
	// so one timer serves the whole wait (Reset discards a stale tick, Go
	// 1.23+), where a time.After per turn made a timer for every file written.
	endChunk := func() bool {
		if done.Load() < seq {
			const poll = 20 * time.Millisecond
			tick := time.NewTimer(poll)
			defer tick.Stop()
			for done.Load() < seq {
				select {
				case <-wroteOne:
				case <-tick.C:
				case <-ctx.Done():
					return false
				}
				tick.Reset(poll)
			}
		}
		r.drainPools()
		return true
	}
	dispatch := func(d fs.Discovered) bool {
		if !d.Skipped {
			if chunkBytes > 0 && chunkBytes+d.SizeBytes > ParseChunkBytes {
				if !endChunk() {
					return false
				}
				chunkBytes = 0
			}
			if chunkBytes == 0 {
				stats.ParseChunks++
			}
			chunkBytes += d.SizeBytes
			stats.MaxChunkBytes = max(stats.MaxChunkBytes, chunkBytes)
		}
		select {
		case window <- struct{}{}:
		case <-ctx.Done():
			return false
		}
		select {
		case work <- job{d: d, seq: seq}:
			seq++
			return true
		case <-ctx.Done():
			return false
		}
	}

	prep, _ := sink.(FilePreparer)
	var parsed atomic.Int64
	for i := 0; i < r.workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range work {
				if ctx.Err() != nil {
					return
				}
				d := j.d

				facts, outcome := r.processFile(ctx, d)
				if prep != nil {
					prep.PrepareFile(&facts)
				}
				switch outcome {
				case outcomeSkipped:
					skipped.Add(1)
				case outcomeFailed:
					failed.Add(1)
				}

				select {
				case queue <- written{facts: facts, path: d.Path, outcome: outcome, seq: j.seq}:
				case <-ctx.Done():
					return
				}

				// Return pooled parser arenas periodically. gotreesitter holds
				// them as strong references until drained, so without this the
				// pool grows with the repository rather than with concurrency
				// and peak memory becomes the sum of every parse. See
				// parse.ReleasePooledMemory for the measurements.
				//
				// In addition, if a worker just parsed a large file (>256 KiB),
				// pooled arenas can spike memory significantly. Check the heap
				// immediately instead of waiting for DrainInterval so generated
				// files do not pin hundreds of megabytes in the pool.
				if n := parsed.Add(1); n%parse.DrainInterval == 0 || d.SizeBytes > LargeFileDrainThreshold {
					r.maybeDrain()
				}
			}
		}()
	}

	if r.streaming {
		// The callback runs one call at a time (see fs.WalkStream), so the
		// count needs no lock. ctx is the internal context: a sink failure
		// cancels it and the walk stops with the workers.
		var found int64
		werr := r.walker.WalkStream(ctx, func(d fs.Discovered) error {
			found++
			if !dispatch(d) {
				return ctx.Err()
			}
			return nil
		})
		stats.FilesDiscovered = found
		if werr != nil && ctx.Err() == nil {
			failRun(fmt.Errorf("discovery: %w", werr))
			cancel()
		}
	} else {
		for _, d := range discovered {
			if !dispatch(d) {
				break
			}
		}
	}
	close(work)
	wg.Wait()
	// Every worker has handed over its last file: the writer finishes the
	// queue and exits.
	close(queue)
	<-writerDone

	// Final drain: the run is over, so every arena in the pool is garbage.
	// Leaving them reachable would keep the indexer's peak footprint resident
	// for the lifetime of a long-running `graphlume watch`.
	r.drainPools()
	r.cached.flush()

	stats.FilesIndexed = indexed.Load()
	stats.FilesSkipped = skipped.Load()
	stats.ParseFailures = failed.Load()
	stats.Symbols = symbols.Load()
	stats.References = refs.Load()
	stats.Imports = imports.Load()
	stats.FilesChangedDuringIndex = r.changedDuringIndex.Load()
	stats.FilesFromCache = r.cached.fromCache()

	// Reconcile once, after wg.Wait, so every counter is final and no worker
	// can still be mutating one. Arithmetic over settled values: no lock, no
	// extra atomic on the hot path, and a result that cannot vary with
	// scheduling. A run may be atomically published and still not cover what it
	// discovered; this is the check that tells the two apart. See reconcile.go.
	stats.Reconciliation = reconcile(stats, ctx.Err() != nil)

	// Persist the verdict through the sink, if the sink can hold one.
	//
	// context.WithoutCancel deliberately: the run this matters most for is the
	// cancelled one, and recording its shortfall through the context that just
	// cancelled it would be the one write guaranteed to fail. The work is one
	// UPDATE of a row the sink already owns.
	if rec, ok := sink.(CompletenessRecorder); ok {
		if err := rec.RecordCompleteness(context.WithoutCancel(ctx), stats.Reconciliation); err != nil && runErr == nil {
			return stats, fmt.Errorf("record index completeness: %w", err)
		}
	}

	if runErr != nil {
		return stats, runErr
	}
	// Cancellation is not a run failure: the caller asked to stop, so Run
	// returns cleanly and lets the caller decide what to do with what was
	// built. A deadline, which nobody asked for, is an error.
	//
	// This is the one path that returns nil with files left unprocessed, and it
	// is why Stats.Reconciliation exists rather than an error being enough. The
	// promise "a partial run is never committed as if complete" is kept by the
	// caller reading Stats.Reconciliation.State, not by this return value.
	if err := ctx.Err(); err != nil && !errors.Is(err, context.Canceled) {
		return stats, err
	}
	return stats, nil
}

// maybeDrain releases pooled parser memory only when the heap warrants it.
//
// An unconditional periodic drain measured 17% lower peak memory for 80% worse
// throughput on a 10,879-file corpus — it discards warm parser state constantly,
// including while memory is perfectly healthy. Sampling the heap first makes the
// cost proportional to the problem: on a repository that never grows large,
// nothing is ever drained and there is no cost at all.
//
// ReadMemStats stops the world briefly, so it runs once per DrainInterval files
// (or immediately after parsing a file exceeding LargeFileDrainThreshold) rather
// than after every file.
func (r *Runner) maybeDrain() {
	now := time.Now().UnixNano()
	last := r.lastDrainCheck.Load()
	if now-last < int64(500*time.Millisecond) {
		return
	}
	if !r.lastDrainCheck.CompareAndSwap(last, now) {
		return
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	// Compare in uint64 space. Converting HeapInuse to int64 would wrap on a
	// heap above 8 EiB — unreachable today, but a silent sign flip would turn
	// this guard permanently on, and the comparison is free either way.
	if r.drainThreshold < 0 || ms.HeapInuse < uint64(r.drainThreshold) {
		return
	}
	r.drainPools()
}

// drainPools releases pooled parser memory. Falls back to the library-only
// drain when the registry cannot drain its own Tagger pools, which is the case
// for a caller-supplied test registry.
func (r *Runner) drainPools() {
	if d, ok := r.parsers.(parse.Drainable); ok {
		d.DrainPools()
		return
	}
	parse.ReleasePooledMemory()
}

// ReadsWithoutGrammar reports whether the index reads a file no grammar
// claims, by its path: configuration, manifests, locale files, documents and
// deployment files, which need text rather than a syntax tree. Such a file is
// recorded with no language, and its content still reaches the index. The
// comparison of the index with the disk asks it too, so a file counts as
// changed exactly when indexing it again could change an answer.
func ReadsWithoutGrammar(path string) bool {
	return analyze.Wants(path) || infra.Candidate(path)
}

// noGrammarReason is the parse_error of a file no grammar applies to.
//
// When detection recognised the content as a language there is no grammar for,
// the reason names it: "why was this .v file skipped" has the answer "it is
// Coq", which is a different answer from "nobody knows what it is".
func noGrammarReason(recognised string) string {
	if recognised == "" {
		return "no grammar for this file type"
	}
	return "no grammar for " + recognised
}

// parseReason is the parse_error of a file the parser has something to say
// about. A file held as plain text because its language has no grammar names
// that language, as noGrammarReason does.
func parseReason(res *parse.Result, recognised string) string {
	if res.Reason == model.ParseReasonTextOnly && res.Language == langdetect.PlainText && recognised != "" {
		return model.FormatParseError(model.ParseReasonTextOnly, noGrammarReason(recognised)+"; indexed for search, no symbols are extracted")
	}
	return res.Err.Error()
}

type outcome int

const (
	outcomeIndexed outcome = iota
	outcomeSkipped
	outcomeFailed
)

func (r *Runner) processFile(ctx context.Context, d fs.Discovered) (FileFacts, outcome) {
	facts := FileFacts{
		File: model.File{
			Path:        d.Path,
			Language:    d.Language,
			ContentHash: d.ContentHash,
			SizeBytes:   d.SizeBytes,
			ModTimeUnix: d.ModTimeUnix,
			ParseStatus: string(parse.StatusOK),
			DetectedBy:  d.DetectedBy,
		},
		Marked: d.Generated || d.Vendored,
	}

	// Discovery already decided to skip (binary, oversized, symlink). The file
	// is still recorded so the gap is visible in the index rather than looking
	// like it never existed.
	if d.Skipped {
		facts.File.ParseStatus = string(parse.StatusSkipped)
		facts.File.ParseError = d.SkipReason
		if d.SkipReason == fs.SkipTooLarge {
			// Named with its size and the limit, in the words the parser uses
			// for the same refusal, so a reader of the index can tell how far
			// over the file is and which setting would admit it.
			facts.File.ParseError = parse.TooLargeError(d.SizeBytes, r.walker.MaxFileSize())
		}
		if d.SkipReason == fs.SkipDataDump {
			facts.File.ParseError = dataDumpError()
		}
		if d.SkipReason == fs.SkipLFSPointer {
			facts.File.ParseError = lfsPointerError()
		}
		// A manifest the walk refused is the case the infra report must not
		// swallow: it reads as "no manifests here" and it is not. Recorded as
		// a problem so the index can say a deployment file exists and was not
		// understood, which is a different claim from its absence.
		if infra.Candidate(d.Path) {
			facts.Infra = infra.File{
				Path:     d.Path,
				Problems: []infra.Problem{{Reason: d.SkipReason}},
			}
			facts.HasInfra = true
		}
		return facts, outcomeSkipped
	}

	// The walker has already decided the language, from the file's content
	// where the extension alone could not say. Asking the registry by path
	// here would throw that away and read every `.m` as MATLAB again.
	limit := r.walker.MaxFileSize()
	if d.Oversized {
		limit = r.walker.ScanLimit()
	}
	p := r.parsers.ForLanguage(d.Language)
	if p == nil {
		facts.File.ParseStatus = string(parse.StatusSkipped)
		facts.File.ParseError = noGrammarReason(d.Recognised)
		// No grammar does not mean nothing to learn. Configuration files and
		// dependency manifests carry declarations that need text rather than a
		// syntax tree, and they are precisely the files no grammar claims —
		// returning here left `graphlume config` reporting zero declared keys on
		// a repository with a .env in its root.
		//
		// Deployment manifests are the same case and then some: a Dockerfile
		// has no grammar by definition, and a compose file is YAML that no
		// parser here claims. Skipping them left every service, port and
		// configuration key out of the index, which is what `graphlume infra`
		// meant when it printed NOT INDEXED on every run.
		if d.HashDeferred || ReadsWithoutGrammar(d.Path) {
			if src, ok, err := r.readSource(&facts, d.Path, limit); err == nil && ok {
				r.adoptReadHash(&facts, src)
				src, _ = decodeText(src)
				if ReadsWithoutGrammar(d.Path) {
					facts.Content = src
					if analyze.Wants(d.Path) {
						facts.Analysis = analyze.File(d.Path, src, nil)
					}
					facts.Infra, facts.HasInfra = infra.Parse(d.Path, src)
				}
			}
		}
		return facts, outcomeSkipped
	}

	// Reserve memory before reading. Acquiring after the read would let every
	// worker buffer a large file simultaneously, which is the spike the budget
	// exists to prevent.
	weight, err := r.budget.acquire(ctx, admissionWeight(d.SizeBytes))
	if err != nil {
		facts.File.ParseStatus = string(parse.StatusFailed)
		facts.File.ParseError = err.Error()
		return facts, outcomeFailed
	}
	defer r.budget.release(weight)

	src, ok, err := r.readSource(&facts, d.Path, limit)
	if err != nil {
		facts.File.ParseStatus = string(parse.StatusFailed)
		facts.File.ParseError = "read: " + err.Error()
		return facts, outcomeFailed
	}
	if !ok {
		return facts, outcomeSkipped
	}
	sum := r.adoptReadHash(&facts, src)
	raw := src
	src, offsets := decodeText(src)
	facts.Content = src
	if d.Oversized {
		// Read, hashed and searchable, but not parsed: see markOversized.
		offsets.Remap(markOversized(ctx, &facts, src, r.walker.MaxFileSize(), p))
		return facts, outcomeSkipped
	}
	if allowance, over := overParseMemory(int64(len(src))); over {
		offsets.Remap(markOverParseMemory(ctx, &facts, src, allowance, p))
		return facts, outcomeSkipped
	}

	res, err := p.Parse(withContentSum(ctx, raw, sum), d.Path, src)
	if err != nil {
		// Only cancellation reaches here; parse problems come back in res.
		facts.File.ParseStatus = string(parse.StatusFailed)
		facts.File.ParseError = err.Error()
		return facts, outcomeFailed
	}

	facts.File.ParseStatus = string(res.Status)
	if res.Err != nil {
		facts.File.ParseError = parseReason(res, d.Recognised)
	}
	facts.ClockLimit = res.ClockLimit
	facts.Symbols = res.Symbols
	facts.References = res.References
	facts.Imports = res.Imports

	// API and database analysis runs on the SAME source the parser just read,
	// while it is still in hand. Doing it later would mean either re-reading
	// every file or persisting content, and the registry deliberately stores
	// neither. It is given the file's symbols so a statement can be attributed
	// to the definition that runs it.
	facts.Analysis = analyze.File(d.Path, src, res.Symbols)
	facts.Calls = analyze.AttributeCalls(d.Path, api.ExtractCalls(d.Path, src), res.Symbols)
	// A manifest that a grammar DOES claim — a .yaml when a YAML parser is
	// registered — must be read as a manifest too. Gating this on the absence
	// of a grammar would make deployment indexing depend on which parsers
	// happen to be compiled in, which is not a property of the repository.
	if infra.Candidate(d.Path) {
		facts.Infra, facts.HasInfra = infra.Parse(d.Path, src)
	}
	// Positions go back to the file's own bytes last: the analysis above
	// read the decoded text and the symbols in its coordinates. The
	// analysis's own definitions (endpoints, tables, keys) are remapped with
	// them so both name the same columns; its other facts (calls, accesses,
	// the generated header) carry lines only, which decoding keeps.
	offsets.Remap(res)
	offsets.Remap(&parse.Result{Symbols: facts.Analysis.Symbols})
	applyCapture(r.walker, &facts)

	if res.Status == parse.StatusFailed {
		return facts, outcomeFailed
	}
	if res.Status == parse.StatusSkipped {
		// Includes the text-only case: the file's text is kept on facts and
		// the sink indexes it for search (see model.TextIndexed), but no tree
		// was built, so it is not counted as parsed.
		return facts, outcomeSkipped
	}
	return facts, outcomeIndexed
}

// largeFileBytes is the size above which a file is admitted as if it were
// several, so that large files are parsed a few at a time.
const largeFileBytes = 512 << 10

// largeFileWeight is how many times its own size a large file reserves.
const largeFileWeight = 8

// admissionWeight is what a file of size bytes reserves from the in-flight
// budget while it is read and parsed.
//
// A parse costs memory in proportion to its source: about 150 bytes of process
// memory per source byte with gotreesitter v0.57.0, so 300 MB for a file at the
// 2 MiB default limit (the measurements are beside parse.DefaultMaxSourceBytes).
// Weighing a file by its plain size would let every worker hold one of those at
// once. Above largeFileBytes a file therefore reserves eight times its size:
// against the default 32 MiB budget that admits two 2 MiB files together and
// one 4 MiB file alone, while any number of ordinary files still run side by
// side. The cost is that a repository made of very large files parses them
// nearly one at a time, which is the intent.
func admissionWeight(size int64) int64 {
	if size > largeFileBytes {
		return size * largeFileWeight
	}
	return size
}

// dataDumpError is the parse error a skipped data dump is recorded with, on
// the full and the incremental path alike.
func dataDumpError() string {
	return model.FormatParseError(model.ParseReasonDataDump,
		"data, not code (rows or an export); index.include_data_dumps: true in .graphlume.yml indexes it")
}

// lfsPointerError is the parse error a skipped Git LFS pointer is recorded
// with, on the full and the incremental path alike.
func lfsPointerError() string {
	return model.FormatParseError(model.ParseReasonLFSPointer,
		"Git LFS pointer, the real content is not in this checkout (run git lfs pull to fetch it)")
}

// applyCapture drops the families of rows index.capture leaves out, from a
// file's facts, on the full and the incremental path alike. Dropping at this
// one point means no later stage has to know a family exists.
func applyCapture(w *fs.Walker, facts *FileFacts) {
	if !w.Captures(config.CaptureFields) {
		kept := facts.Symbols[:0:0]
		for _, s := range facts.Symbols {
			if s.Kind != model.KindField {
				kept = append(kept, s)
			}
		}
		facts.Symbols = kept
	}
	if !w.Captures(config.CaptureIO) {
		facts.Analysis.Accesses = nil
		facts.Analysis.EventBindings = nil
		facts.Calls = nil
	}
}

// sortByPath puts ds in path order, the order work is dispatched in. The
// walker already returns that order (Walker.Walk sorts by the same byte
// comparison), so a sorted list is only checked; a list from anywhere else
// is still sorted.
func sortByPath(ds []fs.Discovered) {
	byPath := func(a, b fs.Discovered) int { return strings.Compare(a.Path, b.Path) }
	if !slices.IsSortedFunc(ds, byPath) {
		slices.SortFunc(ds, byPath)
	}
}
