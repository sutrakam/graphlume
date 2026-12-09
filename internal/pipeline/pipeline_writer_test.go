package pipeline

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/parse"
)

// writerSink is a Sink that checks how the Runner calls it: one WriteFile at
// a time, none after RecordCompleteness, and none after one has failed.
type writerSink struct {
	mu       sync.Mutex
	written  []string
	calls    int
	failAt   int   // the call that fails, 0 for none
	err      error // what it fails with
	block    chan struct{}
	blocked  chan struct{} // closed when the first call is blocked
	inFlight atomic.Int32

	concurrent    bool
	afterRecord   bool
	afterFailure  bool
	recorded      bool
	failed        bool
	recordedCalls int
}

func (s *writerSink) WriteFile(_ context.Context, f FileFacts) error {
	if s.inFlight.Add(1) > 1 {
		s.mu.Lock()
		s.concurrent = true
		s.mu.Unlock()
	}
	defer s.inFlight.Add(-1)

	s.mu.Lock()
	s.calls++
	call := s.calls
	if s.recorded {
		s.afterRecord = true
	}
	if s.failed {
		s.afterFailure = true
	}
	s.mu.Unlock()

	if call == 1 && s.block != nil {
		close(s.blocked)
		<-s.block
	}
	if call == s.failAt {
		s.mu.Lock()
		s.failed = true
		s.mu.Unlock()
		return s.err
	}
	s.mu.Lock()
	s.written = append(s.written, f.File.Path)
	s.mu.Unlock()
	return nil
}

func (s *writerSink) RecordCompleteness(context.Context, Reconciliation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recorded = true
	s.recordedCalls = s.calls
	return nil
}

func (s *writerSink) check(t *testing.T) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.concurrent {
		t.Error("WriteFile was called while another call was in progress")
	}
	if s.afterRecord {
		t.Error("WriteFile was called after RecordCompleteness")
	}
	if s.afterFailure {
		t.Error("WriteFile was called after one had failed")
	}
	if !s.recorded {
		t.Error("RecordCompleteness was not called")
	}
}

// manyFiles writes n small Go files.
func manyFiles(t *testing.T, n int) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{}
	for i := 0; i < n; i++ {
		files[fmt.Sprintf("pkg/f%03d.go", i)] = fmt.Sprintf("package pkg\nfunc F%d() {}\n", i)
	}
	writeTree(t, root, files)
	return root
}

