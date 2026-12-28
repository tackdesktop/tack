#!/bin/bash
# Builds Tack.app (Clack's Teams mode as an app of its own) in dist/.
#   packaging/macos/build-tack.sh 0.2.0          this Mac's processor
#   ARCHS="arm64 amd64" … 0.2.0                  both, one zip each
#   REPO=owner/name                              where it looks for updates
#   REPORT_DSN=https://key@host/1                where error reports go, for those who
#                                                accept; without it there are none
#   SIGN_ID="Developer ID Application: …"        sign for other Macs
# Without SIGN_ID it uses a certificate of your own named "Tack Dev" if this
# Mac trusts one, else an ad hoc signature, which macOS doesn't let notify.
set -euo pipefail
cd "$(dirname "$0")/../.."
version=${1:-0.0.0}
here=$(go env GOHOSTARCH)
export MACOSX_DEPLOYMENT_TARGET=11.0 CGO_ENABLED=1
flags="-s -w -X main.version=v$version -X main.defaultMode=teams -X main.teamsRepo=${REPO:-} -X main.reportDSN=${REPORT_DSN:-}"
sign=${SIGN_ID:-}
if [ -z "$sign" ]; then
  if security find-identity -v -p codesigning | grep -q '"Tack Dev"'; then sign="Tack Dev"; else sign=-; fi
fi
mkdir -p dist
for arch in ${ARCHS:-$here}; do
  case $arch in arm64) cc=arm64 ;; amd64) cc=x86_64 ;; *) echo "unknown arch $arch" >&2; exit 2 ;; esac
  app="dist/$arch/Tack.app"
  rm -rf "$app"
  mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
  GOARCH=$arch CC="clang -arch $cc" go build -trimpath -gcflags=all=-dwarf=false -ldflags="$flags" -o "$app/Contents/MacOS/tack" ./cmd/clack 2> >(grep -v 'ld: warning\|^#' >&2)
  # the transcriber of calls: Apple silicon only, and it says so before macOS 26
  if [ "$arch" = arm64 ]; then
    swiftc -O -swift-version 5 -target arm64-apple-macos11.0 -o "$app/Contents/MacOS/tack-listen" native/listen/main.swift
  fi
  cp assets/tackicon/tack.icns LICENSE THIRD_PARTY_NOTICES.md "$app/Contents/Resources/"
  cp third_party/rusty-teams/LICENSE "$app/Contents/Resources/LICENSE-rusty-teams"
  sed "s/@VERSION@/$version/g" packaging/macos/Info-Tack.plist > "$app/Contents/Info.plist"
  mkdir -p "$app/Contents/Resources/en.lproj" "$app/Contents/Resources/pt-BR.lproj"
  echo '"Send with Tack" = "Send with Tack";' > "$app/Contents/Resources/en.lproj/ServicesMenu.strings"
  echo '"Send with Tack" = "Enviar com o Tack";' > "$app/Contents/Resources/pt-BR.lproj/ServicesMenu.strings"
  printf 'APPL????' > "$app/Contents/PkgInfo"
  plutil -lint -s "$app/Contents/Info.plist"
  for part in "$app/Contents/MacOS/tack-listen" "$app"; do
    [ -e "$part" ] || continue
    case $sign in
      -) codesign --force --sign - "$part" 2>/dev/null ;;
      "Developer ID"*) codesign --force --options runtime --timestamp --entitlements packaging/macos/Clack.entitlements --sign "$sign" "$part" ;;
      *) codesign --force --sign "$sign" "$part" ;;
    esac
  done
  codesign --verify --strict "$app"
  rm -f "dist/Tack-$version-macos-$arch.zip"
  ditto -c -k --keepParent "$app" "dist/Tack-$version-macos-$arch.zip"
  echo "dist/Tack-$version-macos-$arch.zip $(du -h "dist/Tack-$version-macos-$arch.zip" | cut -f1)"
done
