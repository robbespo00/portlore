#!/bin/sh
# Builds the release archives into dist/. Usage: scripts/build-release.sh v1.2.3
set -eu

version=${1:?usage: $0 <version>}
cd "$(dirname "$0")/.."
mkdir -p dist

for target in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64; do
  os=${target%/*}
  arch=${target#*/}
  name="portlore_${version#v}_${os}_${arch}"
  mkdir -p "dist/$name"
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath \
    -ldflags "-s -w -X main.version=$version" -o "dist/$name/portlore" ./cmd/portlore
  cp LICENSE README.md "dist/$name/"
  tar -C dist -czf "dist/$name.tar.gz" "$name"
done

cd dist
if command -v sha256sum >/dev/null; then sha256sum ./*.tar.gz; else shasum -a 256 ./*.tar.gz; fi >checksums.txt
