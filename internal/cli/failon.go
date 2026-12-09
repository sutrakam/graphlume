package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// failOnValue is the value of a gate command's --fail-on flag. The gates that
// began as a boolean (--strict, --fail-on-violations ...) keep that flag as a
// deprecated alias; --fail-on <level> drives the same value, so the command
// body reads one flag and the two spellings cannot disagree: whichever is
// given last wins, and "none" turns the gate off.
//
// On a command whose boolean is a mode switch rather than a gate (--check:
// compare instead of write), --fail-on never turns the mode off. Both the level
// and "none" select the read-only mode; "none" only stops a difference from
// failing the run (see gateOff).
type failOnValue struct {
	level  string
	legacy *pflag.Flag
	mode   bool
	off    bool
	set    string
}

func (v *failOnValue) String() string { return v.set }
func (v *failOnValue) Type() string   { return "level" }

func (v *failOnValue) Set(s string) error {
	switch s {
	case v.level:
		v.set, v.off = s, false
		return v.legacy.Value.Set("true")
	case "none", "":
		v.set, v.off = s, true
		if v.mode {
			return v.legacy.Value.Set("true")
		}
		return v.legacy.Value.Set("false")
	}
	return fmt.Errorf("want %s or none", v.level)
}

// addFailOnGate gives a gate command --fail-on <level> and turns its existing
// boolean flag legacyName into a hidden, deprecated alias of it. Using the old
// name prints the same deprecation notice as every other renamed flag
// (addDeprecatedFlagAlias): one policy for deprecated aliases. The command
// keeps reading the boolean; level names what the gate trips on.
func addFailOnGate(cmd *cobra.Command, legacyName, level string) {
	legacy := cmd.Flags().Lookup(legacyName)
	if legacy == nil {
		panic("fail-on gate: no flag --" + legacyName)
	}
	cmd.Flags().Var(&failOnValue{level: level, legacy: legacy}, "fail-on",
		fmt.Sprintf("exit non-zero when the check trips: %s (none turns the gate off)", level))
	_ = cmd.Flags().MarkDeprecated(legacyName, "use --fail-on "+level)
}

// addFailOnCheck gives a command whose --check (modeName) is a read-only mode
// a --fail-on <level> gate beside it. --check stays a visible flag of its own:
// it chooses comparing over writing. --fail-on <level> selects that mode and
// fails on a difference; --fail-on none selects it and reports the difference
// without failing, so turning the gate off never turns a dry check into a
// write.
func addFailOnCheck(cmd *cobra.Command, modeName, level string) {
	mode := cmd.Flags().Lookup(modeName)
	if mode == nil {
		panic("fail-on check: no flag --" + modeName)
	}
	cmd.Flags().Var(&failOnValue{level: level, legacy: mode, mode: true}, "fail-on",
		fmt.Sprintf("implies --%s; exit non-zero on %s (none reports it and exits 0)", modeName, level))
}

// gateOff reports whether --fail-on none was given, so a read-only check
// reports what it found and exits 0.
func gateOff(cmd *cobra.Command) bool {
	f := cmd.Flags().Lookup("fail-on")
	if f == nil {
		return false
	}
	v, ok := f.Value.(*failOnValue)
	return ok && v.off
}

// softenGate turns a check's verdict (exit 1) into a printed report when
// --fail-on none was given: the finding still reaches stdout, the exit is 0.
// Any other error (a read that failed, a missing index) still fails.
func softenGate(cmd *cobra.Command, err error) error {
	var ec *ExitCodeError
	if err == nil || !gateOff(cmd) || !errors.As(err, &ec) || ec.Code != exitCodeVerdict {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%v (--fail-on none: not failing)\n", err)
	return nil
}