// noLeak waits for the goroutines Run started to be gone.
func noLeak(t *testing.T, before int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<20)
			t.Fatalf("%d goroutines after Run, %d before:\n%s",
				runtime.NumGoroutine(), before, buf[:runtime.Stack(buf, true)])
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitParsed waits until the workers have parsed want files: with the first
// write held, that is the window behind it filled. It replaces a fixed sleep
// that a loaded machine could outlast.
func waitParsed(t *testing.T, parsed *atomic.Int64, want int64) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for parsed.Load() < want {
		if time.Now().After(deadline) {
			t.Fatalf("%d files parsed behind the held write; want %d", parsed.Load(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestRunWritesOneFileAtATime: the parse workers hand their files to a single
// writer, so the sink sees one WriteFile at a time, every file, and nothing
// after RecordCompleteness.
func TestRunWritesOneFileAtATime(t *testing.T) {
	root := manyFiles(t, 120)
	s := &writerSink{}
	var progressed atomic.Int64
	stats, err := runnerFor(t, root, Options{Workers: 6, OnProgress: func(done, _ int64) {
		if done > progressed.Load() {
			progressed.Store(done)
		}
	}}).Run(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	s.check(t)
	if len(s.written) != 120 || stats.FilesIndexed != 120 || progressed.Load() != 120 {
		t.Errorf("written %d, indexed %d, progress %d; want 120 each", len(s.written), stats.FilesIndexed, progressed.Load())
	}
	if s.recordedCalls != 120 {
		t.Errorf("RecordCompleteness came after %d writes, want all 120", s.recordedCalls)
	}
}

// TestSinkErrorStopsTheWorkersAndTheWriter: a write fails while the workers
// are held back by a full window. The run ends with that error, naming the
// file; nothing is written after it; and no worker or writer is left behind.
func TestSinkErrorStopsTheWorkersAndTheWriter(t *testing.T) {
	root := manyFiles(t, 200)
	sentinel := errors.New("disk on fire")
	s := &writerSink{failAt: 1, err: sentinel, block: make(chan struct{}), blocked: make(chan struct{})}
	var parsed atomic.Int64
	before := runtime.NumGoroutine()

	done := make(chan struct{})
	var stats Stats
	var err error
	go func() {
		defer close(done)
		stats, err = runnerFor(t, root, Options{Workers: 4,
			Parsers: countingParsers{parse.NewRegistry(), &parsed}}).Run(context.Background(), s)
	}()
	<-s.blocked
	// The writer is inside the first WriteFile; wait for the workers to fill
	// the window behind it before the write fails.
	waitParsed(t, &parsed, 4*writeWindowPerWorker)
	close(s.block)
	<-done

	if !errors.Is(err, sentinel) || !strings.HasPrefix(err.Error(), "persist pkg/f") {
		t.Fatalf("err = %v; want the sink's error, naming the file", err)
	}
	s.check(t)
	if s.calls != 1 || stats.FilesIndexed != 0 {
		t.Errorf("%d write(s), %d indexed after the first write failed; want 1 and 0", s.calls, stats.FilesIndexed)
	}
	if stats.Reconciliation.Complete() {
		t.Error("a run stopped by a failed write reads as complete")
	}
	noLeak(t, before)
}

// TestCancelWhileTheQueueIsFull: Ctrl-C while the writer is busy and the
// window behind it is full. The run ends cleanly, the files already handed
// to the writer are written, nothing more is parsed, and every goroutine has
// exited.
func TestCancelWhileTheQueueIsFull(t *testing.T) {
	root := manyFiles(t, 200)
	s := &writerSink{block: make(chan struct{}), blocked: make(chan struct{})}
	var parsed atomic.Int64
	before := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})
	var stats Stats
	var err error
	go func() {
		defer close(done)
		stats, err = runnerFor(t, root, Options{Workers: 4,
			Parsers: countingParsers{parse.NewRegistry(), &parsed}}).Run(ctx, s)
	}()
	<-s.blocked
	waitParsed(t, &parsed, 4*writeWindowPerWorker)
	cancel()
	close(s.block)
	<-done

	if err != nil {
		t.Fatalf("a cancelled run should end cleanly, got %v", err)
	}
	s.check(t)
	if len(s.written) == 200 {
		t.Error("cancellation did not stop the run")
	}
	if stats.Reconciliation.Complete() {
		t.Error("a cancelled run reads as complete")
	}
	noLeak(t, before)
}

// slowFirstParsers parses the files whose name starts with "a" slowly, so
// that the workers finish them after files dispatched later, and records the
// order the parses finished in. Both lookups are wrapped: the runner asks by
// language, and the path is known only when Parse is called.
type slowFirstParsers struct {
	parse.Registry
	mu       *sync.Mutex
	finished *[]string
}

type slowParser struct {
	parse.Parser
	r slowFirstParsers
}

func (p slowParser) Parse(ctx context.Context, path string, src []byte) (*parse.Result, error) {
	if strings.HasPrefix(filepath.Base(path), "a") {
		time.Sleep(30 * time.Millisecond)
	}
	res, err := p.Parser.Parse(ctx, path, src)
	p.r.mu.Lock()
	*p.r.finished = append(*p.r.finished, filepath.ToSlash(path))
	p.r.mu.Unlock()
	return res, err
}

func (r slowFirstParsers) wrap(p parse.Parser) parse.Parser {
	if p == nil {
		return nil
	}
	return slowParser{p, r}
}

func (r slowFirstParsers) ForFile(path string) parse.Parser { return r.wrap(r.Registry.ForFile(path)) }

func (r slowFirstParsers) ForLanguage(lang string) parse.Parser {
	return r.wrap(r.Registry.ForLanguage(lang))
}

// TestRunWritesFilesInDispatchOrder: the files reach the sink in the order
// they were dispatched (by path), whichever worker finishes first. Rows are
// numbered in the order they are written, so the numbers a run gives its
// symbols, and every choice made by them, do not depend on scheduling.
func TestRunWritesFilesInDispatchOrder(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{}
	var want []string
	for i := 0; i < 40; i++ {
		p := fmt.Sprintf("pkg/%c%02d.go", 'a'+rune(i%3), i)
		files[p] = fmt.Sprintf("package pkg\nfunc F%d() {}\n", i)
		want = append(want, p)
	}
	writeTree(t, root, files)
	sort.Strings(want)
	s := &writerSink{}
	var finished []string
	parsers := slowFirstParsers{parse.NewRegistry(), &sync.Mutex{}, &finished}
	if _, err := runnerFor(t, root, Options{Workers: 6, Parsers: parsers}).Run(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	s.check(t)
	// The test means something only if the parses really finished out of
	// dispatch order.
	if len(finished) != len(want) {
		t.Fatalf("%d parses finished, want %d", len(finished), len(want))
	}
	if sort.StringsAreSorted(finished) {
		t.Fatal("every parse finished in dispatch order; the slow parses did not take effect")
	}
	if strings.Join(s.written, "\n") != strings.Join(want, "\n") {
		t.Errorf("written in the order\n%s\nwant\n%s", strings.Join(s.written, "\n"), strings.Join(want, "\n"))
	}
}

// countingParsers counts the files parsed.
type countingParsers struct {
	parse.Registry
	n *atomic.Int64
}

type countingParser struct {
	parse.Parser
	n *atomic.Int64
}

func (p countingParser) Parse(ctx context.Context, path string, src []byte) (*parse.Result, error) {
	defer p.n.Add(1)
	return p.Parser.Parse(ctx, path, src)
}

func (r countingParsers) count(p parse.Parser) parse.Parser {
	if p == nil {
		return nil
	}
	return countingParser{p, r.n}
}

func (r countingParsers) ForFile(path string) parse.Parser { return r.count(r.Registry.ForFile(path)) }

func (r countingParsers) ForLanguage(lang string) parse.Parser {
	return r.count(r.Registry.ForLanguage(lang))
}

// TestWorkersParseOnWhileTheWriterIsBusy: a write that takes long does not
// stop the workers handing over what they parsed. They go on parsing until
// the window is full, so the writer finds the files after it already parsed.
// (The queue to the writer used to hold one file per worker: behind a slow
// write, each worker waited with a parsed file in hand instead of parsing the
// next.)
func TestWorkersParseOnWhileTheWriterIsBusy(t *testing.T) {
	root := manyFiles(t, 200)
	s := &writerSink{block: make(chan struct{}), blocked: make(chan struct{})}
	var parsed atomic.Int64
	const workers = 2
	window := int64(workers * writeWindowPerWorker)

	done := make(chan error, 1)
	go func() {
		_, err := runnerFor(t, root, Options{Workers: workers,
			Parsers: countingParsers{parse.NewRegistry(), &parsed}}).Run(context.Background(), s)
		done <- err
	}()
	<-s.blocked
	deadline := time.Now().Add(5 * time.Second)
	for parsed.Load() < window && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	got := parsed.Load()
	close(s.block)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	s.check(t)
	if got < window {
		t.Errorf("%d files parsed while the first write was held; want the window, %d", got, window)
	}
	if got > window {
		t.Errorf("%d files parsed while the first write was held; the window is %d", got, window)
	}
}

// batchSink is a writerSink that also takes files in batches.
type batchSink struct {
	writerSink
	batches  []int // the size of each WriteFiles call
	failFile string
	failErr  error
}

func (s *batchSink) WriteFiles(ctx context.Context, files []FileFacts) (int, error) {
	s.mu.Lock()
	s.batches = append(s.batches, len(files))
	s.mu.Unlock()
	for i, f := range files {
		if f.File.Path == s.failFile {
			s.mu.Lock()
			s.calls++
			s.failed = true
			s.mu.Unlock()
			return i, s.failErr
		}
		if err := s.WriteFile(ctx, f); err != nil {
			return i, err
		}
	}
	return len(files), nil
}

// TestTheWriterWritesWhatIsReadyInBatches: files parsed while the writer was
// busy are handed to a sink that takes batches together, in dispatch order,
// never more than writeBatchFiles at once.
func TestTheWriterWritesWhatIsReadyInBatches(t *testing.T) {
	root := manyFiles(t, 120)
	s := &batchSink{writerSink: writerSink{block: make(chan struct{}), blocked: make(chan struct{})}}
	var progressed, parsed atomic.Int64
	done := make(chan error, 1)
	var stats Stats
	go func() {
		var err error
		stats, err = runnerFor(t, root, Options{Workers: 4,
			Parsers: countingParsers{parse.NewRegistry(), &parsed}, OnProgress: func(n, _ int64) {
				if n > progressed.Load() {
					progressed.Store(n)
				}
			}}).Run(context.Background(), s)
		done <- err
	}()
	<-s.blocked
	waitParsed(t, &parsed, 4*writeWindowPerWorker)
	close(s.block)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	s.check(t)
	want := make([]string, 120)
	for i := range want {
		want[i] = fmt.Sprintf("pkg/f%03d.go", i)
	}
	if strings.Join(s.written, ",") != strings.Join(want, ",") {
		t.Errorf("written out of dispatch order:\n%v", s.written)
	}
	largest := 0
	for _, n := range s.batches {
		largest = max(largest, n)
	}
	if largest < 2 || largest > writeBatchFiles {
		t.Errorf("batches %v: want one of 2 to %d files behind the held write", s.batches, writeBatchFiles)
	}
	if stats.FilesIndexed != 120 || progressed.Load() != 120 {
		t.Errorf("indexed %d, progress %d; want 120", stats.FilesIndexed, progressed.Load())
	}
}

// TestAFailedBatchNamesItsFile: a batch that fails part way counts the files
// written before the failure, names the file that failed, and writes nothing
// after it.
func TestAFailedBatchNamesItsFile(t *testing.T) {
	root := manyFiles(t, 120)
	sentinel := errors.New("disk on fire")
	s := &batchSink{writerSink: writerSink{block: make(chan struct{}), blocked: make(chan struct{})},
		failFile: "pkg/f005.go", failErr: sentinel}
	var parsed atomic.Int64
	before := runtime.NumGoroutine()
	done := make(chan error, 1)
	var stats Stats
	go func() {
		var err error
		stats, err = runnerFor(t, root, Options{Workers: 4,
			Parsers: countingParsers{parse.NewRegistry(), &parsed}}).Run(context.Background(), s)
		done <- err
	}()
	<-s.blocked
	waitParsed(t, &parsed, 4*writeWindowPerWorker)
	close(s.block)
	err := <-done
	if !errors.Is(err, sentinel) || !strings.HasPrefix(err.Error(), "persist pkg/f005.go: ") {
		t.Fatalf("err = %v; want the sink's error, naming pkg/f005.go", err)
	}
	s.check(t)
	if len(s.written) != 5 || stats.FilesIndexed != 5 {
		t.Errorf("%d written, %d indexed; want the 5 before the failure", len(s.written), stats.FilesIndexed)
	}
	noLeak(t, before)
}
