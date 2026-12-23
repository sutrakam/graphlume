// Package sched runs one process's background work one job at a time, in
// priority order with aging, and folds repeated requests for the same work
// into one.
//
// Lower priority numbers run first. A job's effective priority falls by one
// for every aging period it has waited, so low-priority work cannot starve
// behind a steady stream of high-priority work. A job submitted under a key
// that is already queued (not yet running) is not queued again: the caller
// gets the queued job's done channel.
package sched

import (
	"context"
	"sync"
	"time"
)

type job struct {
	key    string
	prio   int
	queued time.Time
	run    func(context.Context)
	done   chan struct{}
}

// Queue is a single-worker priority queue. The zero value is not usable; use New.
type Queue struct {
	aging time.Duration

	mu      sync.Mutex
	jobs    []*job
	byKey   map[string]*job
	wake    chan struct{}
	closed  bool
	ctx     context.Context
	cancel  context.CancelFunc
	stopped chan struct{}
}

// New starts a queue whose jobs gain one priority level per aging period
// waited. aging <= 0 disables aging.
func New(aging time.Duration) *Queue {
	ctx, cancel := context.WithCancel(context.Background())
	q := &Queue{
		aging: aging, byKey: map[string]*job{}, wake: make(chan struct{}, 1),
		ctx: ctx, cancel: cancel, stopped: make(chan struct{}),
	}
	go q.loop()
	return q
}

// Submit queues run under key at prio and returns a channel closed when the
// job (or the queued job it was folded into) has finished or was dropped by
// Close.
func (q *Queue) Submit(key string, prio int, run func(context.Context)) <-chan struct{} {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		c := make(chan struct{})
		close(c)
		return c
	}
	if j, ok := q.byKey[key]; ok {
		if prio < j.prio {
			j.prio = prio
		}
		return j.done
	}
	j := &job{key: key, prio: prio, queued: time.Now(), run: run, done: make(chan struct{})}
	q.jobs = append(q.jobs, j)
	q.byKey[key] = j
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return j.done
}

// Len is how many jobs are queued, not counting one that is running.
func (q *Queue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.jobs)
}

// effective is a job's priority after aging.
func (q *Queue) effective(j *job, now time.Time) int {
	if q.aging <= 0 {
		return j.prio
	}
	return j.prio - int(now.Sub(j.queued)/q.aging)
}

// next removes and returns the job to run now, or nil.
func (q *Queue) next() *job {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.jobs) == 0 {
		return nil
	}
	now := time.Now()
	best := 0
	for i := 1; i < len(q.jobs); i++ {
		a, b := q.jobs[i], q.jobs[best]
		ea, eb := q.effective(a, now), q.effective(b, now)
		if ea < eb || (ea == eb && a.queued.Before(b.queued)) {
			best = i
		}
	}
	j := q.jobs[best]
	q.jobs = append(q.jobs[:best], q.jobs[best+1:]...)
	delete(q.byKey, j.key)
	return j
}

func (q *Queue) loop() {
	defer close(q.stopped)
	for {
		for j := q.next(); j != nil; j = q.next() {
			if q.ctx.Err() == nil {
				j.run(q.ctx)
			}
			close(j.done)
		}
		q.mu.Lock()
		closed := q.closed
		q.mu.Unlock()
		if closed {
			return
		}
		select {
		case <-q.wake:
		case <-q.ctx.Done():
		}
	}
}

// Close lets queued jobs run for up to one second, then cancels the running
// job and waits for the worker to stop.
func (q *Queue) Close() {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		<-q.stopped
		return
	}
	q.closed = true
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
	// Give queued work a bounded chance, then cancel whatever still runs.
	select {
	case <-q.stopped:
	case <-time.After(time.Second):
		q.cancel()
		<-q.stopped
	}
	q.cancel()
}
