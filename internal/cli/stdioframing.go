package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"time"
)

// A malformed line from the client must not end the session.
//
// MCP over stdio is newline-delimited JSON, and the SDK treats a line it cannot
// parse as a fatal transport error: `graphlume serve` exited on the first bad
// frame, and every request after it went unanswered. A client that emits one
// stray line — a debug print, a truncated write, a log statement that escaped
// onto stdout — killed the whole session.
//
// JSON-RPC's own answer is a parse error and a live connection, not a hangup.
// The SDK does not expose a hook for that, so the malformed line is filtered
// out before the decoder ever sees it: the session survives, and the drop is
// logged rather than silently swallowed so a client author can find their bug.
//
// A filter built with a stdioSession also ANSWERS what the SDK would have
// ended the session over, as JSON-RPC prescribes: -32700 (id null) for text
// that is not JSON, -32600 for an empty batch and for a message that is
// neither a request nor a response. A parse error has no id to reply to, so
// its reply carries id null. Without a session the line is only dropped.
type jsonLineFilter struct {
	src  *bufio.Reader
	log  *slog.Logger
	rest []byte
	sess *stdioSession
}

// stdioSession is what the reading and writing halves of one stdio MCP
// session share: a lock so a reply the filter writes never interleaves with
// one the SDK writes, and the ids of requests not yet answered.
//
// The second is what makes end of input safe. A client that writes its
// requests and closes stdin is a normal client (a script, a shell pipe); the
// SDK treats the closed stream as the end of the session and exits while the
// requests are still being worked on, so nothing was answered. The filter
// withholds the end of input until every request it passed on has a reply.
type stdioSession struct {
	mu      sync.Mutex
	out     io.Writer
	pending map[string]struct{}
	idle    *sync.Cond
	// negotiated is the protocol version the client's initialize asked
	// for, as the SDK negotiates it; "" before initialize.
	negotiated string
}

// drainTimeout bounds how long end of input waits for unanswered requests.
const drainTimeout = 2 * time.Minute

func newStdioSession(out io.Writer) *stdioSession {
	s := &stdioSession{out: out, pending: map[string]struct{}{}}
	s.idle = sync.NewCond(&s.mu)
	return s
}

// Writer is the one writer both the SDK and the filter reply through.
func (s *stdioSession) Writer() io.Writer { return sessionWriter{s} }

type sessionWriter struct{ s *stdioSession }

func (w sessionWriter) Write(p []byte) (int, error) {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	n, err := w.s.out.Write(p)
	if len(w.s.pending) > 0 {
		for _, m := range splitMessages(bytes.TrimSpace(p)) {
			if id, ok := extractResponseID(m); ok {
				delete(w.s.pending, id)
			}
		}
		if len(w.s.pending) == 0 {
			w.s.idle.Broadcast()
		}
	}
	return n, err
}

func extractResponseID(data []byte) (string, bool) {
	data = bytes.TrimSpace(data)
	if len(data) < 2 || data[0] != '{' {
		return "", false
	}
	i := 1
	var id string
	hasMethod := false
	for i < len(data) {
		for i < len(data) && (data[i] == ' ' || data[i] == '\t' || data[i] == '\r' || data[i] == '\n' || data[i] == ',') {
			i++
		}
		if i >= len(data) || data[i] == '}' {
			break
		}
		if data[i] != '"' {
			return fallbackExtractID(data)
		}
		keyStart := i + 1
		i++
		for i < len(data) && data[i] != '"' {
			if data[i] == '\\' && i+1 < len(data) {
				i++
			}
			i++
		}
		if i >= len(data) {
			break
		}
		key := string(data[keyStart:i])
		i++
		for i < len(data) && (data[i] == ' ' || data[i] == '\t' || data[i] == '\r' || data[i] == '\n' || data[i] == ':') {
			i++
		}
		if i >= len(data) {
			break
		}
		valStart := i
		depthB, depthC := 0, 0
		inStr := false
		for i < len(data) {
			c := data[i]
			if inStr {
				if c == '\\' && i+1 < len(data) {
					i++
				} else if c == '"' {
					inStr = false
				}
			} else {
				if c == '"' {
					inStr = true
				} else if c == '{' {
					depthB++
				} else if c == '}' {
					if depthB == 0 {
						break
					}
					depthB--
				} else if c == '[' {
					depthC++
				} else if c == ']' {
					depthC--
				} else if c == ',' && depthB == 0 && depthC == 0 {
					break
				}
			}
			i++
		}
		val := bytes.TrimSpace(data[valStart:i])
		switch key {
		case "method":
			hasMethod = true
		case "id":
			id = string(val)
		}
	}
	if !hasMethod && id != "" && id != "null" {
		return id, true
	}
	return "", false
}

