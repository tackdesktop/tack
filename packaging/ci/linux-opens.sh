#!/bin/bash
# Opens a built Tack on a private X server, as CI does:
#   packaging/ci/linux-opens.sh dist/Tack-0.0.0-linux-amd64/tack
# The made-up company has to get its window and quit when asked; the real
# mode, with nobody signed in, has to open the browser for the sign-in.
set -euo pipefail
tack=$(realpath "${1:?the tack binary}")
work=$(mktemp -d)
export LIBGL_ALWAYS_SOFTWARE=1 GALLIUM_DRIVER=llvmpipe CLACK_TIMING=1 DISPLAY=:93
unset WAYLAND_DISPLAY
Xvfb :93 -nolisten tcp -screen 0 1280x800x24 & x=$!
pid=
trap 'kill $x $pid 2>/dev/null || true' EXIT
for _ in $(seq 40); do [ -S /tmp/.X11-unix/X93 ] && break; sleep 0.25; done

# opens HOME-NAME WHAT COMMAND…: runs tack until WHAT holds, then asks it to quit
opens() {
  local home=$work/$1 what=$2; shift 2
  mkdir -p "$home"
  CLACK_TEAMS_HOME=$home CLACK_LOG_DIR=$home/logs "$tack" "$@" > "$home/out" 2>&1 & pid=$!
  local held=0 # twice in a row: a program that is being replaced by another has no name for an instant
  for _ in $(seq 120); do
    if HOME_DIR=$home bash -c "$what"; then held=$((held + 1)); else held=0; fi
    [ $held -ge 2 ] && break
    kill -0 $pid 2>/dev/null || break
    sleep 0.5
  done
  if [ $held -lt 2 ]; then
    echo "it didn't get there: $what"; tail -n 40 "$home/out" "$home"/logs/*.log; return 1
  fi
  sleep 2
  kill -TERM $pid
  for _ in $(seq 60); do kill -0 $pid 2>/dev/null || break; sleep 0.5; done
  if kill -0 $pid 2>/dev/null; then echo "still running 30 s after it was asked to quit"; kill -9 $pid; return 1; fi
}

opens demo 'grep -q "timing: main ready" "$HOME_DIR"/logs/clack.log 2>/dev/null' --demo
echo "the window opens"
opens real 'pgrep -f -- "--user-data-dir=$HOME_DIR" >/dev/null'
echo "the sign-in browser opens"
