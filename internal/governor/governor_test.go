package governor

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSlotsBoundConcurrency(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	a, err := Acquire(ctx, dir, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Acquire(ctx, dir, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(ctx, dir, 2, 50*time.Millisecond); !errors.Is(err, ErrNoSlot) {
		t.Fatalf("third acquire: %v, want ErrNoSlot", err)
	}
	a.Release()
	c, err := Acquire(ctx, dir, 2, time.Second)
	if err != nil {
		t.Fatalf("after a release: %v", err)
	}
	b.Release()
	c.Release()
}

func TestZeroSlotsIsUnbounded(t *testing.T) {
	s, err := Acquire(context.Background(), t.TempDir(), 0, 0)
	if err != nil || s == nil {
		t.Fatalf("%v %v", s, err)
	}
	s.Release()
}
