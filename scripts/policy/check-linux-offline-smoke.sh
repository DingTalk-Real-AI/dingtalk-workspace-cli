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
# missing detail) fail closed.
#
# The POSIX awk fallback parses top-level object fields at each JSON level
# (root -> checks[] item -> detail) so nested sub-objects under detail cannot
# spoof state/payload_version/error_category, matching the jq branch semantics.
validate_doctor_json_posix() {
  json_file="$1"
  awk '
    function is_ws(ch) {
      return ch == " " || ch == "\t" || ch == "\r" || ch == "\n"
    }
    function skip_ws(s, pos,    n) {
      n = length(s)
      while (pos <= n && is_ws(substr(s, pos, 1))) {
        pos++
      }
      return pos
    }
    function scan_string(s, pos,    n, i, ch, esc) {
      n = length(s)
      if (pos > n || substr(s, pos, 1) != "\"") return 0
      esc = 0
      for (i = pos + 1; i <= n; i++) {
        ch = substr(s, i, 1)
        if (esc) { esc = 0; continue }
        if (ch == "\\") { esc = 1; continue }
        if (ch == "\"") return i + 1
      }
      return 0
    }
    function decode_string(raw,    inner, i, n, ch, next_ch, out) {
      inner = substr(raw, 2, length(raw) - 2)
      n = length(inner)
      out = ""
      for (i = 1; i <= n; i++) {
        ch = substr(inner, i, 1)
        if (ch == "\\" && i < n) {
          i++
          next_ch = substr(inner, i, 1)
          if (next_ch == "\"" || next_ch == "\\" || next_ch == "/") out = out next_ch
          else if (next_ch == "n") out = out "\n"
          else if (next_ch == "r") out = out "\r"
          else if (next_ch == "t") out = out "\t"
          else if (next_ch == "b") out = out "\b"
          else if (next_ch == "f") out = out "\f"
          else out = out "\\" next_ch
        } else {
          out = out ch
        }
      }
      return out
    }
    function scan_value(s, pos,    n, ch, depth, in_str, esc, i, rest, stack) {
      n = length(s)
      pos = skip_ws(s, pos)
      if (pos > n) return 0
      ch = substr(s, pos, 1)
      if (ch == "\"") return scan_string(s, pos)
      if (ch == "{" || ch == "[") {
        depth = 0
        in_str = 0
        esc = 0
        for (i = pos; i <= n; i++) {
          ch = substr(s, i, 1)
          if (in_str) {
            if (esc) { esc = 0 }
            else if (ch == "\\") { esc = 1 }
            else if (ch == "\"") { in_str = 0 }
            continue
          }
          if (ch == "\"") { in_str = 1; continue }
          if (ch == "{" || ch == "[") {
            depth++
            stack[depth] = ch
          } else if (ch == "}" || ch == "]") {
            if (depth <= 0) return 0
            if (ch == "}" && stack[depth] != "{") return 0
            if (ch == "]" && stack[depth] != "[") return 0
            delete stack[depth]
            depth--
            if (depth == 0) return i + 1
          }
        }
        return 0
      }
      if (substr(s, pos, 4) == "true") return pos + 4
      if (substr(s, pos, 5) == "false") return pos + 5
      if (substr(s, pos, 4) == "null") return pos + 4
      rest = substr(s, pos)
      if (match(rest, /^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?/)) {
        return pos + RLENGTH
      }
      return 0
    }
    function clear_array(arr,    k) {
      for (k in arr) delete arr[k]
    }
    function parse_object_top(obj, types, raw_vals, str_vals,    n, pos, ch, k_end, key, v_start, v_end, v_ch, v_raw) {
      clear_array(types)
      clear_array(raw_vals)
      clear_array(str_vals)
      n = length(obj)
      pos = skip_ws(obj, 1)
      if (pos > n || substr(obj, pos, 1) != "{") return 0
      pos = skip_ws(obj, pos + 1)
      if (pos <= n && substr(obj, pos, 1) == "}") {
        pos = skip_ws(obj, pos + 1)
        return pos > n
      }
      while (pos <= n) {
        if (substr(obj, pos, 1) != "\"") return 0
        k_end = scan_string(obj, pos)
        if (k_end == 0) return 0
        key = decode_string(substr(obj, pos, k_end - pos))
        pos = skip_ws(obj, k_end)
        if (pos > n || substr(obj, pos, 1) != ":") return 0
        v_start = skip_ws(obj, pos + 1)
        v_end = scan_value(obj, v_start)
        if (v_end == 0) return 0
        v_raw = substr(obj, v_start, v_end - v_start)
        v_ch = substr(v_raw, 1, 1)
        raw_vals[key] = v_raw
        if (v_ch == "\"") {
          types[key] = "string"
          str_vals[key] = decode_string(v_raw)
        } else if (v_ch == "{") {
          types[key] = "object"
          delete str_vals[key]
        } else if (v_ch == "[") {
          types[key] = "array"
          delete str_vals[key]
        } else if (v_raw == "null") {
          types[key] = "null"
          delete str_vals[key]
        } else if (v_raw == "true" || v_raw == "false") {
          types[key] = "bool"
          delete str_vals[key]
        } else {
          types[key] = "number"
          delete str_vals[key]
        }
        pos = skip_ws(obj, v_end)
        if (pos > n) return 0
        ch = substr(obj, pos, 1)
        if (ch == ",") {
          pos = skip_ws(obj, pos + 1)
          continue
        }
        if (ch == "}") {
          pos = skip_ws(obj, pos + 1)
          return pos > n
        }
        return 0
      }
      return 0
    }
    function check_runtime_context_detail(detail_json,    d_types, d_raw, d_str, st, ec_type, ec_val) {
      if (!parse_object_top(detail_json, d_types, d_raw, d_str)) return 0
      if (d_types["payload_version"] != "string" || length(d_str["payload_version"]) == 0) return 0
      if (d_types["state"] != "string") return 0
      st = d_str["state"]
      ec_type = d_types["error_category"]
      ec_val = d_str["error_category"]
      if (st == "ready") {
        if (ec_type == "" || ec_type == "null") return 1
        if (ec_type == "string" && ec_val == "") return 1
        return 0
      }
      if (st == "timeout") {
        return ec_type == "string" && ec_val == "initialization_timeout"
      }
      if (st == "error") {
        return ec_type == "string" && (ec_val == "callback_failed" || ec_val == "invalid_value")
      }
      return 0
    }
    {
      buf = buf $0 "\n"
    }
    END {
      if (!parse_object_top(buf, r_types, r_raw, r_str)) exit 1
      if (r_types["kind"] != "string" || r_str["kind"] != "doctor") exit 1
      if (r_types["checks"] != "array") exit 1
      arr = r_raw["checks"]
      n = length(arr)
      pos = skip_ws(arr, 1)
      if (pos > n || substr(arr, pos, 1) != "[") exit 1
      pos = skip_ws(arr, pos + 1)
      if (pos <= n && substr(arr, pos, 1) == "]") exit 1
      while (pos <= n) {
        e_end = scan_value(arr, pos)
        if (e_end == 0) exit 1
        elem = substr(arr, pos, e_end - pos)
        if (substr(elem, 1, 1) == "{") {
          if (parse_object_top(elem, c_types, c_raw, c_str)) {
            if (c_types["name"] == "string" && c_str["name"] == "runtime_context" && c_types["detail"] == "object") {
              if (check_runtime_context_detail(c_raw["detail"])) {
                exit 0
              }
            }
          }
        }
        pos = skip_ws(arr, e_end)
        if (pos > n) exit 1
        ch = substr(arr, pos, 1)
        if (ch == ",") {
          pos = skip_ws(arr, pos + 1)
          continue
        }
        if (ch == "]") {
          break
        }
        exit 1
      }
      exit 1
    }
  ' "$json_file"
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
    and ((.checks // []) | type == "array" and any(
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
