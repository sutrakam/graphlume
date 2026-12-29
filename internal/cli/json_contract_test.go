package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
)

// decodeJSONObject parses a command's stdout as one JSON object.
func decodeJSONObject(t *testing.T, out string) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not one JSON object: %v\n%s", err, out)
	}
	return doc
}

// TestIndexJSONNamesItsMode: a full build and an incremental update print
// different fields, and the mode field says which one a document is. A
// count that is zero is printed as 0, not left out.
func TestIndexJSONNamesItsMode(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{"go.mod": "module example.com/x\n", "a.go": "package a\n\nconst A = 1\n"})
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	out, _, err := runSplit(t, root, "--json", "index", "--full")
	if err != nil {
		t.Fatalf("index --full: %v\n%s", err, out)
	}
	full := decodeJSONObject(t, out)
	if full["mode"] != "full" {
		t.Errorf("full build: mode = %v, want \"full\"\n%s", full["mode"], out)
	}
	if v, ok := full["references_bound"]; !ok || v != float64(0) {
		t.Errorf("full build: references_bound = %v (present %t), want 0\n%s", v, ok, out)
	}

	out, _, err = runSplit(t, root, "--json", "index")
	if err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	inc := decodeJSONObject(t, out)
	if inc["mode"] != "incremental" {
		t.Errorf("update: mode = %v, want \"incremental\"\n%s", inc["mode"], out)
	}
	if _, ok := inc["files_examined"]; !ok {
		t.Errorf("update: files_examined missing\n%s", out)
	}
}

// TestSCIPPullReportCommitsBehind: commits_behind is 0 for an artifact of
// HEAD itself, and absent only when it is unknown (--from names a directory,
// not a commit).
func TestSCIPPullReportCommitsBehind(t *testing.T) {
	parallelTest(t)
	rep := &scipPullReport{}
	rep.matched("abc", 0, 7)
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if doc := decodeJSONObject(t, string(b)); doc["commits_behind"] != float64(0) {
		t.Errorf("artifact of HEAD: commits_behind = %v, want 0\n%s", doc["commits_behind"], b)
	}
	b, _ = json.Marshal(&scipPullReport{})
	if _, ok := decodeJSONObject(t, string(b))["commits_behind"]; ok {
		t.Errorf("--from: commits_behind present, want absent (unknown)\n%s", b)
	}
}

// TestEmitJSONWritesEmptyCollections: a nil slice or map in a report is
// written as [] or {}; a nil pointer (an unknown value) stays null, and the
// caller's value is not changed.
func TestEmitJSONWritesEmptyCollections(t *testing.T) {
	parallelTest(t)
	type inner struct {
		Items []string `json:"items"`
	}
	type report struct {
		List     []int            `json:"list"`
		Map      map[string]int   `json:"map"`
		Nested   []inner          `json:"nested"`
		Ptr      *inner           `json:"ptr"`
		Unknown  *int             `json:"unknown"`
		Any      any              `json:"any"`
		Omitted  []int            `json:"omitted,omitempty"`
		Raw      json.RawMessage  `json:"raw,omitempty"`
		Bytes    []byte           `json:"bytes"`
		ByName   map[string]inner `json:"by_name"`
		Embedded struct {
			Deep [][]string `json:"deep"`
		} `json:"embedded"`
	}
	r := report{
		Nested: []inner{{}},
		Ptr:    &inner{},
		Any:    map[string]any{"rows": []string(nil)},
		ByName: map[string]inner{"a": {}},
	}
	r.Embedded.Deep = [][]string{nil}
	var buf bytes.Buffer
	if err := emitJSON(&buf, r); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	var nulls []string
	walkJSON(t, "", got, func(path string, v any) {
		if v == nil {
			nulls = append(nulls, path)
		}
	}, nil)
	sort.Strings(nulls)
	if want := []string{".bytes", ".unknown"}; !reflect.DeepEqual(nulls, want) {
		t.Errorf("null at %v, want only %v\n%s", nulls, want, buf.String())
	}
	if _, ok := got["omitted"]; ok {
		t.Errorf("an omitempty list is written\n%s", buf.String())
	}
	if r.Nested[0].Items != nil || r.Ptr.Items != nil || r.Embedded.Deep[0] != nil {
		t.Error("emitJSON changed the value it was given")
	}
}

