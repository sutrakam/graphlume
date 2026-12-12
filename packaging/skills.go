// Package packaging embeds the agent skill files shipped with GraphLume, so
// setup --skills can install them without a network or a separate download.
package packaging

import "embed"

// Skills holds the Claude Code plugin, the Cursor rules and the Factory
// skills, by their directory under packaging/.
//
//go:embed all:claude-plugin all:cursor all:factory
var Skills embed.FS
