package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// apidbFixture builds a miniature service with the shape M7 exists to answer:
// an endpoint, a handler, a repository running literal SQL, and a migration
// declaring the tables it touches.
func apidbFixture(t *testing.T) string {
	t.Helper()
	root := isolate(t)

	files := map[string]string{
		"src/CallbackController.java": `package com.pay.controller;

@RestController
@RequestMapping("/payment")
public class CallbackController {

    @PostMapping("/callback")
    public ResponseEntity<Void> handleCallback(@RequestBody CallbackRequest r) {
        return ResponseEntity.ok().build();
    }
}`,
		"src/TransactionRepository.java": `package com.pay.repository;

@Repository
public class TransactionRepository {

    public Transaction findById(String id) {
        return jdbc.queryForObject(
            "SELECT id, merchant_id, status FROM transactions WHERE id = ?",
            new TransactionMapper(), id);
    }

    public void save(Transaction txn) {
        jdbc.update("UPDATE transactions SET status = ? WHERE id = ?", txn.getStatus(), txn.getId());
        jdbc.update("INSERT INTO transaction_events (transaction_id, event_type) VALUES (?, ?)",
            txn.getId(), "CHANGED");
    }

    public void external() {
        jdbc.update("INSERT INTO audit_log (actor, action) VALUES (?, ?)", "sys", "x");
    }
}`,
		"db/V1__init.sql": `CREATE TABLE transactions (
    id          VARCHAR(64) PRIMARY KEY,
    merchant_id VARCHAR(64) NOT NULL,
    status      VARCHAR(32) NOT NULL
);

CREATE TABLE transaction_events (
    id             BIGSERIAL PRIMARY KEY,
    transaction_id VARCHAR(64) NOT NULL,
    event_type     VARCHAR(32) NOT NULL
);`,
	}
	for path, body := range files {
		full := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return root
}

func TestAPIListsEndpointsWithHandlers(t *testing.T) {
	parallelTest(t)
	root := apidbFixture(t)

	out, err := run(t, root, "api")
	if err != nil {
		t.Fatalf("api: %v\n%s", err, out)
	}
	if !strings.Contains(out, "POST /payment/callback") {
		t.Errorf("endpoint missing; the class-level @RequestMapping prefix may be dropped:\n%s", out)
	}
	if !strings.Contains(out, "handleCallback") {
		t.Errorf("handler not attributed:\n%s", out)
	}
	// Coverage must be stated. "No endpoints" and "no endpoints we can read"
	// are different facts and a reader has to be able to tell them apart.
	if !strings.Contains(out, "spring") {
		t.Errorf("supported frameworks not reported:\n%s", out)
	}
}

func TestDBSeparatesReadsFromWrites(t *testing.T) {
	parallelTest(t)
	root := apidbFixture(t)

	out, err := run(t, root, "db")
	if err != nil {
		t.Fatalf("db: %v\n%s", err, out)
	}
	for _, want := range []string{"transactions", "transaction_events", "audit_log"} {
		if !strings.Contains(out, want) {
			t.Errorf("table %q missing:\n%s", want, out)
		}
	}
	// audit_log is queried but declared by no migration here. Dropping it would
	// make "which tables do we touch that we do not own" unanswerable.
	if !strings.Contains(out, "not declared in this repository") {
		t.Errorf("an externally-owned table was not flagged as such:\n%s", out)
	}
}

// TestDBTableNamesTheWriter is the question this test exists for: not
// "does anything use this table", but "what exactly writes it, and where".
func TestDBTableNamesTheWriter(t *testing.T) {
	parallelTest(t)
	root := apidbFixture(t)

	out, err := run(t, root, "db", "table", "transactions")
	if err != nil {
		t.Fatalf("db table: %v\n%s", err, out)
	}
	if !strings.Contains(out, "WRITTEN BY") || !strings.Contains(out, "save") {
		t.Errorf("the writing method was not named:\n%s", out)
	}
	if !strings.Contains(out, "READ BY") || !strings.Contains(out, "findById") {
		t.Errorf("the reading method was not named:\n%s", out)
	}
	// Attribution must be to the METHOD, not the class that contains it.
	if strings.Contains(out, "TransactionRepository ") {
		t.Errorf("attributed to the class rather than the method:\n%s", out)
	}
	// Every claim carries the statement that justifies it.
	if !strings.Contains(out, "UPDATE") || !strings.Contains(out, "SELECT") {
		t.Errorf("no SQL verb cited as evidence:\n%s", out)
	}
}

func TestAPIAndDBJSON(t *testing.T) {
	parallelTest(t)
	root := apidbFixture(t)

	for _, tc := range []struct {
		args []string
		key  string
	}{
		{[]string{"api", "--json"}, "endpoints"},
		{[]string{"db", "--json"}, "tables"},
		{[]string{"db", "table", "transactions", "--json"}, "writers"},
	} {
		out, err := run(t, root, tc.args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", tc.args, err, out)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%v emitted non-JSON: %v\n%s", tc.args, err, out)
		}
		if _, ok := got[tc.key]; !ok {
			t.Errorf("%v: JSON missing %q", tc.args, tc.key)
		}
	}
}

