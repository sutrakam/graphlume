package cli

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// failOnValue is the value of a gate command's --fail-on flag. The gates that
// began as a boolean (--strict, --check, --fail-on-violations ...) keep that
// flag as a deprecated alias; --fail-on <level> drives the same value, so the
// command body reads one flag and the two spellings cannot disagree: whichever
// is given last wins, and "none" turns the gate off.
type failOnValue struct {
	level  string
	legacy *pflag.Flag
	set    string
}

func (v *failOnValue) String() string { return v.set }
func (v *failOnValue) Type() string   { return "level" }

func (v *failOnValue) Set(s string) error {
	switch s {
	case v.level:
		v.set = s
		return v.legacy.Value.Set("true")
	case "none", "":
		v.set = s
		return v.legacy.Value.Set("false")
	}
	return fmt.Errorf("want %s or none", v.level)
}

// addFailOnGate gives a gate command --fail-on <level> and turns its existing
// boolean flag legacyName into a hidden alias of it (no deprecation notice: a notice on stderr breaks scripts that capture both streams). The command keeps
// reading the boolean; level names what the gate trips on.
func addFailOnGate(cmd *cobra.Command, legacyName, level string) {
	legacy := cmd.Flags().Lookup(legacyName)
	if legacy == nil {
		panic("fail-on gate: no flag --" + legacyName)
	}
	cmd.Flags().Var(&failOnValue{level: level, legacy: legacy}, "fail-on",
		fmt.Sprintf("exit non-zero when the check trips: %s (none turns the gate off)", level))
	legacy.Hidden = true
}