func fallbackExtractID(data []byte) (string, bool) {
	var r struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if json.Unmarshal(data, &r) == nil && len(r.ID) > 0 && r.Method == "" {
		return string(r.ID), true
	}
	return "", false
}

// waitIdle blocks until every tracked request has been answered, or the
// timeout passes.
func (s *stdioSession) waitIdle(timeout time.Duration) {
	deadline := time.AfterFunc(timeout, func() {
		s.mu.Lock()
		s.pending = map[string]struct{}{}
		s.idle.Broadcast()
		s.mu.Unlock()
	})
	defer deadline.Stop()
	s.mu.Lock()
	for len(s.pending) > 0 {
		s.idle.Wait()
	}
	s.mu.Unlock()
}

// reply writes one JSON-RPC error response for a message the filter refused.
//
// It is written past the pending bookkeeping: a refused message was never
// tracked, and its id may be that of a request still in flight (a duplicate),
// whose own answer must still be waited for.
func (s *stdioSession) reply(id json.RawMessage, code int, message string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": message},
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.out.Write(append(b, '\n'))
}

// splitMessages returns the messages in one line: itself, or the elements of
// a batch.
func splitMessages(line []byte) []json.RawMessage {
	if len(line) > 0 && line[0] == '[' {
		var batch []json.RawMessage
		if json.Unmarshal(line, &batch) == nil {
			return batch
		}
		return nil
	}
	return []json.RawMessage{line}
}

// admit decides what to do with one valid-JSON line: it reports whether the
// line goes on to the SDK, having answered it here when it does not.
//
// Everything the SDK's decoder would return as a read error is answered
// here, because the SDK ends the session on any read error: a version tag
// other than "2.0", an id that is not a string, number or null, and a batch
// once the negotiated protocol version no longer allows batches.
func (s *stdioSession) admit(line []byte) bool {
	if len(line) == 0 || line[0] != '[' && line[0] != '{' {
		s.reply(nil, -32600, "Invalid Request: a message is a JSON object or a batch of them")
		return false
	}
	if line[0] == '[' {
		msgs := splitMessages(line)
		if len(msgs) == 0 {
			s.reply(nil, -32600, "Invalid Request: empty batch")
			return false
		}
		if v := s.protocolVersion(); v >= batchlessProtocolVersion {
			s.reply(nil, -32600, "Invalid Request: JSON-RPC batching is not supported in protocol version "+v+"; send one message per line")
			return false
		}
		var calls []json.RawMessage
		seen := make(map[string]bool, len(msgs))
		for _, m := range msgs {
			env, problem := decodeEnvelope(m)
			if problem == "" && env.isCall() {
				if seen[string(env.ID)] {
					problem = "duplicate id " + string(env.ID) + " in one batch"
				}
				seen[string(env.ID)] = true
				calls = append(calls, env.ID)
			}
			if problem != "" {
				s.reply(nil, -32600, "Invalid Request: batch element: "+problem)
				return false
			}
		}
		if dup := s.claim(calls...); dup != nil {
			s.reply(nil, -32600, "Invalid Request: batch element: id "+string(dup)+" is already in use by a request still in flight")
			return false
		}
		return true
	}
	m, problem := decodeEnvelope(line)
	if problem != "" {
		s.reply(m.replyID(), -32600, "Invalid Request: "+problem)
		return false
	}
	if m.isCall() {
		if dup := s.claim(m.ID); dup != nil {
			s.reply(m.ID, -32600, "Invalid Request: id "+string(dup)+" is already in use by a request still in flight; wait for its answer or use another id")
			return false
		}
	}
	if m.Method != nil && *m.Method == "initialize" {
		s.noteInitialize(m.Params)
	}
	return true
}

