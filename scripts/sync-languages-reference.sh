#!/bin/sh
# Rebuilds docs/reference/languages.md from the binary's own report.
# TestTheLanguagesReferenceMatches fails when the two drift.
set -eu
go run ./cmd/graphlume languages --format markdown > docs/reference/languages.md
