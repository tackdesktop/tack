#!/bin/bash
# Builds Tack for this Linux machine, in dist/. It doesn't look for updates.
#   packaging/linux/build-tack.sh 0.2.0
# Libraries it needs to build: docs/LINUX.md
set -euo pipefail
cd "$(dirname "$0")/../.."
version=${1:-0.0.0}
arch=$(go env GOARCH)
name=Tack-$version-linux-$arch
out=dist/$name
rm -rf "$out"
mkdir -p "$out"
CGO_ENABLED=1 go build -trimpath -ldflags="-s -w -X main.version=v$version -X main.defaultMode=teams" -o "$out/tack" ./cmd/clack
cp packaging/linux/tack.desktop LICENSE THIRD_PARTY_NOTICES.md "$out/"
cp third_party/rusty-teams/LICENSE "$out/LICENSE-rusty-teams"
cp assets/tackicon/tack-512.png "$out/tack.png"
tar -C dist -czf "dist/$name.tar.gz" "$name"
echo "dist/$name.tar.gz $(du -h "dist/$name.tar.gz" | cut -f1)"
