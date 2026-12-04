package cli

import "testing"

func TestPriorityOrder(t *testing.T) {
	if prioAgent >= prioImport || prioImport >= prioBackground || prioBackground >= prioIdle {
		t.Fatal("priorities out of order")
	}
}
