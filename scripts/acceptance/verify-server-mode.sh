#!/bin/sh
set -eu
ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)"
exec python3 "$ROOT/scripts/acceptance/verify_server_mode.py" "${DWS_ACCEPTANCE_BINARY:-$ROOT/dws}"
