package mcp

import "context"

// SparedAnswer is an answer's size beside what it stands for: one definition
// of a file, or a part of a kept output. Sizes and the file's path, which the
// ledger keeps only as a hash; never the answer.
type SparedAnswer struct {
	Path      string
	FileBytes int64
	FileLines int
	// Kept marks a part of a kept output. OfAnswer says the output is an
	// answer too long to send whole, not the log of a wrapped command.
	Kept, OfAnswer bool
	// Shown is the bytes of source or output the answer carries.
	Shown int64
}

// spared reports r's size to Deps.Spared. An answer that failed has none.
func (s *Server) spared(ctx context.Context, r *Response, a SparedAnswer) {
	if s.deps.Spared == nil || r == nil {
		return
	}
	for _, it := range r.Items {
		a.Shown += int64(len(it.Excerpt))
	}
	s.deps.Spared(ctx, a)
}
