package api

import "testing"

// A function written on one line has no closing line of its own. Its scan
// ends where the next function starts: read on, it took that function's
// mounts, and a file of such functions was read to its end once for each.
func TestGoLocalMountsStopsAtTheNextFunction(t *testing.T) {
	lines := []string{
		"func a(x int) int { return x }",
		"func b(r chi.Router) {",
		"\tsub := chi.NewRouter()",
		"\tr.Mount(\"/x\", sub)",
		"}",
	}
	if got := goLocalMounts(lines, 0); len(got) != 0 {
		t.Errorf("mounts of a = %v, want none: they are b's", got)
	}
	if got := goLocalMounts(lines, 1); len(got) != 1 {
		t.Errorf("mounts of b = %v, want one", got)
	}
}
