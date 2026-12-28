#!/bin/bash
# Publishes a version of Tack: the packages, their checksums and the signature
# the app checks before it updates.
#   packaging/release/release.sh 0.2.0 [notes.md]
#   DRY=1 …            everything but publishing
#   REPO=owner/name …  a fork's own releases (it needs its own key, too)
set -euo pipefail
cd "$(dirname "$0")/../.."
version=${1:?version}; notes=${2:-}
REPO=${REPO:-tackdesktop/tack}
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "version must be x.y.z" >&2; exit 2; }
if [ "${DRY:-}" != 1 ]; then
  [ -z "$(git status --porcelain)" ] || { echo "commit first" >&2; exit 1; }
  # the app reads releases without a token, so a private repository would
  # look to it like "no new version"
  [ "$(gh repo view "$REPO" --json visibility -q .visibility)" = PUBLIC ] || { echo "$REPO isn't public" >&2; exit 1; }
  ! gh release view "v$version" --repo "$REPO" >/dev/null 2>&1 || { echo "v$version is out already" >&2; exit 1; }
fi
nice go test ./internal/teams ./internal/demo ./internal/desktop ./internal/report ./cmd/clack
out="dist/release-$version"; rm -rf "$out"; mkdir -p "$out"
# where error reports go (docs: internal/report): from the keychain, never from
# the repository. A fork without one has no reports.
REPORT_DSN="${REPORT_DSN:-$(security find-generic-password -s tack-report -a dsn -w 2>/dev/null || true)}"
[ -n "$REPORT_DSN" ] || echo "no REPORT_DSN: this version sends no error reports" >&2
export REPORT_DSN
ARCHS="${ARCHS:-arm64 amd64}" REPO="$REPO" packaging/macos/build-tack.sh "$version"
mv dist/Tack-"$version"-macos-*.zip "$out/"
sed "s|@REPO@|$REPO|g" packaging/release/install.sh > "$out/install.sh"
key=$(go run ./packaging/release sign "$out")
grep -qF "\"$key\"" cmd/clack/teams.go || { echo "the app doesn't accept this key" >&2; exit 1; }
# the package is what people will run: ask it, not the build
"dist/$(go env GOHOSTARCH)/Tack.app/Contents/MacOS/tack" --version | grep -qx "v$version"
ls -l "$out"
[ "${DRY:-}" != 1 ] || exit 0
git tag "v$version" && git push -q "https://github.com/$REPO" "v$version"
args=(--repo "$REPO" --title "Tack $version")
if [ -n "$notes" ]; then args+=(--notes-file "$notes"); else args+=(--notes "Tack $version"); fi
# a draft until every file is up: nobody updates to half a version, and a
# connection that falls costs one more try
again() { for n in 1 2 3 4 5; do "$@" && return; sleep $((n * 15)); done; return 1; }
draft() { gh release view "v$version" --repo "$REPO" >/dev/null 2>&1 || gh release create "v$version" --draft "${args[@]}"; }
again draft
again gh release upload "v$version" "$out"/* --clobber --repo "$REPO"
again gh release edit "v$version" --draft=false --latest --repo "$REPO"
