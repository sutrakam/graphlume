package codehost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

func TestCodehostGitLabComment(t *testing.T) {
	var path, tok string
	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, tok = r.URL.EscapedPath(), r.Header.Get("PRIVATE-TOKEN")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	h := NewGitLab(srv.URL, security.Restrictions{})
	h.Token = "tok-1"
	if err := h.Comment(context.Background(), ChangeRef{Project: "acme/shop", Number: 7}, "hello"); err != nil {
		t.Fatal(err)
	}
	if path != "/api/v4/projects/acme%2Fshop/merge_requests/7/notes" || tok != "tok-1" || got["body"] != "hello" {
		t.Errorf("path=%q token=%q body=%v", path, tok, got)
	}
	if err := h.SetStatus(context.Background(), "acme/shop", "abc123", Status{State: StateSuccess, Name: "graphlume"}); err != nil {
		t.Fatal(err)
	}
	if path != "/api/v4/projects/acme%2Fshop/statuses/abc123" || got["state"] != "success" || got["name"] != "graphlume" {
		t.Errorf("status path=%q body=%v", path, got)
	}
}

func TestCodehostGitLabCommentNeedsToken(t *testing.T) {
	t.Setenv(GitLabTokenEnv, "")
	h := NewGitLab("http://127.0.0.1:1", security.Restrictions{})
	err := h.Comment(context.Background(), ChangeRef{Project: "a/b", Number: 1}, "x")
	if !errors.Is(err, ErrNoToken) {
		t.Fatalf("err = %v, want ErrNoToken", err)
	}
}

func TestCodehostGitLabRefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) }))
	defer srv.Close()
	h := NewGitLab(srv.URL, security.Restrictions{})
	h.Token = "t"
	if err := h.Comment(context.Background(), ChangeRef{Project: "a/b", Number: 1}, "x"); !errors.Is(err, ErrAPI) {
		t.Fatalf("err = %v, want ErrAPI", err)
	}
}

func TestCodehostGitLabFetchArtifactTokenStaysOnHost(t *testing.T) {
	payload := []byte("zipbytes")
	sum := sha256.Sum256(payload)
	var otherTok string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherTok = r.Header.Get("PRIVATE-TOKEN")
		_, _ = w.Write(payload)
	}))
	defer other.Close()
	var apiTok, apiPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiTok, apiPath = r.Header.Get("PRIVATE-TOKEN"), r.URL.EscapedPath()+"?"+r.URL.RawQuery
		// 127.0.0.1 with a different port is a different host.
		http.Redirect(w, r, other.URL+"/blob", http.StatusFound)
	}))
	defer srv.Close()
	h := NewGitLab(srv.URL, security.Restrictions{})
	h.Token = "secret"
	dest := filepath.Join(t.TempDir(), "a.zip")
	err := h.FetchArtifact(context.Background(), ArtifactRef{Project: "acme/shop", Ref: "main", Job: "graphlume-index", SHA256: hex.EncodeToString(sum[:])}, dest)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest); string(b) != string(payload) {
		t.Errorf("dest = %q", b)
	}
	if apiTok != "secret" || otherTok != "" {
		t.Errorf("token to instance %q, to redirect target %q", apiTok, otherTok)
	}
	if apiPath != "/api/v4/projects/acme%2Fshop/jobs/artifacts/main/download?job=graphlume-index" {
		t.Errorf("path = %q", apiPath)
	}
}
