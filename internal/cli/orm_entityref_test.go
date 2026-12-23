package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// An access through an ORM model declared in another file is stored as a
// reference to the model until resolve binds it. What people and agents read
// names the table it was bound to, or says the model's table is not declared
// here; doctor does not take the reference for text misread as SQL.
func TestORMModelInAnotherFileIsNamedByItsTable(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"app/domain/models.py": "from sqlalchemy.orm import declarative_base\nBase = declarative_base()\n\n" +
			"class Invoice(Base):\n    __tablename__ = \"invoices\"\n",
		"app/services/billing.py": "from sqlalchemy.orm import Session\nfrom app.domain.models import Invoice\nfrom app.domain.missing import Ghost\n\n" +
			"def list_invoices(session):\n    return session.query(Invoice).all()\n\n" +
			"def list_ghosts(session):\n    return session.query(Ghost).all()\n",
	})
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve", "--accuracy", "fast"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}

	out, err := run(t, root, "--json", "plan-change", "--files", "app/services/billing.py")
	if err != nil {
		t.Fatalf("plan-change: %v\n%s", err, out)
	}
	var rep struct {
		Tables []struct {
			Name string `json:"name"`
			Line int    `json:"line"`
		} `json:"tables"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	got := map[int]string{}
	for _, tb := range rep.Tables {
		got[tb.Line] = tb.Name
	}
	if got[6] != "invoices" || got[9] != "ghost (ORM model; no table declared for it here)" {
		t.Errorf("tables touched = %+v, want invoices at line 6 and the unbound ghost model at line 9", rep.Tables)
	}
	for _, tb := range rep.Tables {
		if strings.Contains(tb.Name, "@entity") {
			t.Errorf("an internal model reference reached the answer: %q", tb.Name)
		}
	}

	// The table report counts the model's accesses under its table, and
	// names an unbound model as one, not as a table of its own.
	out, err = run(t, root, "--json", "db")
	if err != nil {
		t.Fatalf("db: %v\n%s", err, out)
	}
	var usage struct {
		Tables []struct {
			Table   string `json:"table"`
			Readers int    `json:"readers"`
		} `json:"tables"`
	}
	if err := json.Unmarshal([]byte(out), &usage); err != nil {
		t.Fatalf("decode db: %v\n%s", err, out)
	}
	readers := map[string]int{}
	for _, u := range usage.Tables {
		readers[u.Table] = u.Readers
		if strings.Contains(u.Table, "@entity") {
			t.Errorf("an internal model reference is listed as a table: %q", u.Table)
		}
	}
	if readers["invoices"] != 1 || readers["ghost (ORM model; no table declared for it here)"] != 1 {
		t.Errorf("db tables = %+v, want invoices read once and the unbound ghost model named as one", usage.Tables)
	}

	doc, _ := run(t, root, "doctor", "--verify-index")
	checked := false
	for _, line := range strings.Split(doc, "\n") {
		if strings.Contains(line, "implausible table names") {
			checked = true
			if !strings.HasPrefix(line, "[ok") {
				t.Errorf("doctor counts model references as implausible table names:\n%s", doc)
			}
		}
	}
	if !checked {
		t.Fatalf("doctor --verify-index did not run the table name check:\n%s", doc)
	}
}
