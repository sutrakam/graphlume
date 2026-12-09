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
