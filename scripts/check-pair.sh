#!/usr/bin/env bash
# Tests this core together with a local client. A missing client, a missing
# file or a skipped test stops the script.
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
  # Allowed: a fuzz test skips a seed that is no valid input, and one client
  # test names a limit of the client (tests/directives.test.ts).
  if grep -E '^ *--- SKIP|○ skipped|no tests to run|Tests: +0 total' "$log" | grep -vE 'SKIP: Fuzz|nested DSD inside'; then
    echo "FAILED: $1 did not run each test"
    exit 1
  fi
}

cd "$client"
[ -f oracle-server.js ] || { echo "FAILED: $client is not a checkout of the client"; exit 1; }
[ -d node_modules ] || npm ci --silent --no-audit --no-fund
rm -f "$LVT_CLIENT_BUNDLE"
run "the client builds" "$client" npm run build
[ -f "$LVT_CLIENT_BUNDLE" ] || { echo "FAILED: the build made no $LVT_CLIENT_BUNDLE"; exit 1; }
echo "core    $(git -C "$core" describe --always --dirty --tags)  $core"
echo "client  $(git describe --always --dirty --tags)  $client"
echo "bundle  $(sha256sum "$LVT_CLIENT_BUNDLE" | cut -c1-16)"

run "the client has the types of the messages" "$client" npx jest --verbose wire-types

# The whole package, because each new test can use the client's renderer. The
# latency test has a time limit, and does not use the client.
run "core, with the client's renderer" "$core" go test -count=1 -v -skip TestRangeBuildLatency . ./internal/fuzz/invariants
run "the client applies the messages to a page" "$client" npx jest --verbose wire-fixtures
sed -n 's/^ *wire: /  /p' "$log"
run "the other tests of the client" "$client" npx jest --verbose --testPathIgnorePatterns wire-fixtures wire-types node_modules
if [ "$chrome" != --no-chrome ]; then
  run "Chrome, with the local client" "$core/e2e/inspect" go test -count=1 -v -timeout=40m -skip TestRunningCopy .
  echo OK
else
  echo "OK, but without Chrome"
fi
