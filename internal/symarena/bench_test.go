package symarena

import (
	"strconv"
	"testing"
)

// The arena sits on the path every loaded symbol and reference takes, so the
// two costs that matter are a hit (a string already interned, the common case)
// and a hit under contention (views of one run are built in parallel).

func benchNames(n int) []string {
	names := make([]string, n)
	for i := range names {
		names[i] = "internal/pkg" + strconv.Itoa(i%64) + "/file" + strconv.Itoa(i) + ".go"
	}
	return names
}

func BenchmarkInternHit(b *testing.B) {
	a := newArena()
	names := benchNames(4096)
	for _, n := range names {
		a.Intern(n)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.Intern(names[i&4095])
	}
}

func BenchmarkInternMiss(b *testing.B) {
	names := benchNames(4096)
	b.ReportAllocs()
	b.ResetTimer()
	var a *Arena
	for i := 0; i < b.N; i++ {
		if i&4095 == 0 {
			a = newArena()
		}
		a.Intern(names[i&4095])
	}
}

func BenchmarkInternHitParallel(b *testing.B) {
	a := newArena()
	names := benchNames(4096)
	for _, n := range names {
		a.Intern(n)
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			a.Intern(names[i&4095])
			i++
		}
	})
}
