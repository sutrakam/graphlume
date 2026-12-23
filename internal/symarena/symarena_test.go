package symarena

import (
	"strconv"
	"strings"
	"sync"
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

// TestConcurrentInternKeepsOneCopy: many goroutines interning the same strings
// end with one copy of each and the right count, whichever shard each is in.
func TestConcurrentInternKeepsOneCopy(t *testing.T) {
	a := newArena()
	const workers, n = 8, 500
	got := make([][]string, workers)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			got[w] = make([]string, n)
			for i := 0; i < n; i++ {
				got[w][i] = a.Intern("sym/" + strconv.Itoa(i))
			}
		}(w)
	}
	wg.Wait()
	if a.Len() != n {
		t.Fatalf("Len = %d, want %d", a.Len(), n)
	}
	for w := 1; w < workers; w++ {
		for i := 0; i < n; i++ {
			if unsafe.StringData(got[w][i]) != unsafe.StringData(got[0][i]) {
				t.Fatalf("worker %d holds another copy of string %d", w, i)
			}
		}
	}
}
