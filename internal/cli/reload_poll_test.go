package cli

import (
	"context"
	"io"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/restapi"
)

// TestTokenFileReloadedOnChange: with no reload signal at all (the Windows
// case), a change to the tokens file's modification time is picked up by the
// poll: the added token is accepted and the removed one refused. So is a
// change made after the tokens were loaded and before the polling starts.
func TestTokenFileReloadedOnChange(t *testing.T) {
	t.Run("while polling", func(t *testing.T) { testTokenFileReloaded(t, false) })
	t.Run("before polling starts", func(t *testing.T) { testTokenFileReloaded(t, true) })
}

func testTokenFileReloaded(t *testing.T, changeFirst bool) {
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

	prev := tokenPollInterval
	tokenPollInterval = 20 * time.Millisecond
	defer func() { tokenPollInterval = prev }()
	never := make(chan os.Signal)
	poll := func() { go reloadTokensOn(ctx, never, g, team, base, nil, path, info) }
	if !changeFirst {
		poll()
		time.Sleep(5 * tokenPollInterval) // past the first check
	}

	accepts := func(tok string) bool {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		_, p := team.authenticate(r)
		return p != nil
	}
	if !accepts(oldTok) || accepts(newTok) {
		t.Fatal("before the change: want old accepted, new refused")
	}
	if err := os.WriteFile(path, []byte(entryLine(t, "new", newTok, "minimal", "")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if changeFirst {
		poll()
	}
	deadline := time.Now().Add(10 * time.Second)
	for !accepts(newTok) {
		if time.Now().After(deadline) {
			t.Fatal("timed out: the changed tokens file was not read again")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if accepts(oldTok) {
		t.Error("a token removed from the file is still accepted")
	}
}
