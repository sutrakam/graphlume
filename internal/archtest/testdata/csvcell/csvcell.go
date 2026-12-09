// Package csvcell plants CSV writes of cells that are not neutralised.
package csvcell

import (
	"encoding/csv"
	"io"

	safe "github.com/satyendrakumarsingh/graphlume/internal/csvcell"
)

const header = "name"

func planted(w io.Writer, name string, rows [][]string) {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{name, "n"}) // want
	row := []string{safe.Safe(name)}
	_ = cw.Write(row)                             // want
	_ = cw.Write([]string{"=SUM(A1)"})            // want
	_ = cw.WriteAll(rows)                         // want
	_ = cw.Write([]string{safe.Safe(name) + "x"}) // want
}

func clean(w io.Writer, name string) {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{header, "kind"})
	_ = cw.Write([]string{safe.Safe(name), "n"})
	_ = cw.Write(safe.Row(name, "n"))
	cw.Flush()
}
