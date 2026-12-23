//go:build cgo_parser

package parse

import (
	"sync"
	"testing"
	"unsafe"

	pointer "github.com/mattn/go-pointer"
)

// TestGoPointerConcurrentSaveRestore holds the C runtime's pointer registry
// to two things: the build uses GraphLume's sharded registry (the go.mod
// replace is in effect), and the registry stays correct when many goroutines
// save, restore and release handles at once. Run it with -race.
func TestGoPointerConcurrentSaveRestore(t *testing.T) {
	if pointer.ShardCount != 64 {
		t.Fatalf("ShardCount = %d, want 64", pointer.ShardCount)
	}
	if pointer.Save(nil) != nil {
		t.Fatal("Save(nil) must return nil")
	}
	if pointer.Restore(nil) != nil {
		t.Fatal("Restore(nil) must return nil")
	}
	pointer.Unref(nil) // must not panic

	const goroutines, perG = 16, 500
	type box struct{ g, i int }
	var wg sync.WaitGroup
	for g := range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			handles := make([]unsafe.Pointer, perG)
			for i := range perG {
				handles[i] = pointer.Save(&box{g, i})
			}
			for i, h := range handles {
				v, ok := pointer.Restore(h).(*box)
				if !ok || v.g != g || v.i != i {
					t.Errorf("Restore(handle %d of goroutine %d) = %v, want {%d %d}", i, g, v, g, i)
					return
				}
			}
			for _, h := range handles {
				pointer.Unref(h)
			}
		}()
	}
	wg.Wait()

	// A released handle no longer restores. malloc may hand the same address
	// to a later Save, so this is checked before any further Save.
	h := pointer.Save("kept")
	if got := pointer.Restore(h); got != "kept" {
		t.Fatalf("Restore = %v, want kept", got)
	}
	pointer.Unref(h)
	if got := pointer.Restore(h); got != nil {
		t.Fatalf("Restore after Unref = %v, want nil", got)
	}
}