// TestJSONCommandsWriteNoNullLists runs the query commands with --json over a
// small indexed repository and fails on any null in what they print. An
// empty list is [] and an empty map {}; null is kept for a value that is
// unknown, and none of these commands has one on this fixture.
func TestJSONCommandsWriteNoNullLists(t *testing.T) {
	root := fixtureCopyHeuristic(t, "payment-platform")
	check := func(t *testing.T, args []string) {
		t.Helper()
		out, stderr, err := runSplit(t, root, append([]string{"--json"}, args...)...)
		var ec *ExitCodeError
		if err != nil && !errors.As(err, &ec) {
			t.Fatalf("%v\n%s\n%s", err, out, stderr)
		}
		doc := decodeJSONObject(t, out)
		walkJSON(t, "", doc, func(path string, v any) {
			if v == nil {
				t.Errorf("%s is null", path)
			}
		}, nil)
	}
	// Outside a git repository: no history to read.
	for _, args := range [][]string{{"hotspots"}, {"bus-factor"}} {
		t.Run("nogit_"+strings.Join(args, "_"), func(t *testing.T) { check(t, args) })
	}
	gitRepo(t, root, nil)
	for _, args := range [][]string{
		{"callers", "TransactionService"},
		{"callers", "updateStatus"},
		{"callees", "updateStatus"},
		{"references", "updateStatus"},
		{"explore", "TransactionService"},
		{"explore", "updateStatus"},
		{"implementations", "TransactionService"},
		{"path", "TransactionService", "TransactionService"},
		{"path", "updateStatus", "save"},
		{"dead-code"},
		{"hotspots"},
		{"deps"},
		{"bus-factor"},
		{"communities"},
		{"tests", "updateStatus"},
		{"owners", "updateStatus"},
		{"pr-impact"},
		{"verify"},
		{"enrich", "status"},
		{"indexers", "list"},
		{"status"},
		{"symbol", "updateStatus"},
		{"search", "status"},
		{"api"},
		{"db"},
		{"tour"},
		{"ci", "check", "--base", "HEAD"},
		{"docs"},
		{"plan-change", "updateStatus"},
	} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) { check(t, args) })
	}
}

