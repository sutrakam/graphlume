package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/capability"
)

// The exit-code convention, documented once in docs/CLI.md "Exit codes".
const (
	// exitCodeVerdict: a gate failed, a violation was found, a symbol was not
	// found, or a name has several definitions.
	exitCodeVerdict = 1
	// exitCodeUsage: a bad flag or argument, a revision git does not know included.
	exitCodeUsage = 2
	// exitCodeOperational: no index, a corrupt index, I/O, a timeout.
	exitCodeOperational = 3
	// exitCodeRefused: refused by policy (rename refused, OS policy, root).
	exitCodeRefused = 4
)

// exitCodesLegacy is the value of --exit-codes that restores the codes used
// before the convention, for one release.
const exitCodesLegacy = "legacy"

func newExit(code int, err error) *ExitCodeError {
	return &ExitCodeError{Code: code, Err: err}
}

// exitVerdict marks err as a verdict (exit 1).
func exitVerdict(err error) *ExitCodeError { return newExit(exitCodeVerdict, err) }

// exitUsage marks err as a usage mistake (exit 2).
func exitUsage(err error) *ExitCodeError { return newExit(exitCodeUsage, err) }

// exitOperational marks err as an operational failure (exit 3).
func exitOperational(err error) *ExitCodeError { return newExit(exitCodeOperational, err) }

// exitRefused marks err as a refusal by policy (exit 4).
func exitRefused(err error) *ExitCodeError { return newExit(exitCodeRefused, err) }

// withLegacy sets the code --exit-codes=legacy restores for this error.
func (e *ExitCodeError) withLegacy(code int) *ExitCodeError {
	e.Legacy = code
	return e
}

// silent marks the report as already printed.
func (e *ExitCodeError) silent() *ExitCodeError {
	e.Silent = true
	return e
}

// exitFor is the process exit code for a command's error under the
// convention. An error that names its code keeps it; the rest are sorted by
// what they mean, and anything unclassified is operational.
func exitFor(err error, legacy bool) int {
	var ec *ExitCodeError
	if errors.As(err, &ec) {
		if legacy && ec.Legacy != 0 {
			return ec.Legacy
		}
		return ec.Code
	}
	if legacy {
		return 1
	}
	var unknownRev *git.UnknownRevisionError
	switch {
	case errors.Is(err, errInvalidArgument) || isUsageError(err) || errors.As(err, &unknownRev):
		return exitCodeUsage
	case errors.Is(err, errRefused):
		return exitCodeRefused
	case errors.Is(err, errNotFound) || errors.Is(err, capability.ErrTargetNotFound) || isAmbiguousName(err):
		return exitCodeVerdict
	}
	return exitCodeOperational
}

// isAmbiguousName reports a name that several definitions share: an answer
// about the index, as a name that is not in it is.
func isAmbiguousName(err error) bool {
	var amb *capability.AmbiguousTargetError
	return errors.As(err, &amb)
}

// checkExitCodesFlag refuses a --exit-codes value that is not known.
func checkExitCodesFlag(v string) error {
	switch v {
	case "", exitCodesLegacy:
		return nil
	}
	return fmt.Errorf("%w: --exit-codes must be %q or empty, got %q", errInvalidArgument, exitCodesLegacy, v)
}

// revisionFlags are the flags that name a git revision. Given empty, as
// --base= is when a CI job's $BASE is unset, each one fell back to its
// default (main, or HEAD), so ci check and pr-impact compared main with
// itself and said APPROVE. A revision flag given at all must name one.
var revisionFlags = []string{"base", "head"}

// refuseEmptyRevisionFlags is a usage error for a revision flag set to an
// empty or blank value.
func refuseEmptyRevisionFlags(cmd *cobra.Command) error {
	for _, name := range revisionFlags {
		f := cmd.Flags().Lookup(name)
		if f == nil || !f.Changed || f.Value.Type() != "string" {
			continue
		}
		if strings.TrimSpace(f.Value.String()) == "" {
			return exitUsage(fmt.Errorf("%w: --%s was given an empty value; name a revision, or leave the flag out for its default",
				errInvalidArgument, name))
		}
	}
	return nil
}
