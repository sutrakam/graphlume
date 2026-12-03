package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

func TestDoctorNetworkCheckNamesProxyAndCA(t *testing.T) {
	t.Setenv(download.CAFileEnv, "")
	c := networkTrustCheck()
	if c.Name != "network trust" || c.Status != "ok" || !strings.Contains(c.Detail, "system roots") || !strings.Contains(c.Detail, "proxy") {
		t.Fatalf("check = %+v", c)
	}
	t.Setenv(download.CAFileEnv, filepath.Join(t.TempDir(), "missing.pem"))
	c = networkTrustCheck()
	if c.Status != "fail" || c.Remedy == "" {
		t.Fatalf("a broken GRAPHLUME_CA_FILE did not fail: %+v", c)
	}
}
