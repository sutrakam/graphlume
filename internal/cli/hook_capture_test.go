package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/hookrouter"
	"github.com/satyendrakumarsingh/graphlume/internal/tee"
)

func TestCaptureReadResponseIsOptInAndBounded(t *testing.T) {
	root := t.TempDir()
	in := hookrouter.PostInput{ToolName: "Read", ToolResponse: []byte(`{"type":"text","file":{"content":"` + strings.Repeat("a", 100_000) + `"}}`)}
	t.Setenv("GRAPHLUME_HOOK_CAPTURE", "")
	captureReadResponse(root, in, time.Unix(7, 0))
	if _, err := os.Stat(filepath.Join(root, tee.Dir)); !os.IsNotExist(err) {
		t.Fatal("captured without the opt-in")
	}
	t.Setenv("GRAPHLUME_HOOK_CAPTURE", "1")
	captureReadResponse(root, in, time.Unix(7, 0))
	b, err := os.ReadFile(filepath.Join(root, tee.Dir, "read-response-7.json"))
	if err != nil || len(b) > captureMax || !strings.HasPrefix(string(b), `{"type":"text"`) {
		t.Fatalf("%d bytes, %v", len(b), err)
	}
}
