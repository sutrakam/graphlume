package download

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/auditfile"
	"github.com/satyendrakumarsingh/graphlume/internal/safefile"
)

// THE NETWORK LEDGER.
//
// GraphLume makes no network request unless one is consented to, and every
// request it does make leaves through this package. So this package is where
// they are counted: each HTTP request (a redirect and a retry each count) is
// one line in ~/.graphlume/network.jsonl, written before the request is sent.
// A request the ledger cannot record is not sent, so the ledger never shows
// fewer network requests than were made. The one exception is a request to
// this machine (an offline bundle served on loopback): it never reaches the
// network, so a ledger that cannot be written (a read-only home directory)
// only warns once, on standard error. `graphlume stats --card` reads it back;
// the normal count is zero.
//
// Recording is turned on by the program, not by default: the CLI calls
// SetLedger as it starts, and a test of another package or a library user that
// never does records nothing in anyone's home directory.
//
// Only the time, the host and what was being fetched are recorded. A program
// GraphLume starts that may reach the network itself (gh, docker pull, go
// install, npm, dotnet) does not dial through this package, so its requests
// cannot be counted one by one; RecordSubprocess writes one line for it, with
// the tool named, before it is started. Like a request, a program whose line
// cannot be written is not started.

// LedgerFile is the ledger's name under ~/.graphlume.
const LedgerFile = "network.jsonl"

// ledgerOptions caps the ledger: past 10 MB it is rotated, and three rotated
// files are kept, so a long-lived install cannot fill the disk with it. A
// variable for tests.
var ledgerOptions = auditfile.Options{MaxBytes: 10 << 20, MaxBackups: 3}

// maxLedgerLine bounds one ledger line when it is read back. An entry is a
// few hundred bytes; a longer line is not one and is skipped unread.
const maxLedgerLine = 64 << 10

// maxLedgerHosts bounds the hosts a count keeps apart; the rest are counted
// together under otherHosts.
const (
	maxLedgerHosts = 64
	otherHosts     = "(other)"
)

var ledgerPath atomic.Pointer[string]

// SetLedger records every later request at path; "" stops recording.
func SetLedger(path string) {
	if path == "" {
		ledgerPath.Store(nil)
		return
	}
	ledgerPath.Store(&path)
}

func currentLedger() string {
	if p := ledgerPath.Load(); p != nil {
		return *p
	}
	return ""
}

// LedgerPath is ~/.graphlume/network.jsonl, or "" when there is no home
// directory.
func LedgerPath() string {
	dir := UserDir("")
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, LedgerFile)
}

// LedgerEntry is one request, as the ledger records it.
type LedgerEntry struct {
	// Time is when the request was about to be sent (RFC 3339, UTC).
	Time string `json:"time"`
	// Host is the host name the request went to, without port or user.
	Host string `json:"host"`
	// What names the file being fetched, as the download named it.
	What string `json:"what,omitempty"`
	// Tool names the program that made the request itself (gh, docker,
	// npm, ...); empty for a request GraphLume sent.
	Tool string `json:"tool,omitempty"`
}

// RecordSubprocess writes one ledger line for tool, a program about to be
// started that may reach host itself, fetching what. With recording off it
// does nothing. An error means the line was not written, and the caller does
// not start the program, so the ledger never shows fewer fetches than were
// made. A host on this machine is not the network: an unwritable ledger only
// warns once for it.
func RecordSubprocess(tool, host, what string) error {
	path := currentLedger()
	if path == "" {
		return nil
	}
	err := appendLedger(path, LedgerEntry{
		Time: time.Now().UTC().Format(time.RFC3339Nano),
		Host: host, What: what, Tool: tool,
	})
	if err == nil {
		return nil
	}
	if loopback(host) {
		if _, seen := ledgerWarned.LoadOrStore(path, true); !seen {
			ledgerWarn(fmt.Sprintf("network ledger %s cannot be written (%v); fetches from this machine are made but not recorded", path, err))
		}
		return nil
	}
	return &localError{fmt.Errorf("network ledger %s: %w; %s was not started", path, err, tool)}
}

// appendLedger writes e as one line of the ledger at path.
func appendLedger(path string, e LedgerEntry) error {
	// The ledger lives in ~/.graphlume, which is private (0700).
	if err := safefile.MkdirPrivate(filepath.Dir(path)); err != nil {
		return err
	}
	w, err := auditfile.Open(path, ledgerOptions)
	if err != nil {
		return err
	}
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = w.Write(append(line, '\n'))
	return err
}

// ledgerTransport records each request in the ledger and then sends it.
type ledgerTransport struct {
	base http.RoundTripper
	path string
	what string

	mu sync.Mutex
	w  *auditfile.Writer
}

// ledgerWarn receives the one warning about a ledger that cannot be
// written. A variable for tests.
var ledgerWarn = func(msg string) { fmt.Fprintln(os.Stderr, "warning: "+msg) }

// ledgerWarned holds the ledger paths already warned about.
var ledgerWarned sync.Map

