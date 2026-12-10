package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	acquiregit "github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/gitexec"
	"github.com/satyendrakumarsingh/graphlume/internal/githubapp"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
)

// `serve --all --github-app` answers a GitHub App's pull-request webhooks at
// /hooks/github-app: the pull request's head is fetched into the served
// clone, the same analysis as `pr-impact` runs against the synced index, and
// a check run with the verdict and one annotation per guard finding is
// posted back (internal/githubapp).
//
// The App's credentials come only from the owner's environment and files:
// the App id, the private key's file path and the webhook secret.
const (
	githubAppIDEnv     = "GRAPHLUME_GITHUB_APP_ID"
	githubAppKeyEnv    = "GRAPHLUME_GITHUB_APP_KEY_FILE"
	githubAppSecretEnv = "GRAPHLUME_GITHUB_APP_WEBHOOK_SECRET" //nolint:gosec // G101: the name of an environment variable, not a credential
	githubAppAPIEnv    = "GRAPHLUME_GITHUB_API_URL"
)

// githubAppHandler builds the webhook receiver from the environment.
func (s *repoServer) githubAppHandler() (http.Handler, error) {
	appID, keyFile, secret := os.Getenv(githubAppIDEnv), os.Getenv(githubAppKeyEnv), os.Getenv(githubAppSecretEnv)
	if appID == "" || keyFile == "" || secret == "" {
		return nil, fmt.Errorf("--github-app needs %s, %s and %s", githubAppIDEnv, githubAppKeyEnv, githubAppSecretEnv)
	}
	pem, err := os.ReadFile(filepath.Clean(keyFile)) //nolint:gosec // G304: the owner's own key file, named in their environment
	if err != nil {
		return nil, fmt.Errorf("--github-app: %w", err)
	}
	key, err := githubapp.ParsePrivateKey(pem)
	if err != nil {
		return nil, err
	}
	return &githubapp.Receiver{
		Secret:  secret,
		Client:  &githubapp.Client{API: os.Getenv(githubAppAPIEnv), AppID: appID, Key: key, Restrictions: s.g.Config().Restrictions},
		Analyze: s.analyzePR,
		Logf:    func(format string, args ...any) { s.logger.Warn(fmt.Sprintf(format, args...)) },
	}, nil
}

// servedRepoFor is the served repository whose origin is ownerRepo
// ("owner/name"), by the tail of its remote URL.
func (s *repoServer) servedRepoFor(ctx context.Context, ownerRepo string) (servedRepo, bool) {
	for _, r := range s.repos {
		out, err := gitexec.Command(ctx, r.Root, "remote", "get-url", "origin").Output()
		if err != nil {
			continue
		}
		url := strings.TrimSuffix(strings.TrimSpace(string(out)), ".git")
		if strings.EqualFold(url, ownerRepo) || strings.HasSuffix(strings.ToLower(url), "/"+strings.ToLower(ownerRepo)) ||
			strings.HasSuffix(strings.ToLower(url), ":"+strings.ToLower(ownerRepo)) {
			return r, true
		}
	}
	return servedRepo{}, false
}

// analyzePR is pr-impact on the served clone of pr's repository.
func (s *repoServer) analyzePR(ctx context.Context, pr githubapp.PullRequest) (githubapp.Result, error) {
	repo, ok := s.servedRepoFor(ctx, pr.Repo)
	if !ok {
		return githubapp.Result{}, fmt.Errorf("%s is not a served repository", pr.Repo)
	}
	cfg, err := config.Load(repo.Root)
	if err != nil {
		return githubapp.Result{}, err
	}
	if cfg.ProjectName == "" {
		cfg.ProjectName = repo.ID
	}
	g := s.g.cloneForBackground(0, false)
	g.background = false
	g.Project, g.cfg, g.dbOverride = repo.Root, cfg, repo.DBPath

	// The pull request's commits are not on any branch the sync fetches.
	ref := "refs/graphlume/pr/" + strconv.Itoa(pr.Number)
	if out, err := gitStep(ctx, repo.Root, "fetch", "--quiet", "origin", "+pull/"+strconv.Itoa(pr.Number)+"/head:"+ref); err != nil {
		return githubapp.Result{}, fmt.Errorf("git fetch pull request: %w: %s", err, out)
	}
	git, err := acquiregit.Open(repo.Root)
	if err != nil {
		return githubapp.Result{}, err
	}
	base := pr.BaseSHA
	if base == "" {
		base = resolveDefaultBase(ctx, git)
	}

	sess, err := openQuery(ctx, g)
	if err != nil {
		return githubapp.Result{}, err
	}
	defer sess.close()
	deps := capability.NewDeps(sess.reg, graph.NewForRun(sess.db, sess.runID))
	rep, err := impact.AnalyzeDiff(ctx, deps, sess.runID, impact.DiffRequest{
		Changes: git, BaseRev: base, HeadRev: pr.HeadSHA, Runs: sess.reg, Revisions: git,
		IndexRoot: canonicalRoot(repo.Root),
		Options:   impact.Options{MinConfidence: impact.DefaultMinConfidence},
	})
	if err != nil {
		return githubapp.Result{}, fmt.Errorf("analyze diff between %s and %s: %w", base, pr.HeadSHA, err)
	}
	verdict, _, err := prVerdict(ctx, g, sess, git, base, pr.HeadSHA, "", rep)
	if err != nil {
		return githubapp.Result{}, err
	}
	res := githubapp.Result{Verdict: githubapp.Verdict{Verdict: verdict.Verdict, Reasons: verdict.Reasons}}
	if !rep.RevisionMatchesRange {
		res.Details = "The index was built at " + rep.IndexedRevision + ", not at this pull request's base or head, so the impact is approximate."
	}
	gf, _, gerr := collectGuardFindings(ctx, g, base, 5)
	if gerr != nil && !errors.Is(gerr, context.Canceled) {
		return res, nil // the verdict stands; the annotations are an extra
	}
	for _, f := range gf {
		level := "warning"
		if strings.EqualFold(f.Severity, "error") || strings.EqualFold(f.Severity, "block") {
			level = "failure"
		}
		res.Annotations = append(res.Annotations, githubapp.Annotation{
			Path: f.FilePath, Line: f.Line, EndLine: f.Line, Level: level, Title: f.RuleID, Message: f.Message,
		})
	}
	return res, nil
}
