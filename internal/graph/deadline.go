package graph

import (
	"context"
	"time"
)

// DeadlineMargin is how long before a tool call's hard timeout a walk stops on
// its own. The margin is what lets a walk hand back what it reached, framed as a
// partial answer, instead of the call failing with nothing.
const DeadlineMargin = 3 * time.Second

// deadlineReason is the TruncatedReason of a walk that stopped at Query.Deadline.
const deadlineReason = "deadline: the walk stopped before the call's time limit and reports what it had reached"

// SoftDeadline is the time a walk under ctx should stop by: DeadlineMargin
// before ctx's own deadline. It is the zero time when ctx has no deadline, or
// when less than the margin is left, so a short context keeps only its hard
// deadline and is not answered with an empty walk.
func SoftDeadline(ctx context.Context) time.Time {
	dl, ok := ctx.Deadline()
	if !ok || time.Until(dl) <= DeadlineMargin {
		return time.Time{}
	}
	return dl.Add(-DeadlineMargin)
}
