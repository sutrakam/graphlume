package auditfile

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/safefile"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// SchemaID names the shape of an exported audit line. Every line the file
// sink writes carries it as "schema", so a collector can tell this format from
// a later one; the other fields keep the names the audit log gives them (see
// docs/audit-fields.md). A change that renames or retypes a field gets a new id.
const SchemaID = "graphlume.audit/v1"

const (
	// fileQueue is how many lines wait for the writer before Emit drops.
	fileQueue = 1024
	// fileBatch is the most lines written by one open, write and close.
	fileBatch = 256
	// fileCloseGrace bounds how long Close waits for queued lines to be
	// written: a hung mount must not hold up a server's shutdown.
	fileCloseGrace = 2 * time.Second
)

// FileSink appends every audit line to a JSON-lines file for a log shipper to
// collect, each line one object with "schema" set to SchemaID and its secrets
// redacted (the Writer redacts before any sink sees a line).
//
// The file is opened, appended to and closed for every batch, never held
// open, so rotation needs no signal: once logrotate (or anything else) renames
// the file, the next batch creates a new one at the path, mode 0600, and
// nothing more goes to the renamed copy. Several processes may share one path:
// each batch is a single append-mode write. The file is never written through
// a link.
//
// Emit only queues; one goroutine writes. A full queue or a failed write drops
// the lines (Dropped counts them) and never fails the tool call.
type FileSink struct {
	path  string
	ch    chan []byte
	done  chan struct{}
	drops dropCount

	mu     sync.Mutex
	closed bool

	// write appends one batch; nil means appendFile. Tests only.
	write func([]byte) error
}

// NewFileSink returns a sink appending to path, creating its directory and
// the file now so a path that cannot be written is reported at start rather
// than lost one line at a time.
func NewFileSink(path string) (*FileSink, error) {
	if path == "" {
		return nil, errors.New("audit export file: empty path")
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("audit export file: %w", err)
		}
	}
	f, err := safefile.OpenNoFollow(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("audit export file: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("audit export file %s: %w", path, err)
	}
	s := &FileSink{path: path, ch: make(chan []byte, fileQueue), done: make(chan struct{})}
	go s.loop()
	return s, nil
}

// Path is the file the sink appends to.
func (s *FileSink) Path() string { return s.path }

// SetDropNotice runs f once, on the first line the sink drops.
func (s *FileSink) SetDropNotice(f func()) { s.drops.set(f) }

// Emit queues each line. It never blocks.
func (s *FileSink) Emit(lines []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range bytes.Split(bytes.TrimRight(lines, "\n"), []byte("\n")) {
		if len(bytes.TrimSpace(l)) == 0 {
			continue
		}
		if s.closed {
			s.drops.add(1)
			continue
		}
		select {
		case s.ch <- append([]byte(nil), l...):
		default:
			s.drops.add(1)
		}
	}
}

// Dropped is how many lines were not written.
func (s *FileSink) Dropped() uint64 { return s.drops.load() }

func (s *FileSink) loop() {
	defer close(s.done)
	for l := range s.ch {
		batch := [][]byte{l}
	drain:
		for len(batch) < fileBatch {
			select {
			case m, ok := <-s.ch:
				if !ok {
					break drain
				}
				batch = append(batch, m)
			default:
				break drain
			}
		}
		var buf bytes.Buffer
		for _, b := range batch {
			buf.Write(FormatExport(b))
			buf.WriteByte('\n')
		}
		write := s.write
		if write == nil {
			write = s.appendFile
		}
		if write(buf.Bytes()) != nil {
			s.drops.add(uint64(len(batch)))
		}
	}
}

func (s *FileSink) appendFile(p []byte) error {
	f, err := safefile.OpenNoFollow(s.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(p)
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

// FormatExport is one audit line as an export line: the same object with
// "schema" set to SchemaID, keys sorted, numbers as written. A line that is
// not a JSON object is wrapped as {"schema":...,"raw":"<line>"} so nothing is
// lost and every export line parses.
func FormatExport(line []byte) []byte {
	line = bytes.TrimRight(line, "\r\n")
	m, err := decodeObject(line)
	if err != nil || m == nil {
		raw, _ := security.Redact(string(line))
		m = map[string]any{"raw": raw}
	}
	m["schema"] = SchemaID
	b, err := marshalCompact(m)
	if err != nil {
		raw, _ := security.Redact(string(line))
		b, _ = marshalCompact(map[string]any{"schema": SchemaID, "raw": raw})
	}
	return b
}

// Close writes what is queued, waiting at most fileCloseGrace, and stops.
func (s *FileSink) Close() error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.ch)
	}
	s.mu.Unlock()
	t := time.NewTimer(fileCloseGrace)
	defer t.Stop()
	select {
	case <-s.done:
		return nil
	case <-t.C:
		return fmt.Errorf("audit export file %s: queued lines not written within %s", s.path, fileCloseGrace)
	}
}
