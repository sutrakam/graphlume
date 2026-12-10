package sync

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
)

// HookPrefix is the path a push webhook posts to, followed by the
// repository id: /hooks/sync/<id>.
const HookPrefix = "/hooks/sync/"

// The headers a push is authenticated by. Two hosting services' own, and a
// generic one for anything else that can sign a body.
const (
	// HeaderHubSignature carries "sha256=<hex HMAC-SHA256 of the body>".
	HeaderHubSignature = "X-Hub-Signature-256"
	// HeaderLabToken carries the shared secret itself.
	HeaderLabToken = "X-Gitlab-Token"
	// HeaderSignature is the generic form, "sha256=<hex HMAC-SHA256 of the body>".
	HeaderSignature = "X-GraphLume-Signature-256"
	// headerHubEvent names the event; its "ping" is answered without a sync.
	headerHubEvent = "X-GitHub-Event"
)

// maxHookBody bounds what a push may send; a push event is far smaller.
const maxHookBody = 1 << 20

// ErrNoSecret is NewWebhook's answer to an empty secret: a receiver that
// anyone can trigger makes every caller able to start fetches and rebuilds.
var ErrNoSecret = errors.New("a sync webhook needs a secret (GRAPHLUME_SYNC_SECRET): unsigned pushes are refused")

// Webhook receives push notifications and triggers syncs. Build it with
// NewWebhook.
type Webhook struct {
	secret  []byte
	trigger func(repo string) bool
}

// NewWebhook returns a receiver that calls trigger for each authenticated
// push; trigger reports false for a repository that is not served.
func NewWebhook(secret string, trigger func(repo string) bool) (*Webhook, error) {
	if secret == "" {
		return nil, ErrNoSecret
	}
	return &Webhook{secret: []byte(secret), trigger: trigger}, nil
}

func (h *Webhook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	repo := strings.TrimPrefix(r.URL.Path, HookPrefix)
	if repo == "" || strings.Contains(repo, "/") {
		http.NotFound(w, r)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxHookBody+1))
	if err != nil {
		http.Error(w, "read body", http.StatusBadRequest)
		return
	}
	if len(body) > maxHookBody {
		http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
		return
	}
	if !h.authentic(r.Header, body) {
		http.Error(w, "missing or wrong signature", http.StatusUnauthorized)
		return
	}
	if r.Header.Get(headerHubEvent) == "ping" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !h.trigger(repo) {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// authentic reports whether the request carries proof of the secret: an
// HMAC of the body in either signature header, or the secret in the token
// header.
func (h *Webhook) authentic(hdr http.Header, body []byte) bool {
	for _, name := range []string{HeaderHubSignature, HeaderSignature} {
		if v := hdr.Get(name); v != "" {
			return h.signed(v, body)
		}
	}
	if v := hdr.Get(HeaderLabToken); v != "" {
		return subtle.ConstantTimeCompare([]byte(v), h.secret) == 1
	}
	return false
}

func (h *Webhook) signed(value string, body []byte) bool {
	hexSum, ok := strings.CutPrefix(value, "sha256=")
	if !ok {
		return false
	}
	got, err := hex.DecodeString(hexSum)
	if err != nil {
		return false
	}
	m := hmac.New(sha256.New, h.secret)
	m.Write(body)
	return hmac.Equal(got, m.Sum(nil))
}
