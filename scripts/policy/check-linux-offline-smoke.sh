#!/bin/sh
set -eu

# Run an offline network-isolated cold-start smoke check against a Linux dws
# binary with its embedded runtime payload:
#   DWS_DISABLE_AGENT_CACHE=1 dws doctor --json
#
# In an isolated network namespace, the runtime payload falls back to
# dlopen("libcurl.so.4") / system OpenSSL 3.x; any leaked static OpenSSL 1.1.x
# symbols in dws's .dynsym crash immediately with SIGSEGV (exit 139).

usage() {
  printf 'usage: %s <linux-dws-binary>\n' "$0" >&2
  exit 2
}

[ "$#" -eq 1 ] || usage
BIN="$1"

HOST_OS="$(uname -s)"
if [ "$HOST_OS" != "Linux" ]; then
  printf 'error: offline Linux sandbox smoke requires a Linux host (got %s)\n' "$HOST_OS" >&2
  exit 1
fi

if [ ! -f "$BIN" ] || [ ! -x "$BIN" ]; then
  printf 'error: Linux dws binary is missing or not executable: %s\n' "$BIN" >&2
  exit 1
fi

if ! command -v unshare >/dev/null 2>&1; then
  printf 'error: unshare is required for offline network-namespace smoke testing\n' >&2
  exit 1
fi

JSON_PARSER=""
if command -v jq >/dev/null 2>&1; then
  JSON_PARSER="jq"
elif command -v python3 >/dev/null 2>&1; then
  JSON_PARSER="python3"
else
  printf 'error: jq or python3 is required to strictly parse doctor JSON output\n' >&2
  exit 1
fi

# Detect an unprivileged offline network-namespace launcher:
# 1) Reject root callers (uid 0) up front so neither unshare -Urn nor setpriv
#    can ever execute the binary under test as host root.
# 2) Unprivileged user + network namespace (`unshare -Urn`) — preferred when
#    permitted by the host kernel.
# 3) Passwordless `sudo -n unshare -n` with `setpriv` dropping back to the
#    calling UID/GID before executing the binary — handles Ubuntu 24.04 runners
#    where AppArmor restricts unprivileged user namespaces.
NETNS_MODE=""
CALLER_UID="$(id -u)"
CALLER_GID="$(id -g)"

if [ "$CALLER_UID" -eq 0 ]; then
  printf 'error: refusing to run offline Linux smoke as root (uid 0); run as an unprivileged user\n' >&2
  exit 1
fi

if unshare -Urn true >/dev/null 2>&1; then
  NETNS_MODE="unshare-user"
elif command -v sudo >/dev/null 2>&1 && command -v setpriv >/dev/null 2>&1 &&
  sudo -n unshare -n setpriv --reuid="$CALLER_UID" --regid="$CALLER_GID" --clear-groups true >/dev/null 2>&1; then
  NETNS_MODE="sudo-unshare-setpriv"
else
  printf 'error: cannot create a non-root offline network namespace (neither unshare -Urn nor passwordless sudo -n unshare -n with setpriv succeeded)\n' >&2
  exit 1
fi

TMP_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/dws-linux-offline-smoke.XXXXXX")"
cleanup() {
  rm -rf "$TMP_ROOT" 2>/dev/null || true
}
trap cleanup EXIT HUP INT TERM

# Stage a copy of the binary in the isolated temp directory so adjacent runtime
# payload materialization never dirties the caller's workspace or dist/ tree.
STAGE_DIR="$TMP_ROOT/bin"
HOME_DIR="$TMP_ROOT/home"
CACHE_DIR="$TMP_ROOT/cache"
CONFIG_DIR="$TMP_ROOT/config"
STDOUT_FILE="$TMP_ROOT/doctor.stdout"
STDERR_FILE="$TMP_ROOT/doctor.stderr"
mkdir -p "$STAGE_DIR" "$HOME_DIR" "$CACHE_DIR" "$CONFIG_DIR"
cp "$BIN" "$STAGE_DIR/dws"
chmod 0755 "$STAGE_DIR/dws"

run_offline_doctor() {
  set -- env \
    "HOME=$HOME_DIR" \
    "XDG_CACHE_HOME=$CACHE_DIR" \
    "XDG_CONFIG_HOME=$CONFIG_DIR" \
    "DWS_CONFIG_DIR=$CONFIG_DIR/dws" \
    "DWS_DISABLE_AGENT_CACHE=1" \
    "DWS_DISABLE_KEYCHAIN=1" \
    "DO_NOT_TRACK=1" \
    "DWS_AUDIT=0" \
    "$STAGE_DIR/dws" doctor --json

  case "$NETNS_MODE" in
    unshare-user)
      unshare -Urn "$@"
      ;;
    sudo-unshare-setpriv)
      sudo -n unshare -n setpriv --reuid="$CALLER_UID" --regid="$CALLER_GID" --clear-groups "$@"
      ;;
  esac
}

