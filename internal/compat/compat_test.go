package compat

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func find(t *testing.T, r Report, rule Rule, subjectPart string) Change {
	t.Helper()
	for _, c := range r.Changes {
		if c.Rule == rule && strings.Contains(c.Subject, subjectPart) {
			return c
		}
	}
	t.Fatalf("no %s change mentioning %q in %+v", rule, subjectPart, r.Changes)
	return Change{}
}

func TestCompatProtoFieldReuseBreaking(t *testing.T) {
	base := Side{Files: map[string]string{"pay/refund.proto": `syntax = "proto3";
// comment with { brace
message Refund {
  string id = 1;
  string reason = 2;
  int64 cents = 3;
}
service Pay { rpc Create(Refund) returns (Refund); }
`}}
	head := Side{Files: map[string]string{"pay/refund.proto": `syntax = "proto3";
message Refund {
  string id = 1;
  bool approved = 2;
  reserved 3;
  string note = 4;
}
service Pay { rpc Create(Refund) returns (Refund); }
`}}
	r := Analyze(base, head)
	if r.Verdict != Breaking {
		t.Fatalf("verdict = %s, want BREAKING: %+v", r.Verdict, r.Changes)
	}
	if c := find(t, r, RuleProto, "field 2"); c.Verdict != Breaking || !strings.Contains(c.Message, "reused") || c.Line != 4 {
		t.Fatalf("field 2: %+v", c)
	}
	if c := find(t, r, RuleProto, "field 3"); c.Verdict != Safe {
		t.Fatalf("reserved removal must be SAFE: %+v", c)
	}
	if c := find(t, r, RuleProto, "field 4"); c.Verdict != Safe {
		t.Fatalf("added field must be SAFE: %+v", c)
	}
}

func TestCompatProtoRemovedUnreservedAndRPC(t *testing.T) {
	base := Side{Files: map[string]string{"a.proto": "message M { string a = 1; string b = 2; }\nservice S { rpc Old(M) returns (M); }"}}
	head := Side{Files: map[string]string{"a.proto": "message M { string a = 1; }\nservice S { }"}}
	r := Analyze(base, head)
	if c := find(t, r, RuleProto, "field 2"); c.Verdict != Risky {
		t.Fatalf("unreserved removal: %+v", c)
	}
	if c := find(t, r, RuleProto, "rpc S.Old"); c.Verdict != Breaking {
		t.Fatalf("rpc removal: %+v", c)
	}
}

func TestCompatDroppedColumnStillRead(t *testing.T) {
	sqlBase := "CREATE TABLE users (\n  id int PRIMARY KEY,\n  email text NOT NULL,\n  nick text\n);\n"
	sqlHead := "CREATE TABLE users (\n  id int PRIMARY KEY,\n  nick text\n);\n"
	paths := map[int64]string{1: "db/schema.sql", 2: "svc/mail.go"}
	syms := []model.Symbol{
		{ID: 10, Kind: model.KindColumn, Name: "email", FQN: "table:users.email", FileID: 1},
		{ID: 11, Kind: model.KindFunction, Name: "SendWelcome", FQN: "svc/mail.go:SendWelcome", FileID: 2},
	}
	edges := []model.Edge{{SrcID: 11, DstID: 10, Kind: model.EdgeReads}}
	base := Side{Files: map[string]string{"db/schema.sql": sqlBase}, Symbols: syms, Paths: paths, Edges: edges}
	head := Side{Files: map[string]string{"db/schema.sql": sqlHead}, Symbols: syms[1:], Paths: paths}
	r := Analyze(base, head)
	c := find(t, r, RuleSQL, "column email")
	if c.Verdict != Breaking || len(c.Readers) != 1 || c.Readers[0] != "svc/mail.go:SendWelcome" {
		t.Fatalf("dropped column still read: %+v", c)
	}
	// With the reader gone too, the drop is only RISKY.
	head.Symbols = nil
	if c := find(t, Analyze(base, head), RuleSQL, "column email"); c.Verdict != Risky || len(c.Readers) != 0 {
		t.Fatalf("dropped column, no readers: %+v", c)
	}
}

