package mcp

// Cursors: the opaque next_cursor that continues a paged answer.
//
// An offset alone says "skip N rows", and it says it to whatever the index
// holds when the next page is asked for. Add a caller between two calls and
// offset=50 silently skips a row or shows one twice. A cursor carries the
// position AND the row it continues after, the anchor (a hash of that row's
// stable key: kind, name and path), and the question it belongs to,
// under an HMAC with a key this server made for itself.
//
// THE INDEX'S MUTATION SEQUENCE IS NOT IN IT. It changes on every edit the
// index catches up with, whether or not the edit touched the rows being paged,
// so keying a cursor on it refused a perfectly good cursor after any unrelated
// save. A cursor is now refused only when its anchor is gone: the row it
// continues after is no longer in the answer (anchor_gone). Where the whole
// answer is held in memory the anchor is found again wherever it moved to, so
// rows added or removed ahead of it do not matter; where the answer is paged in
// the store, the row just before the cursor's position is read with the page
// and must still be the anchor.
//
// A cursor this server did not issue for this question is refused as invalid.
//
// THE KEY IS PER SERVER AND NEVER STORED. A cursor is a continuation of an
// answer this server gave; after a restart there is nothing to continue, and
// a key on disk would be one more secret to protect. offset still pages
// across restarts, without the check.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// cursorPos is what a cursor carries.
type cursorPos struct {
	// Offset is the position the next page starts at: the last sort position
	// plus one, and where the anchor is looked for first.
	Offset int

	// Anchor is the key hash of the row the cursor continues after, the last
	// row of the page that issued it; see itemKey. Zero when that page
	// carried no row to name, in which case the position alone is followed.
	Anchor uint64

	// Question is a hash of the tool and every argument but cursor, offset,
	// fresh and budget, so a cursor continues the question it was issued for and no
	// other.
	Question uint64
}

// A cursor's signed body is a version byte, then the offset as a varint and
// the anchor and the question as unsigned varints; the MAC follows it.
const (
	cursorVersion = 2
	cursorMACLen  = 16

	// cursorMaxBodyLen is the longest body: a varint of 64 bits is at most
	// binary.MaxVarintLen64 bytes.
	cursorMaxBodyLen = 1 + 3*binary.MaxVarintLen64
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
	b = binary.AppendUvarint(b, p.Anchor)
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
	off, n := binary.Varint(rest)
	if n <= 0 {
		return cursorPos{}, errCursorForged
	}
	rest = rest[n:]
	anchor, n := binary.Uvarint(rest)
	if n <= 0 {
		return cursorPos{}, errCursorForged
	}
	rest = rest[n:]
	q, n := binary.Uvarint(rest)
	if n <= 0 || n != len(rest) || off < 0 || off > maxCursorOffset {
		return cursorPos{}, errCursorForged
	}
	return cursorPos{Offset: int(off), Anchor: anchor, Question: q}, nil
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
	codeAnchorGone    = "anchor_gone"
	codeInvalidCursor = "invalid_cursor"
)

// hint is the next step for a refused cursor.
func (e *cursorError) hint() string {
	if e.code == codeAnchorGone {
		return "The row this cursor continues after is no longer in the answer (it was removed or renamed by an " +
			"edit or a re-index), so there is no place to read on from. Call again without cursor to read " +
			"from the first page; retrying with this cursor will fail identically."
	}
	return "Pass next_cursor exactly as the previous answer gave it, with the same other arguments, " +
		"or call again without cursor to read from the first page."
}

func anchorGone(format string, args ...any) *cursorError {
	return &cursorError{code: codeAnchorGone, reason: "anchor_gone: " + fmt.Sprintf(format, args...)}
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
			// budget cuts rows from the page and chooses none of them, so a
			// caller may read on with a larger one.
			delete(args, "budget")
			canon, _ := json.Marshal(args)
			h.Write(canon)
		} else {
			h.Write(req.Params.Arguments)
		}
	}
	return binary.BigEndian.Uint64(h.Sum(nil))
}

// itemKey is the stable key of a row, hashed: what it is (kind), what it is
// called, which file it is in. It is the part of a row that survives the
// bounds an answer is cut to (names and paths are clipped, and the clipped
// form is what the next cursor is made from, so only a prefix is compared)
// and does not change when other rows come or go.
//
// The line is left out on purpose: an edit above the row moves it without
// removing it, and a key that held the line turned such a cursor into
// anchor_gone. Rows that share a key (two call sites of one caller in one
// file) are told apart by position: relocate takes the one nearest where the
// cursor expected it.
func itemKey(it Item) uint64 {
	prefix := func(s string) string { return s[:min(len(s), 64)] }
	h := sha256.New()
	for _, f := range []string{it.Kind, prefix(it.Name), prefix(it.FQN), prefix(it.Path)} {
		h.Write([]byte(f))
		h.Write([]byte{0})
	}
	if k := binary.BigEndian.Uint64(h.Sum(nil)); k != 0 {
		return k
	}
	return 1 // zero means "no anchor"
}

// relocate finds the anchor among items: at the position the cursor named when
// it is still there, else at the nearest row with its key. ok is false when no
// row has it.
func relocate(items []Item, anchor uint64, hint int) (at int, ok bool) {
	if hint >= 0 && hint < len(items) && itemKey(items[hint]) == anchor {
		return hint, true
	}
	best := -1
	for i := range items {
		if itemKey(items[i]) != anchor {
			continue
		}
		if best < 0 || abs(i-hint) < abs(best-hint) {
			best = i
		}
	}
	return best, best >= 0
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// window is the rows a tool that pages in the store reads: with a cursor, one
// more, starting at the anchor row itself, which takeAnchor then checks and
// drops. Without one, the page as asked.
func (p *Page) window() (limit, offset int) {
	if p.cursor != nil && p.cursor.Anchor != 0 && p.Offset > 0 {
		return p.Limit + 1, p.Offset - 1
	}
	return p.Limit, p.Offset
}

// takeAnchor drops the anchor row from the rows read through window, and
// records that it was there. When the first row is not the anchor the page
// stays as read and checkCursor refuses it.
func (p *Page) takeAnchor(items []Item) []Item {
	c := p.cursor
	if c == nil || c.Anchor == 0 || p.Offset == 0 {
		return items
	}
	if len(items) > 0 && itemKey(items[0]) == c.Anchor {
		p.anchorOK = true
		return items[1:]
	}
	return items
}

// checkCursor refuses a cursor that does not continue this answer: one issued
// for another question, or whose anchor row is no longer there.
func (s *Server) checkCursor(req *sdk.CallToolRequest, p *Page) error {
	pos := p.cursor
	if pos == nil {
		return nil
	}
	if pos.Question != questionHash(req) {
		return invalidCursor("this cursor was issued for a different question; a cursor continues only the call that returned it")
	}
	if pos.Anchor != 0 && !p.anchorOK {
		return anchorGone("the row this cursor continues after (before position %d) is no longer in the answer", pos.Offset)
	}
	return nil
}

// cursorMinter returns what mints this answer's next_cursor: the position the
// next page starts at and the row it continues after.
func (s *Server) cursorMinter(req *sdk.CallToolRequest) func(offset int, anchor uint64) string {
	q := questionHash(req)
	return func(offset int, anchor uint64) string {
		return s.cursors.mint(cursorPos{Offset: offset, Anchor: anchor, Question: q})
	}
}
