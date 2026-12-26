package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sutrakam/graphlume/internal/hookrouter"
	"github.com/sutrakam/graphlume/internal/safefile"
	"github.com/sutrakam/graphlume/internal/tee"
)

// captureMax bounds one captured response.
const captureMax = 64 << 10

// captureReadResponse keeps the start of one Read tool_response in the
// project's tee directory (ignored by Git and by Claude Code), only when
// GRAPHLUME_HOOK_CAPTURE=1. It exists for one question: what shape Claude
// Code gives a Read result, which a PostToolUse updatedToolOutput must match
// exactly or be ignored. The docs do not say (checked 2026-12-02).
func captureReadResponse(root string, in hookrouter.PostInput, now time.Time) {
	if os.Getenv("GRAPHLUME_HOOK_CAPTURE") != "1" || in.ToolName != "Read" {
		return
	}
	dir := filepath.Join(root, tee.Dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	b := in.ToolResponse
	if len(b) > captureMax {
		b = b[:captureMax]
	}
	_ = safefile.WriteNoFollow(filepath.Join(dir, fmt.Sprintf("read-response-%d.json", now.Unix())), b, 0o600)
}
