package mcp

import (
	"context"
	"crypto/rand"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// ---------------------------------------------------------------- escalation
//
// WHEN TO STOP ASKING.
//
// An agent that asks the same question three times in a row, or whose last
// three calls all failed, is stuck, and the most useful thing an answer can
// do is say so. context and handoff carry an escalation block when one of
// these fires, and nothing at all when none does.
//
// The calls are read from a ring buffer of the last escalationRingSize calls
// the server answered, fed by the same measurement as the audit log, in
// memory, whether or not the log is on. Evaluating it is a scan of that
// buffer and one indexed row read, within escalationBudget.
//
// What counts:
//   - A loop is one tool called with the same arguments (by their salted
//     hash) at the same index position: the committed run and its mutation
//     sequence. Asking again after an edit moved the index is a new question.
//     An empty answer repeated is still a loop.
//   - An error streak is the caller's last calls failing in a row: a tool
//     error or a protocol error. An empty answer is "unresolved", a normal
//     outcome, and ends a streak like any other answer.
//   - A hotspot is a changed file that ranks among the repository's change
//     hotspots, on handoff, where that ranking is already read.
//
// Severity: a loop or a streak is hard at escalationThreshold within
// escalationHardWindow, advisory at that many within escalationHorizon. A
// hotspot is always advisory: the server never has a verify result proving a
// break. escalate_to_human is a recommendation carried in the answer, never a
// refusal of it.

const (
	// escalationBudget bounds the work an answer spends on the advisory.
	escalationBudget = 5 * time.Millisecond
	// escalationRingSize is how many recent calls the server remembers.
	escalationRingSize = 512
	// escalationThreshold is how many calls make a loop or a streak.
	escalationThreshold = 3
	// escalationHardWindow is the span within which a loop or a streak is
	// hard; escalationHorizon the span past which a call is forgotten.
	escalationHardWindow = 5 * time.Minute
	escalationHorizon    = 15 * time.Minute
)

// Severities of a trigger.
const (
	severityHard     = "hard"
	severityAdvisory = "advisory"
)

// EscalationAdvisory says that the caller looks stuck, or that the change it
// is about deserves a person's review.
type EscalationAdvisory struct {
	// Severity is "hard" when any trigger is, otherwise "advisory".
	Severity string `json:"severity"`
	// EscalateToHuman recommends handing the problem to a person: set when
	// a trigger is hard. A recommendation; the answer is complete either way.
	EscalateToHuman bool `json:"escalate_to_human"`
	// Scope is "session" when the calls counted are this session's, or
	// "client" when the transport cannot tell sessions apart and every
	// session of Client was counted together.
	Scope  string `json:"scope"`
	Client string `json:"client,omitempty"`
	// Triggers are what fired, hard ones first.
	Triggers []EscalationTrigger `json:"triggers"`
}

// EscalationTrigger is one reason for the advisory.
type EscalationTrigger struct {
	// Kind is "loop", "error_streak" or "hotspot".
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	// Tool is the tool called in a loop.
	Tool string `json:"tool,omitempty"`
	// Count is the calls counted within the window the severity refers to.
	Count int `json:"count,omitempty"`
	// Files are the hotspot files.
	Files  []string `json:"files,omitempty"`
	Reason string   `json:"reason"`
}

// indexPos is the index state a call was answered from. An unknown position
// equals nothing, so a call whose position could not be read never proves a
// loop.
type indexPos struct {
	run, seq int64
	known    bool
}

// escalationEvent is one answered call, as the ring remembers it: no
// arguments, only their salted hash.
type escalationEvent struct {
	who     string
	when    time.Time
	tool    string
	argHash string
	pos     indexPos
	outcome string
}

// escalationCall is the call being answered, which is not in the ring yet.
type escalationCall struct {
	tool    string
	argHash string
	pos     indexPos
}

// escalationRing holds the last escalationRingSize calls, oldest overwritten.
type escalationRing struct {
	mu   sync.Mutex
	buf  []escalationEvent
	next int
	// salt keys the argument hashes and the X-GraphLume-Session hashes. Per
	// process and never written anywhere: the ring is never persisted.
	salt []byte
}

func newEscalationRing() *escalationRing {
	salt := make([]byte, 32)
	_, _ = rand.Read(salt)
	return &escalationRing{buf: make([]escalationEvent, 0, escalationRingSize), salt: salt}
}

// add remembers one call.
func (r *escalationRing) add(ev escalationEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.buf) < escalationRingSize {
		r.buf = append(r.buf, ev)
		return
	}
	r.buf[r.next] = ev
	r.next = (r.next + 1) % escalationRingSize
}

