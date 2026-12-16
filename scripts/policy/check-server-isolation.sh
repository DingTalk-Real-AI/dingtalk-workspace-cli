#!/bin/sh
set -eu
ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)"
exec python3 "$ROOT/scripts/policy/server-isolation-inventory.py" "$ROOT" "$@"
