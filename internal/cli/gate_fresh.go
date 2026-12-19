package cli

import (
	"context"
	"fmt"
)

// The gates (policy check, ci check, arch --fail-on, pr-impact) judge the
// committed index: a forbidden edge, a boundary crossing or a cycle is looked
// up in its graph. An index built before the commit under review holds none
// of that commit's edges, so the gates passed a violating change while
// `status --fail-if-stale` called the same index stale (CLI end-to-end
// CFG-1).

// indexBehindHead says why the committed index does not describe the commit
// head names, or "" when it does or when that cannot be told: an index that
// recorded no revision, a revision or head this repository cannot resolve
// (the diff analysis reports those itself), or no git at all.
func indexBehindHead(ctx context.Context, s *session, resolve func(context.Context, string) (string, error), head string) (string, error) {
	run, err := s.reg.Run(ctx, s.runID)
	if err != nil {
		return "", fmt.Errorf("read the index's revision: %w", err)
	}
	if run == nil || run.GitRevision == "" || resolve == nil {
		return "", nil
	}
	if head == "" {
		head = "HEAD"
	}
	headSHA, err := resolve(ctx, head)
	if err != nil || headSHA == "" {
		return "", nil //nolint:nilerr // an unresolvable head is the diff's error to report
	}
	runSHA, err := resolve(ctx, run.GitRevision)
	if err != nil || runSHA == "" {
		runSHA = run.GitRevision
	}
	if runSHA == headSHA {
		return "", nil
	}
	return fmt.Sprintf("the index was built at %s, but %s is %s", shortRevision(runSHA), head, shortRevision(headSHA)), nil
}

// refuseStaleGate is the error a gate returns when the index is behind head:
// exit 3, since the gate could not judge the change, not a verdict on it.
func refuseStaleGate(gate, why string) error {
	return exitOperational(fmt.Errorf("%s: %s, so the gate would judge code the index has not seen; "+
		"run 'graphlume index' (and 'graphlume resolve') at that commit, then check again", gate, why))
}

// headResolver resolves a revision through git in root, for a command that
// has no repository handle open.
func headResolver(root string) func(context.Context, string) (string, error) {
	return func(ctx context.Context, rev string) (string, error) {
		if rev == "HEAD" {
			if sha := headRevision(ctx, root); sha != "" {
				return sha, nil
			}
			return "", fmt.Errorf("no HEAD")
		}
		return rev, nil
	}
}