// size is how many calls the ring holds.
func (r *escalationRing) size() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.buf)
}

// recent returns who's calls within the horizon before now, oldest first.
func (r *escalationRing) recent(who string, now time.Time) []escalationEvent {
	cutoff := now.Add(-escalationHorizon)
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []escalationEvent
	for i := range r.buf {
		ev := r.buf[(r.next+i)%len(r.buf)]
		if ev.who == who && !ev.when.Before(cutoff) && !ev.when.After(now) {
			out = append(out, ev)
		}
	}
	return out
}

// evaluate reads the loops and the error streak of who, counting cur, the
// call being answered, as one more call at now. Nil when nothing fires.
func (r *escalationRing) evaluate(who callIdentity, cur escalationCall, now time.Time) *EscalationAdvisory {
	events := r.recent(who.key, now)
	hardFrom := now.Add(-escalationHardWindow)

	// A loop is one call (tool, argument hash, index position) repeated.
	type tally struct{ total, recent int }
	loops := map[escalationCall]*tally{}
	count := func(k escalationCall, when time.Time) {
		if !k.pos.known || k.argHash == "" {
			return
		}
		c := loops[k]
		if c == nil {
			c = &tally{}
			loops[k] = c
		}
		c.total++
		if !when.Before(hardFrom) {
			c.recent++
		}
	}
	for _, ev := range events {
		count(escalationCall{tool: ev.tool, argHash: ev.argHash, pos: ev.pos}, ev.when)
	}
	count(cur, now)

	var triggers []EscalationTrigger
	for k, c := range loops {
		if tr, ok := windowTrigger("loop", c.total, c.recent, func(n int, window string) string {
			return fmt.Sprintf("%s was called %d times with the same arguments at the same index state within %s; asking again will not change the answer", k.tool, n, window)
		}); ok {
			tr.Tool = k.tool
			triggers = append(triggers, tr)
		}
	}

	// The streak is the run of failures that ends with the caller's latest
	// call. The call being answered is not a failure, so it is not part of it.
	var streak tally
	for i := len(events) - 1; i >= 0 && events[i].outcome != outcomeOK; i-- {
		streak.total++
		if !events[i].when.Before(hardFrom) {
			streak.recent++
		}
	}
	if tr, ok := windowTrigger("error_streak", streak.total, streak.recent, func(n int, window string) string {
		return fmt.Sprintf("the last %d calls failed within %s (tool or protocol errors; an empty answer is not one)", n, window)
	}); ok {
		triggers = append(triggers, tr)
	}
	return newEscalationAdvisory(who, triggers)
}

// windowTrigger is a loop or streak trigger when total reaches the threshold
// within the horizon: hard when recent does within the hard window.
func windowTrigger(kind string, total, recent int, reason func(n int, window string) string) (EscalationTrigger, bool) {
	switch {
	case recent >= escalationThreshold:
		return EscalationTrigger{Kind: kind, Severity: severityHard, Count: recent, Reason: reason(recent, "5 minutes")}, true
	case total >= escalationThreshold:
		return EscalationTrigger{Kind: kind, Severity: severityAdvisory, Count: total, Reason: reason(total, "15 minutes")}, true
	}
	return EscalationTrigger{}, false
}

