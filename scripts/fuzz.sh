#!/usr/bin/env bash
# Run every fuzz target for a while: the parsers that read what the network,
# a browser or an uploaded file sends. Usage: scripts/fuzz.sh [time per target]
set -euo pipefail
cd "$(dirname "$0")/.."
time="${1:-20s}"
targets=(
  "./internal/scan FuzzParseNBStat"
  "./internal/scan FuzzCleanTitle"
  "./internal/scan FuzzParseARP"
  "./internal/scan FuzzShortName"
  "./internal/sensor FuzzSSHSoftware"
  "./internal/sensor FuzzNutFields"
  "./internal/sensor FuzzSNMPInput"
  "./internal/syslog FuzzParse"
  "./internal/api FuzzLastForwardedFor"
  "./internal/api FuzzVerifySession"
  "./internal/store FuzzRestore"
  "./internal/backupcrypt FuzzOpen"
)
for t in "${targets[@]}"; do
  read -r pkg name <<<"$t"
  echo "== $name ($pkg, $time)"
  go test "$pkg" -run '^$' -fuzz "^${name}\$" -fuzztime "$time"
done
