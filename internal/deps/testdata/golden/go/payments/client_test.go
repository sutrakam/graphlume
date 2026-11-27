package payments

import "testing"

func TestNewClient(t *testing.T) {
	if NewClient("k", nil) == nil {
		t.Fatal("nil client")
	}
}
