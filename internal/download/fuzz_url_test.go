package download

import (
	"net/http"
	"net/netip"
	"net/url"
	"testing"
)

// dialsLoopback reports whether a request for u reaches this machine: the
// host net/http dials for it is the name localhost or a loopback address.
// It is written apart from loopback() so the two are compared.
func dialsLoopback(u *url.URL) bool {
	host := u.Hostname()
	if host == "localhost" {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.Unmap().IsLoopback()
}

// FuzzAllowedURL: a URL AllowedURL or AllowedLoopback lets through is https,
// or is plain http that net/http would dial on this machine; never plain http
// to anywhere else. AllowedLoopback implies AllowedURL. The redirect check
// reads the URL net/http followed back as a string (req.URL.String()), so a
// URL whose string form is allowed must be one whose own host is.
func FuzzAllowedURL(f *testing.F) {
	for _, s := range []string{
		"https://example.com/x", "http://127.0.0.1:8080/x", "http://localhost/x", "http://[::1]:9/x",
		"http://example.com/x", "http://127.0.0.1.example.com/x", "http://localhost.example.com/x",
		"ftp://127.0.0.1/x", "file:///etc/passwd", "://bad", "", "HTTP://LOCALHOST/", "http://localhost@evil.com/",
		"http://evil.com#@localhost/", "http://[::ffff:127.0.0.1]/", "http://[::1%25lo0]/", "http://127.1/",
		"http://0x7f.0.0.1/", "http://localhost./", "http:localhost", "http:///localhost", "//localhost/x",
		"http://%6c%6fcalhost/", "http://xn--localhost/", "http://127.0.0.1%2f@evil.com/",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		allowed, local := AllowedURL(s), AllowedLoopback(s)
		if local && !allowed {
			t.Fatalf("AllowedLoopback(%q) but not AllowedURL", s)
		}
		if !allowed {
			return
		}
		req, err := http.NewRequest(http.MethodGet, s, nil)
		if err != nil {
			t.Fatalf("AllowedURL(%q) but net/http cannot request it: %v", s, err)
		}
		switch req.URL.Scheme {
		case "https":
			if local {
				t.Fatalf("AllowedLoopback(%q) for an https URL", s)
			}
		case "http":
			if !dialsLoopback(req.URL) {
				t.Fatalf("AllowedURL(%q): plain http to %q, not this machine", s, req.URL.Host)
			}
		default:
			t.Fatalf("AllowedURL(%q) for scheme %q", s, req.URL.Scheme)
		}
		if again := req.URL.String(); AllowedURL(again) && req.URL.Scheme == "http" {
			p, err := url.Parse(again)
			if err != nil || p.Scheme != "http" || !dialsLoopback(p) {
				t.Fatalf("%q reads back as %q, allowed, which does not dial this machine", s, again)
			}
		}
	})
}