// TestEmptyResultsExplainCoverage. Both commands can be silent for two very
// different reasons, and a reader must be able to tell which.
func TestEmptyResultsExplainCoverage(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if err := os.WriteFile(filepath.Join(root, "plain.go"),
		[]byte("package main\n\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}

	out, err := run(t, root, "api")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "coverage limit") {
		t.Errorf("an empty API report does not distinguish 'exposes nothing' from "+
			"'uses something we cannot read':\n%s", out)
	}

	out, err = run(t, root, "db")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "coverage limit") {
		t.Errorf("an empty DB report does not state its limits:\n%s", out)
	}
}

func TestDBTableRejectsUnknownTable(t *testing.T) {
	parallelTest(t)
	root := apidbFixture(t)
	_, err := run(t, root, "db", "table", "nope")
	if err == nil {
		t.Fatal("an unknown table was accepted")
	}
	if !strings.Contains(err.Error(), "known tables include") {
		t.Errorf("the error should list what IS known; got %q", err)
	}
}

// TestDBTableListsColumnsWithTheirSource: db table lists what each schema
// source says about the table's columns. The fixture's only source is a
// Flyway migration, so each column is medium and carries the caveat that
// migrations are not replayed; the same facts are in the JSON.
func TestDBTableListsColumnsWithTheirSource(t *testing.T) {
	parallelTest(t)
	root := apidbFixture(t)

	out, err := run(t, root, "db", "table", "transactions")
	if err != nil {
		t.Fatalf("db table: %v\n%s", err, out)
	}
	for _, want := range []string{"COLUMNS (3 statement(s))", "merchant_id", "varchar(64)", "medium",
		"declare", "migration", "db/V1__init.sql:1", "incremental_migrations_not_replayed"} {
		if !strings.Contains(out, want) {
			t.Errorf("columns section is missing %q:\n%s", want, out)
		}
	}

	out, err = run(t, root, "--json", "db", "table", "transactions")
	if err != nil {
		t.Fatalf("db table --json: %v\n%s", err, out)
	}
	var got struct {
		Columns []struct {
			Column, Confidence, Origin, Operation, Caveat string
		} `json:"columns"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("db table --json: %v\n%s", err, out)
	}
	if len(got.Columns) != 3 {
		t.Fatalf("db table --json: %d column facts, want 3:\n%s", len(got.Columns), out)
	}
	for _, c := range got.Columns {
		if c.Confidence != "medium" || c.Origin != "migration" || c.Operation != "declare" ||
			c.Caveat != "incremental_migrations_not_replayed" {
			t.Errorf("column fact %+v, want a medium migration declaration with the caveat", c)
		}
	}
}

// TestAPIReportsOpenAPIDrift: with a spec in the repository, `api` names the
// operations no route serves and the routes the spec leaves out, in text and
// in JSON.
func TestAPIReportsOpenAPIDrift(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	files := map[string]string{
		"go.mod": "module example.com/shop\n\ngo 1.22\n",
		"api/openapi.yaml": "openapi: 3.0.0\npaths:\n  /users/{id}:\n    get:\n      operationId: getUser\n" +
			"  /health:\n    get:\n      operationId: health\n",
		"server/users.go": "package server\n\nimport \"net/http\"\n\nfunc GetUser(w http.ResponseWriter, r *http.Request) {}\n\n" +
			"func ListAll(w http.ResponseWriter, r *http.Request) {}\n\nfunc Routes(mux *http.ServeMux) {\n" +
			"\tmux.HandleFunc(\"GET /users/:id\", GetUser)\n\tmux.HandleFunc(\"GET /all\", ListAll)\n}\n",
	}
	for path, body := range files {
		full := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	out, err := run(t, root, "api")
	if err != nil {
		t.Fatalf("api: %v\n%s", err, out)
	}
	if !strings.Contains(out, "OpenAPI drift") || !strings.Contains(out, "GET /health") ||
		!strings.Contains(out, "api/openapi.yaml:7") {
		t.Errorf("the unserved operation is not reported:\n%s", out)
	}
	if !strings.Contains(out, "not in the spec: GET /all") {
		t.Errorf("the undocumented route is not reported:\n%s", out)
	}
	if strings.Contains(out, "not in the spec: GET /users") {
		t.Errorf("a route served under a folded template is reported as undocumented:\n%s", out)
	}

	out, err = run(t, root, "api", "--json")
	if err != nil {
		t.Fatalf("api --json: %v\n%s", err, out)
	}
	var got struct {
		Drift struct {
			Operations   int                                `json:"operations"`
			SpecOnly     []struct{ Operation, Path string } `json:"spec_only"`
			Undocumented []struct{ Signature string }       `json:"undocumented"`
		} `json:"spec_drift"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got.Drift.Operations != 2 || len(got.Drift.SpecOnly) != 1 || got.Drift.SpecOnly[0].Operation != "GET /health" ||
		len(got.Drift.Undocumented) != 1 || got.Drift.Undocumented[0].Signature != "GET /all" {
		t.Errorf("spec_drift = %+v", got.Drift)
	}
}
