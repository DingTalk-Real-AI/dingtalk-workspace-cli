#!/usr/bin/env bash
set -euo pipefail

if [[ ${1:-} != run || $# -lt 2 ]]; then
  echo "usage: $0 run <packages...>" >&2
  exit 2
fi
shift

# The planner supplies import paths. Also accept ./ paths for local runs.
module=$(go list -m)
serial=()
race=()
for package in "$@"; do
  path=$package
  if [[ $package == "$module/"* ]]; then
    path="./${package#"$module"/}"
  fi
  case "$path" in
    ./scripts/policy/multi-im-skill-chain|./scripts/policy/multi-doc-skill-chain|\
    ./cmd/interface-snapshot|./scripts/build/runtime-payload|\
    ./scripts/policy/schemacompat|./scripts/policy/commandcompat)
      serial+=("$package") ;;
    *) race+=("$package") ;;
  esac
done

if (( ${#serial[@]} )); then
  go test -v -count=1 -timeout=12m "${serial[@]}"
fi
if (( ${#race[@]} )); then
  go test -v -race -count=1 -timeout=12m "${race[@]}"
fi
