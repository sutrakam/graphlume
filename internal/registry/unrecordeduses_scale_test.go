package registry

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// useShapes are files built so that a scan which looks back, or ahead, from
// every occurrence costs the square of the file's size. Each is about size
// bytes and holds the name Dist all through.
var useShapes = []struct {
	why, kind, lang string
	text            func(size int) string
}{
	{"selectors under a long import list", "field", "go", func(size int) string {
		return "package p\nimport (\n" + strings.Repeat("\t\"x/pkg\"\n", size/18) + ")\nfunc f() {\n" +
			strings.Repeat("\t_ = c.Dist\n", size/24) + "}\n"
	}},
	{"no function to end the head", "field", "go", func(size int) string {
		return "package p\n" + strings.Repeat("var _ = c.Dist\n", size/15)
	}},
	{"backticks and none closed", "field", "typescript", func(size int) string {
		return strings.Repeat("Dist \\`", size/7)
	}},
	{"escaped quotes on one line", "field", "typescript", func(size int) string {
		return "x = \"" + strings.Repeat("Dist \\\"", size/7)
	}},
	{"escaped apostrophes on one line", "field", "typescript", func(size int) string {
		return "x = '" + strings.Repeat("Dist \\'", size/7)
	}},
	{"short strings on one line", "field", "typescript", func(size int) string {
		return strings.Repeat("a('b',Dist);", size/12)
	}},
	{"interpolations in one string", "field", "typescript", func(size int) string {
		return "x = `" + strings.Repeat("${o.Dist}\n", size/10) + "`"
	}},
	{"text of one string", "field", "typescript", func(size int) string {
		return "x = `" + strings.Repeat("Dist\n", size/5) + "`"
	}},
	{"a template in one Go string", "field", "go", func(size int) string {
		return "package p\nvar x = `" + strings.Repeat("{{.Dist}}\n", size/10) + "`"
	}},
	{"one line of Go", "constant", "go", func(size int) string {
		return "package p\nvar x = []int{" + strings.Repeat("Dist, ", size/6) + "}"
	}},
	{"a receiver that is not closed", "constant", "go", func(size int) string {
		return "package p\nfunc (" + strings.Repeat("Dist, ", size/6)
	}},
}

// The check has part of a second for every file that holds the name, so its
// cost has to grow with a file's size and not with the square of it: eight
// times the text is at most some eight times the work. A ratio is compared,
// and the best of several, so that a busy machine does not fail it.
func TestTheUseScanIsLinearInTheFile(t *testing.T) {
	const small, large = 1 << 17, 1 << 20
	for _, s := range useShapes {
		t.Run(s.why, func(t *testing.T) {
			took := func(size int) time.Duration {
				text := s.text(size)
				start := time.Now()
				if _, _, err := unrecordedLines(context.Background(), text, "Dist", s.kind, s.lang, "f", nil, nil, false); err != nil {
					t.Fatal(err)
				}
				return time.Since(start)
			}
			a, b := time.Hour, time.Hour
			for range 5 {
				a, b = min(a, took(small)), min(b, took(large))
				if b < 24*a {
					t.Logf("%v for 128 KB, %v for 1 MB", a, b)
					return
				}
			}
			t.Errorf("1 MB took %v and 128 KB %v: %.0f times as long for 8 times the text", b, a, float64(b)/float64(a))
		})
	}
}

// expiring is a context whose time is up after it was asked a few times.
type expiring struct {
	context.Context
	left int
}

func (e *expiring) Err() error {
	if e.left--; e.left < 0 {
		return context.DeadlineExceeded
	}
	return nil
}

// A scan stopped by its deadline is an error, never a shorter list: the caller
// says the name was not checked. It is noticed inside a file and inside one
// long string, not only between files.
func TestTheUseScanStopsAtItsDeadline(t *testing.T) {
	shapes := append(useShapes[:len(useShapes):len(useShapes)], struct {
		why, kind, lang string
		text            func(size int) string
	}{"one string with the name once", "field", "typescript", func(size int) string {
		return "x = `" + strings.Repeat("a ", size/2) + "`; Dist"
	}})
	for _, s := range shapes {
		t.Run(s.why, func(t *testing.T) {
			lines, _, err := unrecordedLines(&expiring{context.Background(), 2}, s.text(1<<20), "Dist", s.kind, s.lang, "f", nil, nil, false)
			if !errors.Is(err, context.DeadlineExceeded) || lines != nil {
				t.Errorf("err = %v with %d lines, want the deadline's error and none", err, len(lines))
			}
		})
	}
}
