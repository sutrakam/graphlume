package registry

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// GraphQueryResult holds the tabular output of a read-only declarative query.
type GraphQueryResult struct {
	Columns   []string `json:"columns"`
	Rows      [][]any  `json:"rows"`
	TotalRows int      `json:"total_rows"`
	Truncated bool     `json:"truncated"`
}

// QueryGraph executes a guarded read-only SELECT query against the SQLite index database.
//
// Two guards apply. checkReadOnlySQL reads the query as SQL tokens, skipping
// string literals, quoted identifiers and comments, and accepts one SELECT or
// WITH statement that names no write or admin keyword, no pragma_* function
// and none of forbiddenSQLNames. The statement then runs on a connection with
// query_only on, so a write the parser did not foresee still fails inside
// SQLite: a writable store's reader pool is otherwise able to write. The same
// connection carries queryLimits for the query's duration, so no value it
// builds can grow past queryMaxValueBytes, and the rows it returns are
// bounded by queryMaxResultBytes.
func (r *Registry) QueryGraph(ctx context.Context, query string, maxRows int) (*GraphQueryResult, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("registry: database is not open")
	}

	q := strings.TrimSpace(query)
	if q == "" {
		return nil, errors.New("query: empty query string")
	}
	if err := checkReadOnlySQL(q); err != nil {
		return nil, err
	}
	return r.runReadOnlyQuery(ctx, q, maxRows)
}

// forbiddenSQLWords are keywords that start or form a write or admin
// statement. They are matched as whole bare words, never inside a literal.
var forbiddenSQLWords = map[string]bool{
	"INSERT": true, "UPDATE": true, "DELETE": true, "DROP": true, "ALTER": true,
	"ATTACH": true, "DETACH": true, "CREATE": true, "REPLACE": true,
	"TRUNCATE": true, "PRAGMA": true, "VACUUM": true, "REINDEX": true,
	"ANALYZE": true, "SAVEPOINT": true, "RELEASE": true, "BEGIN": true,
	"COMMIT": true, "ROLLBACK": true,
}

// forbiddenSQLNames are functions and tables a query may not name, quoted or
// not. randomblob and zeroblob build a value of any size from one number, in
// one operation the query's timeout cannot interrupt. sqlite_dbpage and
// dbstat read the database's raw pages, free pages included, where text the
// index deleted or redacted can remain until the page is reused.
var forbiddenSQLNames = map[string]bool{
	"RANDOMBLOB": true, "ZEROBLOB": true, "SQLITE_DBPAGE": true, "DBSTAT": true,
}

// Bounds on a query the query tool runs. queryMaxValueBytes is above the
// largest file text the index stores (config.HardMaxFileBytes, 8 MiB), since
// SQLite applies the limit to every row it reads as well as to every value it
// builds; queryMaxColumns is well above the widest table's column count;
// queryMaxResultBytes bounds the text of the rows returned together.
const (
	queryMaxValueBytes  = 9 << 20
	queryMaxColumns     = 128
	queryMaxResultBytes = 16 << 20
)

var queryLimits = store.QueryLimits{ValueBytes: queryMaxValueBytes, Columns: queryMaxColumns}

// sqlWord is a bare or quoted identifier in a query, with the character that
// follows it (after whitespace and comments), which tells a function call
// such as replace(...) from the REPLACE statement.
type sqlWord struct {
	text   string
	quoted bool
	next   byte
}

