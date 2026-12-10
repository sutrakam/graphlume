// Package download is GraphLume's one path for fetching a pinned file: over
// HTTPS (or loopback, for tests), resumed after a reset, size-capped, and kept
// only when its SHA-256 matches the pin. Indexer provisioning and the opt-in
// semantic model both download through it, and both honour GRAPHLUME_OFFLINE
// here, before anything is dialled.
package download

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/errs"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// OfflineEnv names the variable that forbids every download: set to 1 (or
// true, yes, on), nothing is fetched and the caller says what to do instead.
const OfflineEnv = security.OfflineEnv

// Offline reports whether GRAPHLUME_OFFLINE forbids network access.
func Offline() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(OfflineEnv))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// TestNetworkEnv lets a test that truly needs the network say so. Without
// it, a download under `go test` may only reach a loopback test server.
const TestNetworkEnv = "GRAPHLUME_TEST_NETWORK"

// ErrNetworkInTest is a test reaching for the network.
var ErrNetworkInTest = errors.New("download: a test tried to reach the network; use a loopback test server, GRAPHLUME_OFFLINE=1, or GRAPHLUME_TEST_NETWORK=1")

// networkBlockedInTest reports whether u is a non-loopback download inside a
// test binary that did not opt in.
func networkBlockedInTest(u string) bool {
	if !testing.Testing() || os.Getenv(TestNetworkEnv) == "1" {
		return false
	}
	p, err := url.Parse(u)
	return err != nil || !loopback(p.Hostname())
}

var (
	// ErrOffline means GRAPHLUME_OFFLINE is set and the file was not fetched.
	ErrOffline = errors.New(OfflineEnv + "=1 forbids network access")

	// ErrChecksumMismatch means the bytes are not the pinned file: a wrong
	// SHA-256 or a wrong size. Not retried, because nothing a retry can do
	// makes a compromised or stale source right.
	ErrChecksumMismatch = errors.New("download: file does not match its pinned SHA-256")

	// ErrInsecureURL means the URL is neither https nor a loopback address.
	ErrInsecureURL = errors.New("only https:// URLs (or http:// to a loopback address) are fetched")

	// ErrTooLarge means a download whose size is not pinned sent more than
	// MaxBytes. Not retried: the server would send the same again.
	ErrTooLarge = errors.New("download: file exceeds the size limit")
)

// MaxBytes bounds one download whose size is not pinned.
const MaxBytes = 500 << 20 // 500 MiB

// attempts bounds the retries of one download.
const attempts = 4

// Request is one pinned file to fetch.
type Request struct {
	URL    string
	SHA256 string
	// SHA512 is an npm-style Subresource Integrity string, "sha512-<base64>".
	// At least one of SHA256 and SHA512 must be set; when both are, both
	// must match.
	SHA512 string
	// Dest is where the bytes are written: a temporary name the caller
	// renames into place once Verified returns nil. It is removed on every
	// failure.
	Dest string
	Mode os.FileMode
	// What names the file in errors.
	What string
	// Size is the exact pinned size, or 0 when only the digest is pinned (the
	// body is then capped at MaxBytes).
	Size int64
	// Restrictions are the machine's tighten-only limits. Callers check
	// them first, to say what to do instead; this is the last check before
	// anything is dialled.
	Restrictions security.Restrictions
	// Header is sent with the request to URL's own host only: a redirect to
	// another host (object storage behind an artifact URL) never sees it,
	// so a token placed here cannot leak across a redirect.
	Header http.Header
}

// AllowedURL reports whether u may be fetched: https anywhere, or plain http
// only to a host that is exactly a loopback name.
func AllowedURL(u string) bool {
	p, err := url.Parse(u)
	if err != nil || p.Host == "" {
		return false
	}
	switch p.Scheme {
	case "https":
		return true
	case "http":
		return loopback(p.Hostname())
	}
	return false
}

