package analyze

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestSQLInAModuleConstantIsCreditedToTheFunctionsThatRunIt: the statement is
// written at module level and executed inside a function; the function, not
// only the constant, reads the table.
func TestSQLInAModuleConstantIsCreditedToTheFunctionsThatRunIt(t *testing.T) {
	src := `from sqlalchemy import text

_END_SESSION_SQL = text("""
    UPDATE task_sessions SET ended_at = now() WHERE jti = :jti
""")


async def end_session(db, jti):
    await db.execute(_END_SESSION_SQL, {"jti": jti})


async def unrelated(db):
    return 1
`
	sym := func(name string, kind model.EntityKind, start, end int) model.Symbol {
		return model.Symbol{Name: name, Kind: kind, Range: model.Range{Start: model.Position{Line: start}, End: model.Position{Line: end}}}
	}
	path := "app/services/sessions.py"
	symbols := []model.Symbol{
		sym("_END_SESSION_SQL", model.KindConstant, 3, 5),
		sym("end_session", model.KindFunction, 8, 9),
		sym("unrelated", model.KindFunction, 12, 13),
	}
	res := File(path, []byte(src), symbols)
	fn := model.DefaultFQN(path, "end_session")
	other := model.DefaultFQN(path, "unrelated")
	var credited bool
	for _, a := range res.Accesses {
		if a.SrcSymbolFQN == fn && a.Table == "task_sessions" && a.Mode == "WRITE" {
			credited = true
		}
		if a.SrcSymbolFQN == other {
			t.Errorf("a function that never names the constant was credited: %+v", a)
		}
	}
	if !credited {
		t.Errorf("end_session not credited with writing task_sessions: %+v", res.Accesses)
	}
}

// TestSQLWrittenInPiecesIsReadWhole: implicit concatenation and `+` between
// literals.
func TestSQLWrittenInPiecesIsReadWhole(t *testing.T) {
	src := `async def open_tasks(db):
    q = ("SELECT id, status "
         "FROM tasks "
         f"WHERE status = '{s}'")
    return await db.execute(text(q))

String sql = "UPDATE devices SET seen = now() " +
             "WHERE id = ?";
`
	got := map[string]string{}
	for _, st := range statementsIn("a.py", []byte(src)) {
		for _, tb := range st.Tables {
			got[tb] = string(st.Access)
		}
	}
	if got["tasks"] != "READ" {
		t.Errorf("tasks not read from the joined literal: %v", got)
	}
	if got["devices"] != "WRITE" {
		t.Errorf("devices not written from the + concatenation: %v", got)
	}
	// Separate arguments are not one string.
	for _, st := range statementsIn("b.py", []byte(`log("SELECT", "FROM users")`+"\n")) {
		t.Errorf("two arguments joined into a statement: %+v", st)
	}
}