// checkReadOnlySQL accepts a query that is one SELECT or WITH statement,
// optionally followed by semicolons, with no write or admin keyword, no
// pragma_* table-valued function, no load_extension call, none of
// forbiddenSQLNames and no bind parameter.
func checkReadOnlySQL(q string) error {
	words, extra, err := scanSQL(q)
	if err != nil {
		return err
	}
	if extra {
		return errors.New("query: multi-statement queries containing ';' are not permitted")
	}
	if len(words) == 0 || words[0].quoted {
		return errors.New("query: only read-only SELECT and WITH queries are permitted")
	}
	if first := strings.ToUpper(words[0].text); first != "SELECT" && first != "WITH" {
		return errors.New("query: only read-only SELECT and WITH queries are permitted")
	}
	for _, w := range words {
		upper := strings.ToUpper(w.text)
		if strings.HasPrefix(upper, "PRAGMA_") || upper == "LOAD_EXTENSION" || forbiddenSQLNames[upper] {
			return fmt.Errorf("query: forbidden function %q in read-only query", w.text)
		}
		if w.quoted || !forbiddenSQLWords[upper] {
			continue
		}
		// replace(x, y, z) is the string function, not REPLACE INTO.
		if upper == "REPLACE" && w.next == '(' {
			continue
		}
		return fmt.Errorf("query: forbidden keyword %q in read-only query", upper)
	}
	return nil
}

// scanSQL splits q into identifier words, skipping string and blob literals,
// numbers, operators and comments. extra reports a ';' followed by anything
// other than more semicolons, whitespace or comments.
func scanSQL(q string) (words []sqlWord, extra bool, err error) {
	sawSemi := false
	i := 0
	// skipTrivia moves past whitespace and comments and returns the index of
	// the next significant byte.
	skipTrivia := func(j int) int {
		for j < len(q) {
			switch {
			case q[j] == ' ' || q[j] == '\t' || q[j] == '\n' || q[j] == '\r' || q[j] == '\f' || q[j] == '\v':
				j++
			case strings.HasPrefix(q[j:], "--"):
				nl := strings.IndexByte(q[j:], '\n')
				if nl < 0 {
					return len(q)
				}
				j += nl + 1
			case strings.HasPrefix(q[j:], "/*"):
				end := strings.Index(q[j+2:], "*/")
				if end < 0 {
					return len(q)
				}
				j += 2 + end + 2
			default:
				return j
			}
		}
		return j
	}
	nextByte := func(j int) byte {
		j = skipTrivia(j)
		if j < len(q) {
			return q[j]
		}
		return 0
	}
	for {
		i = skipTrivia(i)
		if i >= len(q) {
			return words, extra, nil
		}
		c := q[i]
		if sawSemi && c != ';' {
			extra = true
		}
		switch {
		case c == ';':
			sawSemi = true
			i++
		case c == '\'':
			end, ok := closeQuote(q, i, '\'')
			if !ok {
				return nil, false, errors.New("query: unterminated string literal")
			}
			i = end
		case c == '"' || c == '`' || c == '[':
			closer := c
			if c == '[' {
				closer = ']'
			}
			end, ok := closeQuote(q, i, closer)
			if !ok {
				return nil, false, errors.New("query: unterminated quoted identifier")
			}
			text := q[i+1 : end-1]
			if closer != ']' {
				text = strings.ReplaceAll(text, string([]byte{closer, closer}), string(closer))
			}
			words = append(words, sqlWord{text: text, quoted: true, next: nextByte(end)})
			i = end
		case c == '?' || c == ':' || c == '@' || c == '#' || c == '$':
			// A bind parameter. SQLite reads `$a(...)`, `@a(...)`, `:a::b`
			// and `#a(...)` as one token up to a space or `)`, quotes and
			// semicolons included, so text this scanner would read as a
			// literal can be a second statement to SQLite. QueryGraph binds
			// no arguments, so no query with a parameter can run anyway.
			return nil, false, errors.New("query: bind parameters ($name, :name, @name, #name, ?) are not supported")
		case isSQLWordStart(c):
			j := i + 1
			for j < len(q) && isSQLWordPart(q[j]) {
				j++
			}
			// x'..' and X'..' are blob literals, not the word x.
			if j == i+1 && (c == 'x' || c == 'X') && j < len(q) && q[j] == '\'' {
				end, ok := closeQuote(q, j, '\'')
				if !ok {
					return nil, false, errors.New("query: unterminated blob literal")
				}
				i = end
				continue
			}
			words = append(words, sqlWord{text: q[i:j], next: nextByte(j)})
			i = j
		case c >= '0' && c <= '9':
			j := i + 1
			for j < len(q) && (isSQLWordPart(q[j]) || q[j] == '.') {
				j++
			}
			i = j
		default:
			i++
		}
	}
}