// TestCallersPicksTheCallableLikeTheTool: "TransactionService" names a class
// and its constructor. The callers tool answers for the constructor (a caller
// list is about something callable), so the command's header, its summary
// line and its JSON target name the constructor too, and the JSON lists both
// definitions.
func TestCallersPicksTheCallableLikeTheTool(t *testing.T) {
	parallelTest(t)
	root := fixtureCopyHeuristic(t, "payment-platform")
	const file = "src/main/java/com/pay/service/TransactionService.java"

	out, _, err := runSplit(t, root, "--json", "callers", "TransactionService")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var doc struct {
		Ambiguous bool   `json:"ambiguous"`
		Summary   string `json:"summary"`
		Target    struct {
			Kind string `json:"kind"`
			Path string `json:"path"`
			Line int    `json:"line"`
		} `json:"target"`
		Candidates []struct {
			Kind string `json:"kind"`
			Path string `json:"path"`
			Line int    `json:"line"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !doc.Ambiguous || doc.Target.Kind != "method" || doc.Target.Path != file || doc.Target.Line != 12 {
		t.Errorf("target = %+v (ambiguous %t), want the constructor at %s:12\n%s", doc.Target, doc.Ambiguous, file, out)
	}
	if !strings.Contains(doc.Summary, file+":12") {
		t.Errorf("summary %q does not name the target", doc.Summary)
	}
	if len(doc.Candidates) != 2 || doc.Candidates[0].Line != 12 || doc.Candidates[1].Line != 6 {
		t.Errorf("candidates = %+v, want the constructor then the class\n%s", doc.Candidates, out)
	}

	text, _, err := runSplit(t, root, "callers", "TransactionService")
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	if !strings.Contains(text, "TransactionService (method) at "+file+":12") {
		t.Errorf("the header does not name the constructor:\n%s", text)
	}
	if strings.Contains(text, file+":6, and says nothing") {
		t.Errorf("the ambiguity notice names the class:\n%s", text)
	}
}

// TestOwnersAmbiguousJSON: a name with several definitions is answered under
// --json with a JSON document listing them, and the same exit status 1 as the
// text answer.
func TestOwnersAmbiguousJSON(t *testing.T) {
	parallelTest(t)
	root := fixtureCopyHeuristic(t, "payment-platform")
	out, _, err := runSplit(t, root, "--json", "owners", "TransactionService")
	var ec *ExitCodeError
	if !errors.As(err, &ec) || ec.Code != 1 {
		t.Fatalf("err = %v, want exit 1\n%s", err, out)
	}
	var doc struct {
		Ambiguous  bool   `json:"ambiguous"`
		Query      string `json:"query"`
		Candidates []struct {
			FQN  string `json:"fqn"`
			Kind string `json:"kind"`
			Path string `json:"path"`
			Line int    `json:"line"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, out)
	}
	if !doc.Ambiguous || doc.Query != "TransactionService" || len(doc.Candidates) != 2 || doc.Candidates[0].Path == "" || doc.Candidates[0].Line == 0 {
		t.Errorf("doc = %+v\n%s", doc, out)
	}

	text, _, err := runSplit(t, root, "owners", "TransactionService")
	if !errors.As(err, &ec) || ec.Code != 1 {
		t.Fatalf("text: err = %v, want exit 1\n%s", err, text)
	}
}

// TestJSONErrorsForEveryFailure: under --json a failure prints one error
// document on stdout whatever stage it failed at, including an unknown
// command or flag that stops cobra before --json itself is parsed, and its
// code names the class of failure.
func TestJSONErrorsForEveryFailure(t *testing.T) {
	parallelTest(t)
	root := surfaceProject(t)
	empty := isolate(t)
	for _, c := range []struct {
		dir  string
		args []string
		code string
		exit int
	}{
		{root, []string{"--json", "nosuchcmd"}, "invalid_argument", 2},
		{root, []string{"nosuchcmd", "--json"}, "invalid_argument", 2},
		{root, []string{"symbol", "Rect", "--bogus", "--json"}, "invalid_argument", 2},
		{root, []string{"tour", "-n", "0", "--json"}, "invalid_argument", 2},
		{root, []string{"symbol", "--json"}, "invalid_argument", 2},
		{root, []string{"callers", "NoSuchName", "--json"}, "not_found", 1},
		{empty, []string{"callers", "X", "--json"}, "not_indexed", 3},
	} {
		t.Run(strings.Join(c.args, "_"), func(t *testing.T) {
			cmd := NewRoot()
			var out, errb bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&errb)
			code := executeRootArgs(context.Background(), cmd, append([]string{"--project", c.dir, "--quiet"}, c.args...), &out, &errb)
			if code != c.exit {
				t.Errorf("exit %d, want %d", code, c.exit)
			}
			var doc jsonError
			if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
				t.Fatalf("stdout is not one JSON error document: %v\n%q\nstderr: %s", err, out.String(), errb.String())
			}
			if doc.Error.Code != c.code {
				t.Errorf("code = %q, want %q (%s)", doc.Error.Code, c.code, doc.Error.Message)
			}
		})
	}
}

