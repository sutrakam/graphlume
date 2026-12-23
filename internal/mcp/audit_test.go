package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/observe"
)

// auditCanaries are argument values no audit log may contain: what someone was
// working on, and a credential pasted into a task.
var auditCanaries = []string{"updateStatus", "rotate-the-billing-key", "sk_live_" + "51HcanaryCANARY0000000000", "zzUnknownProbe"}

var testSalt = bytes.Repeat([]byte{7}, 32)

// TestAuditNeverPersistsRawArguments is the regression for the audit log
// writing every call's arguments as sent, next to an arg_hash that therefore
// protected nothing. Each call path (a protocol client, an in-process front
// end, a name no tool has) must leave only the hash and the argument shape.
func TestAuditNeverPersistsRawArguments(t *testing.T) {
	parallelTest(t)
	var buf bytes.Buffer
	fs := newFullServer(t, seedPaymentGraph, withAudit(NewAuditLog(&buf)))
	ctx := context.Background()

	callTool(t, fs.sess, "impact", map[string]any{"symbol": "updateStatus"})
	callTool(t, fs.sess, "context", map[string]any{
		"task": "rotate-the-billing-key using sk_live_" + "51HcanaryCANARY0000000000 " + strings.Repeat("x", 4000),
	})
	inv, err := fs.srv.NewInvoker(ctx, "rest")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = inv.Call(ctx, "search", json.RawMessage(`{"query":"updateStatus"}`))
	_, _ = inv.Call(ctx, "no_such_tool", json.RawMessage(`{"q":"zzUnknownProbe"}`))
	_ = inv.Close()

	text := buf.String()
	for _, c := range auditCanaries {
		if strings.Contains(text, c) {
			t.Errorf("the audit log contains the argument value %q:\n%s", c, text)
		}
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) != 4 {
		t.Fatalf("recorded %d events, want 4:\n%s", len(lines), text)
	}
	for _, line := range lines {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			t.Fatalf("audit line is not JSON: %v\n%s", err, line)
		}
		for _, banned := range []string{"arguments", "arguments_truncated"} {
			if _, ok := raw[banned]; ok {
				t.Errorf("an event carries %q: %s", banned, line)
			}
		}
		if _, ok := raw["arg_hash"]; !ok {
			t.Errorf("an event lacks arg_hash: %s", line)
		}
		_, shaped := raw["arg_shape"]
		_, counted := raw["unknown_args"]
		if !shaped && !counted {
			t.Errorf("an event records neither its declared arguments nor a count of the others: %s", line)
		}
	}
}

// TestAuditArgHashIsStableAndSalted: the same call hashes the same under one
// salt whatever the key order or spacing, differently under another salt, and
// differently for different arguments. That is what makes loop detection work
// across a restart without the hash naming what was asked.
func TestAuditArgHashIsStableAndSalted(t *testing.T) {
	parallelTest(t)
	a := bytes.Repeat([]byte{1}, 32)
	b := bytes.Repeat([]byte{2}, 32)
	h1 := ComputeArgHash(a, "search", json.RawMessage(`{"query":"Login","limit":5}`))
	h2 := ComputeArgHash(a, "search", json.RawMessage(`{ "limit": 5, "query": "Login" }`))
	if h1 != h2 {
		t.Errorf("key order changed the hash: %s vs %s", h1, h2)
	}
	if h1 == ComputeArgHash(b, "search", json.RawMessage(`{"query":"Login","limit":5}`)) {
		t.Error("a different salt gave the same hash")
	}
	if h1 == ComputeArgHash(a, "search", json.RawMessage(`{"query":"Logout","limit":5}`)) {
		t.Error("different arguments gave the same hash")
	}
	if h1 == ComputeArgHash(a, "symbol", json.RawMessage(`{"query":"Login","limit":5}`)) {
		t.Error("a different tool gave the same hash")
	}
}

