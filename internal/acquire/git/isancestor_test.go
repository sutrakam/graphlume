package git

import (
	"context"
	"testing"
)

func TestIsAncestor(t *testing.T) {
	f := newFixture(t)
	f.write("a.txt", "1")
	a := f.commit("a")
	f.write("a.txt", "2")
	b := f.commit("b")
	r := f.open()
	ctx := context.Background()
	if ok, err := r.IsAncestor(ctx, a.String(), b.String()); err != nil || !ok {
		t.Errorf("a is an ancestor of b: %v %v", ok, err)
	}
	if ok, err := r.IsAncestor(ctx, b.String(), a.String()); err != nil || ok {
		t.Errorf("b is not an ancestor of a: %v %v", ok, err)
	}
	if _, err := r.IsAncestor(ctx, "0123456789012345678901234567890123456789", b.String()); err == nil {
		t.Error("unknown commit must be an error")
	}
}
