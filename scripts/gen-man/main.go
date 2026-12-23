// Command gen-man writes the roff manual page of every visible graphlume
// command to a directory. Run it from the repository root:
//
//	go run ./scripts/gen-man -out dist/man -version v1.1.0
//
// SOURCE_DATE_EPOCH, when set, dates the pages (the release job sets it to
// the commit time), so a rebuild of one commit writes the same bytes. It is a
// separate main package, so the page generator is never linked into
// graphlume.
package main

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/sutrakam/graphlume/internal/cli"
	"github.com/sutrakam/graphlume/internal/manpages"
)

func main() {
	out := flag.String("out", "dist/man", "directory to write the pages to")
	version := flag.String("version", cli.Version, "the version each page's footer names")
	flag.Parse()
	date := time.Now().UTC()
	if s := os.Getenv("SOURCE_DATE_EPOCH"); s != "" {
		sec, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gen-man: SOURCE_DATE_EPOCH:", err)
			os.Exit(2)
		}
		date = time.Unix(sec, 0).UTC()
	}
	if err := manpages.Generate(cli.NewRoot(), *out, *version, date); err != nil {
		fmt.Fprintln(os.Stderr, "gen-man:", err)
		os.Exit(1)
	}
}