// TestAuditArgShapeKeepsNoValues: the shape names each argument, its type and
// size, and replaces a key that is not an identifier, since a client can put
// anything in a key.
func TestAuditArgShapeKeepsNoValues(t *testing.T) {
	parallelTest(t)
	declared := map[string]struct{}{"task": {}, "limit": {}, "opts": {}, "ids": {}, "z": {}}
	shape, unknown := argShape(json.RawMessage(`{"task":"secret plan","limit":3,"x y=sk_live_1":true,"opts":{"a":1},"ids":[1,2],"z":null}`), declared)
	want := map[string]string{"task": "string", "limit": "number", "opts": "object", "ids": "array", "z": "null"}
	if len(shape) != len(want) || len(unknown) != 1 || unknown[0] != "x y=sk_live_1" {
		t.Fatalf("shape = %+v, unknown = %q", shape, unknown)
	}
	for _, a := range shape {
		if want[a.Name] != a.Type {
			t.Errorf("%q recorded as %q, want %q", a.Name, a.Type, want[a.Name])
		}
	}
	raw, _ := json.Marshal(shape)
	for _, private := range []string{"secret", "sk_live", "x y"} {
		if strings.Contains(string(raw), private) {
			t.Errorf("the shape carries %q: %s", private, raw)
		}
	}
	var many strings.Builder
	all := map[string]struct{}{}
	many.WriteString("{")
	for i := 0; i < 100; i++ {
		if i > 0 {
			many.WriteString(",")
		}
		fmt.Fprintf(&many, `"k%03d":1`, i)
		all[fmt.Sprintf("k%03d", i)] = struct{}{}
	}
	many.WriteString("}")
	if got, _ := argShape(json.RawMessage(many.String()), all); len(got) != maxAuditArgs+1 || got[maxAuditArgs].Name != auditMoreArgs {
		t.Errorf("a call with 100 declared arguments kept %d shape entries, want %d ending in %s", len(got), maxAuditArgs+1, auditMoreArgs)
	}
	if got, unknown := argShape(json.RawMessage(many.String()), nil); len(got) != 0 || len(unknown) != 100 {
		t.Errorf("100 undeclared names: shape %d, unknown %d; want 0 and 100", len(got), len(unknown))
	}
}

// TestAuditRecordClearsLegacyArguments: no caller can persist arguments by
// setting the field old logs are read into.
func TestAuditRecordClearsLegacyArguments(t *testing.T) {
	parallelTest(t)
	var buf bytes.Buffer
	NewAuditLog(&buf).Record(AuditEvent{
		Time: "2026-11-12T09:00:00Z", Tool: "search", Outcome: "ok",
		LegacyArguments: json.RawMessage(`{"query":"rotate-the-billing-key"}`), LegacyArgsCut: true,
	})
	if strings.Contains(buf.String(), "rotate-the-billing-key") || strings.Contains(buf.String(), "arguments") {
		t.Errorf("Record wrote legacy arguments: %s", buf.String())
	}
}

// TestAuditSaltPersistsPerUser: one salt per directory, created once with
// owner-only permissions, and the same one for every process that asks, even
// when they ask at the same moment.
func TestAuditSaltPersistsPerUser(t *testing.T) {
	parallelTest(t)
	dir := filepath.Join(t.TempDir(), "graphlume")
	const n = 8
	salts := make([][]byte, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			salts[i], errs[i] = LoadOrCreateAuditSalt(dir)
		}(i)
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("LoadOrCreateAuditSalt: %v", errs[i])
		}
		if len(salts[i]) != 32 || !bytes.Equal(salts[i], salts[0]) {
			t.Fatalf("concurrent callers got different salts")
		}
	}
	again, err := LoadOrCreateAuditSalt(dir)
	if err != nil || !bytes.Equal(again, salts[0]) {
		t.Fatalf("the salt changed between loads (%v)", err)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(dir, auditSaltFile))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("salt file mode = %v (%v), want 0600", fi.Mode().Perm(), err)
		}
		di, err := os.Stat(dir)
		if err != nil || di.Mode().Perm()&0o077 != 0 {
			t.Errorf("salt directory mode = %v (%v), want owner-only", di.Mode().Perm(), err)
		}
		// A salt someone made readable is tightened on the next load.
		if err := os.Chmod(filepath.Join(dir, auditSaltFile), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadOrCreateAuditSalt(dir); err != nil {
			t.Fatal(err)
		}
		if fi, _ := os.Stat(filepath.Join(dir, auditSaltFile)); fi.Mode().Perm() != 0o600 {
			t.Errorf("a readable salt was not tightened: %v", fi.Mode().Perm())
		}
	}
}

