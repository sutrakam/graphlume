// Package gitexec plants git runs that bypass internal/gitexec.
package gitexec

import (
	"context"
	osexec "os/exec"
)

const git = "git"

func planted(ctx context.Context, root string) {
	_ = osexec.Command("git", "status")                    // want
	_ = osexec.CommandContext(ctx, git, "-C", root, "log") // want
	_ = osexec.Command("/usr/bin/git", "rev-parse")        // want
	_, _ = osexec.LookPath("git")                          // want
	_ = osexec.CommandContext(ctx, "git.exe", "ls-files")  // want
}

func clean(ctx context.Context) {
	_ = osexec.Command("go", "env")
	_ = osexec.CommandContext(ctx, "gitk")
	_, _ = osexec.LookPath("gh")
}
