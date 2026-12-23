package mcp

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Index jobs that outlive the call that started them.
//
// Indexing a large repository takes longer than an agent will wait on one
// call. `index` with async: true starts the run, answers at once with a job
// id, and `status` with that id reports how far it has got. The run belongs to
// the server, not to the request: it uses its own context, so the client
// closing the connection (or the call timing out) does not cancel it, and a
// client that reconnects asks for the same id.

// IndexRunner re-indexes the project. It reports progress as files done of
// files total (total 0 while unknown) and returns when the index is current.
type IndexRunner func(ctx context.Context, progress func(done, total int)) error

// JobState is where an index job stands.
type JobState string

const (
	JobRunning JobState = "running"
	JobDone    JobState = "done"
	JobFailed  JobState = "failed"
)

// maxKeptJobs bounds the finished jobs the table remembers; the oldest
// finished job is forgotten first.
const maxKeptJobs = 32

// JobStatus is a snapshot of one job.
type JobStatus struct {
	ID       string
	State    JobState
	Done     int
	Total    int
	Err      string
	Started  time.Time
	Finished time.Time
}

type jobTable struct {
	mu    sync.Mutex
	seq   int
	jobs  map[string]*JobStatus
	order []string
}

func newJobTable() *jobTable { return &jobTable{jobs: map[string]*JobStatus{}} }

// start runs fn in the background and returns the new job's id. A job already
// running is returned instead of starting a second index of the same project.
func (t *jobTable) start(fn IndexRunner) string {
	t.mu.Lock()
	for _, id := range t.order {
		if j := t.jobs[id]; j.State == JobRunning {
			t.mu.Unlock()
			return id
		}
	}
	t.seq++
	id := fmt.Sprintf("index-%d", t.seq)
	j := &JobStatus{ID: id, State: JobRunning, Started: time.Now()}
	t.jobs[id] = j
	t.order = append(t.order, id)
	t.forgetOldLocked()
	t.mu.Unlock()

	go func() {
		err := fn(context.Background(), func(done, total int) {
			t.mu.Lock()
			j.Done, j.Total = done, total
			t.mu.Unlock()
		})
		t.mu.Lock()
		j.Finished = time.Now()
		if err != nil {
			j.State, j.Err = JobFailed, err.Error()
		} else {
			j.State = JobDone
		}
		t.mu.Unlock()
	}()
	return id
}

func (t *jobTable) forgetOldLocked() {
	for len(t.order) > maxKeptJobs {
		old := t.order[0]
		if t.jobs[old].State == JobRunning {
			return
		}
		delete(t.jobs, old)
		t.order = t.order[1:]
	}
}

// get returns a copy of the job's status.
func (t *jobTable) get(id string) (JobStatus, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	j, ok := t.jobs[id]
	if !ok {
		return JobStatus{}, false
	}
	return *j, true
}

// latest is the id of the most recently started job, "" when none has run.
func (t *jobTable) latest() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.order) == 0 {
		return ""
	}
	return t.order[len(t.order)-1]
}

func (j JobStatus) summary() string {
	switch j.State {
	case JobDone:
		return fmt.Sprintf("Index job %s is done (%d files).", j.ID, j.Done)
	case JobFailed:
		return fmt.Sprintf("Index job %s failed: %s", j.ID, j.Err)
	}
	if j.Total > 0 {
		return fmt.Sprintf("Index job %s is running: %d of %d files.", j.ID, j.Done, j.Total)
	}
	return fmt.Sprintf("Index job %s is running: %d files so far.", j.ID, j.Done)
}

// indexAction answers the front door's 'index' action: it starts a job when
// async is set, otherwise indexes before answering.
func (s *Server) indexAction(ctx context.Context, req *sdk.CallToolRequest, args frontdoorArgs) (*sdk.CallToolResult, *Response, error) {
	if s.deps.Indexer == nil {
		return failWith("unsupported",
			"Run 'graphlume index' in the project root; this server has no way to write the index.",
			"this server cannot re-index the project")
	}
	if args.Async {
		id := s.jobs.start(s.deps.Indexer)
		st, _ := s.jobs.get(id)
		return s.reply(ctx, req, &Response{
			Summary: st.summary() + " Ask action='status' with job='" + id + "' for its progress; the job keeps running if this connection closes.",
		})
	}
	if err := s.deps.Indexer(ctx, func(int, int) {}); err != nil {
		return failFrom(err, "indexing failed: %v", err)
	}
	return s.reply(ctx, req, &Response{Summary: "Index is up to date."})
}

// statusAction answers the front door's 'status' action for an index job.
func (s *Server) statusAction(ctx context.Context, req *sdk.CallToolRequest, args frontdoorArgs) (*sdk.CallToolResult, *Response, error) {
	id := strings.TrimSpace(args.Job)
	if id == "" {
		id = s.jobs.latest()
		if id == "" {
			return s.reply(ctx, req, &Response{Summary: "No index job has run since this server started. Start one with action='index' and async=true."})
		}
	}
	st, ok := s.jobs.get(id)
	if !ok {
		return failWith("not_found", "Start one with action='index' and async=true.", "no index job %q (it may be older than the last %d jobs, or from before the server restarted)", id, maxKeptJobs)
	}
	return s.reply(ctx, req, &Response{Summary: st.summary()})
}
