package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/download"
	"github.com/sutrakam/graphlume/internal/gitexec"
	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/store"
	reposync "github.com/sutrakam/graphlume/internal/sync"
)

// `serve --all --sync` keeps every served repository current with its
// remote. Each is synced every sync.interval, and when a push webhook at
// /hooks/sync/<id> names it (signed with GRAPHLUME_SYNC_SECRET; without the
// secret there is no webhook, only the schedule). Pushes that arrive while
// a repository syncs fold into one more sync (internal/sync).
//
// One sync, under the repository's reindex.lock: git fetch, then a
// fast-forward of the checked-out branch to its upstream; when HEAD is then
// not the commit the index was built at, a copy of the index is updated in
// <db>.staging and swapped in (store.SwapStaging), and the serve pool moves
// later calls to the new generation while calls in flight finish on the old.

// syncSecretEnv names the webhook secret. It is read from the environment
// only, never from config, so it is not in a file that may be shared.
const syncSecretEnv = "GRAPHLUME_SYNC_SECRET" //nolint:gosec // G101: the name of an environment variable, not a credential

// syncLockWait bounds how long a sync waits for another writer of the same
// index; the next trigger tries again.
const syncLockWait = 2 * time.Minute

// syncGitTimeout bounds each git step of a sync (the fetch, then the
// fast-forward), so a stalled remote cannot hold the index lock.
var syncGitTimeout = 5 * time.Minute

// startSync starts the schedule under ctx and returns the webhook receiver,
// nil when no secret is set. The schedule ends with ctx.
func (s *repoServer) startSync(ctx context.Context, interval time.Duration) (http.Handler, error) {
	ids := make([]string, len(s.repos))
	for i, r := range s.repos {
		ids[i] = r.ID
	}
	sched := reposync.NewScheduler(ctx, reposync.Options{
		Interval: interval,
		Repos:    ids,
		Sync:     s.syncAndRecord,
		Logger:   s.logger,
	})
	go sched.Run()
	secret := os.Getenv(syncSecretEnv)
	if secret == "" {
		return nil, nil
	}
	hook, err := reposync.NewWebhook(secret, sched.Trigger)
	if err != nil {
		return nil, err
	}
	return hook, nil
}

// syncAndRecord is syncRepo, remembering whether it failed for the
// readiness probe (repoServer.ready).
func (s *repoServer) syncAndRecord(ctx context.Context, id string) error {
	err := s.syncRepo(ctx, id)
	switch {
	case err == nil:
		s.syncFailed.Delete(id)
	case ctx.Err() == nil:
		s.syncFailed.Store(id, err)
	}
	return err
}

// syncRepo is one sync of the served repository id.
func (s *repoServer) syncRepo(ctx context.Context, id string) error {
	repo, ok := s.byID[id]
	if !ok {
		return fmt.Errorf("repository %q is not served", id)
	}
	cfg, err := config.Load(repo.Root)
	if err != nil {
		return err
	}
	if cfg.ProjectName == "" {
		cfg.ProjectName = id
	}
	g := s.g.cloneForBackground(0, false)
	g.background = false
	g.Project, g.cfg, g.dbOverride = repo.Root, cfg, repo.DBPath

	lockPath := filepath.Join(filepath.Dir(repo.DBPath), "reindex.lock")
	lock, err := acquireIndexLock(ctx, lockPath, prioBackground, syncLockWait, cfg.Freshness.Fair())
	if err != nil {
		return err
	}
	defer func() { _ = lock.Unlock() }()

	forbiddenBy := indexer.DownloadsForbiddenBy(g.Config().Restrictions)
	if err := fetchFastForward(ctx, repo.Root, forbiddenBy); err != nil {
		return err
	}
	return stagedUpdate(ctx, g, repo.Root, repo.DBPath)
}

// fetchFastForward fetches root's remotes and moves the checked-out branch
// to its upstream when that is a fast-forward. A folder in no repository, or a
// repository with no remote or no upstream, is left as it is; one whose branch
// has diverged is an error (the server's clone is never merged or reset), and
// so is a `git remote` that fails: a sync that could not even list the
// remotes did not find nothing to fetch.
//
// git reaches the remote itself, not through internal/download, so the
// download restriction is applied here: forbiddenBy is what forbids downloads
// ("" when nothing does), and GRAPHLUME_OFFLINE is read directly. A remote on
// this machine (a path or file:// URL) is not the network and is fetched
// regardless. Each remote host gets its line in the network ledger before git
// starts, as a program that dials by itself does.
func fetchFastForward(ctx context.Context, root, forbiddenBy string) error {
	if outsideAnyRepository(root) {
		return nil
	}
	out, err := gitexec.Command(ctx, root, "remote").Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return fmt.Errorf("git remote: %w: %s", err, strings.TrimSpace(string(exitErr.Stderr)))
		}
		return fmt.Errorf("git remote: %w", err)
	}
	if strings.TrimSpace(string(out)) == "" {
		return nil // no remote configured: nothing to fetch from
	}
	if err := allowRemoteFetch(ctx, root, strings.Fields(string(out)), forbiddenBy); err != nil {
		return err
	}
	if out, err := gitStep(ctx, root, "fetch", "--quiet", "--prune"); err != nil {
		return fmt.Errorf("git fetch: %w: %s", err, out)
	}
	if err := gitexec.Command(ctx, root, "rev-parse", "--verify", "--quiet", "@{upstream}").Run(); err != nil {
		return nil //nolint:nilerr // a detached HEAD or a branch with no upstream
	}
	if out, err := gitStep(ctx, root, "merge", "--ff-only", "--quiet", "@{upstream}"); err != nil {
		return fmt.Errorf("fast-forward to upstream: %w: %s", err, out)
	}
	return nil
}

