package parse

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// parseSQL is every symbol of a script as `kind name start-end`.
func parseSQL(t *testing.T, src string) []string {
	t.Helper()
	res := &Result{ErrorNodes: 1}
	addTransactSQL(res, []byte(src))
	var got []string
	for _, s := range res.Symbols {
		got = append(got, fmt.Sprintf("%s %s %d-%d", s.Kind, s.Name, s.Range.Start.Line, s.Range.End.Line))
	}
	return got
}

func TestStandardSQLDefinitionsAreReadFromTheText(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		src  string
		want []string
	}{
		"postgres": {`CREATE TABLE t (a INT[], CHECK (a <@ ARRAY[1]));
CREATE FUNCTION app.done(req UUID) RETURNS boolean LANGUAGE sql AS $$
    SELECT 'it''s; ' || x; -- don't
CREATE FUNCTION inner_text() ...;
$$;
CREATE OR REPLACE FUNCTION "Guard"() RETURNS trigger AS $body$
BEGIN RETURN $$x$$; END $body$ LANGUAGE plpgsql;
CREATE CONSTRAINT TRIGGER trg_a AFTER INSERT ON t
    FOR EACH ROW EXECUTE FUNCTION "Guard"();
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS ix_a ON t (a) WHERE a IS NOT NULL;
CREATE INDEX ON t (a);
CREATE MATERIALIZED VIEW IF NOT EXISTS app.v AS SELECT 1;
-- CREATE VIEW commented AS SELECT 1;
/*
CREATE VIEW blocked AS SELECT 1;
*/`, []string{"function done 2-5", "function Guard 6-7", "function trg_a 8-9", "variable ix_a 10-10", "class v 12-12"}},
		"overloads": {"CREATE FUNCTION f(a INT) RETURNS INT AS $$ SELECT 1 $$;\nCREATE FUNCTION f(a TEXT) RETURNS INT AS $$ SELECT 1 $$;",
			[]string{"function f 1-1", "function f 2-2"}},
		"mysql": {"DELIMITER $$\nCREATE DEFINER=`root`@`%` PROCEDURE `add_one`(IN a INT)\nBEGIN\n  SELECT a;\n  SELECT 2;\nEND $$\nDELIMITER ;\nCREATE VIEW v AS SELECT 1;",
			[]string{"function add_one 2-6", "class v 8-8"}},
		"no semicolon": {"CREATE VIEW v AS SELECT 1\nCREATE VIEW w AS SELECT 2", []string{"class v 1-1", "class w 2-2"}},
	} {
		if got := parseSQL(t, tc.src); !slices.Equal(got, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", name, got, tc.want)
		}
	}
}

// TestSQLReadFromTextRepeatsNothing: what the grammar did read stays one symbol.
func TestSQLReadFromTextRepeatsNothing(t *testing.T) {
	t.Parallel()
	src := "CREATE VIEW a AS SELECT 1;\nCREATE FUNCTION f() RETURNS INT LANGUAGE sql AS $$ SELECT 1 $$;\n" +
		"CREATE TABLE t (a VARCHAR(10)[] NOT NULL DEFAULT '{}', CHECK (a <@ ARRAY['X']::VARCHAR[]));\nCREATE INDEX ix ON t (a);\nCREATE VIEW b AS SELECT 1;\n"
	res, err := NewRegistry().ForLanguage("sql").Parse(context.Background(), "m.sql", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, s := range res.Symbols {
		count[s.Name]++
	}
	for _, name := range []string{"a", "f", "ix", "b"} {
		if count[name] != 1 {
			t.Errorf("%s has %d symbols, want 1: %v", name, count[name], count)
		}
	}
}

func TestAHostileSQLScriptIsReadInTime(t *testing.T) {
	t.Parallel()
	var tags bytes.Buffer
	for i := range 100_000 {
		fmt.Fprintf(&tags, "$a%d$ ", i)
	}
	for name, src := range map[string]string{
		"dollar tags": tags.String(),
		"creates":     strings.Repeat("CREATE FUNCTION f\n", 60_000),
		"begins":      strings.Repeat("CREATE FUNCTION f BEGIN\n", 40_000),
	} {
		start := time.Now()
		addTransactSQL(&Result{ErrorNodes: 1}, []byte(src))
		if d := time.Since(start); d > 20*time.Second {
			t.Errorf("%s: %s", name, d)
		}
	}
}
