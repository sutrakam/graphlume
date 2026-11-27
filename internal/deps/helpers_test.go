package deps

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"sync/atomic"
	"testing"
)

// writeModule lays out a module in a module cache the way the go command
// left it: the extracted tree, plus the minimum it needs to report the
// tree's directory without fetching anything, the go.mod under
// cache/download and the .ziphash that marks the extraction complete.
func writeModule(t *testing.T, modcache, module, version string, files map[string]string) {
	t.Helper()
	dir := filepath.Join(modcache, filepath.FromSlash(module)+"@"+version)
	gomod := "module " + module + "\n\ngo 1.21\n"
	writeTree(t, dir, files)
	writeFile(t, filepath.Join(dir, "go.mod"), gomod)
	dl := filepath.Join(modcache, "cache", "download", filepath.FromSlash(module), "@v")
	writeFile(t, filepath.Join(dl, version+".mod"), gomod)
	writeFile(t, filepath.Join(dl, version+".ziphash"), "h1:fixture\n")
}

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		writeFile(t, filepath.Join(dir, filepath.FromSlash(name)), body)
	}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// goEnv is the environment the go command runs with in a test: the real one
// with the module cache pointed at modcache.
func goEnv(modcache string) []string {
	return append(os.Environ(), "GOMODCACHE="+modcache)
}

// trap is a server standing in for every network endpoint the go command
// could reach: the module proxy, the checksum database and an HTTP proxy. A
// request to it is a download attempt.
type trap struct {
	srv  *httptest.Server
	hits atomic.Int64
}

func newTrap(t *testing.T) *trap {
	t.Helper()
	tr := &trap{}
	tr.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		tr.hits.Add(1)
		http.Error(w, "downloads are forbidden in this test", http.StatusForbidden)
	}))
	t.Cleanup(tr.srv.Close)
	return tr
}

// hostileEnv is an environment that would download if any of it were
// honoured: a reachable proxy, a checksum database, a toolchain switch, VCS
// fetches allowed and vendoring forced.
func (tr *trap) hostileEnv(modcache string) []string {
	return append(os.Environ(),
		"GOMODCACHE="+modcache,
		"GOPROXY="+tr.srv.URL,
		"GOSUMDB=sum.golang.org",
		"GONOSUMDB=",
		"GOVCS=*:all",
		"GOTOOLCHAIN=go1.999.0",
		"GOFLAGS=-mod=vendor",
		"GOWORK=",
		"HTTP_PROXY="+tr.srv.URL,
		"HTTPS_PROXY="+tr.srv.URL,
		"http_proxy="+tr.srv.URL,
		"https_proxy="+tr.srv.URL,
	)
}

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".graphlume", "deps.db")
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, path
}

func importPaths(c []Candidate) []string {
	var out []string
	for _, x := range c {
		out = append(out, x.ImportPath)
	}
	sort.Strings(out)
	return out
}

func symbolNames(r Result) []string {
	var out []string
	for _, s := range r.Symbols {
		if s.Container != "" {
			out = append(out, s.Container+"."+s.Name)
			continue
		}
		out = append(out, s.Name)
	}
	return out
}

func lookup(t *testing.T, s *Store, q Query) Result {
	t.Helper()
	r, err := s.Lookup(context.Background(), q)
	if err != nil {
		t.Fatalf("Lookup(%+v): %v", q, err)
	}
	return r
}

func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(dir, func(p string, _ os.DirEntry, err error) error {
		if err == nil && p != dir {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return out
}
