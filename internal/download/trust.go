package download

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"golang.org/x/net/http/httpproxy"
)

// CAFileEnv names a PEM file of extra root certificates GraphLume trusts for
// its own downloads, on top of the system pool: the certificate of a TLS
// inspecting proxy, say. Child Node processes are given it as
// NODE_EXTRA_CA_CERTS unless the user set that themselves.
const CAFileEnv = "GRAPHLUME_CA_FILE"

// RootCAs returns the pool a download trusts and a one-line description of
// where it came from. A GRAPHLUME_CA_FILE that cannot be read or holds no
// certificate is an error, never a silent fall back to the system pool: the
// user set it because the system pool does not work for them.
func RootCAs() (*x509.CertPool, string, error) {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	src := "system roots"
	file := strings.TrimSpace(os.Getenv(CAFileEnv))
	if file == "" {
		return pool, src, nil
	}
	b, err := os.ReadFile(file) //nolint:gosec // G304: the user named this file
	if err != nil {
		return nil, "", fmt.Errorf("%s=%s: %w", CAFileEnv, file, err)
	}
	if !pool.AppendCertsFromPEM(b) {
		return nil, "", fmt.Errorf("%s=%s holds no PEM certificate", CAFileEnv, file)
	}
	return pool, src + " + " + CAFileEnv + " (" + file + ")", nil
}

// tlsConfig is the TLS configuration every download uses. A broken
// GRAPHLUME_CA_FILE yields nil here; Verified reports the error itself.
func tlsConfig() *tls.Config {
	pool, _, err := RootCAs()
	if err != nil {
		return nil
	}
	return &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
}

// ChildEnv returns env with the trust GraphLume uses handed to a child Node
// process: NODE_EXTRA_CA_CERTS=$GRAPHLUME_CA_FILE when the user set the one
// and not the other. Nothing else is changed.
func ChildEnv(env []string) []string {
	file := strings.TrimSpace(os.Getenv(CAFileEnv))
	if file == "" {
		return env
	}
	for _, kv := range env {
		if strings.HasPrefix(kv, "NODE_EXTRA_CA_CERTS=") {
			return env
		}
	}
	return append(append([]string(nil), env...), "NODE_EXTRA_CA_CERTS="+file)
}

// ProxyReport says which proxy a request to target goes through, with any
// credentials removed: "direct" or the proxy's scheme://host:port.
func ProxyReport(target string) string {
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	// httpproxy reads the environment on every call; net/http's
	// ProxyFromEnvironment caches it for the life of the process.
	u, err := httpproxy.FromEnvironment().ProxyFunc()(req.URL)
	if err != nil {
		return "invalid proxy setting: " + err.Error()
	}
	if u == nil {
		return "direct"
	}
	clean := url.URL{Scheme: u.Scheme, Host: u.Host}
	return clean.String()
}
