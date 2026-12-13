// Package manpages writes a roff manual page for every command a user can
// see. scripts/gen-man and a test use it; the graphlume binary never imports
// it (tests/architecture: TestBinaryDoesNotLinkTheManPageGenerator), so
// cobra/doc and go-md2man stay out of what ships.
package manpages

import (
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/cobra/doc"
)

// Generate writes <dir>/graphlume.1, <dir>/graphlume-index.1, ... for root
// and every available command under it. date stamps every page, so two runs
// on one commit write the same bytes; version names the build in each
// page's footer.
func Generate(root *cobra.Command, dir, version string, date time.Time) error {
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // G301: man pages are public documentation
		return fmt.Errorf("man pages: %w", err)
	}
	header := &doc.GenManHeader{
		Section: "1",
		Date:    &date,
		Source:  "GraphLume " + version,
		Manual:  "GraphLume Manual",
	}
	if err := doc.GenManTree(root, header, dir); err != nil {
		return fmt.Errorf("man pages: %w", err)
	}
	return nil
}
