package download

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/errs"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// releaseTag is what a release tag must look like: v, a digit, then the
// characters a version uses.
var releaseTag = regexp.MustCompile(`^v[0-9][0-9A-Za-z.+-]{0,63}$`)

// LatestReleaseTag reads the latest release's tag from the redirect a
// release host answers for <repository>/releases/latest: it lands on
// .../releases/tag/<tag>. No API is asked, so no API rate limit applies; the
// installer reads the latest release the same way. Every request, the
// redirect included, goes through the download client: GRAPHLUME_OFFLINE, the
// restrictions and the network ledger apply.
func LatestReleaseTag(ctx context.Context, latestURL string, rs security.Restrictions) (string, error) {
	const op = "download.LatestReleaseTag"
	const what = "the latest release tag"
	if err := refuseRequest(op, latestURL, what, rs); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, latestURL, nil)
	if err != nil {
		return "", errs.Wrap(errs.KindInvalid, op, err)
	}
	resp, err := newClient(what).Do(req)
	if err != nil {
		return "", errs.Wrap(errs.KindTransient, op, fmt.Errorf("read %s: %w", redact(latestURL), err))
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", errs.Wrap(statusKind(resp.StatusCode), op, fmt.Errorf("read %s: HTTP %d", redact(latestURL), resp.StatusCode))
	}
	landed := resp.Request.URL
	_, tag, found := strings.Cut(landed.Path, "/releases/tag/")
	tag = strings.TrimSuffix(tag, "/")
	if !found || !releaseTag.MatchString(tag) {
		return "", errs.Wrap(errs.KindInvalid, op, fmt.Errorf("%s did not lead to a release tag (it ended at %s)", redact(latestURL), landed.Redacted()))
	}
	return tag, nil
}