// TestJSONErrorCodeClasses: each class of failure has its own code, through
// any amount of wrapping, and the message is the error's own.
func TestJSONErrorCodeClasses(t *testing.T) {
	parallelTest(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	defer func() { _ = ln.Close() }()
	_, busyErr := net.Listen("tcp", ln.Addr().String())
	for _, c := range []struct {
		err  error
		code string
	}{
		{fmt.Errorf("%w: --limit", errInvalidArgument), "invalid_argument"},
		{errors.New(`unknown flag: --bogus`), "invalid_argument"},
		{fmt.Errorf("callers: %w", errNoIndex("/x/.graphlume/index.db")), "not_indexed"},
		{classed(errNotFound, errors.New("no symbol named \"x\"")), "not_found"},
		{refuseBroadRoot(string(filepath.Separator)), "refused"},
		{fmt.Errorf("serve: %w", busyErr), "port_in_use"},
		{errors.New("disk full"), "error"},
	} {
		if c.err == nil {
			t.Fatalf("no error for %s", c.code)
		}
		if got := jsonErrorCode(c.err); got != c.code {
			t.Errorf("%v: code %q, want %q", c.err, got, c.code)
		}
	}
	if e := errNoIndex("/x/.graphlume/index.db"); e.Error() != "no index at /x/.graphlume/index.db — run 'graphlume init --index' first" {
		t.Errorf("message changed: %q", e)
	}
}

// TestHooksStatusJSON: hooks status answers --json, with the exit status the
// text form has.
func TestHooksStatusJSON(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	gitRepo(t, root, map[string]string{"a.txt": "x\n"})
	out, _, err := runSplit(t, root, "--json", "hooks", "status")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	doc := decodeJSONObject(t, out)
	for _, k := range []string{"post_commit", "post_merge", "post_checkout"} {
		h, ok := doc[k].(map[string]any)
		if !ok || h["installed"] != false {
			t.Errorf("%s = %v\n%s", k, doc[k], out)
		}
	}
}

// TestEveryJSONAnswerIsOneDocument: under --json stdout is one JSON document
// for the commands that once printed text there: an answer, or for a command
// with no JSON form (logs) and for a group of commands run without one of
// them, an invalid_argument error document. --version --json is the version
// command's document.
func TestEveryJSONAnswerIsOneDocument(t *testing.T) {
	root := isolate(t)
	gitRepo(t, root, map[string]string{"a.txt": "x\n"})
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	for _, c := range []struct {
		args    []string
		errCode string // "" for an answer
		key     string // a key the answer has
	}{
		{[]string{"hooks", "install"}, "", "hooks"},
		{[]string{"hooks", "uninstall"}, "", "removed"},
		{[]string{"lesson", "add", "--task", "t"}, "", "path"},
		{[]string{"reload"}, "", "reloaded"},
		{[]string{"logs"}, "invalid_argument", ""},
		{[]string{"hooks"}, "invalid_argument", ""},
		{[]string{"indexers"}, "invalid_argument", ""},
		{[]string{"lesson"}, "invalid_argument", ""},
		{[]string{}, "invalid_argument", ""},
		{[]string{"--version"}, "", "version"},
	} {
		t.Run(strings.Join(append([]string{"x"}, c.args...), "_"), func(t *testing.T) {
			cmd := NewRoot()
			var out, errb bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&errb)
			code := executeRootArgs(context.Background(), cmd, append([]string{"--project", root, "--quiet", "--json"}, c.args...), &out, &errb)
			dec := json.NewDecoder(&out)
			var doc map[string]any
			if err := dec.Decode(&doc); err != nil {
				t.Fatalf("stdout is not JSON: %v\n%q", err, out.String())
			}
			if dec.More() {
				t.Fatalf("stdout holds more than one document")
			}
			if c.errCode == "" {
				if code != 0 {
					t.Errorf("exit %d\n%s", code, errb.String())
				}
				if _, ok := doc[c.key]; !ok {
					t.Errorf("key %q missing: %v", c.key, doc)
				}
				return
			}
			e, _ := doc["error"].(map[string]any)
			if code != 2 || e == nil || e["code"] != c.errCode {
				t.Errorf("exit %d, doc %v; want exit 2 (usage) and code %s", code, doc, c.errCode)
			}
		})
	}
}

