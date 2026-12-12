package indexer

import (
	"os"
	"testing"
)

// TestMain points the toolchain directory, and with it the JVM home and the
// Node indexer cache beside it, at a temporary directory, so no test creates
// anything in the developer's own user cache. A test that needs another
// value sets ToolchainDirEnv itself.
func TestMain(m *testing.M) {
	code := func() int {
		if os.Getenv(ToolchainDirEnv) != "" {
			return m.Run()
		}
		dir, err := os.MkdirTemp("", "graphlume-indexer-test-*")
		if err != nil {
			panic(err)
		}
		defer func() { _ = os.RemoveAll(dir) }()
		_ = os.Setenv(ToolchainDirEnv, dir+string(os.PathSeparator)+"toolchains")
		return m.Run()
	}()
	os.Exit(code)
}
