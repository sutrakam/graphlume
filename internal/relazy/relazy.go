// Package relazy is a regexp.Regexp compiled on first use.
//
// A package-level regexp.MustCompile runs at program start, in every
// process, including `graphlume hook pre-tool`, which Claude Code starts on
// every tool call and which uses none of them. relazy.New records the
// pattern; the first method call compiles it. CompileAll compiles every
// pattern registered so far, which tests call to keep MustCompile's guarantee
// that a bad pattern cannot ship.
package relazy

import (
	"fmt"
	"regexp"
	"sync"
)

// Regexp is a lazily compiled regular expression.
type Regexp struct {
	expr string
	once sync.Once
	re   *regexp.Regexp
}

var (
	allMu sync.Mutex
	all   []*Regexp
)

// New records expr; it is compiled on first use and panics then if invalid.
func New(expr string) *Regexp {
	r := &Regexp{expr: expr}
	allMu.Lock()
	all = append(all, r)
	allMu.Unlock()
	return r
}

// CompileAll compiles every Regexp made so far and reports the first invalid one.
func CompileAll() error {
	allMu.Lock()
	list := append([]*Regexp(nil), all...)
	allMu.Unlock()
	for _, r := range list {
		if _, err := regexp.Compile(r.expr); err != nil {
			return fmt.Errorf("relazy: %q: %w", r.expr, err)
		}
	}
	return nil
}

// Re is the compiled regexp, for code that needs a *regexp.Regexp.
func (r *Regexp) Re() *regexp.Regexp {
	r.once.Do(func() { r.re = regexp.MustCompile(r.expr) })
	return r.re
}

func (r *Regexp) compiled() bool { return r.re != nil }

func (r *Regexp) String() string                          { return r.expr }
func (r *Regexp) Match(b []byte) bool                      { return r.Re().Match(b) }
func (r *Regexp) MatchString(s string) bool                { return r.Re().MatchString(s) }
func (r *Regexp) Find(b []byte) []byte                     { return r.Re().Find(b) }
func (r *Regexp) FindIndex(b []byte) []int                 { return r.Re().FindIndex(b) }
func (r *Regexp) FindString(s string) string               { return r.Re().FindString(s) }
func (r *Regexp) FindStringIndex(s string) []int           { return r.Re().FindStringIndex(s) }
func (r *Regexp) FindSubmatch(b []byte) [][]byte           { return r.Re().FindSubmatch(b) }
func (r *Regexp) FindSubmatchIndex(b []byte) []int         { return r.Re().FindSubmatchIndex(b) }
func (r *Regexp) FindStringSubmatch(s string) []string     { return r.Re().FindStringSubmatch(s) }
func (r *Regexp) FindStringSubmatchIndex(s string) []int   { return r.Re().FindStringSubmatchIndex(s) }
func (r *Regexp) FindAll(b []byte, n int) [][]byte         { return r.Re().FindAll(b, n) }
func (r *Regexp) FindAllIndex(b []byte, n int) [][]int     { return r.Re().FindAllIndex(b, n) }
func (r *Regexp) FindAllString(s string, n int) []string   { return r.Re().FindAllString(s, n) }
func (r *Regexp) FindAllStringIndex(s string, n int) [][]int {
	return r.Re().FindAllStringIndex(s, n)
}
func (r *Regexp) FindAllSubmatch(b []byte, n int) [][][]byte { return r.Re().FindAllSubmatch(b, n) }
func (r *Regexp) FindAllSubmatchIndex(b []byte, n int) [][]int {
	return r.Re().FindAllSubmatchIndex(b, n)
}
func (r *Regexp) FindAllStringSubmatch(s string, n int) [][]string {
	return r.Re().FindAllStringSubmatch(s, n)
}
func (r *Regexp) FindAllStringSubmatchIndex(s string, n int) [][]int {
	return r.Re().FindAllStringSubmatchIndex(s, n)
}
func (r *Regexp) ReplaceAll(src, repl []byte) []byte { return r.Re().ReplaceAll(src, repl) }
func (r *Regexp) ReplaceAllString(src, repl string) string {
	return r.Re().ReplaceAllString(src, repl)
}
func (r *Regexp) ReplaceAllLiteralString(src, repl string) string {
	return r.Re().ReplaceAllLiteralString(src, repl)
}
func (r *Regexp) ReplaceAllStringFunc(src string, f func(string) string) string {
	return r.Re().ReplaceAllStringFunc(src, f)
}
func (r *Regexp) Split(s string, n int) []string { return r.Re().Split(s, n) }
func (r *Regexp) SubexpNames() []string          { return r.Re().SubexpNames() }
func (r *Regexp) SubexpIndex(name string) int    { return r.Re().SubexpIndex(name) }
func (r *Regexp) NumSubexp() int                 { return r.Re().NumSubexp() }
