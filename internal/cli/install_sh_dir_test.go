package cli

import (
	"strings"
	"testing"
)

// M6: `install.sh --dir . --full` must put the toolchains where the binary
// looks for them, <bin>/../share/graphlume/toolchains of its real path. With
// a relative --dir, dirname gave ./share beside the binary instead, so the
// directory is made absolute (and real) before share is placed.
func TestInstallShResolvesItsDirectoryBeforePlacingShare(t *testing.T) {
	sh := repoFile(t, "install.sh")
	resolve := strings.Index(sh, `INSTALL_DIR="$(cd "$INSTALL_DIR" && pwd -P)"`)
	share := strings.Index(sh, `share="$(dirname "$INSTALL_DIR")/share/graphlume"`)
	if resolve < 0 || share < 0 || resolve > share {
		t.Fatalf("install.sh does not resolve INSTALL_DIR before placing share (resolve at %d, share at %d)", resolve, share)
	}
}