# Verify that runtime_context diagnostics prove the embedded native runtime
# payload actually materialized, loaded, bound, and entered native execution:
#   - ready (no error_category, null, or empty string)
#   - timeout / initialization_timeout (expected offline native timeout)
#   - error / callback_failed (expected offline native libcurl/callback error)
#   - error / invalid_value (native callback ran and returned an offline value)
# All non-execution failures (payload_unavailable, unsupported_platform,
# load_failed, symbol_unavailable, binding_failed, initialization_rejected, or
# missing detail) and any malformed/trailing JSON fail closed.
validate_doctor_json_jq() {
  jq -s -e '
    length == 1
    # jq also accepts NaN and Infinity, including in unrelated nested fields.
    and all(.. | numbers; (isnan or isinfinite) | not)
    and (.[0] | (
      type == "object"
      and .kind == "doctor"
      and (.checks | type == "array" and any(
        type == "object"
        and .name == "runtime_context"
        and (.detail | type == "object")
        and (.detail.payload_version | type == "string" and length > 0)
        and (
          (.detail.state == "ready" and (.detail.error_category == null or .detail.error_category == ""))
          or (.detail.state == "timeout" and .detail.error_category == "initialization_timeout")
          or (.detail.state == "error" and (.detail.error_category == "callback_failed" or .detail.error_category == "invalid_value"))
        )
      ))
    ))
  ' "$1" >/dev/null 2>&1
}

validate_doctor_json_python3() {
  python3 - "$1" >/dev/null 2>&1 <<'PY'
import json
import sys


def reject_constant(_value):
    raise ValueError("non-standard JSON constant")


try:
    with open(sys.argv[1], "r", encoding="utf-8") as fh:
        data = json.loads(fh.read(), parse_constant=reject_constant)
except Exception:
    sys.exit(1)

if not isinstance(data, dict) or data.get("kind") != "doctor":
    sys.exit(1)

checks = data.get("checks")
if not isinstance(checks, list):
    sys.exit(1)

for item in checks:
    if not isinstance(item, dict) or item.get("name") != "runtime_context":
        continue
    detail = item.get("detail")
    if not isinstance(detail, dict):
        continue
    pv = detail.get("payload_version")
    if not isinstance(pv, str) or len(pv) == 0:
        continue
    state = detail.get("state")
    if not isinstance(state, str):
        continue
    ec = detail.get("error_category")
    if state == "ready" and (ec is None or ec == ""):
        sys.exit(0)
    if state == "timeout" and ec == "initialization_timeout":
        sys.exit(0)
    if state == "error" and ec in ("callback_failed", "invalid_value"):
        sys.exit(0)

sys.exit(1)
PY
}

status=0
run_offline_doctor >"$STDOUT_FILE" 2>"$STDERR_FILE" || status=$?
if [ "$status" -ne 0 ]; then
  printf 'error: offline Linux smoke failed (mode=%s, exit=%s) for %s\n' "$NETNS_MODE" "$status" "$BIN" >&2
  if [ -s "$STDERR_FILE" ]; then
    printf '%s\n' '--- stderr ---' >&2
    head -n 40 "$STDERR_FILE" >&2
  fi
  if [ -s "$STDOUT_FILE" ]; then
    printf '%s\n' '--- stdout ---' >&2
    head -n 40 "$STDOUT_FILE" >&2
  fi
  exit 1
fi

if [ ! -s "$STDOUT_FILE" ]; then
  printf 'error: offline Linux smoke produced empty stdout (mode=%s) for %s\n' "$NETNS_MODE" "$BIN" >&2
  exit 1
fi

case "$JSON_PARSER" in
  jq)
    if ! validate_doctor_json_jq "$STDOUT_FILE"; then
      printf 'error: offline Linux smoke output did not prove native runtime_context payload loaded and executed (mode=%s, parser=jq)\n' "$NETNS_MODE" >&2
      head -n 40 "$STDOUT_FILE" >&2
      exit 1
    fi
    ;;
  python3)
    if ! validate_doctor_json_python3 "$STDOUT_FILE"; then
      printf 'error: offline Linux smoke output did not prove native runtime_context payload loaded and executed (mode=%s, parser=python3)\n' "$NETNS_MODE" >&2
      head -n 40 "$STDOUT_FILE" >&2
      exit 1
    fi
    ;;
esac

printf 'Linux offline sandbox smoke passed (mode=%s, exit=0): %s\n' "$NETNS_MODE" "$BIN"
