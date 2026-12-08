package cli

import (
	"fmt"
	"strings"
)

// rootExempt names the commands that write nothing under ~/.graphlume or an
// index, so running them as root leaves nothing root-owned behind. Cobra's
// hidden __complete commands serve shell completion.
var rootExempt = map[string]bool{
	"version":          true,
	"help":             true,
	"completion":       true,
	"__complete":       true,
	"__completeNoDesc": true,
}

// refuseRoot reports whether a command may run under effective user id euid.
// Run as root, a command would make ~/.graphlume and the index root-owned,
// and the next run as the user would fail on permissions; it is refused
// unless allowRoot (--allow-root) is set. cmdPath is the cobra command path
// ("graphlume init"); sudoUser is $SUDO_USER, named in the message when set.
func refuseRoot(euid int, sudoUser string, allowRoot bool, cmdPath string) error {
	if euid != 0 || allowRoot {
		return nil
	}
	fields := strings.Fields(cmdPath)
	if len(fields) < 2 || rootExempt[fields[1]] {
		return nil
	}
	user := "your own user"
	if sudoUser != "" && sudoUser != "root" {
		user = sudoUser
	}
	return fmt.Errorf("running as root would make ~/.graphlume and the index root-owned; run as %s, or pass --allow-root", user)
}
