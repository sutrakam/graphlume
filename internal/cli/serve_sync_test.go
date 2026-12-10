package cli

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/gitexec"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	reposync "github.com/satyendrakumarsingh/graphlume/internal/sync"
)

// TestServeAllSyncStagesAndSwaps: a sync of one served repository builds
// the update in the staging file and swaps it in, so the next call answers
// from the new generation; a sync that finds nothing new swaps nothing.
func TestServeAllSyncStagesAndSwaps(t *testing.T) {
	base, rs := serveAllFixtureWith(t, multirepo.RuntimePoolConfig{})
	alpha := rs.byID["alpha"]

	if code, body := restDo(t, http.MethodPost, base+"/r/alpha/api/v1/tools/search", `{"query":"gammaFn"}`, allBearer); code != http.StatusOK || strings.Contains(body, "gamma.go") {
		t.Fatalf("before the sync: %d\n%s", code, body)
	}
	writeFiles(t, alpha.Root, map[string]string{"gamma.go": "package main\n\nfunc gammaFn() {}\n"})

	gen := store.CurrentGeneration(alpha.DBPath)
	if err := rs.syncRepo(context.Background(), "alpha"); err != nil {
		t.Fatal(err)
	}
	if !gen.Replaced() {
		t.Fatal("the sync did not swap a new generation in")
	}
	if _, err := os.Stat(store.StagingPath(alpha.DBPath)); !os.IsNotExist(err) {
		t.Fatalf("the staging file outlived the swap: %v", err)
	}
	if code, body := restDo(t, http.MethodPost, base+"/r/alpha/api/v1/tools/search", `{"query":"gammaFn"}`, allBearer); code != http.StatusOK || !strings.Contains(body, "gamma.go") {
		t.Fatalf("after the sync the new symbol is not answered: %d\n%s", code, body)
	}

	gen = store.CurrentGeneration(alpha.DBPath)
	if err := rs.syncRepo(context.Background(), "alpha"); err != nil {
		t.Fatal(err)
	}
	if gen.Replaced() {
		t.Error("a sync with nothing new swapped the index")
	}
	if _, err := os.Stat(store.StagingPath(alpha.DBPath)); !os.IsNotExist(err) {
		t.Errorf("a sync with nothing new left a staging file: %v", err)
	}
}

// TestServeAllSyncHookRoute: the push webhook is answered without the
// bearer token (a hosting service cannot send it) but only with the secret.
func TestServeAllSyncHookRoute(t *testing.T) {
	_, rs := serveAllFixtureWith(t, multirepo.RuntimePoolConfig{})
	var got []string
	hook, err := reposync.NewWebhook("s3cret", func(id string) bool {
		got = append(got, id)
		return rs.byID[id].ID != ""
	})
	if err != nil {
		t.Fatal(err)
	}
	h := newHTTPHandler(nil, nil, httpServeOptions{Token: testToken, Repos: rs, SyncHook: hook}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)

	if code, _ := restDo(t, http.MethodPost, ts.URL+reposync.HookPrefix+"alpha", `{}`, allBearer); code != http.StatusUnauthorized {
		t.Errorf("hook with only the bearer token: %d, want 401", code)
	}
	if code, _ := restDo(t, http.MethodPost, ts.URL+reposync.HookPrefix+"alpha", `{}`, map[string]string{reposync.HeaderLabToken: "s3cret"}); code != http.StatusAccepted {
		t.Errorf("hook with the secret: %d, want 202", code)
	}
	if len(got) != 1 || got[0] != "alpha" {
		t.Errorf("triggered %v, want [alpha]", got)
	}
}

// TestFetchFastForward: a sync moves the server's clone to what was pushed
// to its upstream, and leaves a repository with no remote alone.
func TestFetchFastForward(t *testing.T) {
	ctx := context.Background()
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := gitexec.Command(ctx, dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "init.defaultBranch=main"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	tmp := t.TempDir()
	origin, clone, work := tmp+"/origin.git", tmp+"/clone", tmp+"/work"
	git(tmp, "init", "--bare", "--quiet", origin)
	git(tmp, "clone", "--quiet", origin, work)
	writeFiles(t, work, map[string]string{"a.go": "package a\n"})
	git(work, "add", ".")
	git(work, "commit", "--quiet", "-m", "one")
	git(work, "push", "--quiet", "origin", "HEAD:main")
	git(tmp, "clone", "--quiet", "--branch", "main", origin, clone)

	writeFiles(t, work, map[string]string{"b.go": "package a\n"})
	git(work, "add", ".")
	git(work, "commit", "--quiet", "-m", "two")
	git(work, "push", "--quiet", "origin", "HEAD:main")
	want := git(work, "rev-parse", "HEAD")

	if err := fetchFastForward(ctx, clone); err != nil {
		t.Fatal(err)
	}
	if got := git(clone, "rev-parse", "HEAD"); got != want {
		t.Fatalf("clone HEAD %s after the sync; want %s", got, want)
	}
	if err := fetchFastForward(ctx, t.TempDir()); err != nil {
		t.Fatalf("a folder with no remote: %v", err)
	}
}
