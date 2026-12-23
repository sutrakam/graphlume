package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// escalationOf is the escalation block of a tool answer, nil when it has none.
func escalationOf(t *testing.T, res *sdk.CallToolResult) *EscalationAdvisory {
	t.Helper()
	if res.IsError {
		t.Fatalf("the call failed:\n%s", resultText(res))
	}
	return structured(t, res.StructuredContent).Escalation
}

// triggerOf is the first trigger of kind in adv.
func triggerOf(adv *EscalationAdvisory, kind string) (EscalationTrigger, bool) {
	if adv == nil {
		return EscalationTrigger{}, false
	}
	for _, tr := range adv.Triggers {
		if tr.Kind == kind {
			return tr, true
		}
	}
	return EscalationTrigger{}, false
}

// assertNoEscalation fails when the answer carries an escalation block, an
// escalation note or the field in its JSON: nothing fired, so nothing is said.
func assertNoEscalation(t *testing.T, res *sdk.CallToolResult, when string) {
	t.Helper()
	if adv := escalationOf(t, res); adv != nil {
		t.Fatalf("%s: escalation %+v, want none", when, adv)
	}
	if text := resultText(res); strings.Contains(text, "Escalation") {
		t.Fatalf("%s: the text speaks of escalation:\n%s", when, text)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"escalation"`) {
		t.Fatalf("%s: the JSON carries an escalation field:\n%s", when, raw)
	}
}

// The third identical call within five minutes, at one index state, is a
// loop: hard, with escalate_to_human recommended, on the answer of the third
// call itself. The first two say nothing.
func TestEscalationTriggersOn3LoopCalls(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	args := map[string]any{"task": "change how entry calls middle"}

	assertNoEscalation(t, callTool(t, fs.sess, "context", args), "first call")
	assertNoEscalation(t, callTool(t, fs.sess, "context", args), "second call")

	third := callTool(t, fs.sess, "context", args)
	adv := escalationOf(t, third)
	loop, ok := triggerOf(adv, "loop")
	if !ok {
		t.Fatalf("third identical call: escalation %+v, want a loop trigger", adv)
	}
	if loop.Tool != "context" || loop.Count != 3 || loop.Severity != "hard" {
		t.Fatalf("loop trigger %+v, want context x3, hard", loop)
	}
	if adv.Severity != "hard" || !adv.EscalateToHuman || adv.Scope != "session" || adv.Client != "" {
		t.Fatalf("escalation %+v, want hard, escalate_to_human, scope session", adv)
	}
	// A recommendation in the payload, never a refusal: the answer is all there.
	if r := structured(t, third.StructuredContent); len(r.Items) == 0 {
		t.Fatalf("the escalated answer lost its items:\n%s", resultText(third))
	}
	text := resultText(third)
	if !strings.Contains(text, "Escalation (hard): context was called 3 times with the same arguments at the same index state within 5 minutes") ||
		!strings.Contains(text, "escalate_to_human") {
		t.Fatalf("the text does not carry the escalation:\n%s", text)
	}

	// A different question is not part of the loop, but the loop it follows
	// still stands within the window.
	other := escalationOf(t, callTool(t, fs.sess, "context", map[string]any{"task": "rename leaf"}))
	if tr, ok := triggerOf(other, "loop"); !ok || tr.Tool != "context" || tr.Count != 3 {
		t.Fatalf("after the loop: escalation %+v, want the context loop still reported", other)
	}

	// handoff reports a loop in the same session: three identical searches.
	srv := newHandoffServer(t)
	for range 3 {
		srv.escalations.add(escalationEvent{who: srv.callIdentity(nil).key, when: srv.now(), tool: "search",
			argHash: "abcd0123", pos: indexPos{run: 1, seq: 0, known: true}, outcome: outcomeOK})
	}
	_, resp, err := srv.buildHandoffWith(context.Background(), nil, handoffArgs{},
		fakeGit(map[string]string{"HEAD": builtSHA, builtSHA: builtSHA}, editMiddle, nil))
	if err != nil || resp == nil {
		t.Fatalf("handoff: %v", err)
	}
	if tr, ok := triggerOf(resp.Escalation, "loop"); !ok || tr.Tool != "search" || tr.Severity != "hard" {
		t.Fatalf("handoff escalation %+v, want the search loop", resp.Escalation)
	}
}

// An edit between calls moves the index's mutation sequence, so asking again
// afterwards is a new question, not a loop. Three asks at the new state are.
func TestEscalationLoopIgnoresReRunAfterIndexChange(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	args := map[string]any{"task": "change how entry calls middle"}
	ctx := context.Background()

	callTool(t, fs.sess, "context", args)
	callTool(t, fs.sess, "context", args)
	run, _, err := fs.srv.deps.Registry.IndexPosition(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fs.srv.deps.Registry.MarkMutated(ctx, run)

	assertNoEscalation(t, callTool(t, fs.sess, "context", args), "first call after the index changed")
	assertNoEscalation(t, callTool(t, fs.sess, "context", args), "second call after the index changed")
	adv := escalationOf(t, callTool(t, fs.sess, "context", args))
	if tr, ok := triggerOf(adv, "loop"); !ok || tr.Count != 3 || tr.Severity != "hard" {
		t.Fatalf("third call at the new index state: escalation %+v, want a loop of 3", adv)
	}
}

// An empty answer is "unresolved", a normal outcome: three of them in a row
// are no failure streak. Three errors are. The same empty answer three times
// over is still a loop.
func TestEscalationEmptyResultIsNotFailure(t *testing.T) {
	parallelTest(t)
	t.Run("empties_are_no_streak", func(t *testing.T) {
		fs := newFullServer(t, seedChain)
		for _, name := range []string{"NoSuchA", "NoSuchB", "NoSuchC"} {
			res := callTool(t, fs.sess, "symbol", map[string]any{"name": name})
			if res.IsError {
				t.Fatalf("symbol %s failed; the test needs an empty answer:\n%s", name, resultText(res))
			}
		}
		assertNoEscalation(t, callTool(t, fs.sess, "context", map[string]any{"task": "change how entry calls middle"}), "after three empty answers")
	})

	t.Run("errors_are_a_streak", func(t *testing.T) {
		fs := newFullServer(t, seedChain)
		for _, name := range []string{" ", "  ", "   "} {
			if res := callTool(t, fs.sess, "callers", map[string]any{"name": name}); !res.IsError {
				t.Fatalf("callers %q should fail; the test needs three tool errors", name)
			}
		}
		adv := escalationOf(t, callTool(t, fs.sess, "context", map[string]any{"task": "change how entry calls middle"}))
		tr, ok := triggerOf(adv, "error_streak")
		if !ok || tr.Count != 3 || tr.Severity != "hard" || !adv.EscalateToHuman {
			t.Fatalf("after three errors: escalation %+v, want a hard error streak of 3", adv)
		}
		if _, loop := triggerOf(adv, "loop"); loop {
			t.Fatalf("three different failing calls were reported as a loop: %+v", adv)
		}
	})

	t.Run("identical_empties_are_a_loop", func(t *testing.T) {
		fs := newFullServer(t, seedChain)
		for range 3 {
			callTool(t, fs.sess, "symbol", map[string]any{"name": "NoSuchA"})
		}
		adv := escalationOf(t, callTool(t, fs.sess, "context", map[string]any{"task": "change how entry calls middle"}))
		if tr, ok := triggerOf(adv, "loop"); !ok || tr.Tool != "symbol" || tr.Count != 3 {
			t.Fatalf("after three identical empty answers: escalation %+v, want a symbol loop", adv)
		}
		if _, streak := triggerOf(adv, "error_streak"); streak {
			t.Fatalf("empty answers were counted as failures: %+v", adv)
		}
	})
}

// Hard needs three within five minutes. Three spread over more than five
// minutes, within the horizon, are advisory, and older ones are forgotten.
func TestEscalationSeverityFollowsTheWindow(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	clock := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	srv.now = func() time.Time { return clock }
	who := srv.callIdentity(nil)
	pos := indexPos{run: 1, known: true}
	add := func(at time.Time, tool, hash, outcome string) {
		srv.escalations.add(escalationEvent{who: who.key, when: at, tool: tool, argHash: hash, pos: pos, outcome: outcome})
	}
	cur := escalationCall{tool: "context", argHash: "ffffffff", pos: pos}

	add(clock.Add(-12*time.Minute), "search", "aaaaaaaa", outcomeOK)
	add(clock.Add(-8*time.Minute), "search", "aaaaaaaa", outcomeOK)
	add(clock.Add(-1*time.Minute), "search", "aaaaaaaa", outcomeOK)
	adv := srv.escalations.evaluate(who, cur, clock)
	tr, ok := triggerOf(adv, "loop")
	if !ok || tr.Severity != "advisory" || adv.Severity != "advisory" || adv.EscalateToHuman {
		t.Fatalf("three over 11 minutes: escalation %+v, want an advisory loop and no escalate_to_human", adv)
	}

	// Past the horizon the first one is forgotten: two remain, no loop.
	clock = clock.Add(4 * time.Minute)
	if adv := srv.escalations.evaluate(who, cur, clock); adv != nil {
		t.Fatalf("with one call past the horizon: escalation %+v, want none", adv)
	}

	// Three errors spread past five minutes are an advisory streak, and an
	// answer, even an empty one, ends it.
	srv = newHandoffServer(t)
	srv.now = func() time.Time { return clock }
	add(clock.Add(-9*time.Minute), "callers", "11111111", outcomeToolError)
	add(clock.Add(-7*time.Minute), "callers", "22222222", outcomeToolError)
	add(clock.Add(-1*time.Minute), "callers", "33333333", outcomeProtocolError)
	adv = srv.escalations.evaluate(who, cur, clock)
	if tr, ok := triggerOf(adv, "error_streak"); !ok || tr.Severity != "advisory" || tr.Count != 3 {
		t.Fatalf("three errors over 8 minutes: escalation %+v, want an advisory streak of 3", adv)
	}
	srv.escalations.add(escalationEvent{who: who.key, when: clock, tool: "symbol", argHash: "44444444", pos: pos, outcome: outcomeOK})
	if adv := srv.escalations.evaluate(who, cur, clock); adv != nil {
		t.Fatalf("after an empty answer: escalation %+v, want the streak ended", adv)
	}

	// Another caller's calls are not this caller's.
	srv = newHandoffServer(t)
	for range 3 {
		srv.escalations.add(escalationEvent{who: "someone-else", when: clock, tool: "search", argHash: "aaaaaaaa", pos: pos, outcome: outcomeToolError})
	}
	if adv := srv.escalations.evaluate(who, cur, clock); adv != nil {
		t.Fatalf("another session's loop and streak were reported here: %+v", adv)
	}
}

// Without a session the server cannot tell apart, triggers are counted per
// client and the advisory says so; a client that sends X-GraphLume-Session is
// grouped by it. A call whose index position is unknown never proves a loop.
func TestEscalationPerClientInStatelessMode(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	srv.deps.SessionMode = SessionModeStateless
	call := func(header string, client *sdk.Implementation) *sdk.CallToolRequest {
		h := http.Header{}
		if header != "" {
			h.Set(sessionHeader, header)
		}
		params := &sdk.CallToolParamsRaw{Name: "context", Arguments: json.RawMessage(`{"task":"x"}`)}
		if client != nil {
			params.Meta = sdk.Meta{sdk.MetaKeyClientInfo: client}
		}
		return &sdk.CallToolRequest{Params: params, Extra: &sdk.RequestExtra{Header: h}}
	}

	agent := &sdk.Implementation{Name: "agent", Version: "2.1"}
	plain := srv.callIdentity(call("", agent))
	if !plain.perClient || plain.client != "agent@2.1" {
		t.Fatalf("stateless with no header: identity %+v, want per client agent@2.1", plain)
	}
	if id := srv.callIdentity(call("", nil)); !id.perClient || id.client != "" || id.key == plain.key {
		t.Fatalf("stateless with no client info: identity %+v, want per client, empty client, not agent's key", id)
	}
	a, b := srv.callIdentity(call("run-a", agent)), srv.callIdentity(call("run-b", agent))
	if a.perClient || b.perClient || a.key == b.key || strings.Contains(a.key, "run-a") {
		t.Fatalf("X-GraphLume-Session: identities %+v and %+v, want two hashed per-session keys", a, b)
	}

	pos := indexPos{run: 1, known: true}
	for range 3 {
		srv.escalations.add(escalationEvent{who: plain.key, when: srv.now(), tool: "search", argHash: "aaaaaaaa", pos: pos, outcome: outcomeOK})
	}
	adv := srv.escalations.evaluate(plain, escalationCall{tool: "context", argHash: "ffffffff", pos: pos}, srv.now())
	if adv == nil || adv.Scope != "client" || adv.Client != "agent@2.1" {
		t.Fatalf("stateless escalation %+v, want scope client for agent@2.1", adv)
	}
	resp := &Response{}
	applyEscalation(resp, adv)
	if !contains(resp.Notes, "Escalation is counted for client agent@2.1, not for one session: without a session id the server cannot tell this client's sessions apart.") {
		t.Fatalf("notes %q do not say the count is per client", resp.Notes)
	}

	// Unknown positions never match, so they never make a loop.
	srv = newHandoffServer(t)
	who := srv.callIdentity(nil)
	for range 3 {
		srv.escalations.add(escalationEvent{who: who.key, when: srv.now(), tool: "search", argHash: "aaaaaaaa", outcome: outcomeOK})
	}
	if adv := srv.escalations.evaluate(who, escalationCall{tool: "search", argHash: "aaaaaaaa"}, srv.now()); adv != nil {
		t.Fatalf("calls at an unknown index position made a loop: %+v", adv)
	}
}

// The advisory is evaluated within its 5 ms budget: the index position is read
// under that deadline, and a read that does not finish leaves the current call
// out of the count instead of holding the answer.
func TestEscalationStaysWithinBudget(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	var deadline time.Time
	start := time.Now()
	srv.indexPosition = func(ctx context.Context) (int64, int64, error) {
		deadline, _ = ctx.Deadline()
		<-ctx.Done()
		return 0, 0, ctx.Err()
	}
	who := srv.callIdentity(nil)
	for range 2 {
		srv.escalations.add(escalationEvent{who: who.key, when: srv.now(), tool: "context", argHash: ComputeArgHash(srv.escalations.salt, "context", nil),
			pos: indexPos{run: 1, known: true}, outcome: outcomeOK})
	}
	resp := &Response{}
	srv.escalate(context.Background(), nil, "context", resp, nil)
	if deadline.IsZero() || deadline.Sub(start) > escalationBudget+50*time.Millisecond {
		t.Fatalf("the position read ran outside the %s budget (deadline %v after start)", escalationBudget, deadline.Sub(start))
	}
	if resp.Escalation != nil {
		t.Fatalf("a call at an unread position was counted into a loop: %+v", resp.Escalation)
	}

	// The ring is bounded: it never holds more than its size.
	for i := range 3 * escalationRingSize {
		srv.escalations.add(escalationEvent{who: who.key, when: srv.now(), tool: "search", argHash: string(rune('a' + i%26)), outcome: outcomeOK})
	}
	if n := srv.escalations.size(); n != escalationRingSize {
		t.Fatalf("ring holds %d events, want %d", n, escalationRingSize)
	}
}

// Changed files that rank among the change hotspots are an advisory trigger
// on handoff, never hard: the server has no verify result proving a break.
func TestEscalationHotspotIsAdvisory(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	srv.deps.History = fixedHistory{
		{SHA: "a", When: 1_700_000_000, Paths: []string{"svc/flow.go"}},
		{SHA: "b", When: 1_700_100_000, Paths: []string{"svc/flow.go"}},
	}
	_, resp, err := srv.buildHandoffWith(context.Background(), nil, handoffArgs{},
		fakeGit(map[string]string{"HEAD": builtSHA, builtSHA: builtSHA}, editMiddle, nil))
	if err != nil || resp == nil {
		t.Fatalf("handoff: %v", err)
	}
	adv := resp.Escalation
	tr, ok := triggerOf(adv, "hotspot")
	if !ok || tr.Severity != "advisory" || len(tr.Files) != 1 || tr.Files[0] != "svc/flow.go" {
		t.Fatalf("handoff escalation %+v, want an advisory hotspot trigger for svc/flow.go", adv)
	}
	if adv.Severity != "advisory" || adv.EscalateToHuman {
		t.Fatalf("a hotspot alone escalated: %+v", adv)
	}
}

// A loop is found on a busy machine too: an answered call's index position
// is recorded however long the read takes, so a slow read (here four times
// the advisory's budget) does not drop the call from the count.
func TestEscalationLoopWithASlowPositionRead(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	read := fs.srv.indexPosition
	fs.srv.indexPosition = func(ctx context.Context) (int64, int64, error) {
		time.Sleep(4 * escalationBudget)
		return read(ctx)
	}
	for range 3 {
		callTool(t, fs.sess, "symbol", map[string]any{"name": "NoSuchA"})
	}
	fs.srv.indexPosition = read
	adv := escalationOf(t, callTool(t, fs.sess, "context", map[string]any{"task": "change how entry calls middle"}))
	if tr, ok := triggerOf(adv, "loop"); !ok || tr.Tool != "symbol" || tr.Count != 3 {
		t.Fatalf("three identical calls with a slow position read: escalation %+v, want a symbol loop of 3", adv)
	}
}
