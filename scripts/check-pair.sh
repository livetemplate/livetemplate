#!/usr/bin/env bash
# Tests this core together with a local client. Nothing is skipped: a missing
# client, a missing file or an old build stops the script.
#
#   scripts/check-pair.sh <client worktree> [--no-chrome]
#
# --no-chrome leaves out the tests of e2e/inspect, which need Docker.
set -euo pipefail

core=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
client=$(cd "${1:?usage: scripts/check-pair.sh <client worktree> [--no-chrome]}" && pwd)
chrome=${2:-}

export GOWORK=off
export LIVETEMPLATE_CLIENT_DIR=$client LIVETEMPLATE_ORACLE_REQUIRED=1
export LIVETEMPLATE_FIXTURES_DIR=$core/testdata/wire LIVETEMPLATE_FIXTURES_REQUIRED=1
export LVT_CLIENT_BUNDLE=$client/dist/livetemplate-client.browser.js

log=$(mktemp)
trap 'rm -f "$log"' EXIT
run() { # title, folder, command...
  echo "== $1"
  (cd "$2" && "${@:3}") >"$log" 2>&1 || { cat "$log"; echo "FAILED: $1"; exit 1; }
  if grep -E '^ *--- SKIP|○ skipped|no tests to run|Tests: +0 total' "$log"; then
    echo "FAILED: $1 did not run each test"
    exit 1
  fi
}

cd "$client"
[ -f oracle-server.js ] || { echo "FAILED: $client is not a checkout of the client"; exit 1; }
[ -d node_modules ] || npm ci --silent --no-audit --no-fund
npm run --silent build >/dev/null 2>&1 || { npm run build; exit 1; }
echo "core    $(git -C "$core" describe --always --dirty --tags)  $core"
echo "client  $(git describe --always --dirty --tags)  $client"
echo "bundle  $(sha256sum "$LVT_CLIENT_BUNDLE" | cut -c1-16)"

run "core writes the same messages" "$core" go test -count=1 -v -run 'TestWire' .
run "core with the client's renderer" "$core" go test -count=1 -v \
  -run 'TSOracle|TypeScriptOracle|TestRange|TestNested|TestStaticsTable|TestContiguousInsert' . ./internal/fuzz/invariants
run "the client applies the messages to a page" "$client" npx jest wire-fixtures
sed -n 's/^ *wire: /  /p' "$log"
if [ "$chrome" != --no-chrome ]; then
  run "Chrome, with the local client" "$core/e2e/inspect" go test -count=1 -v -skip TestRunningCopy .
fi
echo "OK"
