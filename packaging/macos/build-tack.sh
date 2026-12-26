#!/bin/bash
# Builds Tack.app (Clack's Teams mode as an app of its own) in dist/.
#   packaging/macos/build-tack.sh 0.2.0          this Mac's processor
#   ARCHS="arm64 amd64" … 0.2.0                  both, one zip each
#   REPO=owner/name                              where it looks for updates
#   SIGN_ID="Developer ID Application: …"        sign for other Macs; without
#                                                it, the signature is ad hoc
set -euo pipefail
cd "$(dirname "$0")/../.."
version=${1:-0.0.0}
here=$(go env GOHOSTARCH)
export MACOSX_DEPLOYMENT_TARGET=11.0 CGO_ENABLED=1
flags="-s -w -X main.version=v$version -X main.defaultMode=teams -X main.teamsRepo=${REPO:-}"
mkdir -p dist
for arch in ${ARCHS:-$here}; do
  case $arch in arm64) cc=arm64 ;; amd64) cc=x86_64 ;; *) echo "unknown arch $arch" >&2; exit 2 ;; esac
  app="dist/$arch/Tack.app"
  rm -rf "$app"
  mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
  GOARCH=$arch CC="clang -arch $cc" go build -trimpath -gcflags=all=-dwarf=false -ldflags="$flags" -o "$app/Contents/MacOS/tack" ./cmd/clack 2> >(grep -v 'ld: warning\|^#' >&2)
  cp assets/tackicon/tack.icns LICENSE THIRD_PARTY_NOTICES.md "$app/Contents/Resources/"
  cp third_party/rusty-teams/LICENSE "$app/Contents/Resources/LICENSE-rusty-teams"
  sed "s/@VERSION@/$version/g" packaging/macos/Info-Tack.plist > "$app/Contents/Info.plist"
  printf 'APPL????' > "$app/Contents/PkgInfo"
  plutil -lint -s "$app/Contents/Info.plist"
  if [ "${SIGN_ID:--}" = - ]; then
    codesign --force --sign - "$app" 2>/dev/null
  else
    codesign --force --options runtime --timestamp --sign "$SIGN_ID" "$app"
  fi
  codesign --verify --strict "$app"
  rm -f "dist/Tack-$version-macos-$arch.zip"
  ditto -c -k --keepParent "$app" "dist/Tack-$version-macos-$arch.zip"
  echo "dist/Tack-$version-macos-$arch.zip $(du -h "dist/Tack-$version-macos-$arch.zip" | cut -f1)"
done
