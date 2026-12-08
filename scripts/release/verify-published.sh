#!/usr/bin/env bash
# verify-published.sh: run the verification commands the docs publish
# (docs/operations/verifying-a-release.md, .github/SECURITY.md) against a
# published release, then install it with install.sh and require the
# installer to verify the signature.
#
#   scripts/release/verify-published.sh [TAG]     (default: the latest release)
#
# Needs gh (signed in), cosign, sha256sum and curl.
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

root=$(cd "$(dirname "$0")/../.." && pwd)
out=$(sh "$root/install.sh" --dir "$work/bin" --version "$TAG" --require-provenance 2>&1)
printf '%s\n' "$out"
printf '%s\n' "$out" | grep -q "verified with cosign" || { echo "verify-published: install.sh did not verify the signature" >&2; exit 1; }
echo "verify-published: ${TAG} verifies as documented"