// TestPurgeAuditArgumentsRewritesOldLogs: an old log keeps every event and
// every field but the arguments, gains their shape, and a summary of it no
// longer reports legacy events.
func TestPurgeAuditArgumentsRewritesOldLogs(t *testing.T) {
	parallelTest(t)
	old := `{"time":"2026-11-12T09:00:00Z","transport":"mcp","tool":"context","arguments":{"task":"rotate-the-billing-key"},"duration_ms":4,"outcome":"ok","result_bytes":10,"future_field":7}
{"time":"2026-11-12T09:01:00Z","transport":"mcp","tool":"context","arguments":"{\"task\":\"sk_live_` + `51HcanaryCANARY0000000000","arguments_truncated":true,"duration_ms":4,"outcome":"ok","result_bytes":10}
{"time":"2026-11-12T09:02:00Z","transport":"mcp","tool":"search","arg_shape":[{"name":"query","type":"string","bytes":9}],"arg_hash":"0a0b0c0d","duration_ms":4,"outcome":"ok","result_bytes":10}
{"time":"2026-11-12T09:03:00Z","tool":"search","arguments":{"query":"updateStatus"
`
	before, err := SummarizeAudit(strings.NewReader(old), AuditSummaryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if before.LegacyArgumentEvents != 2 {
		t.Errorf("legacy events = %d, want 2", before.LegacyArgumentEvents)
	}

	var out bytes.Buffer
	rep, err := PurgeAuditArguments(strings.NewReader(old), &out, testSalt)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Lines != 4 || rep.Purged != 2 || rep.Dropped != 1 {
		t.Errorf("report = %+v, want 4 lines, 2 purged, 1 dropped", rep)
	}
	for _, c := range auditCanaries {
		if strings.Contains(out.String(), c) {
			t.Errorf("the purged log still contains %q:\n%s", c, out.String())
		}
	}
	if strings.Contains(out.String(), `"arguments`) {
		t.Errorf("the purged log still has argument fields:\n%s", out.String())
	}
	if !strings.Contains(out.String(), `"future_field":7`) {
		t.Errorf("a field this build does not know was lost:\n%s", out.String())
	}
	after, err := SummarizeAudit(bytes.NewReader(out.Bytes()), AuditSummaryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if after.Calls != 3 || after.LegacyArgumentEvents != 0 || after.ResultBytes != before.ResultBytes {
		t.Errorf("after purge: calls=%d legacy=%d bytes=%d; before: calls=%d bytes=%d",
			after.Calls, after.LegacyArgumentEvents, after.ResultBytes, before.Calls, before.ResultBytes)
	}
	// Purging is idempotent.
	var twice bytes.Buffer
	if rep, err := PurgeAuditArguments(bytes.NewReader(out.Bytes()), &twice, testSalt); err != nil || rep.Purged != 0 || twice.String() != out.String() {
		t.Errorf("a second purge changed the log (%+v, %v)", rep, err)
	}
}

func auditLines(t *testing.T, text string) []map[string]any {
	var evs []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("line does not decode (%v): %s", err, line)
		}
		evs = append(evs, m)
	}
	return evs
}

// TestAuditRecordsOnlyDeclaredArgumentNames is the regression for argument
// KEYS reaching the log: "AKIAFAKESECRET123" was written as sent because it was
// under 64 bytes and contained only identifier bytes. A key the schema does
// not declare is counted under unknown_args and hashed into unknown_arg_hash,
// never written; a declared key is kept.
func TestAuditRecordsOnlyDeclaredArgumentNames(t *testing.T) {
	parallelTest(t)
	var buf bytes.Buffer
	fs := newFullServer(t, seedPaymentGraph, withAudit(NewAuditLog(&buf)))
	ctx := context.Background()

	for _, key := range []string{"AKIAFAKESECRET123", "ghp_lowercasecanary"} {
		_, _ = fs.sess.CallTool(ctx, &sdk.CallToolParams{
			Name: "search", Arguments: map[string]any{key: "keyname-carrying-secret"},
		})
	}
	callTool(t, fs.sess, "callers", map[string]any{"name": "updateStatus", "limit": 3})

	text := buf.String()
	for _, c := range []string{"AKIAFAKESECRET123", "ghp_lowercasecanary", "keyname-carrying-secret", "updateStatus"} {
		if strings.Contains(text, c) {
			t.Errorf("the audit log contains %q:\n%s", c, text)
		}
	}
	events := auditLines(t, text)
	if len(events) != 3 {
		t.Fatalf("recorded %d events, want 3:\n%s", len(events), text)
	}
	for i, ev := range events[:2] {
		hash, _ := ev["unknown_arg_hash"].(string)
		if ev["unknown_args"] != float64(1) || len(hash) != 8 || ev["arg_shape"] != nil {
			t.Errorf("event %d: an undeclared argument name was not reduced to a count and a hash: %v", i, ev)
		}
	}
	if events[0]["unknown_arg_hash"] == events[1]["unknown_arg_hash"] {
		t.Error("two different undeclared names hashed alike")
	}
	shape, _ := json.Marshal(events[2]["arg_shape"])
	if string(shape) != `[{"bytes":1,"name":"limit","type":"number"},{"bytes":14,"name":"name","type":"string"}]` ||
		events[2]["unknown_args"] != nil {
		t.Errorf("declared names were not kept as they are: %s %v", shape, events[2])
	}
}

