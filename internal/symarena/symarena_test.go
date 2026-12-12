package symarena

import (
	"strings"
	"testing"
	"unsafe"
)

func TestInternReturnsOneCopy(t *testing.T) {
	a := ForRun(7)
	x := a.Intern(strings.Repeat("ab", 3))
	y := a.Intern(strings.Repeat("ab", 3))
	if unsafe.StringData(x) != unsafe.StringData(y) {
		t.Fatal("two copies of one string")
	}
	if ForRun(7) != a {
		t.Fatal("one run has two arenas")
	}
	var nilArena *Arena
	if got := nilArena.Intern("x"); got != "x" {
		t.Fatalf("nil arena Intern = %q", got)
	}
}

func TestNewRunGetsNewArena(t *testing.T) {
	a := ForRun(100)
	b := ForRun(101)
	if a == b {
		t.Fatal("two runs share an arena")
	}
	ForRun(102)
	if ForRun(100) == a {
		t.Fatal("an arena two runs old is still kept")
	}
}
