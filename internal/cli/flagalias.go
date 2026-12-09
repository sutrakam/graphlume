package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// addDeprecatedFlagAlias keeps an old flag name working as a hidden alias of
// newName for one release. The two names share one value, and using the old one
// prints a deprecation notice that names the new one.
func addDeprecatedFlagAlias(cmd *cobra.Command, oldName, newName string) {
	target := cmd.Flags().Lookup(newName)
	if target == nil {
		panic("flag alias " + oldName + ": no flag --" + newName)
	}
	cmd.Flags().AddFlag(&pflag.Flag{
		Name:        oldName,
		Usage:       target.Usage,
		Value:       target.Value,
		DefValue:    target.DefValue,
		NoOptDefVal: target.NoOptDefVal,
	})
	_ = cmd.Flags().MarkDeprecated(oldName, "use --"+newName)
}

// flagNoticesToStderr sends what the flag parser prints (the deprecation
// notice of an old flag name) to each command's stderr. cobra prints it on the
// command's out stream, which is stdout here, so the notice would land inside
// a --json document. The policy for every deprecated alias is the same: one
// notice naming the new flag, on stderr.
func flagNoticesToStderr(cmd *cobra.Command) {
	cmd.Flags().SetOutput(stderrOf{cmd})
	for _, sub := range cmd.Commands() {
		flagNoticesToStderr(sub)
	}
}

// stderrOf writes to a command's stderr as it is when the write happens, so
// a stream set after the tree is built (SetErr) is the one used.
type stderrOf struct{ cmd *cobra.Command }

func (w stderrOf) Write(p []byte) (int, error) { return w.cmd.ErrOrStderr().Write(p) }

// parseMaxBytes reads a --max-bytes value: empty is the command's default (0),
// "0" or "off" removes the cap (-1, the form the SCIP reader takes), a positive
// number is the cap, and a negative number is refused.
func parseMaxBytes(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	if strings.EqualFold(s, "off") {
		return -1, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: --max-bytes must be a number of bytes, or off for no cap, got %q", errInvalidArgument, s)
	}
	switch {
	case n < 0:
		return 0, fmt.Errorf("%w: --max-bytes must not be negative, got %s (use 0 or off for no cap)", errInvalidArgument, s)
	case n == 0:
		return -1, nil
	}
	return n, nil
}
