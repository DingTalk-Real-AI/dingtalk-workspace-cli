#!/bin/sh
set -eu
ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)"
cd "$ROOT"
case "$(go env GOOS)" in darwin) mode=pie ;; *) mode=default ;; esac
exec go run -buildmode="$mode" ./internal/server/perfprobe "$@"
