// Package exec plants programs run by a name that is not a constant.
package exec

import (
	"context"
	"os"
	osexec "os/exec"
)

const git = "git"

type options struct{ Binary string }

func planted(ctx context.Context, name string, o options) {
	_ = osexec.Command(name, "-v")                    // want
	_ = osexec.CommandContext(ctx, o.Binary)          // want
	_ = osexec.Command(os.Getenv("EDITOR"))           // want
	_, _ = os.StartProcess(name, nil, &os.ProcAttr{}) // want
	p, _ := osexec.LookPath("gh")
	_ = osexec.Command(p) // want
}

func clean(ctx context.Context, arg string) {
	_ = osexec.Command("ps", "-o", "rss=", "-p", arg)
	_ = osexec.CommandContext(ctx, git, "status")
}
