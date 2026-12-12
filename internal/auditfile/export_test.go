package auditfile

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

const sampleLine = `{"time":"2026-12-08T10:11:12.5Z","transport":"mcp","token_name":"ci","tool":"search","duration_ms":12,"outcome":"tool_error","result_bytes":300,"empty":true}`

func TestSyslogRFC5424Format(t *testing.T) {
	got := string(FormatSyslog([]byte(sampleLine+"\n"), "my host", "graphlume", 42, time.Unix(0, 0)))
	// <PRI>VERSION TIMESTAMP HOSTNAME APP PROCID MSGID SD MSG
	re := regexp.MustCompile(`^<(\d+)>1 (\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{6}Z) (\S+) (\S+) (\S+) (\S+) (\[.*?\]|-) (\{.*\})$`)
	m := re.FindStringSubmatch(got)
	if m == nil {
		t.Fatalf("not an RFC 5424 message: %q", got)
	}
	if m[1] != "108" { // facility 13 * 8 + warning 4
		t.Errorf("PRI = %s, want 108", m[1])
	}
	if m[2] != "2026-12-08T10:11:12.500000Z" {
		t.Errorf("timestamp = %s, want the line's own time", m[2])
	}
	if m[3] != "myhost" || m[4] != "graphlume" || m[5] != "42" || m[6] != "tool_call" {
		t.Errorf("header = %v", m[3:7])
	}
	for _, want := range []string{`[graphlume@32473`, `tool="search"`, `outcome="tool_error"`, `token_name="ci"`, `duration_ms="12"`} {
		if !strings.Contains(m[7], want) {
			t.Errorf("structured data %s lacks %s", m[7], want)
		}
	}
	if m[8] != sampleLine {
		t.Errorf("message = %s, want the whole line", m[8])
	}
	// A value with the characters RFC 5424 escapes.
	esc := string(FormatSyslog([]byte(`{"outcome":"ok","tool":"a\"b]c\\"}`), "", "", 1, time.Unix(0, 0)))
	if !strings.Contains(esc, `tool="a\"b\]c\\"`) || !strings.HasPrefix(esc, "<110>1 ") || !strings.Contains(esc, " - - 1 tool_call ") {
		t.Errorf("escaping or nil values wrong: %s", esc)
	}
}

func TestSyslogSinkUDP(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no UDP on loopback")
	}
	defer func() { _ = pc.Close() }()
	s, err := NewSyslogSink(pc.LocalAddr().String(), "graphlume")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	s.Emit([]byte(sampleLine + "\n"))
	_ = pc.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 4096)
	n, _, err := pc.ReadFrom(buf)
	if err != nil || !strings.HasPrefix(string(buf[:n]), "<108>1 ") {
		t.Fatalf("datagram = %q, %v", buf[:n], err)
	}
	if _, err := NewSyslogSink("ftp://x:1", "a"); err == nil {
		t.Error("an unknown scheme was accepted")
	}
}

func TestOTLPExportFields(t *testing.T) {
	got := make(chan []byte, 1)
	var path, ctype string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		path, ctype = r.URL.Path, r.Header.Get("Content-Type")
		got <- b
	}))
	defer srv.Close()
	sink, err := NewOTLPSink(srv.URL, "graphlume")
	if err != nil {
		t.Fatal(err)
	}
	w, err := Open(filepath.Join(t.TempDir(), "audit.jsonl"), Options{Sinks: []Sink{sink}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(sampleLine + "\n")); err != nil {
		t.Fatal(err)
	}
	_ = sink.Close() // flushes
	var body []byte
	select {
	case body = <-got:
	case <-time.After(3 * time.Second):
		t.Fatal("the collector received nothing")
	}
	if path != "/v1/logs" || ctype != "application/json" {
		t.Errorf("request = %s %s", path, ctype)
	}
	var req struct {
		ResourceLogs []struct {
			Resource  struct{ Attributes []otlpAttr } `json:"resource"`
			ScopeLogs []struct {
				LogRecords []struct {
					TimeUnixNano   string
					SeverityNumber int
					SeverityText   string
					Body           map[string]string
					Attributes     []otlpAttr
				}
			}
		}
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatal(err)
	}
	rec := req.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	if req.ResourceLogs[0].Resource.Attributes[0].Value["stringValue"] != "graphlume" {
		t.Errorf("service.name missing")
	}
	if rec.SeverityNumber != 13 || rec.SeverityText != "WARN" || rec.Body["stringValue"] != sampleLine {
		t.Errorf("record = %+v", rec)
	}
	if want := time.Date(2026, 12, 8, 10, 11, 12, 500_000_000, time.UTC).UnixNano(); rec.TimeUnixNano != itoa(want) {
		t.Errorf("time = %s, want %d", rec.TimeUnixNano, want)
	}
	attrs := map[string]map[string]any{}
	for _, a := range rec.Attributes {
		attrs[a.Key] = a.Value
	}
	checks := map[string]any{"graphlume.tool": "search", "graphlume.duration_ms": "12", "graphlume.empty": true, "graphlume.token_name": "ci"}
	for k, want := range checks {
		for _, v := range attrs[k] {
			if v != want {
				t.Errorf("%s = %v, want %v", k, v, want)
			}
		}
		if attrs[k] == nil {
			t.Errorf("attribute %s missing", k)
		}
	}
	if sink.Dropped() != 0 {
		t.Errorf("dropped = %d", sink.Dropped())
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

// stalledConn is a connection to a collector that never reads: Write blocks,
// past any write deadline, until the test releases it.
type stalledConn struct {
	net.Conn
	writing chan struct{} // closed when the first Write starts
	once    sync.Once
	release chan struct{}
}

func (c *stalledConn) Write(p []byte) (int, error) {
	c.once.Do(func() { close(c.writing) })
	<-c.release
	return 0, io.ErrClosedPipe
}

func (c *stalledConn) SetWriteDeadline(time.Time) error { return nil }
func (c *stalledConn) Close() error                     { return nil }

// A collector that accepts but never reads must not slow Emit: lines are
// queued, the sender stalls on its own goroutine, and the overflow is counted.
// The sender is held in Write for as long as the test runs, so the verdict
// does not depend on socket buffer sizes, write timeouts or how fast the
// machine copies: an Emit that waited for the collector would never return.
func TestSyslogSinkEmitDoesNotBlockOnStalledCollector(t *testing.T) {
	s, err := NewSyslogSink("tcp://127.0.0.1:1", "graphlume")
	if err != nil {
		t.Fatal(err)
	}
	conn := &stalledConn{writing: make(chan struct{}), release: make(chan struct{})}
	s.dial = func(string, string, time.Duration) (net.Conn, error) { return conn, nil }
	defer func() {
		close(conn.release)
		_ = s.Close()
	}()

	s.Emit([]byte(sampleLine + "\n"))
	<-conn.writing // the sender holds that line and is stuck writing it

	const extra = 8
	emitted := make(chan struct{})
	go func() {
		defer close(emitted)
		for i := 0; i < syslogQueue+extra; i++ {
			s.Emit([]byte(sampleLine + "\n"))
		}
	}()
	ceiling := time.Minute // only an Emit stuck for good comes near it
	if dl, ok := t.Deadline(); ok && time.Until(dl) < 2*ceiling {
		ceiling = time.Until(dl) / 2
	}
	select {
	case <-emitted:
	case <-time.After(ceiling):
		t.Fatalf("Emit blocked on a stalled collector: %d lines dropped so far", s.Dropped())
	}
	if got := s.Dropped(); got != extra {
		t.Errorf("dropped %d lines, want the %d past the queue of %d", got, extra, syslogQueue)
	}
}