// AllowedLoopback reports whether u is plain http to a loopback address:
// a file served from this machine (an offline bundle), not the network, so
// GRAPHLUME_OFFLINE does not forbid it.
func AllowedLoopback(u string) bool {
	p, err := url.Parse(u)
	return err == nil && p.Scheme == "http" && loopback(p.Hostname())
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Verified downloads r.URL to r.Dest and compares its SHA-256 (and size, when
// pinned) with the pin. The file is left at r.Dest only when both match.
//
// Bounded per phase, not overall: a whole-request Timeout would cut off a
// large file on a slow link however healthy the transfer. Connecting, the TLS
// handshake and the response headers each get a deadline; the body is bounded
// by ctx and by the size cap. Redirects must stay on https, so a mirror cannot
// downgrade the fetch.
func Verified(ctx context.Context, r Request) error {
	return verified(ctx, r, MaxBytes)
}

// verified is Verified with the cap on a download whose size is not pinned
// given, so a test can exceed it without sending MaxBytes.
func verified(ctx context.Context, r Request, maxBytes int64) error {
	return fetchFile(ctx, "download.Verified", r, maxBytes, true)
}

// Unpinned downloads a small file that has no digest to pin it, capped at
// maxBytes: a release's checksum list, whose trust comes from what it is
// checked against afterwards (its signature, and the files it pins). Every
// other rule of Verified applies: GRAPHLUME_OFFLINE, restrictions, https,
// the network ledger, resume and retry. A digest set on r is still checked.
func Unpinned(ctx context.Context, r Request, maxBytes int64) error {
	return fetchFile(ctx, "download.Unpinned", r, maxBytes, false)
}

// refuseRequest is the checks every request makes before anything is
// dialled: GRAPHLUME_OFFLINE, a restriction, then refuseURL's.
func refuseRequest(op, u, what string, rs security.Restrictions) error {
	if err := refuseForbidden(op, u, what, rs); err != nil {
		return err
	}
	return refuseURL(op, u, what)
}

// refuseForbidden refuses a request GRAPHLUME_OFFLINE or a restriction
// forbids.
func refuseForbidden(op, u, what string, rs security.Restrictions) error {
	if Offline() && !AllowedLoopback(u) {
		return errs.Wrap(errs.KindUnsupported, op, fmt.Errorf("%w: not downloading %s from %s", ErrOffline, what, redact(u)))
	}
	if by := rs.DownloadsForbiddenBy; by != "" {
		return errs.Wrap(errs.KindUnsupported, op, fmt.Errorf("%w: %s sets %s: false; not downloading %s from %s",
			security.ErrRestricted, by, security.KeyAllowNetworkDownloads, what, redact(u)))
	}
	return nil
}

// refuseURL refuses a URL that is not https (or loopback http), one a test
// may not reach, and any request while GRAPHLUME_CA_FILE is broken.
func refuseURL(op, u, what string) error {
	if !AllowedURL(u) {
		return errs.Wrap(errs.KindInvalid, op, fmt.Errorf("%w: %s", ErrInsecureURL, redact(u)))
	}
	if networkBlockedInTest(u) {
		return errs.Wrap(errs.KindUnsupported, op, fmt.Errorf("%w: %s from %s", ErrNetworkInTest, what, redact(u)))
	}
	if _, _, caErr := RootCAs(); caErr != nil {
		return errs.Wrap(errs.KindInvalid, op, caErr)
	}
	return nil
}

// newClient is the one HTTP client a download uses: every request it sends,
// a redirect or a retry included, is recorded in the network ledger first
// (ledger.go), each phase has a deadline, and a redirect must stay on https.
func newClient(what string) *http.Client {
	return &http.Client{
		Transport: withLedger(&http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   30 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
			TLSClientConfig:       tlsConfig(),
		}, what),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if !AllowedURL(req.URL.String()) {
				return fmt.Errorf("redirect to %s refused: %w", req.URL.Redacted(), ErrInsecureURL)
			}
			if networkBlockedInTest(req.URL.String()) {
				return fmt.Errorf("redirect to %s refused: %w", req.URL.Redacted(), ErrNetworkInTest)
			}
			return nil
		},
	}
}

