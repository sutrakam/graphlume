// Package parsecache keeps what parsing a file yielded, keyed by the SHA-256
// of the file's content and by the identity of the parser that read it, so a
// file whose bytes were parsed before by the same extractors is never parsed
// again: not after a branch switch back, not in a second worktree, not in a
// second clone that shares the cache directory.
//
// Layout, under the directory a caller opens:
//
//	<identity hex>/index.log         a header line, then one line per entry:
//	                                 blob sha256 -> pack, offset, length, section sha256
//	<identity hex>/pack-NNNNNN.glpack append-only, at most 32 MiB each
//	<identity hex>/lock              taken by a writer for an append, and by Evict
//
// index.log is only appended to, so a flush writes the entries it adds and
// an open cache reads only the lines added since it last read. Evict (run by
// Prune, from the shared store's daily prune) drops the oldest packs past a
// size cap and rewrites the log without their entries; Prune also removes
// the caches of other parser identities nothing has written to for a week.
//
// A section is one result, gob-encoded and zstd-compressed. Its SHA-256 is in
// the index and is checked on every read: a corrupt, torn or truncated
// section is a miss, never a wrong answer and never an error.
package parsecache

import (
	"crypto/sha256"
	"sync"

	"github.com/sutrakam/graphlume/internal/extractver"
	"github.com/sutrakam/graphlume/internal/parse"
)

// formatVersion names the section encoding (wireResult). Change it when the
// encoding changes; it is part of the identity, so old sections are simply
// never asked for. 2: a section carries Result.ClockLimit.
const formatVersion = "2"

var identity = sync.OnceValue(func() [32]byte {
	return identityOf(extractver.BuildIdentity(), parse.ActiveBackendName)
})

// Identity is this build's parser identity: a SHA-256 over the extractor
// sources and grammar pin (as internal/extractver records them at build
// time), the per-language extractor versions, the parsing runtime (pure Go or
// C) and the cache's own section format. Any change to what a file extracts
// changes it, with no manual bump; a rebuild of the same extractors keeps it,
// so two GraphLume binaries built from the same extractor sources share
// entries.
func Identity() [32]byte { return identity() }

func identityOf(extractor, backend string) [32]byte {
	h := sha256.New()
	for _, part := range []string{"graphlume parse cache", formatVersion, extractor, backend} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}
