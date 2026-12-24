package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// listHashEnv makes TestToolListIsTheSameInEveryProcess print its hashes and
// stop: it is what the test runs itself again with.
const listHashEnv = "GRAPHLUME_TEST_LIST_HASHES"

// TestToolListIsTheSameInEveryProcess: tools/list, byte for byte, is what
// another process of the same build lists, so a client's prompt cache and a
// kept list outlive a restart.
func TestToolListIsTheSameInEveryProcess(t *testing.T) {
	var got bytes.Buffer
	for _, p := range []config.MCPProfile{config.MCPMinimal, config.MCPCompact, config.MCPStandard, config.MCPFull} {
		fs := newFullServer(t, seedChain, withProfile(p))
		res, err := fs.sess.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if p == config.MCPMinimal && len(res.Tools) > 8 {
			t.Errorf("the default profile lists %d tools, more than 8", len(res.Tools))
		}
		if res.TTLMs != listTTLMs || res.CacheScope != "private" {
			t.Errorf("%s: a client may keep the list for %d ms, scope %q", p, res.TTLMs, res.CacheScope)
		}
		raw, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&got, "tools/list %s %x\n", p, sha256.Sum256(raw))
	}
	if os.Getenv(listHashEnv) != "" {
		fmt.Print(got.String())
		return
	}
	for range 2 {
		cmd := exec.Command(os.Args[0], "-test.run=^TestToolListIsTheSameInEveryProcess$", "-test.count=1") //nolint:gosec // the test binary itself
		cmd.Env = append(os.Environ(), listHashEnv+"=1")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("list in another process: %v\n%s", err, out)
		}
		if !bytes.HasPrefix(out, got.Bytes()) {
			t.Fatalf("another process lists other tools:\n%s\nhere:\n%s", out, got.String())
		}
	}
	t.Log("\n" + got.String())
}
