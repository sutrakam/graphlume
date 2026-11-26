//go:build !windows

package cli

import (
	"context"
	"io"
	"net/http/httptest"
	"os"
	"os/signal"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/restapi"
)

// TestReloadReadsTheTokensFileAgain: after graphlume reload (SIGHUP), a token
// added to the file is accepted and a removed one refused; a file that no
// longer parses leaves the loaded tokens in place.
func TestReloadReadsTheTokensFileAgain(t *testing.T) {
	root := queryFixture(t)
	g := &Global{Project: root, Quiet: true}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", root, "--quiet", "version"})
	cmd.SetOut(io.Discard)
	if err := g.setup(cmd); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	base, closeServer, err := openAgentServer(ctx, g, agentServerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer closeServer()

	oldTok, newTok := mustToken(t), mustToken(t)
	path := writeTokensFile(t, 0o600, entryLine(t, "old", oldTok, "minimal", ""))
	tokens, _, err := loadTokensFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info := restapi.Info{Project: "fixture", Version: "test"}
	team, closeTeam, err := buildTeamAccess(ctx, base, tokens, info)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTeam()

	ch := make(chan os.Signal, 1)
	notifyReload(ch)
	defer signal.Stop(ch)
	go reloadTokensOn(ctx, ch, g, team, base, path, info)

	accepts := func(tok string) bool {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		_, p := team.authenticate(r)
		return p != nil
	}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for: %s", what)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if !accepts(oldTok) || accepts(newTok) {
		t.Fatal("before the reload: want old accepted, new refused")
	}

	if err := os.WriteFile(path, []byte(entryLine(t, "new", newTok, "minimal", "")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := sendReload(os.Getpid()); err != nil {
		t.Fatal(err)
	}
	waitFor("the new token accepted", func() bool { return accepts(newTok) })
	if accepts(oldTok) {
		t.Error("a token removed from the file is still accepted after the reload")
	}

	if err := os.WriteFile(path, []byte("{not json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := team.cur.Load()
	if err := sendReload(os.Getpid()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if team.cur.Load() != before || !accepts(newTok) {
		t.Error("a malformed file replaced the loaded tokens")
	}
}
