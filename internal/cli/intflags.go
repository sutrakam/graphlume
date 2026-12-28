package cli

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// intFlagOwnRange marks an integer flag whose command checks the value
// itself (a range such as 1 to 50, a port) or for which a negative number
// means something (a negative number is a valid value).
const intFlagOwnRange = -1 << 31

// intFlagMinimum is the smallest value each integer count, size, depth or
// budget flag takes when it is given. 0 is allowed where the flag's help says
// 0 means the default, none or every row; 1 where 0 would print or read
// nothing. --limit is not listed: checkLimitFlags has its own rule for it.
// TestEveryIntFlagIsClassified fails for a flag that is not here, so a new
// one is classified when it is added.
var intFlagMinimum = map[string]int{
	"graphlume watch --max":                1,
	"graphlume api --offset":               0,
	"graphlume bus-factor --commits":       1,
	"graphlume bus-factor --depth":         0,
	"graphlume bus-factor --min-commits":   0,
	"graphlume bus-factor --months":        1,
	"graphlume communities --members":      0,
	"graphlume compare --max-per-section":  0,
	"graphlume compile --max-scope":        0,
	"graphlume config --offset":            0,
	"graphlume context --max-files":        0,
	"graphlume context --max-lines":        0,
	"graphlume context --max-symbols":      0,
	"graphlume db --offset":                0,
	"graphlume diff --max-evidence-sites":  0,
	"graphlume diff --max-per-section":     0,
	"graphlume docs --max-components":      0,
	"graphlume docs --max-depth":           0,
	"graphlume docs --max-endpoints":       0,
	"graphlume doctor --rss-pid":           0,
	"graphlume explore --line":             0,
	"graphlume implementations --line":     1,
	"graphlume gain --days":                1,
	"graphlume guard diff --threshold":     0,
	"graphlume handoff --budget":           intFlagOwnRange,
	"graphlume hook wrap --max-tokens":     0,
	"graphlume exec --max-tokens":          0,
	"graphlume hotspots --commits":         1,
	"graphlume impact --depth":             0,
	"graphlume impact --max-seeds":         0,
	"graphlume impact --offset":            0,
	"graphlume index --workers":            0,
	"graphlume index pull --lookback":      0,
	"graphlume init --workers":             0,
	"graphlume lesson report --top":        0,
	"graphlume logs --lines":               1,
	"graphlume migrate --to":               0,
	"graphlume owners --commits":           0,
	"graphlume owners --depth":             0,
	"graphlume pack --max-file-kb":         0,
	"graphlume path --max-depth":           1,
	"graphlume path --max-paths":           1,
	"graphlume prompt --max-tokens":        0,
	"graphlume prompt --timeout-ms":        intFlagOwnRange,
	"graphlume ps profile --seconds":       intFlagOwnRange,
	"graphlume rename --max-sites":         0,
	"graphlume report pr --max-rows":       0,
	"graphlume resolve --workers":          0,
	"graphlume scip pull --lookback":       0,
	"graphlume scope --max-files":          intFlagOwnRange,
	"graphlume stats --days":               0,
	"graphlume stats --slowest":            intFlagOwnRange,
	"graphlume system --max-edges":         0,
	"graphlume system --max-shared-tables": 0,
	"graphlume system --max-unjoined":      0,
	"graphlume system impact --depth":      1,
	"graphlume tour --depth":               1,
	"graphlume tour --width":               1,
	"graphlume ui --port":                  intFlagOwnRange,
	"graphlume ui export --depth":          intFlagOwnRange,
	"graphlume view --port":                intFlagOwnRange,
	"graphlume watch --workers":            0,
}

// isIntFlag reports a flag that holds a whole number.
func isIntFlag(f *pflag.Flag) bool {
	switch f.Value.Type() {
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64":
		return true
	}
	return false
}

// intFlagKey names f as intFlagMinimum does: the path of the command that
// defines it, then the flag.
func intFlagKey(cmd *cobra.Command, f *pflag.Flag) string {
	for c := cmd; c != nil; c = c.Parent() {
		if c.LocalFlags().Lookup(f.Name) == f {
			return c.CommandPath() + " --" + f.Name
		}
	}
	return cmd.CommandPath() + " --" + f.Name
}

// checkIntFlags refuses an integer flag the user gave below its minimum, so a
// negative depth or a zero line count is an error rather than an empty or
// default answer.
func checkIntFlags(cmd *cobra.Command) error {
	var bad error
	cmd.Flags().Visit(func(f *pflag.Flag) {
		if bad != nil || f.Name == "limit" || !isIntFlag(f) {
			return
		}
		lo, ok := intFlagMinimum[intFlagKey(cmd, f)]
		if !ok || lo == intFlagOwnRange {
			return
		}
		n, err := strconv.ParseInt(f.Value.String(), 10, 64)
		if err != nil || n >= int64(lo) {
			return
		}
		if lo == 0 {
			bad = fmt.Errorf("%w: --%s must not be negative, got %s (omit it for the default)", errInvalidArgument, f.Name, f.Value.String())
			return
		}
		bad = fmt.Errorf("%w: --%s must be at least %d, got %s (omit it for the default)", errInvalidArgument, f.Name, lo, f.Value.String())
	})
	return bad
}
