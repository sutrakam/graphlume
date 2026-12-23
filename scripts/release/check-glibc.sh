#!/usr/bin/env bash
# Fails when a binary needs a newer glibc than the supported minimum.
#
# usage: check-glibc.sh <binary> [max-version]   (default max 2.17)
#
# It reads the GLIBC_x.y symbol versions the binary imports (objdump -T) and
# prints the highest. A statically linked or non-glibc binary has none, which
# passes. $OBJDUMP overrides the objdump program.
set -euo pipefail

bin="${1:?usage: check-glibc.sh <binary> [max-version]}"
max="${2:-2.17}"
objdump="${OBJDUMP:-objdump}"

highest="$("$objdump" -T "$bin" | grep -o 'GLIBC_[0-9][0-9.]*' | sed 's/^GLIBC_//' | sort -t. -k1,1n -k2,2n -k3,3n -u | tail -n1 || true)"
if [ -z "$highest" ]; then
  echo "$bin: no GLIBC symbol versions (<= $max)"
  exit 0
fi
echo "$bin: highest GLIBC symbol is $highest (limit $max)"
top="$(printf '%s\n%s\n' "$highest" "$max" | sort -t. -k1,1n -k2,2n -k3,3n | tail -n1)"
if [ "$top" != "$max" ]; then
  echo "::error::$bin needs GLIBC_$highest, newer than the supported GLIBC_$max" >&2
  exit 1
fi
