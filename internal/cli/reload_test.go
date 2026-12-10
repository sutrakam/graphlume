//go:build !windows

package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"testing"
	"time"

	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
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
	go reloadTokensOn(ctx, ch, g, team, base, nil, path, info)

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

// TestConfigReloadAudited: a reload that changes the tokens file writes one
// config_change line holding the SHA-256 of the old and the new file, and
// neither the tokens nor the file's content.
func TestConfigReloadAudited(t *testing.T) {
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
	auditPath := filepath.Join(t.TempDir(), "audit.jsonl")
	base, closeServer, err := openAgentServer(ctx, g, agentServerOptions{AuditPath: auditPath})
	if err != nil {
		t.Fatal(err)
	}
	defer closeServer()

	oldTok, newTok := mustToken(t), mustToken(t)
	path := writeTokensFile(t, 0o600, entryLine(t, "old", oldTok, "minimal", ""))
	oldRaw, _ := os.ReadFile(path)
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
	go reloadTokensOn(ctx, ch, g, team, base, nil, path, info)

	newRaw := []byte(entryLine(t, "new", newTok, "minimal", "") + "\n")
	if err := os.WriteFile(path, newRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := sendReload(os.Getpid()); err != nil {
		t.Fatal(err)
	}
	sum := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

	var line string
	deadline := time.Now().Add(10 * time.Second)
	for line == "" {
		if time.Now().After(deadline) {
			t.Fatal("no config_change line in the audit log")
		}
		data, _ := os.ReadFile(auditPath)
		for _, l := range strings.Split(string(data), "\n") {
			if strings.Contains(l, `"config_change"`) {
				line = l
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	var ev devmcp.ConfigChangeEvent
	if err := json.Unmarshal([]byte(line), &ev); err != nil {
		t.Fatal(err)
	}
	if ev.What != "tokens_file" || ev.OldSHA256 != sum(oldRaw) || ev.NewSHA256 != sum(newRaw) {
		t.Errorf("config_change = %+v, want tokens_file %s -> %s", ev, sum(oldRaw), sum(newRaw))
	}
	for _, secret := range []string{oldTok, newTok, string(newRaw)} {
		if strings.Contains(line, strings.TrimSpace(secret)) {
			t.Errorf("the config_change line contains file content or a token: %s", line)
		}
	}
}

// TestConfigReloadAuditedWithoutABaseServer: serve --all has no base tool
// server; its own audit log still gets the config_change line of a reloaded
// tokens file.
func TestConfigReloadAuditedWithoutABaseServer(t *testing.T) {
	g := &Global{Quiet: true}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	path := writeTokensFile(t, 0o600, entryLine(t, "old", mustToken(t), "minimal", ""))
	tokens, _, err := loadTokensFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info := restapi.Info{Version: "test"}
	team, closeTeam, err := buildTeamAccess(ctx, nil, tokens, info)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTeam()
	var buf bytes.Buffer
	lw := &lockedWriter{w: &buf}
	audit := devmcp.NewAuditLog(lw)
	ch := make(chan os.Signal, 1)
	go reloadTokensOn(ctx, ch, g, team, nil, audit, path, info)

	if err := os.WriteFile(path, []byte(entryLine(t, "new", mustToken(t), "minimal", "")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ch <- os.Interrupt
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		lw.mu.Lock()
		got := buf.String()
		lw.mu.Unlock()
		if strings.Contains(got, `"event":"config_change"`) && strings.Contains(got, `"what":"tokens_file"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no config_change line after the reload: %q", got)
		}
	}
}
