package cli

import "testing"

// The front door's 'index' and 'status' actions need an index runner; a
// serve that may write the index (CheckEdits) gets one, a read-only server
// and the portal do not.
func TestServeIndexerWiring(t *testing.T) {
	if serveIndexer(agentServerOptions{CheckEdits: true}, t.TempDir()) == nil {
		t.Fatal("a serve that writes the index has no index runner: the front door's 'index' action answers unsupported")
	}
	if serveIndexer(agentServerOptions{}, t.TempDir()) != nil {
		t.Fatal("a server that never writes the index was given an index runner")
	}
	if serveIndexer(agentServerOptions{CheckEdits: true, ReadOnly: true}, t.TempDir()) != nil {
		t.Fatal("a read-only server was given an index runner")
	}
}
