package context

import "testing"

func TestShortlistScalesWithCorpus(t *testing.T) {
	if got := shortlistSize(5000, 10); got != 200 {
		t.Fatalf("5k symbols: %d, want 200", got)
	}
	if got := shortlistSize(300000, 10); got != 1000 {
		t.Fatalf("300k symbols: %d, want 1000", got)
	}
	if got := shortlistSize(10_000_000, 10); got != 1000 {
		t.Fatalf("cap: %d", got)
	}
}

func TestShortlistAtLeastEightK(t *testing.T) {
	if got := shortlistSize(5000, 50); got != 400 {
		t.Fatalf("k=50: %d, want 400", got)
	}
	if got := shortlistSize(5000, 500); got != 1000 {
		t.Fatalf("k=500 clamps to 1000: %d", got)
	}
}

func TestShortlistDeterministic(t *testing.T) {
	for i := 0; i < 5; i++ {
		if a, b := shortlistSize(123456, 20), shortlistSize(123456, 20); a != b {
			t.Fatal("not deterministic")
		}
	}
}
