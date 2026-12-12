package download

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/auditfile"
)

// useLedger records this test's requests at a ledger of its own and puts
// recording back as it was afterwards.
func useLedger(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state", LedgerFile)
	SetLedger(path)
	t.Cleanup(func() { SetLedger("") })
	return path
}

func ledgerLines(t *testing.T, path string) []LedgerEntry {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // G304: a path under t.TempDir
	if err != nil {
		t.Fatalf("read the ledger: %v", err)
	}
	var out []LedgerEntry
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var e LedgerEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("ledger line is not an entry: %q", line)
		}
		out = append(out, e)
	}
	return out
}

// TestVerifiedRecordsEveryRequestInTheLedger: every HTTP request the download
// path sends is one ledger line, a redirect and a retry included, so the
// count is of requests and not of downloads.
func TestVerifiedRecordsEveryRequestInTheLedger(t *testing.T) {
	path := useLedger(t)
	body := bytes.Repeat([]byte("graphlume-"), 50_000)
	cut, calls := cuttingServer(t, body, len(body)/3, true)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, cut.URL+"/asset", http.StatusFound)
	}))
	t.Cleanup(redirect.Close)

	dest := filepath.Join(t.TempDir(), "asset")
	if err := Verified(context.Background(), Request{URL: redirect.URL, SHA256: digest(body), Dest: dest, What: "test asset"}); err != nil {
		t.Fatalf("download: %v", err)
	}
	// Two attempts, each a redirect then the file: four requests.
	got := ledgerLines(t, path)
	if want := 2 * int(atomic.LoadInt32(calls)); len(got) != want {
		t.Fatalf("ledger has %d entries, want %d (every request, redirects included): %+v", len(got), want, got)
	}
	for _, e := range got {
		if e.Host != "127.0.0.1" || e.What != "test asset" {
			t.Errorf("entry %+v, want host 127.0.0.1 and what %q", e, "test asset")
		}
		if _, err := time.Parse(time.RFC3339Nano, e.Time); err != nil {
			t.Errorf("entry time %q is not RFC 3339: %v", e.Time, err)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("ledger mode %v, want owner-only", mode)
	}
}

// TestALedgerThatCannotBeWrittenWarnsOnceAndDoesNotBlock: a ledger that
// cannot be opened (a read-only home directory) costs the record, not the
// download. The user is warned once, and every request still goes out.
// A request to the network that the ledger cannot record is not sent.
func TestARequestThatCannotBeRecordedIsNotSent(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	SetLedger(filepath.Join(blocker, LedgerFile))
	t.Cleanup(func() { SetLedger("") })
	// Past the test guard, so the ledger is what refuses; the .invalid host
	// cannot be reached if it did not.
	t.Setenv(TestNetworkEnv, "1")
	dest := filepath.Join(dir, "x")
	err := Verified(context.Background(), Request{URL: "https://example.invalid/x", SHA256: digest([]byte("x")), Dest: dest, What: "x"})
	if err == nil || !strings.Contains(err.Error(), "network ledger") || !strings.Contains(err.Error(), "not sent") {
		t.Fatalf("err = %v, want a refusal naming the network ledger", err)
	}
	if _, statErr := os.Stat(dest); statErr == nil {
		t.Error("a file was left behind")
	}
}

// A request to this machine (a --from bundle on 127.0.0.1) is sent even when
// the ledger cannot be written, with one warning.
func TestALedgerThatCannotBeWrittenWarnsOnceAndDoesNotBlock(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	SetLedger(filepath.Join(blocker, LedgerFile))
	t.Cleanup(func() { SetLedger("") })
	var warnings []string
	saved := ledgerWarn
	ledgerWarn = func(msg string) { warnings = append(warnings, msg) }
	t.Cleanup(func() { ledgerWarn = saved })

	ts, calls := countingServer(t, []byte("x"))
	for i := range 2 {
		dest := filepath.Join(dir, "x"+strconv.Itoa(i))
		if err := Verified(context.Background(), Request{URL: ts.URL, SHA256: digest([]byte("x")), Dest: dest, What: "x"}); err != nil {
			t.Fatalf("download %d: %v", i, err)
		}
	}
	if n := atomic.LoadInt32(calls); n != 2 {
		t.Errorf("%d request(s) sent, want 2", n)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "network ledger") {
		t.Fatalf("warnings = %q, want one naming the network ledger", warnings)
	}
}