// TestDoctorFailureIsOneJSONDocument: a failing check under --json is the
// check report alone, with exit status 2; no error document follows it.
func TestDoctorFailureIsOneJSONDocument(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if _, err := run(t, root, "init"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile)})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, db, ctx)
	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO edges_v(index_run_id, src_id, dst_id, kind, confidence, source)
		VALUES(1, 1, 9999, 'CALLS', 'high', 'source_code')`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	cmd := NewRoot()
	var out, errb bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errb)
	code := executeRootArgs(ctx, cmd, []string{"--project", root, "--quiet", "--json", "doctor", "--verify-index"}, &out, &errb)
	if code != 3 {
		t.Errorf("exit %d, want 3", code)
	}
	dec := json.NewDecoder(&out)
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if _, isErr := doc["error"]; isErr || dec.More() {
		t.Errorf("stdout holds an error document or a second document:\n%v", doc)
	}
	if !strings.Contains(errb.String(), "check(s) failed") {
		t.Errorf("stderr does not say the checks failed: %q", errb.String())
	}
}

// TestToolBackedCommandFailuresUnderJSON: a command that is one agent tool
// (handoff, scope) and whose tool refuses the call prints a JSON error
// document under --json, with the tool's own error code, and in text mode
// says so on stderr, never on stdout. A handoff budget of 0 and of -5 are
// refused the same way.
func TestToolBackedCommandFailuresUnderJSON(t *testing.T) {
	parallelTest(t)
	root := surfaceProject(t)
	gitRepo(t, root, nil)
	// Every case is refused with invalid_argument, a usage mistake, so every
	// case exits 2: the exit class and the --json error code agree.
	for _, c := range []struct {
		args []string
		exit int
	}{
		{[]string{"handoff", "--budget", "-5"}, 2},
		{[]string{"handoff", "--budget", "0"}, 2},
		{[]string{"handoff", "--base", "nosuchref"}, 2},
		{[]string{"scope", "x", "--max-files", "-1"}, 2},
	} {
		args := c.args
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			cmd := NewRoot()
			var out, errb bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&errb)
			code := executeRootArgs(context.Background(), cmd, append([]string{"--project", root, "--quiet", "--json"}, args...), &out, &errb)
			var doc jsonError
			if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
				t.Fatalf("stdout is not a JSON error document: %v\n%s", err, out.String())
			}
			if code != c.exit || doc.Error.Code != "invalid_argument" || doc.Error.Message == "" || strings.Contains(doc.Error.Message, "SYSTEM METADATA") {
				t.Errorf("exit %d, error %+v", code, doc.Error)
			}

			cmd = NewRoot()
			out.Reset()
			errb.Reset()
			cmd.SetOut(&out)
			cmd.SetErr(&errb)
			code = executeRootArgs(context.Background(), cmd, append([]string{"--project", root, "--quiet"}, args...), &out, &errb)
			if code != c.exit || strings.TrimSpace(out.String()) != "" || !strings.Contains(errb.String(), "out of range") && !strings.Contains(errb.String(), "nosuchref") {
				t.Errorf("text: exit %d, stdout %q, stderr %q", code, out.String(), errb.String())
			}
		})
	}
}

// TestResolveReResolveJSONIsOneDocument: resolve --re-resolve --json prints
// one document, with the reset counts in it rather than a line before it.
func TestResolveReResolveJSONIsOneDocument(t *testing.T) {
	parallelTest(t)
	root := surfaceProject(t)
	out, _, err := runSplit(t, root, "--json", "resolve", "--re-resolve")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	doc := decodeJSONObject(t, out)
	for _, k := range []string{"heuristic_references_reset", "heuristic_edges_dropped"} {
		if _, ok := doc[k]; !ok {
			t.Errorf("%s missing\n%s", k, out)
		}
	}
}

// TestSystemIndexJSONIsOneDocument: system index --json prints one document
// with a result per member; progress goes to stderr.
func TestSystemIndexJSONIsOneDocument(t *testing.T) {
	parallelTest(t)
	a, b := surfaceProject(t), surfaceProject(t)
	out, _, err := runSplit(t, a, "--json", "system", "index", "--member", "a="+a, "--member", "b="+b)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var doc struct {
		Members []struct {
			Name    string         `json:"name"`
			Index   map[string]any `json:"index"`
			Resolve map[string]any `json:"resolve"`
		} `json:"members"`
		Failed []string `json:"failed"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, out)
	}
	if len(doc.Members) != 2 || doc.Members[0].Name != "a" || doc.Members[0].Index["mode"] == nil || doc.Members[1].Resolve == nil || doc.Failed == nil {
		t.Errorf("doc = %+v\n%s", doc, out)
	}
}

