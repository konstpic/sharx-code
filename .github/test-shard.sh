#!/usr/bin/env bash
set -euo pipefail

# Keep the entire package list dynamic, including packages added in future.
if [[ $1 == other ]]; then
  service=$(go list ./web/service)
  packages=$(go list ./... | grep -Fxv "$service")
  mapfile -t targets <<< "$packages"
  go test -count=1 "${targets[@]}"
  exit 0
fi

# Each runner has its own PostgreSQL. Keep subtests with their parent and
# run the binary in the package directory, as go test normally does.
shard=$1
total=$2
binary="$RUNNER_TEMP/service.test"
go test -c -o "$binary" ./web/service
cd web/service
names=$("$binary" -test.list '^(Test|Example|Fuzz)' | grep -E '^(Test|Example|Fuzz)[^[:space:]]*$' | LC_ALL=C sort)
pattern=$(awk -v i="$shard" -v n="$total" '
  NF && (NR-1)%n == i-1 {printf "%s%s", sep, $0; sep="|"}
' <<< "$names")
test -n "$pattern"
"$binary" -test.run "^($pattern)$" -test.count=1 -test.timeout=10m
