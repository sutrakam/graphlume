package parse

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/sutrakam/graphlume/pkg/model"
)

// # The clock on reading a tree
//
// The parser's allowance (budget) ends when the tree is built. What is read
// from the tree afterwards (scopes, owners, flags) is linear in ordinary files,
// and a rule that is not, on a file made to find it, would hold a worker with
// nothing to stop it. Reading a tree has an allowance of its own, of the same
// size as the parse's.
//
// The passes meet the clock where they all go: descIndex.named, which finds the
// node of a tag, and the walk of shape.go. Once the time is up the first
// finds nothing and the second stops, so what is left of every pass ends
// at once. The facts are then incomplete, and an incomplete fact is a wrong one
// (a call of a parameter read as a call of a function), so nothing is extracted
// from the file: see readingStopped.

// readClock is the clock of one tree. A nil clock never runs out.
type readClock struct {
	ctx  context.Context
	asks int
	over bool
}

// readClocks finds the clock of the tree being read by its root, for the passes
// that are handed the root and nothing else.
var readClocks sync.Map

// readClockEvery is how many questions are answered between two looks at the
// time.
const readClockEvery = 32

// out reports whether the time to read the tree is up.
func (c *readClock) out() bool {
	if c == nil || c.over {
		return c != nil
	}
	if c.asks++; c.asks%readClockEvery == 0 {
		c.over = c.ctx.Err() != nil
	}
	return c.over
}

// startReading starts the clock of a tree. The context it returns ends with the
// clock, for a pass that checks one. stop must be called before the tree is
// released, and may be called again.
func (c parserConfig) startReading(ctx context.Context, root *ts.Node, language string, srcLen int) (reading context.Context, stop func()) {
	reading, cancel := context.WithTimeout(ctx, c.readingBudget(language, srcLen))
	clock := &readClock{ctx: reading}
	readClocks.Store(root, clock)
	return reading, func() {
		readClocks.CompareAndDelete(root, clock)
		cancel()
	}
}

func readClockOf(root *ts.Node) *readClock {
	if c, ok := readClocks.Load(root); ok {
		return c.(*readClock)
	}
	return nil
}

// readingBudget is how long the passes over one tree may take: what the parse
// of the file is allowed. A shorter ceiling set for the parse is not theirs:
// the tree of a parse it stopped is still read.
func (c parserConfig) readingBudget(language string, srcLen int) time.Duration {
	if c.reading > 0 {
		return c.reading
	}
	scaled := parserConfig{ceiling: DefaultParseCeiling}.budget(language, srcLen)
	return max(scaled, c.budget(language, srcLen))
}

// readingStopped records a file whose tree could not be read in time.
func readingStopped(res *Result, allowed time.Duration) {
	res.Status = StatusPartial
	res.Reason = model.ParseReasonBudgetExceeded
	res.Imports = nil
	res.Err = errors.New(model.FormatParseError(res.Reason, fmt.Sprintf(
		"reading the syntax tree passed the %s wall-clock ceiling for a file of this size (a safety net that depends on machine speed; %s); "+
			"no definitions or references are extracted from this file", allowed, model.ParseNoteRunDependent)))
}