// TestNoLedgerUnlessTurnedOn: a program that never calls SetLedger (a test
// of another package, a library user) records nothing anywhere.
func TestNoLedgerUnlessTurnedOn(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	SetLedger("")
	ts, _ := countingServer(t, []byte("x"))
	if err := Verified(context.Background(), Request{URL: ts.URL, SHA256: digest([]byte("x")), Dest: filepath.Join(t.TempDir(), "x")}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(LedgerPath()); !os.IsNotExist(err) {
		t.Errorf("a ledger was written without SetLedger: %v", err)
	}
}

// TestCountRequestsByWindowAndHost: the count honours the window (since
// inclusive, until exclusive), groups by host in a fixed order, and skips a
// line that is not an entry rather than miscounting it.
func TestCountRequestsByWindowAndHost(t *testing.T) {
	path := filepath.Join(t.TempDir(), LedgerFile)
	lines := []string{
		`{"time":"2026-11-01T10:00:00Z","host":"github.com","what":"model"}`,
		`{"time":"2026-11-02T10:00:00.5Z","host":"proxy.golang.org","what":"tool"}`,
		`not json`,
		`{"time":"2026-11-02T11:00:00Z","host":"github.com","what":"model"}`,
		`{"time":"not a time","host":"github.com"}`,
		`{"time":"2026-11-03T00:00:00Z","host":"github.com","what":"model"}`,
		strings.Repeat("x", 2*maxLedgerLine),
		`{"time":"2026-11-02T12:00:00Z","host":"api.nuget.org","what":"tool"}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	all, err := CountRequests(path, time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if all.Total != 5 || all.Skipped != 3 || !all.Recorded {
		t.Errorf("whole ledger: %+v, want 5 requests and 3 skipped lines", all)
	}
	if got := hostList(all.Hosts); got != "github.com=3 api.nuget.org=1 proxy.golang.org=1" {
		t.Errorf("hosts = %s", got)
	}

	since := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	until := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	day, err := CountRequests(path, since, until)
	if err != nil {
		t.Fatal(err)
	}
	if day.Total != 3 || hostList(day.Hosts) != "api.nuget.org=1 github.com=1 proxy.golang.org=1" {
		t.Errorf("2026-11-02 only: %+v", day)
	}

	none, err := CountRequests(filepath.Join(t.TempDir(), LedgerFile), time.Time{}, time.Time{})
	if err != nil || none.Total != 0 || none.Recorded {
		t.Errorf("a missing ledger: %+v, %v; want zero requests and Recorded false", none, err)
	}
}

func hostList(hs []HostRequests) string {
	parts := make([]string, 0, len(hs))
	for _, h := range hs {
		parts = append(parts, h.Host+"="+strconv.FormatInt(h.Requests, 10))
	}
	return strings.Join(parts, " ")
}

// TestNetworkLedgerCapped: the ledger rotates at its size cap and keeps three
// rotated files, however many requests are recorded.
func TestNetworkLedgerCapped(t *testing.T) {
	path := useLedger(t)
	old := ledgerOptions
	ledgerOptions = auditfile.Options{MaxBytes: 400, MaxBackups: 3}
	t.Cleanup(func() { ledgerOptions = old })
	for i := 0; i < 60; i++ {
		if err := RecordSubprocess("npm", "registry.example", "pkg-"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	backups, _ := filepath.Glob(filepath.Join(filepath.Dir(path), stem+"-*.jsonl"))
	if len(backups) != 3 {
		t.Fatalf("%d rotated ledgers kept, want 3", len(backups))
	}
	if fi, err := os.Stat(path); err != nil || fi.Size() > 400+300 {
		t.Fatalf("ledger size %v (err %v) is past the cap", fi, err)
	}
}