// fetchFile is Verified (pinned) or Unpinned.
func fetchFile(ctx context.Context, op string, r Request, maxBytes int64, pinned bool) error {
	if err := refuseForbidden(op, r.URL, r.What, r.Restrictions); err != nil {
		return err
	}
	if pinned && strings.TrimSpace(r.SHA256) == "" && strings.TrimSpace(r.SHA512) == "" {
		return errs.Wrap(errs.KindInvalid, op, fmt.Errorf("%w: %s has no pinned digest", ErrChecksumMismatch, r.What))
	}
	if err := refuseURL(op, r.URL, r.What); err != nil {
		return err
	}
	// A pinned size is a cut-off: bytes past it are not taken, and a short
	// file fails the size check below. Without one, the cap is a limit the
	// file must stay within (strict), reported as ErrTooLarge when it does
	// not, rather than cut there and then failing the digest.
	limit, strict := maxBytes, true
	if r.Size > 0 {
		limit, strict = r.Size, false
	}
	mode := r.Mode
	if mode == 0 {
		mode = 0o600
	}
	client := newClient(r.What)
	client.Transport = sameHostHeaders{base: client.Transport, host: hostOf(r.URL), header: r.Header}

	// A large file over an ordinary connection is reset part way often
	// enough to matter. Each retry asks only for what is missing (HTTP
	// Range); a server that ignores the range sends the whole file again,
	// which starts the file over. The digest is taken over the finished
	// file, so a resumed download is checked exactly like one that never
	// stopped.
	f, err := os.OpenFile(r.Dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode) //nolint:gosec // G304: a temporary name under a directory GraphLume owns
	if err != nil {
		return errs.Wrap(errs.KindInternal, op, err)
	}
	fail := func(kind errs.Kind, err error) error {
		_ = f.Close()
		_ = os.Remove(r.Dest)
		return errs.Wrap(kind, op, err)
	}
	var have int64
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return fail(errs.KindTransient, ctx.Err())
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		next, done, err := fetchPart(ctx, client, r.URL, f, have, limit, strict)
		have = next
		if err == nil && done {
			lastErr = nil
			break
		}
		lastErr = err
		var perm *permanentError
		var local *localError
		if errors.As(err, &perm) || errors.As(err, &local) || ctx.Err() != nil {
			break
		}
	}
	if lastErr != nil {
		if ctx.Err() != nil {
			return fail(errs.KindCancelled, ctx.Err())
		}
		var local *localError
		if errors.As(lastErr, &local) {
			return fail(errs.KindInternal, fmt.Errorf("%s: %w", r.What, local.err))
		}
		// A failure no retry fixes is not transient: a 404 is not_found, a
		// file over the cap unsupported, another refusal invalid.
		var perm *permanentError
		if errors.As(lastErr, &perm) {
			return fail(perm.kind, lastErr)
		}
		return fail(errs.KindTransient, lastErr)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(r.Dest)
		return errs.Wrap(errs.KindInternal, op, err)
	}
	if r.Size > 0 && have != r.Size {
		_ = os.Remove(r.Dest)
		return errs.Wrap(errs.KindCorrupt, op, fmt.Errorf("%w: %s is %d bytes, pinned %d", ErrChecksumMismatch, r.What, have, r.Size))
	}
	if strings.TrimSpace(r.SHA256) != "" {
		observed, err := SHA256File(r.Dest)
		if err != nil {
			_ = os.Remove(r.Dest)
			return errs.Wrap(errs.KindInternal, op, err)
		}
		if !EqualHex(observed, r.SHA256) {
			_ = os.Remove(r.Dest)
			return errs.Wrap(errs.KindCorrupt, op, fmt.Errorf("%w: %s has sha256 %s, pinned %s", ErrChecksumMismatch, r.What, observed, r.SHA256))
		}
	}
	if strings.TrimSpace(r.SHA512) != "" {
		observed, err := SRI512File(r.Dest)
		if err != nil {
			_ = os.Remove(r.Dest)
			return errs.Wrap(errs.KindInternal, op, err)
		}
		if observed != strings.TrimSpace(r.SHA512) {
			_ = os.Remove(r.Dest)
			return errs.Wrap(errs.KindCorrupt, op, fmt.Errorf("%w: %s has %s, pinned %s", ErrChecksumMismatch, r.What, observed, r.SHA512))
		}
	}
	return nil
}

