#!/usr/bin/env bash
# Local dry run of release.yml's build on an exported public tree.
set -euo pipefail
src="$1"; VERSION="$2"
cd "$src"
git init -q 2>/dev/null || true; git add -A >/dev/null; git -c user.name=r -c user.email=r@l commit -qm dry >/dev/null 2>&1 || true
build_time=$(date -u +%Y-%m-%dT%H:%M:%SZ); commit=$(git rev-parse HEAD)
pkg="github.com/sutrakam/graphlume/internal/cli"
ldflags="-s -w -X ${pkg}.Version=${VERSION} -X ${pkg}.Commit=${commit} -X ${pkg}.BuildTime=${build_time}"
rm -rf dist && mkdir -p dist
for t in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64; do
  os=${t%/*}; arch=${t#*/}; d=dist/${os}_${arch}; mkdir -p $d
  bin=graphlume; [ "$os" = windows ] && bin=graphlume.exe
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "$ldflags" -o $d/$bin ./cmd/graphlume
  cp LICENSE NOTICE README.md $d/
  if [ "$os" = windows ]; then (cd $d && zip -qr "../graphlume_${VERSION}_${os}_${arch}.zip" $bin LICENSE NOTICE README.md); cp $d/$bin dist/graphlume.exe
  else tar -czf "dist/graphlume_${VERSION}_${os}_${arch}.tar.gz" -C $d $bin LICENSE NOTICE README.md; fi
done
mkdir -p dist/universal_mac && lipo -create -output dist/universal_mac/graphlume dist/darwin_amd64/graphlume dist/darwin_arm64/graphlume
cp LICENSE NOTICE README.md dist/universal_mac/ && (cd dist/universal_mac && zip -qr ../graphlume-mac.zip graphlume LICENSE NOTICE README.md)
# cgo parser builds, as on the release runner (Linux).
docker run --rm --platform linux/arm64 -v "$PWD":/src -w /src -e VERSION="$VERSION" -e LDF="$ldflags" golang:1.26.11 bash -c '
  set -e; apt-get update -qq >/dev/null && apt-get install -y -qq gcc-x86-64-linux-gnu >/dev/null
  mkdir -p dist/linux_amd64_cgo dist/linux_arm64_cgo
  CC=x86_64-linux-gnu-gcc CGO_ENABLED=1 GOOS=linux GOARCH=amd64 go build -buildvcs=false -tags cgo_parser -trimpath -ldflags "$LDF" -o dist/linux_amd64_cgo/graphlume ./cmd/graphlume
  CGO_ENABLED=1 GOOS=linux GOARCH=arm64 go build -buildvcs=false -tags cgo_parser -trimpath -ldflags "$LDF" -o dist/linux_arm64_cgo/graphlume ./cmd/graphlume
  ./dist/linux_arm64_cgo/graphlume version'
for c in linux_amd64_cgo linux_arm64_cgo; do cp LICENSE NOTICE README.md dist/$c/; tar -czf "dist/graphlume_${VERSION}_${c}.tar.gz" -C dist/$c graphlume LICENSE NOTICE README.md; done
(cd dist && shasum -a 256 *.tar.gz *.zip *.exe > SHA256SUMS && cat SHA256SUMS | wc -l)
./scripts/release/verify-stamp.sh "$VERSION"
dist/darwin_arm64/graphlume version
docker run --rm --platform linux/arm64 -v "$PWD/dist":/d alpine:3 /d/linux_arm64/graphlume version
echo DRYRUN-OK
