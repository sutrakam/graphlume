package mcp

// Cursors: the opaque next_cursor that continues a paged answer.
//
// An offset alone says "skip N rows", and it says it to whatever the index
// holds when the next page is asked for. Re-index between the two calls, or let
// an incremental update add a caller, and offset=50 silently skips a row or
// shows one twice. A cursor carries the position together with the index it
// was read from, (run_id, mutation_seq), and the question it belongs to, under
// an HMAC with a key this server made for itself. A cursor from a changed
// index is refused as stale, never followed into shifted rows; one this server
// did not issue for this question is refused as invalid.
//
// THE KEY IS PER SERVER AND NEVER STORED. A cursor is a continuation of an
// answer this server gave; after a restart there is nothing to continue, and
// a key on disk would be one more secret to protect. offset still pages
// across restarts, without the check.

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// cursorPos is what a cursor carries.
type cursorPos struct {
	Offset      int
	RunID       int64
	MutationSeq int64

	// Question is a hash of the tool and every argument but cursor, offset
	// and fresh, so a cursor continues the question it was issued for and no
	// other.
	Question uint64
}

// A cursor's signed body is a version byte, then the offset, run and
// mutation sequence as varints and the question as an unsigned varint; the
// MAC follows it.
const (
	cursorVersion = 1
	cursorMACLen  = 16

	// cursorMaxBodyLen is the longest body: a varint of 64 bits is at most
	// binary.MaxVarintLen64 bytes.
	cursorMaxBodyLen = 1 + 4*binary.MaxVarintLen64
)

// cursorTextLen is the length of the longest cursor, which is what a
// next_cursor line is charged before its cursor is minted: never less than it
// will cost.
var cursorTextLen = base64.RawURLEncoding.EncodedLen(cursorMaxBodyLen + cursorMACLen)

// cursorKey signs and checks this server's cursors.
type cursorKey []byte

// newCursorKey makes the per-server key.
func newCursorKey() (cursorKey, error) {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, fmt.Errorf("mcp: cursor key: %w", err)
	}
	return k, nil
}

func (k cursorKey) mac(body []byte) []byte {
	m := hmac.New(sha256.New, k)
	m.Write(body)
	return m.Sum(nil)[:cursorMACLen]
}

// mint encodes p as an opaque cursor.
func (k cursorKey) mint(p cursorPos) string {
	b := make([]byte, 0, cursorMaxBodyLen+cursorMACLen)
	b = append(b, cursorVersion)
	b = binary.AppendVarint(b, int64(p.Offset))
	b = binary.AppendVarint(b, p.RunID)
	b = binary.AppendVarint(b, p.MutationSeq)
	b = binary.AppendUvarint(b, p.Question)
	return base64.RawURLEncoding.EncodeToString(append(b, k.mac(b)...))
}

// errCursorForged is a cursor this server did not mint, or one altered since.
var errCursorForged = errors.New("cursor was not issued by this server, or was altered")

// open checks a cursor's signature and decodes it.
func (k cursorKey) open(s string) (cursorPos, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(raw) <= cursorMACLen || len(raw) > cursorMaxBodyLen+cursorMACLen {
		return cursorPos{}, errCursorForged
	}
	body, sum := raw[:len(raw)-cursorMACLen], raw[len(raw)-cursorMACLen:]
	if !hmac.Equal(sum, k.mac(body)) || body[0] != cursorVersion {
		return cursorPos{}, errCursorForged
	}
	rest := body[1:]
	next := func() int64 {
		v, n := binary.Varint(rest)
		if n <= 0 {
			rest = nil
			return -1
		}
		rest = rest[n:]
		return v
	}
	off, run, seq := next(), next(), next()
	q, n := binary.Uvarint(rest)
	if n <= 0 || n != len(rest) || off < 0 || off > maxCursorOffset {
		return cursorPos{}, errCursorForged
	}
	return cursorPos{Offset: int(off), RunID: run, MutationSeq: seq, Question: q}, nil
}

// maxCursorOffset is the largest offset a cursor may carry; this server never
// mints one near it, so anything above was not minted here.
const maxCursorOffset = 1 << 31

// cursorError is a refused cursor, with the wire code and the remedy.
type cursorError struct {
	code   string
	reason string
}

func (e *cursorError) Error() string { return e.reason }

const (
	codeStaleCursor   = "stale_cursor"
	codeInvalidCursor = "invalid_cursor"
)

// hint is the next step for a refused cursor.
func (e *cursorError) hint() string {
	if e.code == codeStaleCursor {
		return "The index changed after this cursor was issued (a re-index or an incremental update), so its " +
			"position no longer points at the same row. Call again without cursor to read from the first page; " +
			"retrying with this cursor will fail identically."
	}
	return "Pass next_cursor exactly as the previous answer gave it, with the same other arguments, " +
		"or call again without cursor to read from the first page."
}

func staleCursor(format string, args ...any) *cursorError {
	return &cursorError{code: codeStaleCursor, reason: "stale_cursor: " + fmt.Sprintf(format, args...)}
}

