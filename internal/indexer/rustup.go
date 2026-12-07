package indexer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// rustupWhich asks rustup where the active toolchain's rust-analyzer is,
// with auto-install off, so nothing is downloaded by asking. It returns the
// real binary inside the toolchain: running it, rather than the proxy rustup
// puts on PATH, means a missing component is an error rustup reports here
// instead of a version probe that fails for a reason it does not say. It is
// asked from the temporary directory: rustup reads a rust-toolchain.toml in
// its working directory, and a repository's must not choose the answer.
func rustupWhich(ctx context.Context, r Runner, audit AuditSink) (string, bool) {
	rustup, err := r.LookPath("rustup")
	if err != nil {
		return "", false
	}
	res, runErr := r.Run(ctx, Command{
		Path: rustup, Args: []string{"which", "rust-analyzer"},
		Env: envWith(os.Environ(), "RUSTUP_AUTO_INSTALL=0"), Timeout: 15 * time.Second,
		Dir: os.TempDir(),
	})
	recordErr(audit, ActionProbe, AuditRecord{Indexer: SCIPRustAnalyzer, Language: LangRust, Result: res}, runErr)
	if runErr != nil || res.ExitCode != 0 {
		return "", false
	}
	// Not firstLine: that caps a version banner, and a path is longer.
	p, _, _ := strings.Cut(strings.TrimSpace(string(res.Stdout)), "\n")
	p = strings.TrimSpace(p)
	if !filepath.IsAbs(p) {
		return "", false
	}
	if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	return p, true
}
