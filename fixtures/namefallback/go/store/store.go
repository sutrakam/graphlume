package store

import "strings"

// Close is the package-level function a method of the same name calls.
func Close() error { return nil } // def go.Close

type DB struct{} // def go.DB

func (d *DB) Close() error { // def go.DB.Close
	return Close() // cap Close -> go.DB.Close; bind Close -> go.Close
}

type Writer struct{} // def go.Writer

// The only WriteString in the module.
func (w *Writer) WriteString(s string) {} // def go.Writer.WriteString

type Pool struct{} // def go.Pool

func (p *Pool) Reset() {} // def go.Pool.Reset

func Render(parts []string) string {
	var b strings.Builder
	b.WriteString("x")           // cap WriteString -> go.Writer.WriteString
	new(strings.Builder).Reset() // cap Reset -> go.Pool.Reset
	return b.String()
}
