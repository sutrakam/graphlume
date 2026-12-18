package db

import "strings"

// railsAppFile reports whether a Ruby file is application code a Rails
// model constant is used from: under app/ or lib/. A seed, a spec or a
// script is not read for guessed model uses.
func railsAppFile(path string) bool {
	p := "/" + strings.ToLower(strings.ReplaceAll(path, `\`, "/"))
	return strings.Contains(p, "/app/") || strings.Contains(p, "/lib/")
}
