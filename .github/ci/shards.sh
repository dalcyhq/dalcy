#!/usr/bin/env bash
# Splits the cmd/dalcy tests over the CI test shards.
#
#   shards.sh run <1-4>   run the tests of one shard
#   shards.sh check       fail unless every test runs in exactly one shard
#
# Shards 1 to 3 run the tests whose names match a pattern. Shard 4 runs every other test, so a new test lands in
# shard 4 and is never left out. Every other package runs in shard 4 as well.
set -euo pipefail

# Top-level test name patterns, balanced by measured run time (seconds on one core: about 160, 155, 105, 170).
shard1='^TestSeekIdentity$'
shard2='^(TestChunk|TestWindows|TestTransition|TestWholeRender)'
shard3='^(TestPlan|TestSpeed|TestOp)'
rest="${shard1}|${shard2}|${shard3}"

timeout=20m
pkg=./cmd/dalcy

# filter prints the go test flags that select the cmd/dalcy tests of shard $1.
filter() {
  case "$1" in
  1) echo "-run=${shard1}" ;;
  2) echo "-run=${shard2}" ;;
  3) echo "-run=${shard3}" ;;
  4) echo "-skip=${rest}" ;;
  *) echo "unknown shard: $1" >&2; return 1 ;;
  esac
}

# shard4_packages prints every package except cmd/dalcy, so a package added later is tested too.
shard4_packages() {
  go list ./... | grep -vx 'github.com/dalcyhq/dalcy/cmd/dalcy' || true
}

case "${1:-}" in
run)
  shard="${2:?usage: shards.sh run <1-4>}"
  flag="$(filter "$shard")"
  if [ "$shard" = 4 ]; then
    mapfile -t packages < <(shard4_packages)
    go test -race -timeout "$timeout" "${packages[@]}"
  fi
  go test -race -timeout "$timeout" "$flag" "$pkg"
  ;;
check)
  # go test -list ignores -run and -skip, so the shard patterns are given to -list directly. Shard 4 runs
  # -skip with the same patterns, so it holds the listed tests that no other shard lists.
  all="$(go test -list '.' "$pkg" | grep '^Test' | sort)"
  [ -n "$all" ] || { echo "no tests found in $pkg" >&2; exit 1; }
  seen=""
  for pattern in "$shard1" "$shard2" "$shard3"; do
    mine="$(go test -list "$pattern" "$pkg" | grep '^Test' | sort || true)"
    [ -n "$mine" ] || { echo "no test matches the shard pattern $pattern" >&2; exit 1; }
    echo "pattern $pattern: $(echo "$mine" | wc -l) tests"
    seen="${seen}${mine}"$'\n'
  done
  seen="$(echo -n "$seen" | sort)"
  dup="$(echo "$seen" | uniq -d)"
  [ -z "$dup" ] || { echo "tests in more than one shard:" >&2; echo "$dup" >&2; exit 1; }
  others="$(comm -23 <(echo "$all") <(echo "$seen"))"
  [ -n "$others" ] || { echo "shard 4 runs no tests" >&2; exit 1; }
  echo "shard 4 (everything else): $(echo "$others" | wc -l) tests"
  echo "all $(echo "$all" | wc -l) tests are in exactly one shard"
  # Every package is cmd/dalcy (split by test above) or run whole by shard 4.
  covered="$(printf '%s\n' "github.com/dalcyhq/dalcy/cmd/dalcy" "$(shard4_packages)" | sort)"
  missing="$(comm -23 <(go list ./... | sort) <(echo "$covered"))"
  [ -z "$missing" ] || { echo "packages in no shard:" >&2; echo "$missing" >&2; exit 1; }
  echo "all $(go list ./... | wc -l) packages are in a shard"
  ;;
*)
  echo "usage: shards.sh run <1-4> | check" >&2
  exit 2
  ;;
esac
