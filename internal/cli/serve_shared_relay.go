package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
)

// The relay's half of a `serve --shared` session.
//
// The shared server is one process behind every client, so when it dies (a
// crash, an upgrade, a kill) every relay loses its connection at once. A relay
// that then exited left its client with no GraphLume and no reason. So the
// relay outlives the server: it answers the requests the server took with it,
// and at the client's next message connects again, starting a server when none
// answers. The new server is given the client's own initialize first, and its
// answer to that is kept from the client, which already has one.
//
// It connects at the next message and not at once: a server the user stopped
// on purpose must not be started again by every idle window.

// sharedRelay is one client's session over successive shared servers.
type sharedRelay struct {
	ctx   context.Context
	path  string
	root  string
	flags sharedFlags
	log   func(msg string, args ...any)

	outMu sync.Mutex
	out   io.Writer

	mu   sync.Mutex
	conn net.Conn // nil: the server is gone and none was needed since
	stop func() bool
	// pending are the client's requests not yet answered.
	pending map[string]struct{}
	// asked are the server's own requests not yet answered (roots/list): an
	// answer to one a dead server asked is not passed to the next.
	asked map[string]struct{}
	// initialize and initialized are the client's opening messages, given to
	// each later server; initID is the id of the first while it is unanswered.
	initialize, initialized []byte
	initID                  string
	clientDone              bool

	finished chan error // buffered: how the session ended
}

// relayShared connects a client's stdin and stdout to the shared server on
// path for the repository at root, starting the server when none answers.
// The server refuses a relay whose flags are not its own. It returns when the
// client closes its side, or when no session could be opened at the start.
func relayShared(ctx context.Context, path, root string, flags sharedFlags, in io.Reader, out io.Writer, log func(string, ...any)) error {
	conn, br, stop, err := openSharedSessionRetrying(ctx, path, root, flags)
	if err != nil {
		return err
	}
	if log == nil {
		log = func(string, ...any) {}
	}
	r := &sharedRelay{ctx: ctx, path: path, root: root, flags: flags, log: log, out: out,
		conn: conn, stop: stop, pending: map[string]struct{}{}, asked: map[string]struct{}{},
		finished: make(chan error, 1)}
	defer r.hangUp()
	go r.fromServer(conn, br)
	go r.fromClient(in)
	select {
	case err := <-r.finished:
		return err
	case <-ctx.Done():
		return nil
	}
}

// openSharedSessionRetrying is openSharedSession, once more when the server
// was exiting for want of clients as it took the connection. Nothing of the
// client's has been sent by then.
func openSharedSessionRetrying(ctx context.Context, path, root string, flags sharedFlags) (net.Conn, *bufio.Reader, func() bool, error) {
	conn, br, stop, err := openSharedSession(ctx, path, root, flags)
	if errors.Is(err, errSharedClosedEarly) && ctx.Err() == nil {
		conn, br, stop, err = openSharedSession(ctx, path, root, flags)
	}
	return conn, br, stop, err
}

func (r *sharedRelay) finish(err error) {
	select {
	case r.finished <- err:
	default:
	}
}

// hangUp closes the connection when the session is over.
func (r *sharedRelay) hangUp() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dropLocked()
}

func (r *sharedRelay) dropLocked() {
	if r.conn != nil {
		r.stop()
		_ = r.conn.Close()
		r.conn = nil
	}
}

// write sends one or more whole lines to the client.
func (r *sharedRelay) write(b []byte) error {
	r.outMu.Lock()
	defer r.outMu.Unlock()
	_, err := r.out.Write(b)
	return err
}

// refuse answers the client's request id with an error.
func (r *sharedRelay) refuse(id json.RawMessage, code int, message string) {
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": id,
		"error": map[string]any{"code": code, "message": message},
	})
	_ = r.write(append(b, '\n'))
}

// fromServer copies the server's messages on conn to the client, noting which
// requests they answer, until the connection ends.
func (r *sharedRelay) fromServer(conn net.Conn, br *bufio.Reader) {
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 && err == nil {
			r.noteServerLine(line)
			if werr := r.write(line); werr != nil {
				r.finish(fmt.Errorf("shared server: %w", werr)) // the client no longer reads
				return
			}
		}
		if err != nil {
			r.serverGone(conn)
			return
		}
	}
}

func (r *sharedRelay) noteServerLine(line []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range splitMessages(bytes.TrimSpace(line)) {
		if id, ok := extractResponseID(m); ok {
			delete(r.pending, id)
			if id == r.initID {
				r.initID = ""
			}
			continue
		}
		if e, problem := decodeEnvelope(m); problem == "" && e.isCall() {
			r.asked[string(e.ID)] = struct{}{}
		}
	}
}

// serverGone is the end of the connection conn. When the client is done it
// ends the session; otherwise the requests the server took with it are
// answered, since no other server will.
func (r *sharedRelay) serverGone(conn net.Conn) {
	r.mu.Lock()
	if r.conn != conn {
		r.mu.Unlock()
		return
	}
	r.dropLocked()
	lost := make([]string, 0, len(r.pending))
	for id := range r.pending {
		lost = append(lost, id)
	}
	clear(r.pending)
	clear(r.asked)
	if r.initID != "" {
		// Never answered: the client sends it again or gives up.
		r.initID, r.initialize = "", nil
	}
	done := r.clientDone || r.ctx.Err() != nil
	r.mu.Unlock()

	for _, id := range lost {
		r.refuse(json.RawMessage(id), -32603, "the shared GraphLume server stopped before it answered this request, "+
			"so whether an edit it asked for was made is not known. Send the request again: a new server is started for it")
	}
	if done {
		var err error
		if len(lost) > 0 && r.ctx.Err() == nil {
			err = errors.New("the shared server stopped before it answered every request")
		}
		r.finish(err)
		return
	}
	r.log("the shared server stopped; the next request connects to a new one", "socket", r.path)
}

