package mcp

import (
	"context"
	"strings"
	"testing"
	"time"
)

func withIndexer(f IndexRunner) fullOption { return func(d *Deps) { d.Indexer = f } }

func jobIDFrom(t *testing.T, text string) string {
	t.Helper()
	i := strings.Index(text, "index-")
	if i < 0 {
		t.Fatalf("no job id in %q", text)
	}
	j := i
	for j < len(text) && (text[j] == '-' || text[j] == '_' || (text[j] >= 'a' && text[j] <= 'z') || (text[j] >= '0' && text[j] <= '9')) {
		j++
	}
	return text[i:j]
}

func TestAsyncIndexJob(t *testing.T) {
	parallelTest(t)
	release := make(chan struct{})
	started := make(chan struct{})
	fs := newFullServer(t, seedChain, withProfile("frontdoor"), withIndexer(func(ctx context.Context, progress func(int, int)) error {
		progress(3, 10)
		close(started)
		<-release
		progress(10, 10)
		return nil
	}))
	text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "index", "async": true}))
	id := jobIDFrom(t, text)
	<-started
	running := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "status", "job": id}))
	if !strings.Contains(running, "running") || !strings.Contains(running, "3 of 10") {
		t.Fatalf("running status = %s", running)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		done := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "status", "job": id}))
		if strings.Contains(done, "is done") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job never finished: %s", done)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestJobSurvivesDisconnect(t *testing.T) {
	parallelTest(t)
	release := make(chan struct{})
	ctxErr := make(chan error, 1)
	fs := newFullServer(t, seedChain, withProfile("frontdoor"), withIndexer(func(ctx context.Context, progress func(int, int)) error {
		<-release
		ctxErr <- ctx.Err()
		return nil
	}))
	text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "index", "async": true}))
	id := jobIDFrom(t, text)
	_ = fs.sess.Close()
	close(release)
	select {
	case err := <-ctxErr:
		if err != nil {
			t.Fatalf("job context cancelled by disconnect: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("job did not finish after disconnect")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, ok := fs.srv.jobs.get(id)
		if ok && st.State == JobDone {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("job state = %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