// claim records ids as requests in flight, all or none: when one is already
// in flight it returns that id and records nothing. A second request with an
// in-flight id would get one answer between the two (E2E D10).
func (s *stdioSession) claim(ids ...json.RawMessage) json.RawMessage {
	if len(ids) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if _, busy := s.pending[string(id)]; busy {
			return id
		}
	}
	for _, id := range ids {
		s.pending[string(id)] = struct{}{}
	}
	return nil
}

// batchlessProtocolVersion is the first MCP protocol version without
// JSON-RPC batches.
const batchlessProtocolVersion = "2025-06-18"

// batchProtocolVersions are the versions before it that the SDK negotiates
// as asked; any other version asked for is answered with a newer one.
var batchProtocolVersions = map[string]bool{"2025-03-26": true, "2024-11-05": true}

// noteInitialize records the protocol version an initialize request asks
// for, as the version the SDK will negotiate.
func (s *stdioSession) noteInitialize(params json.RawMessage) {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(params, &p)
	v := p.ProtocolVersion
	if !batchProtocolVersions[v] && v < batchlessProtocolVersion {
		v = batchlessProtocolVersion // negotiated up to a supported version
	}
	s.mu.Lock()
	if s.negotiated == "" {
		s.negotiated = v
	}
	s.mu.Unlock()
}

func (s *stdioSession) protocolVersion() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.negotiated
}

// envelope is the JSON-RPC part of one message.
type envelope struct {
	Version *string         `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  *string         `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
	idOK    bool
}

func (e envelope) isCall() bool { return e.Method != nil && len(e.ID) > 0 && string(e.ID) != "null" }

// replyID is the id an error answer carries: the message's own when it is a
// valid id, null otherwise.
func (e envelope) replyID() json.RawMessage {
	if e.idOK {
		return e.ID
	}
	return nil
}

// decodeEnvelope reads one message's envelope and names what makes it an
// invalid request, or returns "".
func decodeEnvelope(msg []byte) (envelope, string) {
	var e envelope
	if len(msg) == 0 || msg[0] != '{' {
		return e, "a message is a JSON object"
	}
	if err := json.Unmarshal(msg, &e); err != nil {
		return e, "a member has the wrong type"
	}
	e.idOK = validID(e.ID)
	switch {
	case !e.idOK:
		return e, "an id is a string, a number or null"
	case e.Version == nil || *e.Version != "2.0":
		return e, `"jsonrpc" must be "2.0"`
	case e.Method == nil && len(e.Result) == 0 && len(e.Error) == 0:
		return e, "no method"
	case !intID(e.ID):
		// The SDK holds a number id as an int64: 1.5 was answered as 1 and
		// 2^70 as 2^63-1, so the client never saw its own id again (E2E D10).
		return e, "a number id is a whole number from -2^63 to 2^63-1, written without a fraction or exponent"
	case e.Method != nil && string(bytes.TrimSpace(e.ID)) == "null":
		// The SDK takes a request with id null for a notification and never
		// answers it (E2E D10).
		return e, "a request id is not null; leave the id out to send a notification"
	}
	return e, ""
}

// intID reports whether a number id is one the SDK echoes back unchanged: a
// canonical int64. Ids that are not numbers pass.
func intID(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] == '"' || string(raw) == "null" {
		return true
	}
	n, err := strconv.ParseInt(string(raw), 10, 64)
	return err == nil && strconv.FormatInt(n, 10) == string(raw)
}

// validID reports whether raw is an id the SDK decodes: absent, null, a
// string or a number.
func validID(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return true
	}
	switch raw[0] {
	case '"':
		return true
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return true
	}
	return false
}

