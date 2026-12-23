package answercache

import (
	"context"
	"time"
)

// warmWorkers is how many warm-up calls run at once. Two keeps the machine
// free for the person's own first page, which joins any call already running.
const warmWorkers = 2

// revisionPoll is how often the watcher reads the revision to notice a
// re-index made by another process.
const revisionPoll = 2 * time.Second

// startWarm runs the warm-up and then watches for a new revision, until ctx
// ends. before, when set, runs first, beside the warm-up (it loads what many
// tools share, such as the symbol index). done, when set, is told how long the
// warm-up took and how many calls it asked.
func (c *answerCache) startWarm(ctx context.Context, before func(context.Context), done func(time.Duration, int)) {
	c.bg.Add(1)
	go func() {
		defer c.bg.Done()
		start := time.Now()
		calls := make([]warmCall, 0, len(c.seeds))
		for _, s := range c.seeds {
			// Spelled as the cache keys a person's call, whatever the
			// spelling above.
			if args, ok := canonicalArgs([]byte(s.Args)); ok && cacheableTools[s.Tool] {
				calls = append(calls, warmCall{Tool: s.Tool, Args: args})
			}
		}
		finished := make(chan struct{})
		if before != nil {
			go func() {
				defer close(finished)
				before(ctx)
			}()
		} else {
			close(finished)
		}
		c.warm(ctx, calls, warmWorkers)
		<-finished
		if done != nil && ctx.Err() == nil {
			done(time.Since(start), len(calls))
		}
		c.watch(ctx, revisionPoll)
	}()
}