// TestAuditReplacesUndeclaredToolNames is the regression for a tool NAME
// reaching the log: "AKIAFAKESECRET123_tool" was written as sent, cut only at
// 128 bytes. A name GraphLume does not declare is "(unknown)" and a salted
// hash, over the protocol and through an in-process front end alike; a
// declared name is kept.
func TestAuditReplacesUndeclaredToolNames(t *testing.T) {
	parallelTest(t)
	var buf bytes.Buffer
	fs := newFullServer(t, seedPaymentGraph, withAudit(NewAuditLog(&buf)))
	ctx := context.Background()

	for _, name := range []string{"AKIAFAKESECRET123_tool", "ghp_lowercasecanary_tool", "ghp_lowercasecanary_tool"} {
		_, _ = fs.sess.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: map[string]any{"q": "x"}})
	}
	inv, err := fs.srv.NewInvoker(ctx, "rest")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = inv.Call(ctx, "inproc_canary_zq", json.RawMessage(`{"q":"x"}`))
	_ = inv.Close()
	callTool(t, fs.sess, "search", map[string]any{"query": "x"})

	text := buf.String()
	for _, c := range []string{"AKIAFAKESECRET123", "ghp_lowercasecanary", "inproc_canary_zq"} {
		if strings.Contains(text, c) {
			t.Errorf("the audit log contains the tool name %q:\n%s", c, text)
		}
	}
	events := auditLines(t, text)
	if len(events) != 5 {
		t.Fatalf("recorded %d events, want 5:\n%s", len(events), text)
	}
	hashes := make([]string, 4)
	for i := 0; i < 4; i++ {
		h, _ := events[i]["tool_hash"].(string)
		if events[i]["tool"] != "(unknown)" || len(h) != 8 {
			t.Errorf("event %d: an undeclared tool was recorded as %v", i, events[i])
		}
		hashes[i] = h
	}
	if hashes[1] != hashes[2] || hashes[0] == hashes[1] || hashes[3] == hashes[1] {
		t.Errorf("tool hashes %v: the same name must hash alike and different names apart", hashes)
	}
	if events[4]["tool"] != "search" || events[4]["tool_hash"] != nil {
		t.Errorf("a declared tool lost its name: %v", events[4])
	}
}

// TestAuditSaltWaitsForAWriterStillWriting: a salt file another server has
// created but not yet filled is waited for, not reported as an error. Before
// the fix the loser of the creation race gave up after three immediate
// retries and the full-package run failed now and then.
func TestAuditSaltWaitsForAWriterStillWriting(t *testing.T) {
	parallelTest(t)
	dir := filepath.Join(t.TempDir(), "graphlume")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, auditSaltFile)
	if err := os.WriteFile(p, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := bytes.Repeat([]byte{7}, 32)
	done := make(chan struct{})
	go func() {
		defer close(done)
		time.Sleep(50 * time.Millisecond)
		_ = os.WriteFile(p, want, 0o600)
	}()
	got, err := LoadOrCreateAuditSalt(dir)
	<-done
	if err != nil {
		t.Fatalf("LoadOrCreateAuditSalt: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got a salt other than the one the first writer finished")
	}
}