// fromClient passes the client's messages to the server, line by line, until
// the client closes its side.
func (r *sharedRelay) fromClient(in io.Reader) {
	lines := newJSONLineFilter(in, nil)
	for {
		line, err := lines.readBoundedLine()
		if errors.Is(err, errFrameTooLarge) {
			r.refuse(nil, -32700, "Parse error: frame too large")
			continue
		}
		if len(line) > 0 {
			r.toServer(line)
		}
		if err != nil {
			break
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clientDone = true
	if r.conn == nil {
		r.finish(nil)
		return
	}
	// End of the client's input: the server answers what is pending, then
	// ends the session and closes its side.
	if uc, ok := r.conn.(*net.UnixConn); ok {
		_ = uc.CloseWrite()
	}
}

// toServer sends one line of the client's, connecting to a new server first
// when the last one is gone. When that fails, the requests in the line are
// answered with the reason and the relay stays, to try again at the next.
func (r *sharedRelay) toServer(line []byte) {
	msgs := splitMessages(bytes.TrimSpace(line))
	r.mu.Lock()
	if r.conn == nil && len(bytes.TrimSpace(line)) > 0 {
		if err := r.reconnectLocked(line); err != nil {
			r.mu.Unlock()
			if r.ctx.Err() != nil {
				return
			}
			r.log("no shared server for this request", "error", err)
			for _, m := range msgs {
				if e, problem := decodeEnvelope(m); problem == "" && e.isCall() {
					r.refuse(e.ID, -32603, "the shared GraphLume server stopped, and a new one could not be used: "+err.Error())
				}
			}
			return
		}
	}
	conn := r.conn
	if conn == nil {
		r.mu.Unlock()
		return
	}
	for _, m := range msgs {
		if id, ok := extractResponseID(m); ok {
			if _, mine := r.asked[id]; !mine && len(msgs) == 1 {
				r.mu.Unlock()
				return // the answer to a question a server that is gone asked
			}
			delete(r.asked, id)
			continue
		}
		r.noteClientMessage(m)
	}
	r.mu.Unlock()
	// Not under the lock: fromServer needs it to go on reading, and a server
	// whose answers are not read may stop reading too. A failed write is a
	// server that is gone: fromServer sees the same end and answers for what is
	// pending.
	_, _ = conn.Write(line)
}

// noteClientMessage records a request as pending and keeps the client's
// opening messages. m may point into the read buffer. r.mu is held.
func (r *sharedRelay) noteClientMessage(m []byte) {
	e, problem := decodeEnvelope(m)
	if problem != "" {
		return // the server answers it
	}
	if e.isCall() {
		r.pending[string(e.ID)] = struct{}{}
	}
	if e.Method == nil {
		return
	}
	switch *e.Method {
	case "initialize":
		r.initialize, r.initID = append(bytes.Clone(bytes.TrimSpace(m)), '\n'), string(e.ID)
		r.initialized = nil
	case "notifications/initialized":
		r.initialized = append(bytes.Clone(bytes.TrimSpace(m)), '\n')
	case "notifications/cancelled":
		var p struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(e.Params, &p) == nil {
			delete(r.pending, string(p.RequestID)) // it may never be answered
		}
	}
}

// reconnectLocked opens a session on a new server and brings it to where the
// client's was. next is the message it is opened for: a client that is about
// to initialize is not initialized twice. r.mu is held.
func (r *sharedRelay) reconnectLocked(next []byte) error {
	conn, br, stop, err := openSharedSessionRetrying(r.ctx, r.path, r.root, r.flags)
	if err != nil {
		return err
	}
	if e, problem := decodeEnvelope(bytes.TrimSpace(next)); r.initialize != nil &&
		(problem != "" || e.Method == nil || *e.Method != "initialize") {
		if err := replayInitialize(conn, br, r.initialize, r.initialized); err != nil {
			stop()
			_ = conn.Close()
			return err
		}
	}
	r.conn, r.stop = conn, stop
	r.log("connected to a new shared server", "socket", r.path)
	go r.fromServer(conn, br)
	return nil
}

// replayInitialize gives a new server the client's opening messages and reads
// its answer to the first, which the client is not sent.
func replayInitialize(conn net.Conn, br *bufio.Reader, initialize, initialized []byte) error {
	e, _ := decodeEnvelope(bytes.TrimSpace(initialize))
	if _, err := conn.Write(initialize); err != nil {
		return fmt.Errorf("open the client's session on the new shared server: %w", err)
	}
	for {
		line, err := br.ReadBytes('\n')
		if err != nil {
			return fmt.Errorf("open the client's session on the new shared server: %w", err)
		}
		if id, ok := extractResponseID(line); ok && id == string(e.ID) {
			break
		}
	}
	if len(initialized) == 0 {
		return nil
	}
	if _, err := conn.Write(initialized); err != nil {
		return fmt.Errorf("open the client's session on the new shared server: %w", err)
	}
	return nil
}
