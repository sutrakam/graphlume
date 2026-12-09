package cli

import "testing"

func TestPriorityOrder(t *testing.T) {
	parallelTest(t)
	if prioAgent >= prioImport || prioImport >= prioBackground || prioBackground >= prioIdle {
		t.Fatal("priorities out of order")
	}
}
