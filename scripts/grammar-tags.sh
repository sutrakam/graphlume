#!/bin/sh
# Prints the build tags that choose the tree-sitter grammars a GraphLume binary
# links, as one comma-separated word for `go build -tags`:
#
#   go build -tags "$(scripts/grammar-tags.sh)" ./cmd/graphlume
#   go build -tags "$(scripts/grammar-tags.sh),embedmodel" ./cmd/graphlume
#
# The grammars are the first column of internal/grammarset/grammars.tsv. gotreesitter
# embeds every grammar it carries unless it is built with grammar_subset and one
# grammar_subset_<name> per wanted grammar; gotreesitter_no_copyleft also keeps
# its copyleft scanners out. Four grammars are not listed and so are in no
# binary built with these tags: caddy, disassembly and jq (GPL-3.0) and nim
# (MPL-2.0). scripts/release/checkgrammars checks a built binary for them.
#
# POSIX sh, no dependencies: the container build runs it on Alpine.
set -eu

list="$(dirname "$0")/../internal/grammarset/grammars.tsv"
[ -r "$list" ] || { echo "grammar-tags: cannot read $list" >&2; exit 1; }

tab="$(printf '\t')"
tags="grammar_subset,gotreesitter_no_copyleft"
while IFS= read -r line || [ -n "$line" ]; do
  name="${line%%"$tab"*}"
  case "$name" in
    ''|'#'*) continue ;;
    caddy|disassembly|jq|nim)
      echo "grammar-tags: $list lists $name, which must not ship (copyleft)" >&2
      exit 1 ;;
    *[!a-z0-9_]*)
      echo "grammar-tags: $list: not a grammar name: $name" >&2
      exit 1 ;;
  esac
  tags="$tags,grammar_subset_$name"
done < "$list"
printf '%s\n' "$tags"
