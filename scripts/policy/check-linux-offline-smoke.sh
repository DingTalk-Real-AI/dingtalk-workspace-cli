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

# Detect an unprivileged offline network-namespace launcher:
# 1) Unprivileged user + network namespace (`unshare -Urn`) — preferred when
#    permitted by the host kernel.
# 2) Passwordless `sudo -n unshare -n` with `setpriv` dropping back to the
#    calling UID/GID before executing the binary — handles Ubuntu 24.04 runners
#    where AppArmor restricts unprivileged user namespaces.
# Never execute the binary under test as host root.
NETNS_MODE=""
CALLER_UID="$(id -u)"
CALLER_GID="$(id -g)"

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
#   - ready (no error_category)
#   - timeout / initialization_timeout (expected offline native timeout)
#   - error / callback_failed (expected offline native libcurl/callback error)
#   - error / invalid_value (native callback ran and returned an offline value)
# All non-execution failures (payload_unavailable, unsupported_platform,
# load_failed, symbol_unavailable, binding_failed, initialization_rejected, or
# missing detail) fail closed.
validate_doctor_json_posix() {
  json_file="$1"
  compact="$(tr -d ' \t\r\n' < "$json_file")"
  printf '%s\n' "$compact" | grep -Fq '"kind":"doctor"' || return 1

  # Extract the complete JSON object for .checks[] with "name":"runtime_context"
  # and then isolate its nested "detail":{...} object without relying on key order.
  rc_detail="$(printf '%s\n' "$compact" | awk '
    function extract_object(src, start,    i, n, ch, depth, in_str, esc) {
      n = length(src)
      depth = 0
      in_str = 0
      esc = 0
      for (i = start; i <= n; i++) {
        ch = substr(src, i, 1)
        if (in_str) {
          if (esc) { esc = 0 }
          else if (ch == "\\") { esc = 1 }
          else if (ch == "\"") { in_str = 0 }
          continue
        }
        if (ch == "\"") { in_str = 1; continue }
        if (ch == "{") { depth++ }
        else if (ch == "}") {
          depth--
          if (depth == 0) return substr(src, start, i - start + 1)
        }
      }
      return ""
    }
    {
      s = $0
      idx = index(s, "\"checks\":[")
      if (idx == 0) exit 1
      pos = idx + length("\"checks\":[")
      n = length(s)
      while (pos <= n) {
        ch = substr(s, pos, 1)
        if (ch == "]") break
        if (ch == "{") {
          obj = extract_object(s, pos)
          if (obj == "") exit 1
          if (index(obj, "\"name\":\"runtime_context\"") > 0) {
            dpos = index(obj, "\"detail\":{")
            if (dpos == 0) exit 1
            detail = extract_object(obj, dpos + length("\"detail\":"))
            if (detail == "") exit 1
            print detail
            exit 0
          }
          pos += length(obj)
          continue
        }
        pos++
      }
      exit 1
    }
  ')" || return 1

  [ -n "$rc_detail" ] || return 1
  printf '%s\n' "$rc_detail" | grep -Eq '"payload_version":"[^"]+"' || return 1
  if printf '%s\n' "$rc_detail" | grep -Eq '"error_category":"(payload_unavailable|unsupported_platform|load_failed|symbol_unavailable|binding_failed|initialization_rejected)"|"state":"unavailable"'; then
    return 1
  fi
  if printf '%s\n' "$rc_detail" | grep -Fq '"state":"ready"'; then
    if printf '%s\n' "$rc_detail" | grep -Fq '"error_category":'; then
      return 1
    fi
    return 0
  fi
  if printf '%s\n' "$rc_detail" | grep -Fq '"state":"timeout"' &&
    printf '%s\n' "$rc_detail" | grep -Fq '"error_category":"initialization_timeout"'; then
    return 0
  fi
  if printf '%s\n' "$rc_detail" | grep -Fq '"state":"error"' &&
    printf '%s\n' "$rc_detail" | grep -Eq '"error_category":"(callback_failed|invalid_value)"'; then
    return 0
  fi
  return 1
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

if command -v jq >/dev/null 2>&1; then
  if ! jq -e '
    type == "object"
    and .kind == "doctor"
    and ((.checks // []) | any(
      .name == "runtime_context"
      and (.detail | type == "object")
      and ((.detail.payload_version // "") | type == "string" and length > 0)
      and (
        (.detail.state == "ready" and ((.detail.error_category // "") == ""))
        or (.detail.state == "timeout" and .detail.error_category == "initialization_timeout")
        or (.detail.state == "error" and (.detail.error_category == "callback_failed" or .detail.error_category == "invalid_value"))
      )
    ))
  ' "$STDOUT_FILE" >/dev/null 2>&1; then
    printf 'error: offline Linux smoke output did not prove native runtime_context payload loaded and executed (mode=%s)\n' "$NETNS_MODE" >&2
    head -n 40 "$STDOUT_FILE" >&2
    exit 1
  fi
else
  if ! validate_doctor_json_posix "$STDOUT_FILE"; then
    printf 'error: offline Linux smoke output did not prove native runtime_context payload loaded and executed (mode=%s)\n' "$NETNS_MODE" >&2
    head -n 40 "$STDOUT_FILE" >&2
    exit 1
  fi
fi

printf 'Linux offline sandbox smoke passed (mode=%s, exit=0): %s\n' "$NETNS_MODE" "$BIN"
