package cli

import (
	"bufio"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A relay with an unknown --tool-profile is refused before it starts a
// server that could only fail where nobody sees it.
func TestSharedRelayFlagsRefuseUnknownToolProfile(t *testing.T) {
	if _, err := sharedRelayFlags("", "nosuch", "", false, false, true); err == nil || !strings.Contains(err.Error(), "--tool-profile") {
		t.Fatalf("unknown tool profile: %v, want an error naming --tool-profile", err)
	}
	if _, err := sharedRelayFlags("", "scout", "", false, false, true); err != nil {
		t.Fatalf("scout: %v", err)
	}
}

// A server that never answers is reported with the log it writes to.
func TestRelayNamesServeLogWhenServerDoesNotAnswer(t *testing.T) {
	sock := sharedSocketForTest(t)
	prevWait, prevStart := sharedStartWait, startSharedDaemon
	sharedStartWait = 300 * time.Millisecond
	startSharedDaemon = func(string, sharedFlags) error { return nil }
	t.Cleanup(func() { sharedStartWait, startSharedDaemon = prevWait, prevStart })
	err := relayShared(context.Background(), sock, t.TempDir(), sharedTestFlags, strings.NewReader(""), io.Discard, nil)
	if err == nil || !strings.Contains(err.Error(), filepath.Join(filepath.Dir(sock), "serve.log")) {
		t.Fatalf("relay to a server that never answers: %v, want an error naming serve.log", err)
	}
}

// A server that closes a connection before answering it (it was exiting
// idle as it took the connection) does not fail the client: the relay
// starts a fresh server, once.
func TestRelayRetriesWhenServerClosesBeforeAnswering(t *testing.T) {
	a, _ := twoProjects(t)
	sock := sharedSocketForTest(t)
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		_, _ = bufio.NewReader(conn).ReadString('\n')
		_ = ln.Close()
		_ = conn.Close()
	}()
	g := globalFor(t, a, "")
	var started atomic.Int32
	prev := startSharedDaemon
	startSharedDaemon = func(path string, _ sharedFlags) error {
		started.Add(1)
		startSharedForTest(t, g, path)
		return nil
	}
	t.Cleanup(func() { startSharedDaemon = prev })

	cs := relayClient(t, sock, a)
	if text := overviewText(t, cs); !strings.Contains(text, "alphaproj") {
		t.Fatalf("client after a server closed early got:\n%s", text)
	}
	if n := started.Load(); n != 1 {
		t.Errorf("the relay started %d servers, want 1", n)
	}
}

// Two spellings of one repository (through a symbolic link) share one
// runtime: one index handle and one writer.
func TestSharedServerOneRuntimePerRepositorySpelling(t *testing.T) {
	a, _ := twoProjects(t)
	link := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(a, link); err != nil {
		t.Skip("symbolic links unavailable:", err)
	}
	sock := sharedSocketForTest(t)
	s := startSharedForTest(t, globalFor(t, a, ""), sock)
	_ = overviewText(t, relayClient(t, sock, a))
	_ = overviewText(t, relayClient(t, sock, link))
	if n := s.builds.Load(); n != 1 {
		t.Errorf("%d runtimes built for two spellings of one repository, want 1", n)
	}
}

// An index swapped under a repository's runtime is followed by that
// runtime, for its open sessions and new ones alike: a new client does not
// get a second runtime (and a second writer) beside the old one.
func TestSharedServerKeepsOneRuntimeAcrossIndexSwap(t *testing.T) {
	a, _ := twoProjects(t)
	sock := sharedSocketForTest(t)
	g := globalFor(t, a, "")
	s := startSharedForTest(t, g, sock)
	old := relayClient(t, sock, a)
	_ = overviewText(t, old)

	db := globalFor(t, a, a).DBPath()
	data, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	tmp := db + ".new"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, db); err != nil {
		t.Fatal(err)
	}

	if text := overviewText(t, relayClient(t, sock, a)); !strings.Contains(text, "alphaproj") {
		t.Fatalf("new client after the swap got:\n%s", text)
	}
	if text := overviewText(t, old); !strings.Contains(text, "alphaproj") {
		t.Fatalf("open client after the swap got:\n%s", text)
	}
	if n := s.builds.Load(); n != 1 {
		t.Errorf("%d runtimes built for one repository across an index swap, want 1", n)
	}
}

// A relative --audit-log is each repository's own, as with stdio serve, and
// opened with the configuration loaded at that repository; repositories
// naming one file share one writer.
func TestSharedServerAuditPerRepository(t *testing.T) {
	a, b := twoProjects(t)
	sock := sharedSocketForTest(t)
	opts := sharedTestOpts
	opts.AuditPath = filepath.Join(".graphlume", "audit.jsonl")
	// The server runs outside every repository, as the daemon does.
	s := startSharedWith(t, globalFor(t, t.TempDir(), ""), sock, opts)
	flags := sharedFlagsOf(opts)
	for _, root := range []string{a, b} {
		cs := relayClientFlags(t, sock, root, flags)
		_ = overviewText(t, cs)
		_ = cs.Close()
	}
	deadline := time.Now().Add(10 * time.Second)
	for _, root := range []string{a, b} {
		p := filepath.Join(root, ".graphlume", "audit.jsonl")
		for {
			if data, err := os.ReadFile(p); err == nil && strings.Contains(string(data), "overview") {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("no overview call recorded in %s", p)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	s.auditMu.Lock()
	n := len(s.audits)
	s.auditMu.Unlock()
	if n > 2 {
		t.Errorf("%d audit writers for two repositories' files, want at most 2", n)
	}
}