func invalidCursor(format string, args ...any) *cursorError {
	return &cursorError{code: codeInvalidCursor, reason: "invalid_cursor: " + fmt.Sprintf(format, args...)}
}

// pageFailure renders a refused page argument: a cursor with its own code and
// remedy, anything else as the malformed limit or offset it is.
func pageFailure(err error) (*sdk.CallToolResult, *Response, error) {
	var ce *cursorError
	if errors.As(err, &ce) {
		return failEcho(ce.code, ce.hint(), "%s: the cursor was refused"+errEvidenceTail, ce.Error(), ce.code)
	}
	return failEcho("invalid_argument", "Pass limit and offset as non-negative numbers, or omit them.",
		"limit or offset is malformed"+errEvidenceTail, err.Error())
}

// questionHash identifies the question a call asks: its tool and its
// arguments, without the ones that only choose a page of the answer or how
// its source is served. Map keys marshal sorted, so the same arguments hash
// the same however a client ordered them.
func questionHash(req *sdk.CallToolRequest) uint64 {
	h := sha256.New()
	if req != nil && req.Params != nil {
		h.Write([]byte(req.Params.Name))
		h.Write([]byte{0})
		args := map[string]any{}
		if len(req.Params.Arguments) > 0 && json.Unmarshal(req.Params.Arguments, &args) == nil {
			delete(args, "cursor")
			delete(args, "offset")
			delete(args, "fresh")
			canon, _ := json.Marshal(args)
			h.Write(canon)
		} else {
			h.Write(req.Params.Arguments)
		}
	}
	return binary.BigEndian.Uint64(h.Sum(nil))
}

// runRead is the run a call answered from and that run's mutation sequence,
// recorded by currentRun the first time the call resolves its run, before it
// reads a row.
type runRead struct {
	mu    sync.Mutex
	known bool
	runID int64
	seq   int64
}

type runReadKey struct{}

// withRunRead gives a call somewhere to record the run it reads.
func withRunRead(ctx context.Context) context.Context {
	return context.WithValue(ctx, runReadKey{}, &runRead{})
}

func runReadFrom(ctx context.Context) *runRead {
	rr, _ := ctx.Value(runReadKey{}).(*runRead)
	return rr
}

// record keeps the first run the call resolved. A later resolution in the same
// call does not move it: the rows were read from the first.
func (rr *runRead) record(runID, seq int64) {
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if !rr.known {
		rr.known, rr.runID, rr.seq = true, runID, seq
	}
}

// read is what record kept, and whether it kept anything for runID.
func (rr *runRead) read(runID int64) (int64, bool) {
	if rr == nil {
		return 0, false
	}
	rr.mu.Lock()
	defer rr.mu.Unlock()
	return rr.seq, rr.known && rr.runID == runID && runID > 0
}

// noteRunRead records the run a call resolved and its mutation sequence. A
// failed read of the sequence records nothing, so the answer mints no cursor
// and a cursor passed in is refused: neither can be checked.
func (s *Server) noteRunRead(ctx context.Context, runID int64) {
	rr := runReadFrom(ctx)
	if rr == nil {
		return
	}
	seq, err := s.deps.Registry.MutationSeq(ctx, runID)
	if err != nil {
		return
	}
	rr.record(runID, seq)
}

// checkCursor refuses a cursor that does not continue this answer: one issued
// for another question, or by an index that has changed since, including
// during this call.
func (s *Server) checkCursor(ctx context.Context, req *sdk.CallToolRequest, p *Page, runID int64) error {
	pos := p.cursor
	if pos == nil {
		return nil
	}
	if pos.Question != questionHash(req) {
		return invalidCursor("this cursor was issued for a different question; a cursor continues only the call that returned it")
	}
	seq, ok := runReadFrom(ctx).read(runID)
	if !ok {
		return staleCursor("the index this answer was read from could not be identified, so the cursor cannot be checked against it")
	}
	if pos.RunID != runID {
		return staleCursor("the cursor was issued by index run %d and the index is now run %d", pos.RunID, runID)
	}
	if pos.MutationSeq != seq {
		return staleCursor("index run %d has been updated since the cursor was issued (mutation %d, now %d)",
			runID, pos.MutationSeq, seq)
	}
	if now, err := s.deps.Registry.MutationSeq(ctx, runID); err != nil || now != seq {
		return staleCursor("index run %d was updated while this page was being read", runID)
	}
	return nil
}

// cursorMinter returns what mints this answer's next_cursor, or nil when the
// index it was read from is not known, in which case the answer pages by
// offset alone.
func (s *Server) cursorMinter(ctx context.Context, req *sdk.CallToolRequest, runID int64) func(offset int) string {
	seq, ok := runReadFrom(ctx).read(runID)
	if !ok {
		return nil
	}
	q := questionHash(req)
	return func(offset int) string {
		return s.cursors.mint(cursorPos{Offset: offset, RunID: runID, MutationSeq: seq, Question: q})
	}
}
