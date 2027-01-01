#!/bin/bash
# Opens a built Tack.app on a Mac with nobody at it, as CI does:
#   packaging/ci/quiet-start.sh dist/amd64/Tack.app
# One that an update started again by itself has to stay behind the app in
# front, with its window or without one, as it was; one that somebody opens
# comes to the front. It takes the screen: not for a Mac in use.
set -euo pipefail
app=$(cd "${1:?the app}" && pwd)
work=$(mktemp -d)
cat > "$work/windows.swift" <<'EOF'
import CoreGraphics
import Foundation
// the windows on the screen of a process, and whose is the one in front
let pid = Int(CommandLine.arguments[1])!
let all = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] ?? []
let normal = all.filter { $0[kCGWindowLayer as String] as? Int == 0 }
print(normal.filter { $0[kCGWindowOwnerPID as String] as? Int == pid }.count)
EOF
swiftc -o "$work/windows" "$work/windows.swift"
pid=
trap 'kill $pid 2>/dev/null || true; killall Calculator 2>/dev/null || true' EXIT
front() { lsappinfo info -only bundleid "$(lsappinfo front)" | sed -n 's/.*="\(.*\)"$/\1/p'; } # bundleID="…", or "CFBundleIdentifier"="…"

# starts NAME ARGS…: opens the app and waits until it's ready
starts() {
  local home=$work/$1; shift
  mkdir -p "$home"
  open -a Calculator
  for _ in $(seq 40); do [ "$(front)" = com.apple.calculator ] && break; sleep 0.5; done
  [ "$(front)" = com.apple.calculator ] || { echo "the calculator isn't in front: $(front)"; return 1; }
  open "${quiet[@]}" --env CLACK_TEAMS_HOME="$home" --env CLACK_LOG_DIR="$home/logs" --env CLACK_TIMING=1 "$app" --args "$@" --demo
  for _ in $(seq 120); do grep -q 'ui: core ready' "$home"/logs/clack.log 2>/dev/null && break; sleep 0.5; done
  grep -q 'ui: core ready' "$home"/logs/clack.log || { echo "it didn't open"; tail -n 40 "$home"/logs/clack.log; return 1; }
  sleep 3
  pid=$(pgrep -f "$app/Contents/MacOS/tack" | head -1)
}
ends() {
  kill -TERM "$pid"
  for _ in $(seq 60); do kill -0 "$pid" 2>/dev/null || { pid=; return 0; }; sleep 0.5; done
  echo "still running 30 s after it was asked to quit"; return 1
}
is() { # WHAT FRONT WINDOWS
  local f w; f=$(front); w=$("$work/windows" "$pid")
  echo "$1: $f in front, $w windows"
  [ "$f" = "$2" ] && [ "$w" = "$3" ] || { echo "want $2 and $3"; exit 1; }
}

quiet=(-g)
starts shown -quiet-start=shown
is "started again with its window" com.apple.calculator 1
ends
starts hidden -quiet-start=hidden
is "started again with no window" com.apple.calculator 0
open "$app" # the Dock's click
sleep 3
is "opened from the Dock then" app.tack.desktop 1
ends
quiet=(-n)
starts opened
is "opened by somebody" app.tack.desktop 1
ends