// TestAuditSaltWithoutHardLinks: on a config directory whose filesystem has
// no hard links, the salt is still created (by an exclusive create), so the
// server starts, and a second load reads the same salt.
func TestAuditSaltWithoutHardLinks(t *testing.T) {
	old := linkAuditSalt
	linkAuditSalt = func(oldname, newname string) error {
		return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: syscall.ENOTSUP}
	}
	t.Cleanup(func() { linkAuditSalt = old })
	dir := filepath.Join(t.TempDir(), "graphlume")
	salt, err := LoadOrCreateAuditSalt(dir)
	if err != nil || len(salt) != 32 {
		t.Fatalf("LoadOrCreateAuditSalt without hard links: %v (%d bytes)", err, len(salt))
	}
	again, err := LoadOrCreateAuditSalt(dir)
	if err != nil || !bytes.Equal(again, salt) {
		t.Fatalf("the salt changed between loads (%v)", err)
	}
}

// TestAuditLineHasRepoAndAddr: an event names the repository's base name, and
// for an HTTP call the peer address and a printable User-Agent; subject stays
// absent until single sign-on exists.
func TestAuditLineHasRepoAndAddr(t *testing.T) {
	parallelTest(t)
	root := filepath.Join(t.TempDir(), "payments")
	fs := newFullServer(t, seedPaymentGraph, withRepoRoot(root))
	call := &sdk.CallToolRequest{Params: &sdk.CallToolParamsRaw{Name: "search"}, Extra: &sdk.RequestExtra{
		TokenInfo: &auth.TokenInfo{UserID: "ci", Extra: map[string]any{"remote_addr": "192.0.2.7"}},
		Header:    http.Header{"User-Agent": []string{"agent/1.0\nforged"}},
	}}
	ev := fs.srv.auditEvent(call, callMeasure{tool: "search", started: time.Now()}, nil)
	var buf bytes.Buffer
	NewAuditLog(&buf).Record(ev)
	var got map[string]any
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["repo"] != "payments" || got["remote_addr"] != "192.0.2.7" || got["user_agent"] != "agent/1.0forged" {
		t.Errorf("line lacks repo/addr/agent: %s", buf.String())
	}
	if _, ok := got["subject"]; ok {
		t.Errorf("subject written before SSO exists: %s", buf.String())
	}
}

// TestAuditAndMetricsNameTheServedRepoID: a server that knows the id it is
// served under (serve --all) records that id, not the folder's base name, in
// both the audit line and the metrics, so two repositories with the same
// folder name do not merge and the ids match /r/<id> and `project`.
func TestAuditAndMetricsNameTheServedRepoID(t *testing.T) {
	parallelTest(t)
	var buf bytes.Buffer
	fs := newFullServer(t, seedPaymentGraph, withRepoRoot(filepath.Join(t.TempDir(), "payments")), func(d *Deps) {
		d.RepoID = "team-payments"
		d.Audit = NewAuditLog(&buf)
	})
	callTool(t, fs.sess, "search", map[string]any{"query": "Save"})
	if !strings.Contains(buf.String(), `"repo":"team-payments"`) {
		t.Errorf("audit line does not name the served id:\n%s", buf.String())
	}
	rec := httptest.NewRecorder()
	observe.Serve().Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(rec.Body.String(), `repo="team-payments"`) {
		t.Errorf("metrics do not name the served id:\n%s", rec.Body.String())
	}
}

// TestRoutedCallIsRecordedWhereItArrived: a call that names another served
// repository with `project` is answered there, but the session it arrived on
// records it too, with its own transport and the repository that answered.
func TestRoutedCallIsRecordedWhereItArrived(t *testing.T) {
	parallelTest(t)
	var buf bytes.Buffer
	fs := newFullServer(t, seedPaymentGraph, func(d *Deps) {
		d.RepoID = "alpha"
		d.Audit = NewAuditLog(&buf)
	})
	fs.srv.RouteRepos(RepoRouter{
		Self:    "alpha",
		Visible: func(context.Context) []string { return []string{"alpha", "beta"} },
		Call: func(context.Context, string, string, json.RawMessage) (CallResult, error) {
			return CallResult{Text: "answered by beta"}, nil
		},
	})
	callTool(t, fs.sess, "search", map[string]any{"query": "Save", "project": "beta"})
	var ev map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &ev); err != nil {
		t.Fatalf("want one audit line, got %q: %v", buf.String(), err)
	}
	if ev["transport"] != "mcp" || ev["routed_to"] != "beta" || ev["repo"] != "alpha" || ev["tool"] != "search" {
		t.Errorf("routed call recorded as %v", ev)
	}
}