// SHA256File returns the lower-case hex SHA-256 of the file at path.
func SHA256File(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // G304: callers pass files GraphLume wrote or was pointed at
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// EqualHex compares two hex digests, ignoring case and surrounding space. An
// empty digest never matches: there is nothing to verify against. The values
// are public, so there is no secret to leak through timing.
func EqualHex(got, want string) bool {
	if strings.TrimSpace(want) == "" || strings.TrimSpace(got) == "" {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(got), strings.TrimSpace(want))
}

// UserDir returns ~/.graphlume/<sub>: the per-user directory provisioned
// indexers and the semantic model are kept in. Empty when there is no home
// directory.
func UserDir(sub string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".graphlume", sub)
}

// permanentError is a failure no retry fixes (a 404, a refused URL, a file
// over the cap). kind is how Verified reports it; err, when set, is a
// sentinel it wraps.
type permanentError struct {
	msg  string
	kind errs.Kind
	err  error
}

func (e *permanentError) Error() string { return e.msg }
func (e *permanentError) Unwrap() error { return e.err }

// statusKind is how a 4xx answer is reported: 404 and 410 say the file is
// not there, any other refusal that the request as made is not served.
func statusKind(code int) errs.Kind {
	if code == http.StatusNotFound || code == http.StatusGone {
		return errs.KindNotFound
	}
	return errs.KindInvalid
}

// localError is a failure on this machine's side of a download: the
// temporary file could not be written (a full disk, a quota, a file-size
// limit, a read-only file system). Retrying the network does not fix it, so
// it fails at once.
type localError struct{ err error }

func (e *localError) Error() string { return e.err.Error() }
func (e *localError) Unwrap() error { return e.err }

// localWriter tags every write failure as a localError, so a failure of the
// copy can be told apart from a failure of the connection.
type localWriter struct{ f *os.File }

func (w localWriter) Write(p []byte) (int, error) {
	n, err := w.f.Write(p)
	if err != nil {
		return n, &localError{err}
	}
	return n, nil
}

// fetchPart downloads url from byte offset have onwards into f, up to limit
// bytes in all. It returns how many bytes f now holds, whether the file is
// complete, and an error. A server that answers a range request with the
// whole file (200) restarts it. With strict, a body past limit is an
// ErrTooLarge instead of being cut at limit.
func fetchPart(ctx context.Context, client *http.Client, u string, f *os.File, have, limit int64, strict bool) (int64, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return have, false, &permanentError{msg: err.Error(), kind: errs.KindInvalid}
	}
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	resp, err := client.Do(req)
	if err != nil {
		return have, false, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusPartialContent && have > 0:
		// Appending at have.
	case resp.StatusCode == http.StatusOK:
		if have > 0 {
			if err := f.Truncate(0); err != nil {
				return 0, false, &localError{err}
			}
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				return 0, false, &localError{err}
			}
		}
		have = 0
	case resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooManyRequests:
		// The server asks to be tried again later: a retry can succeed.
		return have, false, fmt.Errorf("download %s: HTTP %d", redact(u), resp.StatusCode)
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		return have, false, &permanentError{msg: fmt.Sprintf("download %s: HTTP %d", redact(u), resp.StatusCode), kind: statusKind(resp.StatusCode)}
	default:
		return have, false, fmt.Errorf("download %s: HTTP %d", redact(u), resp.StatusCode)
	}
	room := limit - have
	if strict {
		room++ // one byte past the limit is enough to know it was passed
	}
	n, err := io.Copy(localWriter{f}, io.LimitReader(resp.Body, room))
	if strict && have+n > limit {
		return have + n, false, &permanentError{
			msg:  fmt.Sprintf("%v: %s sent more than %d bytes", ErrTooLarge, redact(u), limit),
			kind: errs.KindUnsupported, err: ErrTooLarge,
		}
	}
	return have + n, err == nil, err
}

// Redact drops any user:password from a URL, for every place a URL is
// shown: an error, a prompt, a report.
func Redact(u string) string { return redact(u) }

// redact drops any user:password from a URL before it reaches an error.
func redact(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return "(unparseable URL)"
	}
	return p.Redacted()
}

// SRI512File returns the npm Subresource Integrity string of the file at path:
// "sha512-" followed by the standard base64 of its SHA-512.
func SRI512File(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // G304: callers pass files GraphLume wrote
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha512.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha512-" + base64.StdEncoding.EncodeToString(h.Sum(nil)), nil
}
