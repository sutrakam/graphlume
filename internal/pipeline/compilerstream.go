package pipeline

import (
	"context"
	"sync"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

// indexStream runs the compiler indexers in the background and hands each
// project's outcome to the importing goroutine as soon as its indexer has
// exited, so that the indexes already written are imported while the other
// indexers still run. On a repository of 144 TypeScript projects the imports
// took 52 s and all of them started only after the last indexer had exited.
//
// It decides nothing about order: the importer asks for the steps in the order
// it imports them (see RunCompilerIndexers), and await blocks until the one
// asked for has ended. Every method is safe on a nil stream, which is the
// stream of a pass whose runs all ended before the first import.
type indexStream struct {
	steps map[int]*streamStep // by place in CompilerIndexOutcome.Steps
	order []int               // the same places, in plan order
	// settle records a step's outcome. It is called on the importing
	// goroutine, once per step; execErr is Execute's error when the step
	// never reported an outcome of its own.
	settle func(p pending, e *indexer.Execution, s *indexer.Skip, execErr error)

	mu   sync.Mutex    // guards streamStep.delivered, exec and skip
	done chan struct{} // closed when Execute has returned
	err  error         // Execute's error, read once done is closed
}

type streamStep struct {
	p       pending
	arrived chan struct{} // closed when the step's outcome is in

	delivered bool
	exec      *indexer.Execution
	skip      *indexer.Skip

	// The importing goroutine's own.
	settled  bool
	imported bool
}

// startIndexStream starts Execute on the steps of toRun and returns at once.
func startIndexStream(ctx context.Context, plan indexer.Plan, xopts indexer.Options, toRun []pending,
	settle func(p pending, e *indexer.Execution, s *indexer.Skip, execErr error)) *indexStream {
	s := &indexStream{
		steps:  make(map[int]*streamStep, len(toRun)),
		settle: settle,
		done:   make(chan struct{}),
	}
	byID := make(map[string]*streamStep, len(toRun))
	for _, p := range toRun {
		st := &streamStep{p: p, arrived: make(chan struct{})}
		s.steps[p.idx] = st
		s.order = append(s.order, p.idx)
		byID[projectID(p.step.Project)] = st
	}
	xopts.OnStepResult = func(step indexer.Step, e *indexer.Execution, sk *indexer.Skip) {
		s.mu.Lock()
		defer s.mu.Unlock()
		st := byID[projectID(step.Project)]
		if st == nil || st.delivered {
			return
		}
		st.delivered, st.exec, st.skip = true, e, sk
		close(st.arrived)
	}
	go func() {
		defer close(s.done)
		_, s.err = indexer.Execute(ctx, plan, xopts)
	}()
	return s
}

// running reports whether the step at i is one whose outcome is not yet
// recorded.
func (s *indexStream) running(i int) bool {
	if s == nil {
		return false
	}
	st := s.steps[i]
	return st != nil && !st.settled
}

// await blocks until the step at i has ended, and records its outcome. A step
// that is not one of the runs, or is already recorded, returns at once.
func (s *indexStream) await(i int) {
	if s == nil {
		return
	}
	st := s.steps[i]
	if st == nil || st.settled {
		return
	}
	select {
	case <-st.arrived:
	case <-s.done:
	}
	s.mu.Lock()
	e, sk := st.exec, st.skip
	s.mu.Unlock()
	var execErr error
	if e == nil && sk == nil {
		// Only Execute's return closes done without the step's outcome.
		<-s.done
		execErr = s.err
	}
	st.settled = true
	s.settle(st.p, e, sk, execErr)
}

// importing records that the step at i is being imported.
func (s *indexStream) importing(i int) {
	if s == nil {
		return
	}
	if st := s.steps[i]; st != nil {
		st.imported = true
	}
}

// finish waits for Execute to return, records every outcome not yet recorded,
// and returns Execute's error with the steps that were not imported.
func (s *indexStream) finish() ([]pending, error) {
	if s == nil {
		return nil, nil
	}
	<-s.done
	var notImported []pending
	for _, i := range s.order {
		s.await(i)
		if st := s.steps[i]; !st.imported {
			notImported = append(notImported, st.p)
		}
	}
	return notImported, s.err
}

// wait blocks until Execute has returned: no indexer is running after it.
func (s *indexStream) wait() {
	if s == nil {
		return
	}
	<-s.done
}
