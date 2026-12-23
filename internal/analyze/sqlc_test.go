package analyze

import (
	"strings"
	"testing"
)

// TestSqlcQueryFilesAreRead pins a coverage claim rather than adding one: a
// sqlc query file is plain SQL with `-- name:` comments, and the .sql path
// already strips the comments and reads every statement.
func TestSqlcQueryFilesAreRead(t *testing.T) {
	src := `-- name: GetAuthor :one
SELECT * FROM authors
WHERE id = $1 LIMIT 1;

-- name: CreateAuthor :one
INSERT INTO authors (name, bio) VALUES ($1, $2)
RETURNING *;

-- name: DeleteAuthor :exec
DELETE FROM authors WHERE id = $1;
`
	got := locatedSummary("db/query/authors.sql", src)
	want := []string{
		"2 SELECT READ authors true ",
		"6 INSERT WRITE authors true ",
		"10 DELETE WRITE authors true ",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	// The same text in documentation is prose, not queries.
	if got := statementsIn("docs/queries.md", []byte(src)); len(got) != 0 {
		t.Errorf("SQL in a Markdown file was read: %+v", got)
	}
}
