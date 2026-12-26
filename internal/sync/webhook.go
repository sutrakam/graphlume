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
	gosync "sync"

	"github.com/sutrakam/graphlume/internal/httpx"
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
	HeaderLabToken = "X-Gitlab-Token" //nolint:gosec // G101: the name of an HTTP header, not a credential
	// HeaderSignature is the generic form, "sha256=<hex HMAC-SHA256 of the body>".
	HeaderSignature = "X-GraphLume-Signature-256"
	// headerHubEvent names the event; its "ping" is answered without a sync.
	headerHubEvent = "X-GitHub-Event"
	// HeaderHubDelivery, HeaderLabDelivery and HeaderDelivery carry the
	// sender's id of one delivery. A signature covers the body only, so the
	// same signed push could be posted again, to this repository's path or
	// another's; a delivery id already seen starts no sync.
	HeaderHubDelivery = "X-GitHub-Delivery"
	HeaderLabDelivery = "X-Gitlab-Event-UUID"
	HeaderDelivery    = "X-GraphLume-Delivery"
)

// seenDeliveries is how many delivery ids a receiver remembers. A replay
// older than that many pushes is a sync that would have run anyway.
const seenDeliveries = 4096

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

	mu    gosync.Mutex
	seen  map[string]struct{}
	order []string // seen ids, oldest first, at most seenDeliveries
}

// NewWebhook returns a receiver that calls trigger for each authenticated
// push; trigger reports false for a repository that is not served.
func NewWebhook(secret string, trigger func(repo string) bool) (*Webhook, error) {
	if secret == "" {
		return nil, ErrNoSecret
	}
	return &Webhook{secret: []byte(secret), trigger: trigger, seen: map[string]struct{}{}}, nil
}

// firstDelivery reports whether this push has not been received before, and
// remembers it. A push is known by its delivery id and, when the hosting
// service signed it, by its body too: that service's push bodies differ from
// one push to the next, and its delivery id is not signed, so a replay with
// the id changed is still caught. A push with neither is always new.
func (h *Webhook) firstDelivery(hdr http.Header, body []byte) bool {
	var keys []string
	for _, name := range []string{HeaderHubDelivery, HeaderLabDelivery, HeaderDelivery} {
		if v := strings.TrimSpace(hdr.Get(name)); v != "" {
			keys = append(keys, name+":"+v)
			break
		}
	}
	if hdr.Get(HeaderHubSignature) != "" {
		sum := sha256.Sum256(body)
		keys = append(keys, "body:"+hex.EncodeToString(sum[:]))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, k := range keys {
		if _, dup := h.seen[k]; dup {
			return false
		}
	}
	for _, k := range keys {
		if len(h.order) >= seenDeliveries {
			delete(h.seen, h.order[0])
			h.order = h.order[1:]
		}
		h.seen[k] = struct{}{}
		h.order = append(h.order, k)
	}
	return true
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
	bodyRead := httpx.LimitBodyTime(w)
	body, err := io.ReadAll(io.LimitReader(r.Body, maxHookBody+1))
	bodyRead(err)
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
	if !h.firstDelivery(r.Header, body) {
		// Already received: answered as done, so a sender's retry of a
		// delivery that did arrive is not reported as a failure.
		w.WriteHeader(http.StatusOK)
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
