package download

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func writeTestCA(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "graphlume test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRootCAsAddsGraphlumeCAFile(t *testing.T) {
	t.Setenv(CAFileEnv, writeTestCA(t))
	pool, src, err := RootCAs()
	if err != nil || pool == nil {
		t.Fatalf("RootCAs: %v", err)
	}
	if !strings.Contains(src, "GRAPHLUME_CA_FILE") {
		t.Fatalf("source = %q, want it to name GRAPHLUME_CA_FILE", src)
	}
}

func TestRootCAsRefusesUnreadableOrEmptyFile(t *testing.T) {
	t.Setenv(CAFileEnv, filepath.Join(t.TempDir(), "missing.pem"))
	if _, _, err := RootCAs(); err == nil {
		t.Fatal("a missing CA file was accepted silently")
	}
	empty := filepath.Join(t.TempDir(), "empty.pem")
	_ = os.WriteFile(empty, []byte("not a cert"), 0o600)
	t.Setenv(CAFileEnv, empty)
	if _, _, err := RootCAs(); err == nil {
		t.Fatal("a file with no certificate was accepted")
	}
}

func TestChildEnvExportsCAToNodeOnlyWhenUnset(t *testing.T) {
	ca := writeTestCA(t)
	t.Setenv(CAFileEnv, ca)
	env := ChildEnv([]string{"PATH=/bin"})
	if !slices.Contains(env, "NODE_EXTRA_CA_CERTS="+ca) {
		t.Fatalf("NODE_EXTRA_CA_CERTS not exported: %v", env)
	}
	env = ChildEnv([]string{"PATH=/bin", "NODE_EXTRA_CA_CERTS=/mine.pem"})
	if !slices.Contains(env, "NODE_EXTRA_CA_CERTS=/mine.pem") || slices.Contains(env, "NODE_EXTRA_CA_CERTS="+ca) {
		t.Fatalf("user's NODE_EXTRA_CA_CERTS overridden: %v", env)
	}
}

func TestProxyReportNamesEffectiveProxyWithoutCredentials(t *testing.T) {
	// The lower-case names are read when the upper-case ones are empty, so a
	// no_proxy covering the registry in the environment would bypass the
	// proxy. Cleared first: on Windows the names are one variable.
	t.Setenv("https_proxy", "")
	t.Setenv("no_proxy", "")
	t.Setenv("HTTPS_PROXY", "http://user:secret@proxy.example:3128")
	t.Setenv("NO_PROXY", "")
	r := ProxyReport("https://registry.npmjs.org/")
	if !strings.Contains(r, "proxy.example:3128") || strings.Contains(r, "secret") {
		t.Fatalf("report = %q", r)
	}
}
