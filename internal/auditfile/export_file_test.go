package auditfile

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// awsDocKey is the access key id AWS publishes for documentation; the
// redactor recognises it like a real one.
const awsDocKey = "AKIAIOSFODNN7EXAMPLE"

// secretLine is an audit line one of whose free-text fields carries a key.
const secretLine = `{"time":"2026-12-08T10:11:12.5Z","transport":"rest","tool":"search","outcome":"ok","duration_ms":3,"user_agent":"curl key=` + awsDocKey + `","empty":false}`

func readExport(t *testing.T, path string) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // G304: the test's own temp file
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("export line %q is not JSON: %v", sc.Text(), err)
		}
		out = append(out, m)
	}
	return out
}

// TestFileSinkWritesSchemaAndRedacts: every audited event reaches the export
// file as one JSON object carrying the schema id, with its fields under their
// own names and any secret in a value redacted, while the audit log itself
// keeps the line as written.
func TestFileSinkWritesSchemaAndRedacts(t *testing.T) {
	dir := t.TempDir()
	exp := filepath.Join(dir, "export", "audit-export.jsonl")
	sink, err := NewFileSink(exp)
	if err != nil {
		t.Fatal(err)
	}
	w, err := Open(filepath.Join(dir, "audit.jsonl"), Options{Sinks: []Sink{sink}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(sampleLine + "\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteBatch([]byte(secretLine + "\n" + sampleLine + "\n")); err != nil {
		t.Fatal(err)
	}
	if err := sink.Close(); err != nil {
		t.Fatal(err)
	}
	got := readExport(t, exp)
	if len(got) != 3 {
		t.Fatalf("export holds %d lines, want 3", len(got))
	}
	for i, m := range got {
		if m["schema"] != SchemaID {
			t.Errorf("line %d schema = %v, want %s", i, m["schema"], SchemaID)
		}
		if m["tool"] != "search" || m["time"] == nil {
			t.Errorf("line %d lost its fields: %v", i, m)
		}
	}
	if got[0]["duration_ms"] != float64(12) || got[0]["empty"] != true {
		t.Errorf("types changed: %v", got[0])
	}
	ua, _ := got[1]["user_agent"].(string)
	if strings.Contains(ua, awsDocKey) || !strings.Contains(ua, "[REDACTED:") {
		t.Errorf("user_agent = %q, want the key redacted", ua)
	}
	raw, _ := os.ReadFile(exp) //nolint:gosec // G304: the test's own temp file
	if bytes.Contains(raw, []byte(awsDocKey)) {
		t.Error("the export file holds the key")
	}
	if fi, err := os.Stat(exp); err == nil && runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("export mode = %v, want 0600", fi.Mode().Perm())
	}
	if sink.Dropped() != 0 {
		t.Errorf("dropped = %d", sink.Dropped())
	}
}

// TestFileSinkFollowsRotation: the export is opened for each write, so a file
// renamed away (logrotate's default) is replaced by a new one at the path on
// the next line, and nothing more goes to the renamed copy.
func TestFileSinkFollowsRotation(t *testing.T) {
	dir := t.TempDir()
	exp := filepath.Join(dir, "export.jsonl")
	sink, err := NewFileSink(exp)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sink.Close() }()
	sink.Emit([]byte(sampleLine + "\n"))
	waitFor(t, func() bool { return len(readExport(t, exp)) == 1 })
	if err := os.Rename(exp, exp+".1"); err != nil {
		t.Fatal(err)
	}
	sink.Emit([]byte(sampleLine + "\n"))
	waitFor(t, func() bool { _, err := os.Stat(exp); return err == nil && len(readExport(t, exp)) == 1 })
	if n := len(readExport(t, exp+".1")); n != 1 {
		t.Errorf("rotated copy holds %d lines, want 1", n)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in 5s")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestFileSinkStalledDiskDropsWithoutBlocking: a write that never returns (a
// hung network mount) holds only the sink's goroutine. Emit keeps returning,
// the overflow past the bounded queue is counted, the first drop is reported
// once, and Close returns in bounded time.
func TestFileSinkStalledDiskDropsWithoutBlocking(t *testing.T) {
	sink, err := NewFileSink(filepath.Join(t.TempDir(), "export.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	writing, release := make(chan struct{}), make(chan struct{})
	var started atomic.Bool
	sink.write = func([]byte) error {
		if started.CompareAndSwap(false, true) {
			close(writing)
		}
		<-release
		return errors.New("stalled")
	}
	var notices atomic.Int32
	sink.SetDropNotice(func() { notices.Add(1) })
	defer close(release)

	sink.Emit([]byte(sampleLine + "\n"))
	<-writing
	const extra = 5
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < fileQueue+extra; i++ {
			sink.Emit([]byte(sampleLine + "\n"))
		}
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("Emit blocked on a stalled disk")
	}
	if got := sink.Dropped(); got != extra {
		t.Errorf("dropped %d, want the %d past the queue of %d", got, extra, fileQueue)
	}
	if n := notices.Load(); n != 1 {
		t.Errorf("drop notice ran %d times, want once", n)
	}
	start := time.Now()
	_ = sink.Close()
	if d := time.Since(start); d > fileCloseGrace+5*time.Second {
		t.Errorf("Close took %s on a stalled disk", d)
	}
}

// TestFileSinkRefusesUnwritablePath: a path that cannot be written is an
// error when the sink is made, not a silent loss of every line.
func TestFileSinkRefusesUnwritablePath(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewFileSink(filepath.Join(blocker, "export.jsonl")); err == nil {
		t.Error("a path under a regular file was accepted")
	}
	if _, err := NewFileSink(""); err == nil {
		t.Error("an empty path was accepted")
	}
}

// TestNoSinksWritesNoExport: without a sink configured, writing the audit log
// creates nothing beside it but its lock.
func TestNoSinksWritesNoExport(t *testing.T) {
	dir := t.TempDir()
	w, err := Open(filepath.Join(dir, "audit.jsonl"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(sampleLine + "\n")); err != nil {
		t.Fatal(err)
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if n := e.Name(); n != "audit.jsonl" && n != "audit.lock" {
			t.Errorf("unexpected file %s", n)
		}
	}
}

// TestSyslogSinkRedacts: the syslog message carries the redacted line too.
func TestSyslogSinkRedacts(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no UDP on loopback")
	}
	defer func() { _ = pc.Close() }()
	s, err := NewSyslogSink("udp://"+pc.LocalAddr().String(), "graphlume")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	w, err := Open(filepath.Join(t.TempDir(), "audit.jsonl"), Options{Sinks: []Sink{s}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(secretLine + "\n")); err != nil {
		t.Fatal(err)
	}
	_ = pc.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 8192)
	n, _, err := pc.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	msg := string(buf[:n])
	re := regexp.MustCompile(`^<\d{1,3}>1 \d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{6}Z \S+ graphlume \d+ tool_call (\[.*?\]|-) \{.*\}$`)
	if !re.MatchString(msg) {
		t.Errorf("not an RFC 5424 message: %q", msg)
	}
	if strings.Contains(msg, awsDocKey) || !strings.Contains(msg, "[REDACTED:") {
		t.Errorf("message not redacted: %q", msg)
	}
}

// TestSyslogUnixSocket: unix:// sends to a local datagram socket (the local
// syslog daemon's /dev/log), one RFC 5424 message per datagram.
func TestSyslogUnixSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		if _, err := NewSyslogSink("unix:///dev/log", "graphlume"); err == nil || !strings.Contains(err.Error(), "not supported") {
			t.Errorf("err = %v, want not supported on Windows", err)
		}
		return
	}
	// A short directory: a socket path is limited to about 100 bytes.
	dir, err := os.MkdirTemp("", "gls")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	sock := filepath.Join(dir, "log")
	pc, err := net.ListenPacket("unixgram", sock)
	if err != nil {
		t.Skip("no unix datagram sockets here")
	}
	defer func() { _ = pc.Close() }()
	s, err := NewSyslogSink("unix://"+sock, "graphlume")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	s.Emit([]byte(sampleLine + "\n"))
	_ = pc.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 8192)
	n, _, err := pc.ReadFrom(buf)
	if err != nil || !strings.HasPrefix(string(buf[:n]), "<108>1 ") {
		t.Fatalf("datagram = %q, %v", buf[:n], err)
	}
	if _, err := NewSyslogSink("unix://", "graphlume"); err == nil {
		t.Error("an empty socket path was accepted")
	}
}

// TestParseSyslogAddr covers the address forms the config accepts.
func TestParseSyslogAddr(t *testing.T) {
	for in, want := range map[string]string{
		"127.0.0.1:514":       "udp 127.0.0.1:514",
		"udp://h:514":         "udp h:514",
		"tcp://h:6514":        "tcp h:6514",
		"unix:///var/run/log": "unix /var/run/log",
	} {
		if runtime.GOOS == "windows" && strings.HasPrefix(in, "unix") {
			continue
		}
		n, a, err := ParseSyslogAddr(in)
		if err != nil || n+" "+a != want {
			t.Errorf("ParseSyslogAddr(%q) = %q %q %v, want %s", in, n, a, err, want)
		}
	}
	for _, bad := range []string{"ftp://h:1", "tcp://nohost", "unix://rel/path"} {
		if _, _, err := ParseSyslogAddr(bad); err == nil {
			t.Errorf("ParseSyslogAddr(%q) accepted", bad)
		}
	}
}
