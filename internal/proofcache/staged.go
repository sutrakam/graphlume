package proofcache

// StagingLedger is the file in a repository's cache directory (Dir) that
// lists what a compiler pass has staged in the repository's tree. It exists
// while the pass runs, and after one that died until the next cleans up. The
// pipeline writes it (staging.go there); a walk reads it to leave those files
// out.
const StagingLedger = "staged-files.json"

// StagedFile is one entry of the ledger.
type StagedFile struct {
	Path string `json:"path"`
	// SHA256 is the digest of what GraphLume wrote; empty for a file a tool
	// creates during the run (an inferred tsconfig.json).
	SHA256 string `json:"sha256,omitempty"`
}
