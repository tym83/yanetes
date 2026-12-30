#!/usr/bin/env bash
# Builds ya for the computers of people:
#
#   programs.sh <version> <directory>
set -euo pipefail

version=$1
mkdir -p "$2"
out=$(cd "$2" && pwd)
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
for platform in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
	CGO_ENABLED=0 GOOS=${platform%/*} GOARCH=${platform#*/} go build -trimpath -ldflags '-s -w' -o "$work/ya" ./cmd/ya
	cp LICENSE "$work/"
	tar -C "$work" --owner=0 --group=0 -czf "$out/ya-$version-${platform/\//-}.tar.gz" ya LICENSE
done
cd "$out" && sha256sum ya-*.tar.gz >SHA256SUMS
