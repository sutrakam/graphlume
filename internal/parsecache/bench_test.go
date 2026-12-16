package parsecache

import (
	"strconv"
	"testing"

	"github.com/sutrakam/graphlume/internal/parse"
)

// A warm index reads one cached result per unchanged file, and a cold one
// writes one per file: Get on a hit and PutAll are the two hot paths.

func BenchmarkGetHit(b *testing.B) {
	c, err := OpenIdentity(b.TempDir(), testID)
	if err != nil {
		b.Fatal(err)
	}
	const n = 256
	blobs := make([][32]byte, n)
	for i := range blobs {
		blobs[i] = blobOf("package x\nfunc Run" + strconv.Itoa(i) + "() {}\n")
		if err := c.Put(blobs[i], sampleResult("Run"+strconv.Itoa(i))); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := c.Get(blobs[i%n]); !ok {
			b.Fatal("miss on a stored blob")
		}
	}
}

func BenchmarkGetMiss(b *testing.B) {
	c, err := OpenIdentity(b.TempDir(), testID)
	if err != nil {
		b.Fatal(err)
	}
	if err := c.Put(blobOf("seed"), sampleResult("Seed")); err != nil {
		b.Fatal(err)
	}
	absent := blobOf("never stored")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := c.Get(absent); ok {
			b.Fatal("hit on an absent blob")
		}
	}
}

func BenchmarkPutAll(b *testing.B) {
	const n = 64
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		c, err := OpenIdentity(b.TempDir(), testID)
		if err != nil {
			b.Fatal(err)
		}
		results := benchBatch(n, i)
		b.StartTimer()
		if err := c.PutAll(results); err != nil {
			b.Fatal(err)
		}
	}
}

func benchBatch(n, round int) map[[32]byte]*parse.Result {
	out := make(map[[32]byte]*parse.Result, n)
	for j := 0; j < n; j++ {
		name := "Run" + strconv.Itoa(round) + "_" + strconv.Itoa(j)
		out[blobOf("package x\nfunc "+name+"() {}\n")] = sampleResult(name)
	}
	return out
}
