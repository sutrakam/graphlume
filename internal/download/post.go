package download

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/satyendrakumarsingh/graphlume/internal/errs"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// maxPostReply bounds the reply to a post: a code host answers a comment or
// a status with a small JSON object.
const maxPostReply = 1 << 20

// sameHostHeaders adds header to requests for host only, so credentials do
// not follow a redirect to another host.
type sameHostHeaders struct {
	base   http.RoundTripper
	host   string
	header http.Header
}

func (t sameHostHeaders) RoundTrip(req *http.Request) (*http.Response, error) {
	if len(t.header) == 0 || req.URL.Host != t.host {
		return t.base.RoundTrip(req)
	}
	req = req.Clone(req.Context())
	for k, v := range t.header {
		req.Header[k] = append([]string(nil), v...)
	}
	return t.base.RoundTrip(req)
}

func hostOf(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return p.Host
}

// PostRequest is one JSON post to a service the operator named, such as a
// code host's comment or status API.
type PostRequest struct {
	URL    string
	Header http.Header
	Body   []byte
	// What names the post in errors and in the network ledger.
	What         string
	Restrictions security.Restrictions
}

// PostJSON sends r.Body to r.URL and returns the status and the (capped)
// reply. It makes the same checks as Verified (GRAPHLUME_OFFLINE, restrictions,
// https or loopback, the network ledger), does not follow a redirect to
// another host with the headers, and does not retry: a post is not idempotent.
func PostJSON(ctx context.Context, r PostRequest) (int, []byte, error) {
	const op = "download.PostJSON"
	if err := refuseRequest(op, r.URL, r.What, r.Restrictions); err != nil {
		return 0, nil, err
	}
	client := newClient(r.What)
	client.Transport = sameHostHeaders{base: client.Transport, host: hostOf(r.URL), header: r.Header}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.URL, bytes.NewReader(r.Body))
	if err != nil {
		return 0, nil, errs.Wrap(errs.KindInvalid, op, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, errs.Wrap(errs.KindTransient, op, fmt.Errorf("%s: %w", r.What, err))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPostReply))
	if err != nil {
		return resp.StatusCode, nil, errs.Wrap(errs.KindTransient, op, err)
	}
	return resp.StatusCode, body, nil
}
