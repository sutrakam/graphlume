package mcp

import (
	"crypto/sha256"
	"regexp"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Standing text: what GraphLume says of every answer alike.
//
// The advice under a verdict, the freshness caveat, the list of files changed
// since indexing and the note that static analysis cannot see reflection are
// the same words on answer after answer. Around a seven-line function they
// were four fifths of the bytes. A conversation is sent each of them once;
// while it still holds the text, a later answer leaves it out or points back
// at it.
//
// What an answer says of ITSELF is never left out: the first line with its
// INCOMPLETE or UNRELIABLE, the freshness word, the verdict and its counts,
// and any note that is not on the list below. So a reader who never saw the
// long form still learns that the answer is stale, or partial.
//
// The rules are the ledger's (dedup.go): only a conversation has one, a text
// is sent again after maxCallsRetained answers, and fresh: true sends all.

// standingNotes are the openings of the notes that describe GraphLume or the
// index, not the symbol asked about.
var standingNotes = []string{
	"This is a LOWER BOUND. ",
	"Risk = ",
	"NOT VISIBLE (unresolved_references): ",
	"No indexed name is spelled like that. ",
	"No callers found in index. ",
	"An update of the index is part way through: ",
	"Compiler proof is still being added in the background ",
}

// standingMinBytes is the shortest text worth remembering: below it the
// pointer costs about what the text does.
const standingMinBytes = 80

// standingMax bounds the texts remembered per conversation. There are a few
// dozen; past it the memory is dropped and everything is sent again.
const standingMax = 256

// heldText is what of an answer's standing text the conversation holds.
type heldText struct {
	changed  bool // the list of files changed since the index
	caveat   bool
	signal   bool // staleDiskSignal or staleIndexSignal
	nextStep bool
	notes    map[string]bool // by the note's text
}

func isStandingNote(n string) bool {
	if len(n) < standingMinBytes {
		return false
	}
	if isWeakConfidenceNote(n) {
		return true
	}
	for _, p := range standingNotes {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

func isStaleSignal(sig string) bool { return sig == staleDiskSignal || sig == staleIndexSignal }

// caveatTime is the time a caveat gives for the last look at the working
// tree. It moves with every edit and says nothing the freshness word does not.
var caveatTime = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)`)

type standingKey [32]byte

func keyOfStanding(project, kind, text string) standingKey {
	return sha256.Sum256([]byte(project + "\x00" + kind + "\x00" + text))
}

// deliverStanding marks what of r's standing text this conversation holds,
// and remembers the rest as sent. With mayWithhold false it only remembers.
// It returns the rendered bytes the answer lost.
func (l *sessionLedger) deliverStanding(project string, r *Response, mayWithhold bool) int {
	if l == nil || r == nil || r.NotModified || r.repeatable || r.terse {
		return 0 // a terse answer leaves standing text out: it was not sent
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.answers++
	if l.standing == nil || len(l.standing) > standingMax {
		l.standing = map[standingKey]int64{}
	}
	r.newStanding = nil
	held := func(kind, text string) bool {
		k := keyOfStanding(project, kind, text)
		at, ok := l.standing[k]
		if ok && mayWithhold && l.answers-at <= maxCallsRetained {
			return true
		}
		l.standing[k] = l.answers
		r.newStanding = append(r.newStanding, k)
		return false
	}
	var h heldText
	if p := r.Provenance; p != nil {
		if p.ChangedOnDisk > 0 {
			h.changed = held("changed", changedLine(p))
		}
		if c := p.shownCaveat(); len(c) >= standingMinBytes {
			h.caveat = held("caveat", caveatTime.ReplaceAllString(c, ""))
		}
	}
	if v := r.Verdict; v != nil {
		// The advice for an answer that is weak, partial or unknown is about
		// what not to conclude from it, and is given every time.
		if v.Status == VerdictProven || v.Status == VerdictStrong || v.Status == VerdictMixed {
			if len(v.NextStep) >= standingMinBytes {
				h.nextStep = held("next", v.NextStep)
			}
		}
		for _, sig := range v.Signals {
			if isStaleSignal(sig) {
				h.signal = held("signal", sig)
			}
		}
	}
	for _, n := range r.Notes {
		if !isStandingNote(n) {
			continue
		}
		text := n
		if isWeakConfidenceNote(n) {
			text = "weak" // it differs by a count the verdict gives too
		}
		if held("note", text) {
			if h.notes == nil {
				h.notes = map[string]bool{}
			}
			h.notes[n] = true
		}
	}
	if !h.changed && !h.caveat && !h.signal && !h.nextStep && len(h.notes) == 0 {
		return 0
	}
	before := len(r.RenderText())
	r.held = h
	return before - len(r.RenderText())
}

// forgetStanding takes back what deliverStanding remembered for r, an answer
// that was not sent after all.
func (s *Server) forgetStanding(req *sdk.CallToolRequest, r *Response) {
	l := s.conversationLedger(req)
	if l == nil || r == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, k := range r.newStanding {
		delete(l.standing, k)
	}
}

// heldNoteBytes is how much of a note already sent its pointer repeats:
// enough to find it by.
const heldNoteBytes = 44

// heldNotesLine names, by their openings, the notes an answer leaves out.
// The weak-confidence note needs no pointer: the verdict's counts say it.
func (r *Response) heldNotesLine() string {
	var names []string
	for _, n := range r.Notes {
		if r.held.notes[n] && !isWeakConfidenceNote(n) {
			names = append(names, `"`+clip(singleLine(n), heldNoteBytes)+`"`)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "note: these notes from earlier answers hold here too: " + strings.Join(names, ", ") + "\n"
}

// repeatMinBytes is the shortest note body worth replacing by a pointer.
const repeatMinBytes = 60

// withoutRepeat is note n, or its label alone when an earlier note of the
// same answer already gave its body word for word: impact names one gap both
// as INCOMPLETE FOR THIS SYMBOL and as NOT VISIBLE.
func withoutRepeat(n string, earlier []string) string {
	label, body, ok := strings.Cut(n, ": ")
	if !ok || !strings.HasPrefix(label, "NOT VISIBLE (") || len(body) < repeatMinBytes {
		return n
	}
	for _, e := range earlier {
		if strings.Contains(e, body) {
			return label + ": as said above."
		}
	}
	return n
}

// shownCaveat is the caveat as the text prints it: the files it names are
// already on the "changed since index" line above it.
func (p *Provenance) shownCaveat() string {
	if p.staleCaveat == "" || p.ChangedOnDisk == 0 {
		return p.Caveat
	}
	return strings.Replace(p.Caveat, p.staleCaveat, staleCaveatShort, 1)
}

const staleCaveatShort = "What this answer shows of the files above is their indexed version. " +
	"Ask again once they are re-indexed, or run `graphlume index`."