func (t *ledgerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.record(req); err != nil {
		if !loopback(req.URL.Hostname()) {
			if req.Body != nil {
				_ = req.Body.Close()
			}
			return nil, &localError{fmt.Errorf("network ledger %s: %w; the request was not sent", t.path, err)}
		}
		// A request to this machine (an offline bundle served on
		// 127.0.0.1) never reaches the network, so a home directory the
		// ledger cannot be written in does not stop it.
		if _, seen := ledgerWarned.LoadOrStore(t.path, true); !seen {
			ledgerWarn(fmt.Sprintf("network ledger %s cannot be written (%v); requests to this machine are sent but not recorded", t.path, err))
		}
	}
	return t.base.RoundTrip(req)
}

func (t *ledgerTransport) record(req *http.Request) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.w == nil {
		// The ledger lives in ~/.graphlume, which is private (0700).
		if err := safefile.MkdirPrivate(filepath.Dir(t.path)); err != nil {
			return err
		}
		w, err := auditfile.Open(t.path, ledgerOptions)
		if err != nil {
			return err
		}
		t.w = w
	}
	line, err := json.Marshal(LedgerEntry{
		Time: time.Now().UTC().Format(time.RFC3339Nano),
		Host: req.URL.Hostname(),
		What: t.what,
	})
	if err != nil {
		return err
	}
	_, err = t.w.Write(append(line, '\n'))
	return err
}

// withLedger wraps base so each request is recorded first, when recording is
// on; otherwise it returns base.
func withLedger(base http.RoundTripper, what string) http.RoundTripper {
	path := currentLedger()
	if path == "" {
		return base
	}
	return &ledgerTransport{base: base, path: path, what: what}
}

// Requests is what a ledger adds up to over a window.
type Requests struct {
	// Total is the requests recorded in the window.
	Total int64 `json:"total"`
	// Hosts splits Total by host: most requests first, then by name.
	Hosts []HostRequests `json:"hosts"`
	// Skipped counts lines that were not entries, or had no readable time.
	Skipped int64 `json:"skipped,omitempty"`
	// Recorded is whether the ledger file exists at all. A missing ledger
	// means this user's GraphLume has never sent a request since it began
	// recording.
	Recorded bool `json:"recorded"`
}

// HostRequests is the requests to one host.
type HostRequests struct {
	Host     string `json:"host"`
	Requests int64  `json:"requests"`
}

// CountRequests reads the ledger at path and counts the requests whose time
// is at or after since and before until; a zero bound leaves that side open.
// A missing ledger is zero requests, not an error.
func CountRequests(path string, since, until time.Time) (Requests, error) {
	var out Requests
	f, err := os.Open(path) //nolint:gosec // G304: the ledger GraphLume itself writes under ~/.graphlume
	if errors.Is(err, fs.ErrNotExist) {
		out.Hosts = []HostRequests{}
		return out, nil
	}
	if err != nil {
		return out, fmt.Errorf("read the network ledger: %w", err)
	}
	defer func() { _ = f.Close() }()
	out.Recorded = true

	hosts := map[string]int64{}
	r := bufio.NewReaderSize(f, maxLedgerLine)
	for {
		line, tooLong, err := readLedgerLine(r)
		if len(line) > 0 || tooLong {
			if tooLong {
				out.Skipped++
			} else if at, host, ok := parseLedgerLine(line); !ok {
				out.Skipped++
			} else if (since.IsZero() || !at.Before(since)) && (until.IsZero() || at.Before(until)) {
				out.Total++
				if _, seen := hosts[host]; !seen && len(hosts) >= maxLedgerHosts {
					host = otherHosts
				}
				hosts[host]++
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, fmt.Errorf("read the network ledger: %w", err)
		}
	}
	out.Hosts = make([]HostRequests, 0, len(hosts))
	for h, n := range hosts {
		out.Hosts = append(out.Hosts, HostRequests{Host: h, Requests: n})
	}
	sort.Slice(out.Hosts, func(i, j int) bool {
		if out.Hosts[i].Requests != out.Hosts[j].Requests {
			return out.Hosts[i].Requests > out.Hosts[j].Requests
		}
		return out.Hosts[i].Host < out.Hosts[j].Host
	})
	return out, nil
}

// readLedgerLine returns the next line without its newline. A line longer
// than the reader's buffer is consumed and reported as tooLong, never held.
func readLedgerLine(r *bufio.Reader) (line []byte, tooLong bool, err error) {
	for {
		chunk, err := r.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			tooLong = true
			continue
		}
		if tooLong {
			return nil, true, err
		}
		if n := len(chunk); n > 0 && chunk[n-1] == '\n' {
			chunk = chunk[:n-1]
		}
		return chunk, false, err
	}
}

func parseLedgerLine(line []byte) (time.Time, string, bool) {
	var e LedgerEntry
	if err := json.Unmarshal(line, &e); err != nil || e.Host == "" {
		return time.Time{}, "", false
	}
	at, err := time.Parse(time.RFC3339Nano, e.Time)
	if err != nil {
		return time.Time{}, "", false
	}
	return at, e.Host, true
}
