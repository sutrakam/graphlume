package parse

import (
	"os"
	"testing"
)

func TestHeapCeilingIsOnlySetWhenAsked(t *testing.T) {
	t.Setenv(heapCeilingEnv, "")
	_ = os.Unsetenv(heapCeilingEnv)
	DisableHeapCeilingUnlessSet()
	if v, _ := os.LookupEnv(heapCeilingEnv); v != "0" {
		t.Fatalf("%s = %q, want 0", heapCeilingEnv, v)
	}
	t.Setenv(heapCeilingEnv, "4096")
	DisableHeapCeilingUnlessSet()
	if v := os.Getenv(heapCeilingEnv); v != "4096" {
		t.Fatalf("a value the user set was overwritten: %q", v)
	}
}
