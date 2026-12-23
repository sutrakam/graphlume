package parse

import (
	"context"
	"strings"
	"testing"
)

// A Swift file with a function-type attribute and an error is retried with
// the attribute blanked; one that has a hundred errors the mask cannot reach
// is not: the retry parses the whole file again for nothing (see
// maskRetryErrorLimit). From gotreesitter v0.59 the grammar reads the
// attribute itself, so the small file carries one error of its own to be
// retried at all.
func TestSwiftMaskRetryIsSkippedForAFileWithManyErrors(t *testing.T) {
	if raceEnabled {
		t.Skip("wall-clock sensitive: the race detector slows parsing past the allowance on small CI runners; CI runs this test without -race")
	}
	const attr = "typealias Handler = @escaping @Sendable (_ data: Int) -> Void\nfunc keep(_ h: @Sendable (_ d: Int) -> Void) {}\n"
	heavy := attr + strings.Repeat("let a = = 1\nfunc f() { if { } }\n", 200)

	var seen []maskRetry
	maskRetryObserver = func(m maskRetry) { seen = append(seen, m) }
	defer func() { maskRetryObserver = nil }()
	p := NewRegistry().ForLanguage("swift")

	parse := func(src string) {
		t.Helper()
		seen = nil
		if _, err := p.Parse(context.Background(), "a.swift", []byte(src)); err != nil {
			t.Fatal(err)
		}
	}

	parse(attr + "let a = = 1\n")
	if len(seen) != 1 {
		t.Fatalf("a small file with the attribute and one error was retried %d times, want once", len(seen))
	}

	saved := maskRetryErrorLimit["swift"]
	maskRetryErrorLimit["swift"] = 1 << 30
	parse(heavy)
	maskRetryErrorLimit["swift"] = saved
	if len(seen) != 1 || seen[0].PlainErrors < saved {
		t.Fatalf("the heavy file must reach the limit for this test to mean anything: %+v", seen)
	}

	parse(heavy)
	if len(seen) != 0 {
		t.Errorf("a file with %d errors was retried: %+v", seen[0].PlainErrors, seen)
	}
}
