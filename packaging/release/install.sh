#!/bin/bash
# Puts Tack in ~/Applications. From then on it updates itself.
#   curl -fsSL https://github.com/@REPO@/releases/latest/download/install.sh | bash
set -euo pipefail
lang=$(defaults read -g AppleLocale 2>/dev/null || echo "${LANG:-}")
say() { case $lang in pt*) echo "$1" ;; *) echo "$2" ;; esac; }
repo=${TACK_REPO:-@REPO@}
base=${TACK_BASE:-https://github.com/$repo/releases/latest/download}
[ "$(uname)" = Darwin ] || { say "Por enquanto o Tack só tem versão para macOS." "Tack is only for macOS for now." >&2; exit 1; }
case $(uname -m) in arm64) arch=arm64 ;; *) arch=amd64 ;; esac
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
curl -fsSL "$base/SHA256SUMS" -o "$tmp/SHA256SUMS"
line=$(grep -E "  Tack-[0-9.]+-macos-$arch\.zip$" "$tmp/SHA256SUMS") || { say "Não há pacote para este Mac ($arch)." "There is no package for this Mac ($arch)." >&2; exit 1; }
zip=${line##* }
say "Baixando $zip" "Downloading $zip"
curl -fL --progress-bar "$base/$zip" -o "$tmp/$zip"
(cd "$tmp" && echo "$line" | shasum -a 256 -c - >/dev/null) || { say "O arquivo baixado não confere com o publicado." "The download isn't the file that was published." >&2; exit 1; }
ditto -x -k "$tmp/$zip" "$tmp/app"
codesign --verify --strict "$tmp/app/Tack.app"
if pgrep -f 'Tack.app/Contents/MacOS/tack' >/dev/null; then say "Feche o Tack e rode de novo." "Quit Tack and run this again." >&2; exit 1; fi
dest="${TACK_DEST:-$HOME/Applications}"
mkdir -p "$dest"
rm -rf "$dest/Tack.app"
mv "$tmp/app/Tack.app" "$dest/"
found=
for b in "Google Chrome" "Microsoft Edge" "Brave Browser" "Chromium"; do
  for d in /Applications "$HOME/Applications"; do [ ! -d "$d/$b.app" ] || found=1; done
done
[ -n "$found" ] || say "Atenção: o Tack precisa do Chrome, Edge ou Brave para o login do Teams." "Note: Tack needs Chrome, Edge or Brave to sign in to Teams."
say "Pronto: $dest/Tack.app" "Done: $dest/Tack.app"
[ -n "${TACK_NO_OPEN:-}" ] || open "$dest/Tack.app"