// gitStep runs one git step of a sync under its own deadline of
// syncGitTimeout, returning its trimmed output.
func gitStep(ctx context.Context, root string, args ...string) (string, error) {
	stepCtx, cancel := context.WithTimeout(ctx, syncGitTimeout)
	defer cancel()
	out, err := gitexec.Command(stepCtx, root, args...).CombinedOutput()
	if err != nil && errors.Is(stepCtx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("timed out after %s", syncGitTimeout)
	}
	return strings.TrimSpace(string(out)), err
}

// stagedUpdate brings the index at dbPath up to date with root without
// writing to it: the update runs on a copy in the staging file, which is
// then swapped in. When the index already names HEAD's commit, nothing is
// copied; when the update changed no file and HEAD's commit is the one the
// index names, nothing is swapped. A new HEAD whose commits touch no indexed
// file is still swapped in, so the index records it and the next sync skips
// the copy. The caller holds the index lock.
func stagedUpdate(ctx context.Context, g *Global, root, dbPath string) error {
	live, err := openWritableCurrent(ctx, dbPath)
	if err != nil {
		return err
	}
	current, err := registry.New(live).CurrentRun(ctx)
	if err != nil {
		_ = live.Close()
		if errors.Is(err, registry.ErrNoCommittedRun) {
			return fmt.Errorf("%s has no index yet: run 'graphlume index' in it once", root)
		}
		return err
	}
	if head := headRevision(ctx, root); head != "" && head == current.GitRevision {
		return live.Close()
	}
	staging, err := store.CopyToStaging(ctx, live)
	if cerr := live.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	changed, err := updateStaging(ctx, g, root, staging)
	if err != nil || !changed {
		_, _ = store.PrepareStaging(dbPath) // clears the staging files
		return err
	}
	return store.SwapStaging(dbPath)
}

// updateStaging runs an incremental update on the staging copy and closes
// it, reporting whether any file or the recorded commit changed.
func updateStaging(ctx context.Context, g *Global, root, staging string) (bool, error) {
	db, err := openWritable(ctx, g, staging)
	if err != nil {
		return false, err
	}
	changed, err := refreshStaging(ctx, g, root, db)
	// Closed before the swap: the close checkpoints the staging log into
	// the one file SwapStaging renames.
	if cerr := db.Close(); err == nil {
		err = cerr
	}
	return changed, err
}

func refreshStaging(ctx context.Context, g *Global, root string, db *store.DB) (bool, error) {
	reg := registry.New(db)
	current, err := reg.CurrentRun(ctx)
	if err != nil {
		return false, fmt.Errorf("read the staging index: %w", err)
	}
	before := current.GitRevision
	walker, err := fs.NewWalker(root, g.Config())
	if err != nil {
		return false, fmt.Errorf("prepare discovery: %w", err)
	}
	stats, _, err := refreshIndex(ctx, reg, current, walker, root, false, g.compactPolicy(), g.semanticRuntime(), g)
	if err != nil {
		return false, fmt.Errorf("update the staging index: %w", err)
	}
	// refreshIndex stamps HEAD's commit on the run when it moved.
	return stats.Added+stats.Modified+stats.Deleted > 0 || current.GitRevision != before, nil
}

// allowRemoteFetch refuses a fetch the download restriction forbids and
// records each remote host in the network ledger. A fetch that cannot be
// recorded is not made.
func allowRemoteFetch(ctx context.Context, root string, remotes []string, forbiddenBy string) error {
	seen := map[string]bool{}
	for _, name := range remotes {
		out, err := gitexec.Command(ctx, root, "remote", "get-url", name).Output()
		if err != nil {
			continue // git fetch will say what is wrong with it
		}
		host := remoteHost(strings.TrimSpace(string(out)))
		if host == "" || seen[host] {
			continue
		}
		seen[host] = true
		if download.Offline() {
			return fmt.Errorf("%w: not running git fetch against %s", download.ErrOffline, host)
		}
		if forbiddenBy != "" {
			return fmt.Errorf("%w: %s sets %s: false; not running git fetch against %s",
				security.ErrRestricted, forbiddenBy, security.KeyAllowNetworkDownloads, host)
		}
		if err := download.RecordSubprocess("git", host, "git fetch"); err != nil {
			return err
		}
	}
	return nil
}

// remoteHost is the host a git remote URL names, without user, port or path;
// "" for a path or file:// URL, which is on this machine.
func remoteHost(url string) string {
	if rest, ok := strings.CutPrefix(url, "file://"); ok && rest != "" {
		return ""
	}
	if i := strings.Index(url, "://"); i >= 0 {
		host := url[i+3:]
		if j := strings.IndexAny(host, "/?#"); j >= 0 {
			host = host[:j]
		}
		if j := strings.LastIndex(host, "@"); j >= 0 {
			host = host[j+1:]
		}
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		return strings.ToLower(strings.Trim(host, "[]"))
	}
	// scp-like: [user@]host:path, unless the part before the colon is a path.
	if i := strings.Index(url, ":"); i > 0 && !strings.ContainsAny(url[:i], "/\\") {
		host := url[:i]
		if j := strings.LastIndex(host, "@"); j >= 0 {
			host = host[j+1:]
		}
		return strings.ToLower(host)
	}
	return ""
}
