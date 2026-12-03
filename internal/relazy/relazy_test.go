package relazy

import (
	"regexp"
	"testing"
)

func TestCompiledOnFirstUseOnly(t *testing.T) {
	r := New(`a(b+)c`)
	if r.compiled() {
		t.Fatal("compiled at New")
	}
	if m := r.FindStringSubmatch("xabbbc"); len(m) != 2 || m[1] != "bbb" {
		t.Errorf("match %v", m)
	}
	if !r.compiled() {
		t.Error("not compiled after use")
	}
	if r.String() != `a(b+)c` {
		t.Errorf("String = %q", r.String())
	}
	var _ *regexp.Regexp = r.Re()
}

// TestEveryRegisteredPatternCompiles keeps the panic MustCompile gave at init:
// a bad pattern fails this test instead of the first call that uses it.
func TestEveryRegisteredPatternCompiles(t *testing.T) {
	_ = New(`ok`)
	if err := CompileAll(); err != nil {
		t.Fatal(err)
	}
}
