package auditfile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Sink receives each audit line after it has been written to the log. Emit
// gets one or more whole lines (each ends in a newline) and must not block:
// a collector that is slow or down must not slow the tool call a line records.
// A sink that cannot deliver drops the line; the log file stays the record.
type Sink interface {
	Emit(lines []byte)
	Close() error
}

const (
	// syslogFacility is 13, "log audit" (RFC 5424, table 1).
	syslogFacility = 13
	// syslogSDID is the structured-data id of the fields a collector can
	// filter on without parsing the message. The enterprise number is the
	// documentation one reserved by RFC 5612.
	syslogSDID = "graphlume@32473"
	// syslogDialTimeout and syslogWriteTimeout keep a dead collector from
	// holding up the writer.
	syslogDialTimeout  = 500 * time.Millisecond
	syslogWriteTimeout = 500 * time.Millisecond
)

// syslogFields are the audit fields copied into the structured data, in
// order. Everything else stays in the message, which is the whole JSON line.
var syslogFields = []string{"tool", "outcome", "transport", "token_name", "session", "repo", "duration_ms"}

// FormatSyslog is one audit JSON line as an RFC 5424 message, without framing:
//
//	<PRI>1 TIMESTAMP HOSTNAME APP-NAME PROCID MSGID [SD] MSG
//
// PRI is facility 13 (log audit) with a severity from the outcome: ok is
// informational (6), tool_error a warning (4), protocol_error an error (3).
// TIMESTAMP is the line's own time when it has one, else now. MSGID is
// tool_call. The message is the line itself, so no field is lost.
func FormatSyslog(line []byte, host, app string, procID int, now time.Time) []byte {
	line = bytes.TrimRight(line, "\r\n")
	var f map[string]any
	_ = json.Unmarshal(line, &f)
	sev := 6
	switch f["outcome"] {
	case "tool_error":
		sev = 4
	case "protocol_error":
		sev = 3
	}
	ts := now.UTC()
	if s, ok := f["time"].(string); ok {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			ts = t.UTC()
		}
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "<%d>1 %s %s %s %s tool_call ", syslogFacility*8+sev,
		ts.Format("2006-01-02T15:04:05.000000Z"), syslogToken(host, 255), syslogToken(app, 48), strconv.Itoa(procID))
	var sd bytes.Buffer
	for _, k := range syslogFields {
		v, ok := f[k]
		if !ok {
			continue
		}
		var s string
		switch x := v.(type) {
		case string:
			s = x
		case float64:
			s = strconv.FormatFloat(x, 'f', -1, 64)
		default:
			continue
		}
		fmt.Fprintf(&sd, ` %s="%s"`, k, syslogEscape(s))
	}
	if sd.Len() == 0 {
		b.WriteByte('-')
	} else {
		b.WriteString("[" + syslogSDID)
		b.Write(sd.Bytes())
		b.WriteByte(']')
	}
	b.WriteByte(' ')
	b.Write(line)
	return b.Bytes()
}

// syslogToken is s as a header field: printable ASCII without spaces, at most
// n bytes, "-" when nothing is left.
func syslogToken(s string, n int) string {
	var b strings.Builder
	for _, r := range s {
		if r > 32 && r < 127 {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if len(out) > n {
		out = out[:n]
	}
	if out == "" {
		return "-"
	}
	return out
}

// syslogEscape escapes an SD-PARAM value: backslash, quote and the closing
// bracket (RFC 5424, section 6.3.3).
func syslogEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, `]`, `\]`).Replace(s)
}

// SyslogSink sends audit lines to a syslog collector as RFC 5424 messages.
// UDP sends one datagram per message; TCP frames each message with its octet
// count (RFC 6587) and redials after a failure. Emit only queues: one
// goroutine dials and writes, so a collector that is down or blackholed costs
// the audit writer nothing. A full queue or a failed send drops the line
// (Dropped counts them).
type SyslogSink struct {
	network, addr, host, app string
	ch                       chan []byte
	done                     chan struct{}

	mu      sync.RWMutex
	closed  bool
	dropped uint64

	// conn belongs to the sender goroutine; Close touches it only after done.
	conn net.Conn
	// dial, when set, opens conn in place of net.DialTimeout. Tests only.
	dial func(network, addr string, timeout time.Duration) (net.Conn, error)
}

