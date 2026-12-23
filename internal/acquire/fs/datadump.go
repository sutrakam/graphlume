package fs

import (
	"bytes"
	"io"
	"os"
	"path"
	"strings"
)

// Data dumps (U-11). A database export or a CSV extract is data, not code.
// Read, it was refused as too large or parsed into syntax errors; either way
// it added nothing to the graph while its count read as a gap in coverage.
// The walk records such a file as skipped with reason data_dump, unless the
// repository sets index.include_data_dumps.

// dataDumpExts are the extensions a file over the size limit is called data
// for. JSON is not here: a large .json is as often configuration.
var dataDumpExts = map[string]bool{
	".sql": true, ".csv": true, ".tsv": true, ".jsonl": true, ".ndjson": true, ".dump": true,
}

func isDataExt(rel string) bool { return dataDumpExts[strings.ToLower(path.Ext(rel))] }

// dumpRowLines is how many row lines a SQL head must hold, with no schema
// statement, to be called data. A seed of a few rows stays indexed.
const dumpRowLines = 20

// sqlHeadIsData reports whether a .sql file's first binarySniffLen bytes are
// rows and no schema. rel is repo-relative and read through root. A file that
// cannot be read, or is not a regular file, is not called data.
func sqlHeadIsData(root *os.Root, rel string) bool {
	if strings.ToLower(path.Ext(rel)) != ".sql" {
		return false
	}
	f, err := openRegular(root, osRel(rel))
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, binarySniffLen)
	n, _ := io.ReadFull(f, buf)
	return headIsRows(buf[:n])
}

// headIsRows: at least dumpRowLines lines that start an INSERT, REPLACE or
// COPY, continue an INSERT's VALUES with "(", or sit inside a COPY ... FROM
// stdin block; and no line that starts CREATE or ALTER. A schema dump keeps
// its CREATE TABLE first, so it stays indexed: its tables are what the schema
// reports read.
func headIsRows(head []byte) bool {
	rows, inCopy := 0, false
	for _, raw := range bytes.Split(head, []byte("\n")) {
		l := strings.ToLower(strings.TrimSpace(string(raw)))
		switch {
		case inCopy:
			if l == `\.` {
				inCopy = false
			} else if l != "" {
				rows++
			}
		case strings.HasPrefix(l, "create ") || strings.HasPrefix(l, "alter "):
			return false
		case strings.HasPrefix(l, "copy ") && strings.Contains(l, "from stdin"):
			inCopy = true
			rows++
		case strings.HasPrefix(l, "insert ") || strings.HasPrefix(l, "replace into") || strings.HasPrefix(l, "copy "):
			rows++
		case rows > 0 && strings.HasPrefix(l, "("):
			rows++
		}
	}
	return rows >= dumpRowLines
}
