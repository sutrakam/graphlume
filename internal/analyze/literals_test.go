package analyze

import (
	"fmt"
	"strings"
	"testing"
)

func embeddedAt(path, src string) string {
	var out []string
	for _, st := range embeddedStatements(path, src) {
		out = append(out, fmt.Sprintf("%d %s %s", st.Line, st.Access, strings.Join(st.Tables, ",")))
	}
	return strings.Join(out, "\n")
}

// TestSQLInTheStringFormsOfOneLanguage: a query is read out of each string
// form its language has, on the line the string opens.
func TestSQLInTheStringFormsOfOneLanguage(t *testing.T) {
	for _, c := range []struct{ name, path, src, want string }{
		{"php quotes across lines", "src/Repo.php", `<?php
// It's the owner's list; don't touch.
$a = $db->query("
    SELECT id, name
    FROM invoices
    WHERE id = ?");
$b = 'UPDATE accounts
      SET label = \'x\'
      WHERE id = 1';
$c = "SELECT id FROM plans WHERE id = 1";
`, "3 READ invoices\n7 WRITE accounts\n10 READ plans"},
		{"php heredoc and nowdoc", "src/Repo.php", `<?php
$a = $db->query(<<<SQL
    SELECT id, name FROM invoices WHERE owner = 'it''s'
    SQL, [1]);
$b = <<<'EOT'
DELETE FROM sessions WHERE id = 1
EOT;
$c = "SELECT id FROM plans WHERE id = 1";
`, "2 READ invoices\n5 WRITE sessions\n8 READ plans"},
		{"ruby", "app/q.rb", `# don't
a = "SELECT id, name
     FROM invoices"
b = execute(<<~SQL.squish, 'x')
  INSERT INTO audits (id)
  VALUES (1)
SQL
c = %q{SELECT id, {x} FROM plans WHERE id = 1}
d = run(<<-A, <<-B)
  DELETE FROM one WHERE id = 1
  A
  DELETE FROM two WHERE id = 1
  B
e = 'SELECT id FROM last_one WHERE id = 1'
`, "2 READ invoices\n4 WRITE audits\n8 READ plans\n9 WRITE one\n9 WRITE two\n14 READ last_one"},
		{"rust", "src/q.rs", `const A: &'static str = r#"
    SELECT id, "name" FROM invoices WHERE id = 1
"#;
fn f<'a>(x: &'a str) -> char { q("UPDATE accounts \
    SET label = 1 WHERE id = 2"); '"' }
const B: &str = r"SELECT id FROM plans WHERE id = 1";
`, "1 READ invoices\n4 WRITE accounts\n6 READ plans"},
		{"c# verbatim", "src/Q.cs", `var dir = @"C:\";
var a = @"
  SELECT [Id], ""Name""
  FROM Invoices
  WHERE Id = @id";
var b = $@"UPDATE Accounts
  SET Label = 'x' WHERE Id = {id}";
var c = @"SELECT Id FROM Plans " + @"WHERE Id = 1";
`, "2 READ invoices\n6 WRITE accounts\n8 READ plans"},
		{"shell heredoc", "bin/purge.sh", `psql "$URL" <<'SQL'
DELETE FROM sessions WHERE expires < now()
SQL
echo "it's done"
`, "1 WRITE sessions"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := embeddedAt(c.path, c.src); got != c.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, c.want)
			}
		})
	}
}

// TestNoSQLFromTextBetweenStrings: an apostrophe in prose, a shift, an
// append, a modulo and a heredoc of plain text open no statement, and the
// forms of one language are not read in another.
func TestNoSQLFromTextBetweenStrings(t *testing.T) {
	for _, c := range []struct{ name, path, src string }{
		{"php comment apostrophes", "a.php", "<?php\n// don't\n// select a plan from the list where it isn't\n$x = 1;\n"},
		{"ruby append", "a.rb", "list <<ITEM\nselect id, name from invoices where id = 1\n"},
		{"ruby modulo", "a.rb", "n = total %(select + one)\nm = [a, b]\nfrom(x).where(id: 1)\n"},
		{"ruby text heredoc", "a.rb", "puts <<~TEXT\n  Select a plan from the list.\nTEXT\n"},
		{"php text across lines", "a.php", "<?php\n$x = 'Select a plan\nfrom the list';\n"},
		{"java has no line-spanning quotes", "A.java", "String a = \"SELECT id, name\nFROM invoices WHERE id = 1\";\n"},
		{"javascript @\"", "a.js", "x = @\"SELECT id, name\nFROM invoices WHERE id = 1\"\n"},
		{"unterminated", "a.php", "<?php\n$x = \"SELECT id, name\nFROM invoices WHERE id = 1\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := embeddedAt(c.path, c.src); got != "" {
				t.Errorf("read %q", got)
			}
		})
	}
}
