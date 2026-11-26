package indexer

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

// TestOfflineProvisioningNeverDialsOrAsks: under GRAPHLUME_OFFLINE=1 an
// indexer that is not installed is refused before anyone is asked and before
// any request, on every channel, with an error that names the variable.
func TestOfflineProvisioningNeverDialsOrAsks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv(download.OfflineEnv, "1")
	var calls int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&calls, 1)
		_, _ = w.Write([]byte("binary"))
	}))
	defer ts.Close()

	var asked int
	prompt := func(context.Context, ProvisionRequest) (bool, error) { asked++; return true, nil }
	pins := []Pin{
		{Indexer: SCIPClang, Language: LangCPP, Version: "0.5.0", Binary: "scip-clang", Channel: ChannelStandaloneRelease,
			ReleaseURL: ts.URL, ReleaseSHA256: sha256Of("binary")},
		{Indexer: SCIPGo, Language: LangGo, Version: "v0.1.0", Binary: "scip-go", Channel: ChannelGoInstall, Module: "example.com/scip-go"},
	}
	for _, pin := range pins {
		for _, policy := range []config.ProvisionPolicy{config.ProvisionAuto, config.ProvisionPrompt} {
			r := newFakeRunner("go")
			p := &Provisioner{Runner: r, Policy: policy, Prompt: prompt, AssumeYes: true, Audit: &MemoryAudit{}}
			_, err := p.Ensure(context.Background(), pin)
			if !errors.Is(err, download.ErrOffline) {
				t.Errorf("%s/%s: err = %v, want ErrOffline", pin.Indexer, policy, err)
			}
			if len(r.calls()) != 0 {
				t.Errorf("%s/%s: ran %d commands while offline", pin.Indexer, policy, len(r.calls()))
			}
		}
	}
	if asked != 0 || atomic.LoadInt32(&calls) != 0 {
		t.Errorf("asked %d times and made %d requests while offline", asked, calls)
	}
}
