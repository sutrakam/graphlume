package githubapp

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestDeliveriesAreSerialisedPerRepoAndCoalescedPerPR pins that a burst of
// synchronize events for one pull request runs one analysis at a time in
// the repository and skips the heads a newer push replaced.
func TestDeliveriesAreSerialisedPerRepoAndCoalescedPerPR(t *testing.T) {
	release := make(chan struct{})
	heads := make(chan string, 8)
	var running, most int32
	rc := &Receiver{
		Secret: "s",
		Client: &Client{},
		Analyze: func(_ context.Context, pr PullRequest) (Result, error) {
			n := atomic.AddInt32(&running, 1)
			for {
				m := atomic.LoadInt32(&most)
				if n <= m || atomic.CompareAndSwapInt32(&most, m, n) {
					break
				}
			}
			if pr.HeadSHA == "h1" {
				<-release
			}
			atomic.AddInt32(&running, -1)
			heads <- pr.HeadSHA
			return Result{}, nil
		},
	}
	for _, h := range []string{"h1", "h2", "h3"} {
		body := strings.Replace(prBody, `"h1"`, `"`+h+`"`, 1)
		deliver(t, rc, body, "pull_request", sign("s", []byte(body)))
		if h == "h1" {
			time.Sleep(50 * time.Millisecond) // h1 is under analysis
		}
	}
	close(release)
	var got []string
	timeout := time.After(5 * time.Second)
	for len(got) < 2 {
		select {
		case h := <-heads:
			got = append(got, h)
		case <-timeout:
			t.Fatalf("analysed %v, want h1 then h3", got)
		}
	}
	select {
	case h := <-heads:
		got = append(got, h)
	case <-time.After(200 * time.Millisecond):
	}
	if strings.Join(got, ",") != "h1,h3" {
		t.Errorf("analysed %v, want h1 then h3 (h2 was replaced before it ran)", got)
	}
	if most := atomic.LoadInt32(&most); most != 1 {
		t.Errorf("%d analyses ran at once in one repository, want 1", most)
	}
}