// newEscalationAdvisory wraps triggers for who, sorted hard first, then by
// kind and tool. Nil when there are none.
func newEscalationAdvisory(who callIdentity, triggers []EscalationTrigger) *EscalationAdvisory {
	if len(triggers) == 0 {
		return nil
	}
	sort.Slice(triggers, func(i, j int) bool {
		a, b := triggers[i], triggers[j]
		if (a.Severity == severityHard) != (b.Severity == severityHard) {
			return a.Severity == severityHard
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Tool != b.Tool {
			return a.Tool < b.Tool
		}
		return a.Count > b.Count
	})
	adv := &EscalationAdvisory{Severity: severityAdvisory, Scope: "session", Triggers: triggers}
	if who.perClient {
		adv.Scope, adv.Client = "client", who.client
	}
	for _, tr := range triggers {
		if tr.Severity == severityHard {
			adv.Severity, adv.EscalateToHuman = severityHard, true
		}
	}
	return adv
}

// hotspotTrigger is the advisory for changed files that are change hotspots.
func hotspotTrigger(files []string) (EscalationTrigger, bool) {
	if len(files) == 0 {
		return EscalationTrigger{}, false
	}
	files = append([]string(nil), files...)
	sort.Strings(files)
	return EscalationTrigger{
		Kind: "hotspot", Severity: severityAdvisory, Files: files,
		Reason: "the changed files " + strings.Join(files, ", ") +
			" rank among the repository's change hotspots; have a person review them before merging",
	}, true
}

// recordEscalation remembers one answered call for later advisories. Called
// by the middleware with the measurement the audit log is written from.
func (s *Server) recordEscalation(ctx context.Context, call *sdk.CallToolRequest, m callMeasure) {
	s.escalations.add(escalationEvent{
		who:     s.callIdentity(call).key,
		when:    m.started,
		tool:    clip(m.tool, auditToolBytes),
		argHash: ComputeArgHash(s.escalations.salt, m.tool, call.Params.Arguments),
		pos:     s.positionOf(context.WithoutCancel(ctx)),
		outcome: m.outcome,
	})
}

// positionOf reads the index position of a call already answered, with no
// deadline of its own: the answer has been computed, and one indexed row is
// small beside it. Under the advisory's 5 ms budget a busy machine lost the
// read, and with it the call from every loop count (a loop of identical
// calls went unreported).
func (s *Server) positionOf(ctx context.Context) indexPos {
	run, seq, err := s.indexPosition(ctx)
	if err != nil {
		return indexPos{}
	}
	return indexPos{run: run, seq: seq, known: true}
}

// positionWithin reads the index position of the call being answered within
// escalationBudget, which bounds what the advisory adds to that answer;
// unknown when the read fails or does not finish in time.
func (s *Server) positionWithin(ctx context.Context) indexPos {
	ctx, cancel := context.WithTimeout(ctx, escalationBudget)
	defer cancel()
	run, seq, err := s.indexPosition(ctx)
	if err != nil {
		return indexPos{}
	}
	return indexPos{run: run, seq: seq, known: true}
}

// escalate adds the escalation advisory for the call answering tool to resp,
// when anything fires. hotspotFiles are the changed files that rank among the
// change hotspots, on the answers that read that ranking.
func (s *Server) escalate(ctx context.Context, call *sdk.CallToolRequest, tool string, resp *Response, hotspotFiles []string) {
	var args []byte
	if call != nil && call.Params != nil {
		args = call.Params.Arguments
	}
	who := s.callIdentity(call)
	cur := escalationCall{tool: tool, argHash: ComputeArgHash(s.escalations.salt, tool, args), pos: s.positionWithin(ctx)}
	adv := s.escalations.evaluate(who, cur, s.now())
	if tr, ok := hotspotTrigger(hotspotFiles); ok {
		var triggers []EscalationTrigger
		if adv != nil {
			triggers = adv.Triggers
		}
		adv = newEscalationAdvisory(who, append(triggers, tr))
	}
	applyEscalation(resp, adv)
}

// applyEscalation puts adv on resp, with its notes first among the notes.
// Nothing is added when adv is nil.
func applyEscalation(resp *Response, adv *EscalationAdvisory) {
	if adv == nil {
		return
	}
	notes := make([]string, 0, len(adv.Triggers)+2+len(resp.Notes))
	for _, tr := range adv.Triggers {
		notes = append(notes, "Escalation ("+tr.Severity+"): "+tr.Reason+".")
	}
	if adv.EscalateToHuman {
		notes = append(notes, "escalate_to_human is recommended: stop retrying and tell the person what is blocking. "+
			"This is advice; the answer is complete.")
	}
	if adv.Scope == "client" {
		notes = append(notes, "Escalation is counted for client "+adv.Client+
			", not for one session: without a session id the server cannot tell this client's sessions apart.")
	}
	resp.Notes = append(notes, resp.Notes...)
	resp.Escalation = adv
}