// newJSONLineFilter wraps r, passing through only lines that are syntactically
// valid JSON.
//
// A frame longer than the read buffer is gathered chunk by chunk up to
// maxFrameBytes, so the buffer is sized for a common frame, not the largest:
// a shared server runs one filter per client, and a buffer of maxFrameBytes
// each held 16 MiB per connection whether or not a frame ever needed it. A
// line beyond maxFrameBytes is answered as too large rather than truncated:
// handing the decoder half a frame would manufacture the exact corruption
// this filter exists to absorb.
func newJSONLineFilter(r io.Reader, log *slog.Logger) *jsonLineFilter {
	return &jsonLineFilter{src: bufio.NewReaderSize(r, frameReadBytes), log: log}
}

// newSessionFilter is newJSONLineFilter for a live session: it answers what
// it rejects and holds back end of input until requests are answered.
func newSessionFilter(r io.Reader, sess *stdioSession, log *slog.Logger) *jsonLineFilter {
	f := newJSONLineFilter(r, log)
	f.sess = sess
	return f
}

// maxFrameBytes bounds one buffered frame (16 MiB).
const maxFrameBytes = 16 << 20

// frameReadBytes is the filter's read buffer (64 KiB); longer frames are
// gathered across reads.
const frameReadBytes = 64 << 10

var errFrameTooLarge = errors.New("frame exceeded maximum size")

func (f *jsonLineFilter) readBoundedLine() ([]byte, error) {
	var line []byte
	for {
		chunk, err := f.src.ReadSlice('\n')
		if err == nil {
			if len(line) == 0 {
				return chunk, nil
			}
			return append(line, chunk...), nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			if len(line)+len(chunk) > maxFrameBytes {
				// Drain remainder of the oversized line until newline
				for {
					_, drainErr := f.src.ReadSlice('\n')
					if drainErr == nil || !errors.Is(drainErr, bufio.ErrBufferFull) {
						break
					}
				}
				return nil, errFrameTooLarge
			}
			line = append(line, chunk...)
			continue
		}
		if len(chunk) > 0 {
			line = append(line, chunk...)
		}
		return line, err
	}
}

func (f *jsonLineFilter) Read(p []byte) (int, error) {
	for len(f.rest) == 0 {
		line, err := f.readBoundedLine()
		if errors.Is(err, errFrameTooLarge) {
			if f.sess != nil {
				f.sess.reply(nil, -32700, "Parse error: frame too large")
			}
			if f.log != nil {
				f.log.Warn("dropped an oversized line from the MCP client; the session continues",
					"max_bytes", maxFrameBytes)
			}
			continue
		}
		if len(line) > 0 {
			trimmed := trimSpaceBytes(line)
			switch {
			case len(trimmed) == 0:
				f.rest = line
			case json.Valid(trimmed):
				if f.sess == nil || f.sess.admit(trimmed) {
					f.rest = line
				}
			default:
				if f.sess != nil {
					f.sess.reply(nil, -32700, "Parse error")
				}
				if f.log != nil {
					// Bounded in the log too: a hostile client could otherwise write
					// a megabyte of junk straight into the operator's journal.
					f.log.Warn("dropped a malformed line from the MCP client; the session continues",
						"bytes", len(trimmed), "prefix", string(firstN(trimmed, 120)))
				}
			}
		}
		if err != nil {
			if len(f.rest) == 0 {
				if f.sess != nil {
					// The client has said all it will say. Let the server
					// finish answering before the session is allowed to end.
					f.sess.waitIdle(drainTimeout)
				}
				return 0, err
			}
			break
		}
	}
	n := copy(p, f.rest)
	f.rest = f.rest[n:]
	return n, nil
}

func trimSpaceBytes(b []byte) []byte {
	start := 0
	for start < len(b) && isSpaceByte(b[start]) {
		start++
	}
	end := len(b)
	for end > start && isSpaceByte(b[end-1]) {
		end--
	}
	return b[start:end]
}

func isSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\v' || c == '\f'
}

func firstN(b []byte, n int) []byte {
	if len(b) <= n {
		return b
	}
	return b[:n]
}
