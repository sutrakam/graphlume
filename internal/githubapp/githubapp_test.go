package githubapp

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

const prBody = `{"action":"synchronize","installation":{"id":77},"repository":{"full_name":"o/r"},
"pull_request":{"number":5,"base":{"ref":"main","sha":"b1"},"head":{"sha":"h1"}}}`

func deliver(t *testing.T, rc *Receiver, body, event, sig string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, HookPath, strings.NewReader(body))
	req.Header.Set("X-GitHub-Event", event)
	if sig != "" {
		req.Header.Set("X-Hub-Signature-256", sig)
	}
	rec := httptest.NewRecorder()
	rc.ServeHTTP(rec, req)
	return rec.Code
}

func TestGitHubAppWebhookSignature(t *testing.T) {
	var ran int
	rc := &Receiver{
		Secret: "s3cret",
		Client: &Client{},
		Analyze: func(context.Context, PullRequest) (Result, error) {
			ran++
			return Result{}, nil
		},
		Spawn: func(job func()) {}, // the analysis itself is not under test
	}
	good := sign("s3cret", []byte(prBody))
	for name, c := range map[string]struct {
		sig  string
		want int
	}{
		"missing":   {"", http.StatusUnauthorized},
		"wrong key": {sign("other", []byte(prBody)), http.StatusUnauthorized},
		"no prefix": {strings.TrimPrefix(good, "sha256="), http.StatusUnauthorized},
		"valid":     {good, http.StatusAccepted},
	} {
		if got := deliver(t, rc, prBody, "pull_request", c.sig); got != c.want {
			t.Errorf("%s: status %d, want %d", name, got, c.want)
		}
	}
	if got := deliver(t, rc, "{}", "ping", sign("s3cret", []byte("{}"))); got != http.StatusNoContent {
		t.Errorf("ping: status %d", got)
	}
	closed := strings.Replace(prBody, "synchronize", "closed", 1)
	if got := deliver(t, rc, closed, "pull_request", sign("s3cret", []byte(closed))); got != http.StatusNoContent {
		t.Errorf("closed: status %d", got)
	}
	if Valid("", []byte("x"), sign("", []byte("x"))) {
		t.Error("an empty secret validated a signature")
	}
	if ran != 0 {
		t.Errorf("analysis ran %d times without a spawn", ran)
	}
}

func TestCheckRunFromVerdict(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var posted CheckRun
	var tokenAuthJWT bool
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/app/installations/77/access_tokens":
			tokenAuthJWT = strings.Count(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ".") == 2
			_, _ = w.Write([]byte(`{"token":"inst-token"}`))
		case "/repos/o/r/check-runs":
			if r.Header.Get("Authorization") != "Bearer inst-token" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&posted)
			w.WriteHeader(http.StatusCreated)
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	anns := make([]Annotation, 0, 60)
	for i := 0; i < 60; i++ {
		anns = append(anns, Annotation{Path: "a.go", Message: "m"})
	}
	rc := &Receiver{
		Client: &Client{API: api.URL, AppID: "42", Key: key},
		Analyze: func(_ context.Context, pr PullRequest) (Result, error) {
			return Result{Verdict: Verdict{Verdict: "BLOCK", Reasons: []string{"guard: 1 blocking finding"}}, Annotations: anns}, nil
		},
	}
	if err := rc.Report(context.Background(), PullRequest{Repo: "o/r", Number: 5, HeadSHA: "h1", InstallationID: 77}); err != nil {
		t.Fatal(err)
	}
	if !tokenAuthJWT {
		t.Error("installation token was not requested with a JWT")
	}
	if posted.HeadSHA != "h1" || posted.Status != "completed" || posted.Conclusion != "failure" {
		t.Errorf("check run = %+v", posted)
	}
	if n := len(posted.Output.Annotations); n != 50 {
		t.Errorf("annotations = %d, want 50", n)
	}
	if !strings.Contains(posted.Output.Summary, "10 more") || !strings.Contains(posted.Output.Summary, "guard: 1") {
		t.Errorf("summary = %q", posted.Output.Summary)
	}
	if posted.Output.Annotations[0].Line != 1 || posted.Output.Annotations[0].Level != "warning" {
		t.Errorf("annotation defaults = %+v", posted.Output.Annotations[0])
	}

	for verdict, want := range map[string]string{"APPROVE": "success", "REVIEW": "neutral", "": "neutral"} {
		if got := CheckRunFromVerdict("n", "h", Verdict{Verdict: verdict}, nil, "").Conclusion; got != want {
			t.Errorf("%q -> %s, want %s", verdict, got, want)
		}
	}

	// A failed analysis is posted as neutral, never a pass.
	posted = CheckRun{}
	rc.Analyze = func(context.Context, PullRequest) (Result, error) { return Result{}, context.DeadlineExceeded }
	_ = rc.Report(context.Background(), PullRequest{Repo: "o/r", HeadSHA: "h2", InstallationID: 77})
	if posted.Conclusion != "neutral" || !strings.Contains(posted.Output.Summary, "did not finish") {
		t.Errorf("failed analysis check = %+v", posted)
	}
}