func TestCompatSQLAlterAndNotNull(t *testing.T) {
	base := Side{Files: map[string]string{"1.sql": "CREATE TABLE t (a int, b text);"}}
	head := Side{Files: map[string]string{
		"1.sql": "CREATE TABLE t (a int, b text);",
		"2.sql": "ALTER TABLE t ADD COLUMN c int NOT NULL;\nALTER TABLE t ADD COLUMN d int;\nALTER TABLE t ALTER COLUMN a TYPE bigint;",
	}}
	r := Analyze(base, head)
	if c := find(t, r, RuleSQL, "column c"); c.Verdict != Risky {
		t.Fatalf("c: %+v", c)
	}
	if c := find(t, r, RuleSQL, "column d"); c.Verdict != Safe {
		t.Fatalf("d: %+v", c)
	}
	if c := find(t, r, RuleSQL, "column a"); c.Verdict != Risky {
		t.Fatalf("a: %+v", c)
	}
}

func TestCompatRouteRemoved(t *testing.T) {
	base := Side{Routes: []Route{{Key: "GET /refunds", File: "api.go", Line: 4, Handler: "list"}, {Key: "POST /refunds", Handler: "create"}}}
	head := Side{Routes: []Route{{Key: "POST /refunds", Handler: "createV2"}}}
	r := Analyze(base, head)
	if c := find(t, r, RuleRoute, "GET /refunds"); c.Verdict != Breaking {
		t.Fatalf("removed route: %+v", c)
	}
	if c := find(t, r, RuleRoute, "POST /refunds"); c.Verdict != Risky {
		t.Fatalf("handler change: %+v", c)
	}
}

func TestCompatSignatureReaders(t *testing.T) {
	paths := map[int64]string{1: "lib/pay.go", 2: "cmd/main.go"}
	bsyms := []model.Symbol{
		{ID: 1, Kind: model.KindFunction, Name: "Refund", FQN: "lib/pay.go:Refund", FileID: 1, Exported: true, Signature: "func Refund(id string)"},
		{ID: 2, Kind: model.KindFunction, Name: "main", FQN: "cmd/main.go:main", FileID: 2},
	}
	hsyms := []model.Symbol{
		{ID: 1, Kind: model.KindFunction, Name: "Refund", FQN: "lib/pay.go:Refund", FileID: 1, Exported: true, Signature: "func Refund(id string, cents int)"},
		bsyms[1],
	}
	edges := []model.Edge{{SrcID: 2, DstID: 1, Kind: model.EdgeCalls}}
	r := Analyze(Side{Symbols: bsyms, Paths: paths, Edges: edges}, Side{Symbols: hsyms, Paths: paths})
	if c := find(t, r, RuleSignature, "Refund"); c.Verdict != Breaking || len(c.Readers) != 1 {
		t.Fatalf("%+v", c)
	}
}

func TestCompatAdditiveSafe(t *testing.T) {
	base := Side{Files: map[string]string{"a.proto": "message M { string a = 1; }", "s.sql": "CREATE TABLE t (a int);"},
		Routes: []Route{{Key: "GET /a"}}}
	head := Side{Files: map[string]string{"a.proto": "message M { string a = 1; string b = 2; }\nmessage N { int32 x = 1; }", "s.sql": "CREATE TABLE t (a int, b text);\nCREATE TABLE u (id int);"},
		Routes: []Route{{Key: "GET /a"}, {Key: "GET /b"}}}
	r := Analyze(base, head)
	if r.Verdict != Safe || r.Breaking != 0 || r.Risky != 0 || r.Safe == 0 {
		t.Fatalf("additive change must be SAFE: %+v", r)
	}
	if !strings.Contains(Changelog(r), "Additions") {
		t.Fatal(Changelog(r))
	}
	if got := Changelog(Analyze(base, base)); !strings.Contains(got, "No contract changes") {
		t.Fatal(got)
	}
}
