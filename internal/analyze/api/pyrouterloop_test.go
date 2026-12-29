package api

import (
	"slices"
	"testing"
)

// The list a loop mounts is often closed on a line of its own, at column 0
// for a loop at the top of the file.
func TestPyRouterLoopsClosedAtColumnZero(t *testing.T) {
	for _, b := range []string{"()", "[]"} {
		lines := []string{
			"for r in " + b[:1],
			"    users.router,",
			"    orders.router,",
			b[1:] + ":",
			"    app.include_router(r)",
		}
		got, ok := pyRouterLoops(lines).itemsAt("r", 4)
		if want := []string{"users.router", "orders.router"}; !ok || !slices.Equal(got, want) {
			t.Errorf("%s: items = %v, %v; want %v", b, got, ok, want)
		}
	}
}
