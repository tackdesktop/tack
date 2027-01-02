#!/bin/bash
# The window's tests in parts, as CI runs them:
#   packaging/ci/ui.sh 0|1|2|3|4|5   a sixth of internal/ui's
#   packaging/ci/ui.sh others        every package below it
set -euo pipefail
cd "$(dirname "$0")/../.."
part=${1:?part}
if [ "$part" = others ]; then
  # skipped: it compares colors around a picture from Slack's site
  go test -timeout 15m -skip '^TestHuddleShotsWindowCompact$' $(go list ./internal/ui/... | grep -v '/internal/ui$')
  exit
fi
bin=$(mktemp -d)/ui.test
go test -c -o "$bin" ./internal/ui
cd internal/ui
tests=$("$bin" -test.list . | grep '^Test' | awk -v p="$part" 'NR % 6 == p' | paste -sd '|' -)
log=$(mktemp)
if "$bin" -test.run "^($tests)\$" -test.timeout 15m > "$log" 2>&1; then
  echo "part $part: ok"
  exit
fi
# the last is what was running when the time ran out
grep -E '^(--- FAIL|panic|FAIL)|^ +(--- FAIL|[a-z_0-9]+_test\.go:)|^[[:space:]]+Test[A-Za-z0-9_/]+ \(' "$log" || tail -50 "$log"
exit 1
