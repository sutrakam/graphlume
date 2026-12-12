package sync

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	gosync "sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestSyncOnSchedule: every repository is synced once per interval, without
// any push.
func TestSyncOnSchedule(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu gosync.Mutex
	calls := map[string]int{}
	s := NewScheduler(ctx, Options{
		Interval: 10 * time.Millisecond,
		Repos:    []string{"a", "b"},
		Sync: func(_ context.Context, repo string) error {
			mu.Lock()
			calls[repo]++
			mu.Unlock()
			return nil
		},
	})
	done := make(chan struct{})
	go func() { s.Run(); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		a, b := calls["a"], calls["b"]
		mu.Unlock()
		if a >= 2 && b >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after 5s: a synced %d times, b %d; want each at least twice", a, b)
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after its context ended")
	}
}

// TestSyncCoalescesPushes: pushes that arrive while a sync of the same
// repository runs fold into one more sync after it, never one each.
func TestSyncCoalescesPushes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release := make(chan struct{})
	started := make(chan struct{}, 10)
	var n atomic.Int32
	s := NewScheduler(ctx, Options{
		Repos: []string{"a"},
		Sync: func(_ context.Context, _ string) error {
			if n.Add(1) == 1 {
				started <- struct{}{}
				<-release
			}
			return nil
		},
	})
	if !s.Trigger("a") {
		t.Fatal("Trigger refused a served repository")
	}
	<-started
	for range 5 {
		s.Trigger("a")
	}
	close(release)
	s.Wait()
	if got := n.Load(); got != 2 {
		t.Fatalf("syncs = %d; want 2 (the running one and one for the 5 pushes during it)", got)
	}
	if s.Trigger("nope") {
		t.Fatal("Trigger accepted a repository that is not served")
	}
}

func sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// TestWebhookHMACRequired: a receiver is not built without a secret, and a
// push that is not signed with it starts no sync.
func TestWebhookHMACRequired(t *testing.T) {
	if _, err := NewWebhook("", func(string) bool { return true }); err == nil {
		t.Fatal("NewWebhook accepted an empty secret")
	}
	const secret = "s3cret"
	var got []string
	h, err := NewWebhook(secret, func(repo string) bool {
		got = append(got, repo)
		return repo == "a"
	})
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"ref":"refs/heads/main"}`)
	post := func(path string, hdr map[string]string) int {
		r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for name, hdr := range map[string]map[string]string{
		"unsigned":        nil,
		"wrong signature": {HeaderHubSignature: sign("other", body)},
		"wrong token":     {HeaderLabToken: "other"},
		"bad encoding":    {HeaderSignature: "sha256=zz"},
	} {
		if code := post(HookPrefix+"a", hdr); code != http.StatusUnauthorized {
			t.Errorf("%s: status %d; want 401", name, code)
		}
	}
	if len(got) != 0 {
		t.Fatalf("unauthenticated requests triggered syncs: %v", got)
	}
	for name, hdr := range map[string]map[string]string{
		"hub":     {HeaderHubSignature: sign(secret, body)},
		"lab":     {HeaderLabToken: secret},
		"generic": {HeaderSignature: sign(secret, body)},
	} {
		if code := post(HookPrefix+"a", hdr); code != http.StatusAccepted {
			t.Errorf("%s: status %d; want 202", name, code)
		}
	}
	if code := post(HookPrefix+"b", map[string]string{HeaderSignature: sign(secret, body)}); code != http.StatusNotFound {
		t.Errorf("unknown repository: status %d; want 404", code)
	}
	r := httptest.NewRequest(http.MethodGet, HookPrefix+"a", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: status %d; want 405", w.Code)
	}
}

// TestWebhookDeliveryIsSyncedOnce: a signed push carries a delivery id; the
// same delivery seen again, at its own repository or at any other, starts
// no sync, so a captured push cannot be replayed into fetch-and-rebuild
// cycles.
func TestWebhookDeliveryIsSyncedOnce(t *testing.T) {
	const secret = "s3cret"
	var got []string
	h, err := NewWebhook(secret, func(repo string) bool {
		got = append(got, repo)
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"ref":"refs/heads/main"}`)
	post := func(path, delivery string) int {
		r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		r.Header.Set(HeaderHubSignature, sign(secret, body))
		r.Header.Set(HeaderHubDelivery, delivery)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if code := post(HookPrefix+"a", "d-1"); code != http.StatusAccepted {
		t.Fatalf("first delivery: status %d; want 202", code)
	}
	for _, path := range []string{HookPrefix + "a", HookPrefix + "b"} {
		if code := post(path, "d-1"); code != http.StatusOK {
			t.Errorf("replay to %s: status %d; want 200 without a sync", path, code)
		}
	}
	// The delivery id is not signed: the same body under a new id is the
	// same push.
	if code := post(HookPrefix+"b", "d-2"); code != http.StatusOK {
		t.Errorf("replay under a new delivery id: status %d; want 200 without a sync", code)
	}
	body = []byte(`{"ref":"refs/heads/main","after":"b2"}`)
	if code := post(HookPrefix+"b", "d-3"); code != http.StatusAccepted {
		t.Errorf("a new push: status %d; want 202", code)
	}
	if strings.Join(got, ",") != "a,b" {
		t.Errorf("syncs triggered: %v; want a,b", got)
	}
}