// closeQuote returns the index just past the quote that closes the one at
// q[open], treating a doubled closer as an escaped one.
func closeQuote(q string, open int, closer byte) (int, bool) {
	for j := open + 1; j < len(q); j++ {
		if q[j] != closer {
			continue
		}
		if closer != ']' && j+1 < len(q) && q[j+1] == closer {
			j++
			continue
		}
		return j + 1, true
	}
	return 0, false
}

func isSQLWordStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

// isSQLWordPart: `$` continues an identifier, as in SQLite, but does not
// start one; a leading `$` is a bind parameter.
func isSQLWordPart(c byte) bool {
	return isSQLWordStart(c) || c == '$' || (c >= '0' && c <= '9')
}

// runReadOnlyQuery runs q on one connection with query_only on and puts the
// setting back before the connection returns to the pool. If it cannot be put
// back, the connection is discarded rather than left read-only for a writer.
func (r *Registry) runReadOnlyQuery(ctx context.Context, q string, maxRows int) (res *GraphQueryResult, err error) {
	if maxRows <= 0 {
		maxRows = 50
	}
	if maxRows > 200 {
		maxRows = 200
	}

	conn, err := r.db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, "PRAGMA query_only = ON"); err != nil {
		return nil, fmt.Errorf("query: set query_only: %w", err)
	}
	defer func() {
		// The caller's context may be done; the reset must still run.
		if _, rerr := conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA query_only = OFF"); rerr != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}()
	restore, err := store.LimitConn(conn, queryLimits)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer func() {
		if rerr := restore(); rerr != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}()

	queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	rows, err := conn.QueryContext(queryCtx, q)
	if err != nil {
		return nil, queryError(err)
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("query columns: %w", err)
	}

	res = &GraphQueryResult{
		Columns: cols,
		Rows:    make([][]any, 0, maxRows),
	}

	rowCount, size := 0, 0
	for rows.Next() {
		if rowCount >= maxRows {
			res.Truncated = true
			break
		}
		rawValues := make([]any, len(cols))
		scanArgs := make([]any, len(cols))
		for i := range rawValues {
			scanArgs[i] = &rawValues[i]
		}
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, fmt.Errorf("scan row: %w", queryError(err))
		}

		cleanRow := make([]any, len(cols))
		for i, v := range rawValues {
			switch val := v.(type) {
			case []byte:
				cleanRow[i] = string(val)
			case nil:
				cleanRow[i] = nil
			case sql.NullString:
				if val.Valid {
					cleanRow[i] = val.String
				} else {
					cleanRow[i] = nil
				}
			default:
				cleanRow[i] = val
			}
			if s, ok := cleanRow[i].(string); ok {
				size += len(s)
			}
		}
		if size > queryMaxResultBytes {
			return nil, fmt.Errorf("query: the result is larger than %d MiB; select fewer rows or shorter columns (substr, length)", queryMaxResultBytes>>20)
		}
		res.Rows = append(res.Rows, cleanRow)
		rowCount++
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate rows: %w", queryError(err))
	}

	res.TotalRows = len(res.Rows)
	return res, nil
}

// queryError names the limit a query ran into, so the caller can narrow it.
func queryError(err error) error {
	if store.IsTooBig(err) {
		return fmt.Errorf("query: a value or row is larger than the %d MiB a query may build or read: %w", queryMaxValueBytes>>20, err)
	}
	return fmt.Errorf("query: %w", err)
}
