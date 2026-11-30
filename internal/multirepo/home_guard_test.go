package multirepo

import (
	"context"
	"errors"
	"os"
	"testing"
)

// The audit found registry entries 001/002 in a developer's real
// ~/.graphlume/registry.json, rewritten by every `go test ./...`
// (internal/pipeline's parity test runs `init` in-process). Inside a test
// binary, writing the registry under the real home is a bug in the test, so
// it fails loudly instead of logging a warning nobody reads.
func TestRegistryWritesRefuseTheRealHomeInTests(t *testing.T) {
	fake := t.TempDir()
	prev := realHome
	realHome = func() string { return fake }
	t.Cleanup(func() { realHome = prev })

	mustPanic := func(name string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s wrote under the real home inside a test binary", name)
			}
		}()
		f()
	}
	mustPanic("SaveGlobalRegistry", func() {
		_ = SaveGlobalRegistry(fake, &GlobalRegistry{SchemaVersion: GlobalRegistryCurrentVersion})
	})
	mustPanic("RegisterProject", func() {
		_ = RegisterProject(context.Background(), fake, ProjectEntry{RootPath: t.TempDir()})
	})
	if _, err := os.Stat(GlobalRegistryPath(fake)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("registry.json exists under the guarded home: %v", err)
	}

	// Any other home is still writable.
	other := t.TempDir()
	if err := RegisterProject(context.Background(), other, ProjectEntry{RootPath: t.TempDir()}); err != nil {
		t.Fatalf("a temporary home was refused: %v", err)
	}
}
