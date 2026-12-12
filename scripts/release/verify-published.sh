#!/usr/bin/env bash
# verify-published.sh: run the verification commands the docs publish
# (docs/operations/verifying-a-release.md, .github/SECURITY.md) against a
# published release, then install it with install.sh and require the
# installer to verify the signature.
#
#   scripts/release/verify-published.sh [TAG]     (default: the latest release)
#
# Needs gh (signed in), cosign, sha256sum, curl and jq.
set -euo pipefail
REPO="${REPO:-sutrakam/graphlume}"
TAG="${1:-$(gh release view --repo "$REPO" --json tagName --jq .tagName)}"
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
cd "$work"
gh release download "$TAG" --repo "$REPO" --pattern SHA256SUMS --pattern SHA256SUMS.sigstore.json
# The archives are .tar.xz from v1.1.0; v1.0.0 published .tar.gz.
ARCHIVE="graphlume_${TAG}_linux_amd64.tar.xz"
awk -v n="$ARCHIVE" '$2 == n || $2 == "*" n { f = 1 } END { exit !f }' SHA256SUMS || ARCHIVE="graphlume_${TAG}_linux_amd64.tar.gz"
gh release download "$TAG" --repo "$REPO" --pattern "$ARCHIVE"

cosign verify-blob \
  --bundle SHA256SUMS.sigstore.json \
  --certificate-identity "https://github.com/${REPO}/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  SHA256SUMS
sha256sum -c --ignore-missing SHA256SUMS
# The archives are attested by build-release.yml. A release made before it was
# split out of release.yml was attested by release.yml, so that is tried next.
if ! gh attestation verify "$ARCHIVE" --repo "$REPO" \
  --signer-workflow "${REPO}/.github/workflows/build-release.yml" \
  --source-ref "refs/tags/${TAG}" --deny-self-hosted-runners; then
  gh attestation verify "$ARCHIVE" --repo "$REPO" \
    --signer-workflow "${REPO}/.github/workflows/release.yml" \
    --source-ref "refs/tags/${TAG}" --deny-self-hosted-runners
fi

# The MCP Registry entry is what clients install from: it must name this tag
# and carry the real bundle hashes. The committed server.json (on the tag and
# on main) is the template the release fills, so it keeps all-zero hashes by
# design; only its version is checked.
v="${TAG#v}"
name="io.github.sutrakam/graphlume"
curl -fsSL "https://registry.modelcontextprotocol.io/v0.1/servers/${name//\//%2F}/versions/${v}" -o registry.json \
  || { echo "verify-published: ${name} ${v} is not in the MCP Registry" >&2; exit 1; }
if grep -q '0\{64\}' registry.json; then
  echo "verify-published: the MCP Registry entry for ${v} has a placeholder fileSha256" >&2; exit 1
fi
if ! jq -e --arg v "$v" '(.server // .) as $s | [$s.version, ($s.packages[]? | .version // empty)] | all(. == $v)' registry.json >/dev/null; then
  echo "verify-published: the MCP Registry entry names a version other than ${v}" >&2; exit 1
fi
for ref in "$TAG" main; do
  got=$(curl -fsSL "https://raw.githubusercontent.com/${REPO}/${ref}/server.json" | jq -r .version)
  [ "$got" = "$v" ] || { echo "verify-published: server.json on ${ref} says ${got}, the release is ${v}" >&2; exit 1; }
done

root=$(cd "$(dirname "$0")/../.." && pwd)
out=$(sh "$root/install.sh" --dir "$work/bin" --version "$TAG" --require-provenance 2>&1)
printf '%s\n' "$out"
printf '%s\n' "$out" | grep -q "verified with cosign" || { echo "verify-published: install.sh did not verify the signature" >&2; exit 1; }
echo "verify-published: ${TAG} verifies as documented"
