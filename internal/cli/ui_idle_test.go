package cli

import (
	stdctx "context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// TestHubIdleExit: a hub that has served no request for the idle period
// cancels itself; a request resets the clock; 0 never exits.
func TestHubIdleExit(t *testing.T) {
	act := newHubActivity()
	h := act.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))

	ctx, cancel := stdctx.WithCancel(stdctx.Background())
	defer cancel()
	exited := make(chan struct{})
	go func() {
		act.WatchIdle(ctx, 150*time.Millisecond, 10*time.Millisecond, cancel)
		close(exited)
	}()

	// Requests keep it alive past the idle period.
	for i := 0; i < 6; i++ {
		time.Sleep(50 * time.Millisecond)
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	}
	if ctx.Err() != nil {
		t.Fatal("the hub exited while requests were arriving")
	}
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("the hub did not exit after the idle period")
	}
	<-exited

	// Zero never exits.
	ctx2, cancel2 := stdctx.WithTimeout(stdctx.Background(), 100*time.Millisecond)
	defer cancel2()
	fired := false
	newHubActivity().WatchIdle(ctx2, 0, 10*time.Millisecond, func() { fired = true })
	if fired {
		t.Fatal("idle 0 must never exit")
	}
}

// TestHubIdleKeptByOpenStream: a request still being served (an open page's
// events stream, whose tab sends nothing while hidden) is activity for as long
// as it stays open.
func TestHubIdleKeptByOpenStream(t *testing.T) {
	act := newHubActivity()
	release := make(chan struct{})
	started := make(chan struct{})
	h := act.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
	}))
	go h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	<-started

	ctx, cancel := stdctx.WithCancel(stdctx.Background())
	defer cancel()
	exited := make(chan struct{})
	go func() {
		act.WatchIdle(ctx, 100*time.Millisecond, 10*time.Millisecond, cancel)
		close(exited)
	}()
	time.Sleep(400 * time.Millisecond)
	if ctx.Err() != nil {
		t.Fatal("the hub exited while a stream was open")
	}
	close(release)
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("the hub did not exit after the stream closed and the idle period passed")
	}
	<-exited
}

func TestHubIdleExitConfig(t *testing.T) {
	var c config.Config
	if got := c.UIIdleExitDuration(); got != 8*time.Hour {
		t.Fatalf("default = %v, want 8h", got)
	}
	c.UIIdleExit = "30m"
	if got := c.UIIdleExitDuration(); got != 30*time.Minute {
		t.Fatalf("got %v", got)
	}
	c.UIIdleExit = "0"
	if got := c.UIIdleExitDuration(); got != 0 {
		t.Fatalf("got %v", got)
	}
	c.UIIdleExit = "soon"
	if c.Validate() == nil {
		t.Fatal("ui.idle_exit \"soon\" must be refused")
	}
}
