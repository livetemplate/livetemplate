#!/usr/bin/env bash
# Runs all tests of core. The root package has most of the tests, and they run
# one after the other. So this script divides them into parts that run at the
# same time. The tests that measure time (Latency in the name) run alone at the
# end. Arguments go to each `go test`, for example -race or -v.
#
#   scripts/test.sh            4 parts
#   TEST_PARTS=8 scripts/test.sh
set -euo pipefail
export GOWORK=off
parts=${TEST_PARTS:-4}
logs=$(mktemp -d)
trap 'rm -rf "$logs"' EXIT

go test -list . . | grep -E '^(Test|Example|Fuzz)' > "$logs/all"
grep Latency "$logs/all" | paste -sd '|' > "$logs/timed"
grep -v Latency "$logs/all" > "$logs/names"
root=$(go list .)

pids=()
for ((i = 0; i < parts; i++)); do
    run=$(awk -v n="$parts" -v i="$i" 'NR % n == i' "$logs/names" | paste -sd '|')
    go test -timeout=300s "$@" -run "^($run)\$" . > "$logs/$i" 2>&1 &
    pids+=($!)
done
go list ./... | grep -vxF "$root" | xargs go test -timeout=300s "$@" > "$logs/packages" 2>&1 &
pids+=($!)

failed=0
for pid in "${pids[@]}"; do
    wait "$pid" || failed=1
done
go test -timeout=300s "$@" -run "^($(cat "$logs/timed"))\$" . > "$logs/timed.log" 2>&1 || failed=1
cat "$logs/packages" "$logs/timed.log"
for ((i = 0; i < parts; i++)); do cat "$logs/$i"; done
echo "$(wc -l < "$logs/all") tests of the root package in $parts parts, and $(tr '|' '\n' < "$logs/timed" | wc -l) of them alone"
exit "$failed"
