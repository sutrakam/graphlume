package pipeline

import (
	"context"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// mountNotes records, for the endpoints of one mount pass, which of them have
// a prefix the pass could not read or could not choose. A name alone cannot
// say that: "GET /:id" reads the same for a router served at the root and for
// one served under a prefix nobody could work out.
//
// Like the names, the notes are recomputed on every run, so a mount that
// becomes readable takes its note away again.
type mountNotes struct {
	ctx   context.Context
	reg   *registry.Registry
	runID int64
	docs  map[int64]string
	confs map[int64]model.Confidence
	// extracted holds the routes of files read again to restore a confidence.
	extracted map[string][]api.Route
}

func newMountNotes(ctx context.Context, reg *registry.Registry, runID int64) *mountNotes {
	return &mountNotes{ctx: ctx, reg: reg, runID: runID, docs: map[int64]string{},
		confs: map[int64]model.Confidence{}, extracted: map[string][]api.Route{}}
}

// mountNote is the note a composed name calls for: raw is the route as its
// file declares it, several whether the pass found more than one prefix.
func mountNote(raw, want string, several bool) string {
	switch {
	case several:
		return api.SeveralMountsDoc
	case strings.Contains(want, api.UnreadPart) && !strings.Contains(raw, api.UnreadPart):
		return api.UnreadMountDoc
	}
	return ""
}

// set gives an endpoint a mount note, or takes the one it has away. What the
// route's own file says about it is never overwritten: that route is already
// noted and already below high.
func (n *mountNotes) set(e registry.EndpointRow, route rawRoute, note string) {
	if route.reread {
		// Its file's own note is worked out again with the constants of other
		// files, and stands above a mount's.
		doc, conf := route.doc, route.conf
		if doc == "" && note != "" {
			doc = note
			if conf == model.ConfidenceHigh {
				conf = model.ConfidenceMedium
			}
		}
		if doc != e.Doc {
			n.docs[e.ID] = doc
		}
		if conf != e.Confidence {
			n.confs[e.ID] = conf
		}
		return
	}
	raw := route.sig
	if e.Doc != "" && !api.IsMountNote(e.Doc) {
		return
	}
	if note != e.Doc {
		n.docs[e.ID] = note
	}
	if note != "" {
		if e.Confidence == model.ConfidenceHigh || e.Confidence == model.ConfidenceExact || n.confs[e.ID] == model.ConfidenceHigh {
			n.confs[e.ID] = model.ConfidenceMedium
		}
		return
	}
	if e.Doc == "" {
		return
	}
	// The confidence the note lowered is the one the file's own reading gives.
	routes, ok := n.extracted[e.Path]
	if !ok {
		if content, err := n.reg.FileContent(n.ctx, n.runID, e.Path); err == nil {
			routes = api.Extract(e.Path, []byte(content))
		}
		n.extracted[e.Path] = routes
	}
	for _, r := range routes {
		if r.Line == e.Line && r.Signature() == raw && r.Confidence != e.Confidence {
			n.confs[e.ID] = r.Confidence
			return
		}
	}
}

func (n *mountNotes) write() error {
	if err := n.reg.SetEndpointDocs(n.ctx, n.docs); err != nil {
		return err
	}
	return n.reg.SetEndpointConfidence(n.ctx, n.confs)
}

// underPrefix is a route signature with a prefix put before its path.
func underPrefix(sig, prefix string) string {
	if method, p, ok := strings.Cut(sig, " "); ok {
		return method + " " + api.JoinRoutePath(prefix, p)
	}
	return sig
}