const (
	// syslogQueue is how many lines wait for the sender before Emit drops.
	syslogQueue = 256
	// syslogCloseGrace bounds how long Close keeps sending what is queued.
	syslogCloseGrace = time.Second
)

// NewSyslogSink returns a sink for addr, "udp://host:514" or "tcp://host:6514";
// a bare host:port is UDP. Nothing is dialled until the first line.
func NewSyslogSink(addr, app string) (*SyslogSink, error) {
	network := "udp"
	if i := strings.Index(addr, "://"); i >= 0 {
		network, addr = addr[:i], addr[i+3:]
	}
	if network != "udp" && network != "tcp" {
		return nil, fmt.Errorf("syslog address: scheme %q: want udp or tcp", network)
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return nil, fmt.Errorf("syslog address %q: want host:port", addr)
	}
	host, _ := os.Hostname()
	s := &SyslogSink{network: network, addr: addr, host: host, app: app,
		ch: make(chan []byte, syslogQueue), done: make(chan struct{})}
	go s.loop()
	return s, nil
}

// Emit queues each line. It never blocks.
func (s *SyslogSink) Emit(lines []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range bytes.Split(bytes.TrimRight(lines, "\n"), []byte("\n")) {
		if len(bytes.TrimSpace(l)) == 0 {
			continue
		}
		if s.closed {
			s.dropped++
			continue
		}
		// Only Emit sends, under s.mu, so a queue with room keeps it until
		// the send below. Checking first spares copying a line that would
		// be dropped: the copy is the only work Emit does per line.
		if len(s.ch) == cap(s.ch) {
			s.dropped++
			continue
		}
		s.ch <- append([]byte(nil), l...)
	}
}

// Dropped is how many lines were not delivered.
func (s *SyslogSink) Dropped() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.dropped
}

func (s *SyslogSink) addDropped(n uint64) {
	s.mu.Lock()
	s.dropped += n
	s.mu.Unlock()
}

func (s *SyslogSink) loop() {
	defer close(s.done)
	var cutoff time.Time // set once the queue is closed
	for l := range s.ch {
		if cutoff.IsZero() {
			s.mu.RLock()
			if s.closed {
				cutoff = time.Now().Add(syslogCloseGrace)
			}
			s.mu.RUnlock()
		}
		if !cutoff.IsZero() && time.Now().After(cutoff) {
			s.addDropped(1)
			continue
		}
		msg := FormatSyslog(l, s.host, s.app, os.Getpid(), time.Now())
		if s.network == "tcp" {
			msg = append([]byte(strconv.Itoa(len(msg))+" "), msg...)
		}
		if s.send(msg) != nil {
			s.drop()
			if s.send(msg) != nil { // one redial, then the line is dropped
				s.drop()
				s.addDropped(1)
			}
		}
	}
	s.drop()
}

func (s *SyslogSink) send(msg []byte) error {
	if s.conn == nil {
		var c net.Conn
		var err error
		if s.dial != nil {
			c, err = s.dial(s.network, s.addr, syslogDialTimeout)
		} else {
			c, err = net.DialTimeout(s.network, s.addr, syslogDialTimeout)
		}
		if err != nil {
			return err
		}
		s.conn = c
	}
	_ = s.conn.SetWriteDeadline(time.Now().Add(syslogWriteTimeout))
	_, err := s.conn.Write(msg)
	return err
}

func (s *SyslogSink) drop() {
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
}

// Close sends what is queued, for at most a second, and stops.
func (s *SyslogSink) Close() error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.ch)
	}
	s.mu.Unlock()
	<-s.done
	return nil
}
