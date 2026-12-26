package githubapp

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/sutrakam/graphlume/internal/httpx"
)

// HookPath is where the receiver is mounted.
const HookPath = "/hooks/github-app"

// CheckName is the name of the check run GraphLume reports.
const CheckName = "GraphLume pr-impact"

const maxBody = 5 << 20 // GitHub caps a delivery at 25 MB; a pull-request event is far smaller

// analyzeTimeout bounds one analysis, fetch included.
const analyzeTimeout = 10 * time.Minute

// PullRequest is what the receiver takes from a pull-request event.
type PullRequest struct {
	Repo           string // owner/name
	Number         int
	BaseSHA        string
	BaseRef        string
	HeadSHA        string
	InstallationID int64
}

// Result is what analysing a pull request yields.
type Result struct {
	Verdict     Verdict
	Annotations []Annotation
	Details     string
}

// Receiver authenticates deliveries and reports each pull request's verdict.
type Receiver struct {
	Secret  string
	Client  *Client
	Analyze func(ctx context.Context, pr PullRequest) (Result, error)
	// Logf receives one line per failure; nil discards them.
	Logf func(format string, args ...any)
	// Spawn runs a job off the request, since GitHub expects an answer within
	// ten seconds and an analysis takes longer. Nil: a goroutine.
	Spawn func(job func())

	// The queue: one worker per repository runs its analyses one at a time
	// (each fetches into the same served clone), and a delivery for a pull
	// request that is still waiting replaces the waiting one, so a burst of
	// pushes is analysed once, at the newest head.
	mu      sync.Mutex
	pending map[string]map[int]PullRequest
	busy    map[string]bool
}

// enqueue queues pr behind its repository's running analysis, replacing a
// queued one for the same pull request, and starts the repository's worker
// when none runs.
func (rc *Receiver) enqueue(pr PullRequest) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if rc.pending == nil {
		rc.pending, rc.busy = map[string]map[int]PullRequest{}, map[string]bool{}
	}
	if rc.pending[pr.Repo] == nil {
		rc.pending[pr.Repo] = map[int]PullRequest{}
	}
	rc.pending[pr.Repo][pr.Number] = pr
	if rc.busy[pr.Repo] {
		return
	}
	rc.busy[pr.Repo] = true
	spawn := rc.Spawn
	if spawn == nil {
		spawn = func(job func()) { go job() }
	}
	spawn(func() { rc.drain(pr.Repo) })
}

// drain runs repo's queued analyses one at a time until none is left.
func (rc *Receiver) drain(repo string) {
	for {
		rc.mu.Lock()
		var next PullRequest
		found := false
		for n, pr := range rc.pending[repo] {
			next, found = pr, true
			delete(rc.pending[repo], n)
			break
		}
		if !found {
			delete(rc.pending, repo)
			rc.busy[repo] = false
			rc.mu.Unlock()
			return
		}
		rc.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), analyzeTimeout)
		if err := rc.Report(ctx, next); err != nil && rc.Logf != nil {
			rc.Logf("github app: %s#%d: %v", next.Repo, next.Number, err)
		}
		cancel()
	}
}

// Valid reports whether signature ("sha256=<hex>") is the HMAC-SHA256 of body
// under secret. An empty secret validates nothing.
func Valid(secret string, body []byte, signature string) bool {
	if secret == "" {
		return false
	}
	hexSum, ok := strings.CutPrefix(signature, "sha256=")
	if !ok {
		return false
	}
	got, err := hex.DecodeString(hexSum)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), got)
}

type event struct {
	Action       string `json:"action"`
	Installation struct {
		ID int64 `json:"id"`
	} `json:"installation"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	PullRequest struct {
		Number int  `json:"number"`
		Draft  bool `json:"draft"`
		Base   struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		} `json:"base"`
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	} `json:"pull_request"`
}

// ServeHTTP answers a delivery: 401 for a missing or wrong signature, 204 for
// events it does not act on, 202 once a pull request's analysis is under way.
func (rc *Receiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	bodyRead := httpx.LimitBodyTime(w)
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	bodyRead(err)
	if err != nil {
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return
	}
	if !Valid(rc.Secret, body, r.Header.Get("X-Hub-Signature-256")) {
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}
	if r.Header.Get("X-GitHub-Event") != "pull_request" {
		w.WriteHeader(http.StatusNoContent) // ping and every other event
		return
	}
	var ev event
	if err := json.Unmarshal(body, &ev); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	switch ev.Action {
	case "opened", "synchronize", "reopened", "ready_for_review":
	default:
		w.WriteHeader(http.StatusNoContent)
		return
	}
	pr := PullRequest{
		Repo: ev.Repository.FullName, Number: ev.PullRequest.Number,
		BaseSHA: ev.PullRequest.Base.SHA, BaseRef: ev.PullRequest.Base.Ref,
		HeadSHA: ev.PullRequest.Head.SHA, InstallationID: ev.Installation.ID,
	}
	if pr.Repo == "" || pr.HeadSHA == "" || pr.InstallationID == 0 {
		http.Error(w, "incomplete pull_request event", http.StatusBadRequest)
		return
	}
	rc.enqueue(pr)
	w.WriteHeader(http.StatusAccepted)
}

// Report analyses pr and posts its check run. A failed analysis is posted as
// a neutral check saying so, never as a pass.
func (rc *Receiver) Report(ctx context.Context, pr PullRequest) error {
	res, aerr := rc.Analyze(ctx, pr)
	var run CheckRun
	if aerr != nil {
		run = CheckRunFromVerdict(CheckName, pr.HeadSHA,
			Verdict{Verdict: "UNKNOWN", Reasons: []string{"analysis did not finish: " + aerr.Error()}}, nil, "")
	} else {
		run = CheckRunFromVerdict(CheckName, pr.HeadSHA, res.Verdict, res.Annotations, res.Details)
	}
	token, err := rc.Client.InstallationToken(ctx, pr.InstallationID)
	if err != nil {
		return errors.Join(aerr, err)
	}
	return errors.Join(aerr, rc.Client.CreateCheckRun(ctx, token, pr.Repo, run))
}