// TestAmbiguousJSONSummaryMatchesTheAnswer: when the agent tool answers for
// none of several same-named definitions, the command still answers for one;
// its JSON summary says which, as the text does, rather than the tool's
// "answered for none".
func TestAmbiguousJSONSummaryMatchesTheAnswer(t *testing.T) {
	parallelTest(t)
	root := fixtureCopyHeuristic(t, "langs/go")
	for _, cmdName := range []string{"callers", "callees"} {
		out, _, err := runSplit(t, root, "--json", cmdName, "Area")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		var doc struct {
			Summary string `json:"summary"`
			Target  struct {
				Path string `json:"path"`
				Line int    `json:"line"`
			} `json:"target"`
			Candidates []any `json:"candidates"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal(err)
		}
		where := fmt.Sprintf("%s:%d", doc.Target.Path, doc.Target.Line)
		if strings.Contains(doc.Summary, "for none") || !strings.Contains(doc.Summary, where) || len(doc.Candidates) != 2 {
			t.Errorf("%s: summary %q, target %s, %d candidates", cmdName, doc.Summary, where, len(doc.Candidates))
		}
	}
}

// TestNoIndexAdviceIsOneSmallStep: the advice for a missing index names the
// command that creates and fills it. 'init' alone leaves it empty, and 'init
// --all' also connects every agent on the machine, which nobody asked for by
// looking up a symbol. Every command gives the same advice.
func TestNoIndexAdviceIsOneSmallStep(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	for _, args := range [][]string{{"symbol", "main"}, {"status"}, {"doctor"}} {
		out, err := run(t, root, args...)
		if err != nil {
			out += err.Error()
		}
		if !strings.Contains(out, "'graphlume init --index'") || strings.Contains(out, "init --all") || strings.Contains(out, "'graphlume init'") {
			t.Errorf("%v without an index does not advise 'graphlume init --index' alone:\n%s", args, out)
		}
	}
	out, err := run(t, root, "init", "--index")
	if err != nil {
		t.Fatalf("the advised command failed: %v\n%s", err, out)
	}
	if out, err := run(t, root, "symbol", "main"); err != nil || !strings.Contains(out, "main.go") {
		t.Errorf("after the advised command, symbol main = %v\n%s", err, out)
	}
}

// TestIndexCreatesMissingIndex: index in a project init never ran in builds
// the index instead of refusing.
func TestIndexCreatesMissingIndex(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	out, err := run(t, root, "index")
	if err != nil {
		t.Fatalf("index without init: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root, IndexDir, IndexFile)); err != nil {
		t.Fatalf("index not created: %v", err)
	}
	sym, err := run(t, root, "symbol", "main")
	if err != nil || !strings.Contains(sym, "main") {
		t.Errorf("symbol after index: %v\n%s", err, sym)
	}
}

// TestIndexCreatesMissingIndexWithFlags: flags given to index (its own and the
// global ones) are not handed to the nested init, which would reject them.
func TestIndexCreatesMissingIndexWithFlags(t *testing.T) {
	// Cobra falls back to os.Args[1:] for a command with nil args unless the
	// binary is a test binary; make os.Args look like the real binary's.
	saved := os.Args
	t.Cleanup(func() { os.Args = saved })
	for _, args := range [][]string{
		{"index", "--quiet"},
		{"index", "--json"},
		{"index", "--json", "--full"},
	} {
		root := isolate(t)
		writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
		os.Args = append([]string{"graphlume"}, args...)
		out, err := run(t, root, args...)
		if err != nil {
			t.Fatalf("%v without init: %v\n%s", args, err, out)
		}
		if _, err := os.Stat(filepath.Join(root, IndexDir, IndexFile)); err != nil {
			t.Fatalf("%v: index not created: %v", args, err)
		}
	}
}
