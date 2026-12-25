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

# Detect the safest working offline network-namespace launcher:
# 1) Unprivileged user + network namespace (`unshare -Urn`) — preferred when
#    permitted by the host kernel.
# 2) Passwordless `sudo -n unshare -n` with `setpriv` dropping back to the
#    calling UID/GID — handles Ubuntu 24.04 runners where AppArmor restricts
#    unprivileged user namespaces.
# 3) Passwordless `sudo -n unshare -n` fallback when `setpriv` is unavailable.
NETNS_MODE=""
CALLER_UID="$(id -u)"
CALLER_GID="$(id -g)"

if unshare -Urn true >/dev/null 2>&1; then
  NETNS_MODE="unshare-user"
elif command -v sudo >/dev/null 2>&1 && command -v setpriv >/dev/null 2>&1 &&
  sudo -n unshare -n setpriv --reuid="$CALLER_UID" --regid="$CALLER_GID" --clear-groups true >/dev/null 2>&1; then
  NETNS_MODE="sudo-unshare-setpriv"
elif command -v sudo >/dev/null 2>&1 && sudo -n unshare -n true >/dev/null 2>&1; then
  NETNS_MODE="sudo-unshare"
else
  printf 'error: cannot create an offline network namespace (neither unshare -Urn nor passwordless sudo -n unshare -n succeeded)\n' >&2
  exit 1
fi

TMP_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/dws-linux-offline-smoke.XXXXXX")"
cleanup() {
  rm -rf "$TMP_ROOT" 2>/dev/null || {
    if [ "$NETNS_MODE" = "sudo-unshare" ] && command -v sudo >/dev/null 2>&1; then
      sudo -n rm -rf "$TMP_ROOT" 2>/dev/null || true
    fi
  }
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
if [ "$NETNS_MODE" = "sudo-unshare" ]; then
  chmod 0777 "$TMP_ROOT" "$STAGE_DIR" "$HOME_DIR" "$CACHE_DIR" "$CONFIG_DIR"
fi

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
    sudo-unshare)
      sudo -n unshare -n "$@"
      ;;
  esac
}

status=0
run_offline_doctor >"$STDOUT_FILE" 2>"$STDERR_FILE" || status=$?
if [ "$status" -ne 0 ]; then
  printf 'error: offline Linux smoke failed (mode=%s, exit=%s) for %s\n' "$NETNS_MODE" "$status" "$BIN" >&2
  if [ -s "$STDERR_FILE" ]; then
    printf '--- stderr ---\n' >&2
    head -n 40 "$STDERR_FILE" >&2
  fi
  if [ -s "$STDOUT_FILE" ]; then
    printf '--- stdout ---\n' >&2
    head -n 40 "$STDOUT_FILE" >&2
  fi
  exit 1
fi

if [ ! -s "$STDOUT_FILE" ]; then
  printf 'error: offline Linux smoke produced empty stdout (mode=%s) for %s\n' "$NETNS_MODE" "$BIN" >&2
  exit 1
fi

if command -v jq >/dev/null 2>&1; then
  if ! jq -e 'type == "object" and .kind == "doctor" and ((.checks // []) | any(.name == "runtime_context"))' "$STDOUT_FILE" >/dev/null 2>&1; then
    printf 'error: offline Linux smoke output did not contain a valid doctor runtime_context JSON report (mode=%s)\n' "$NETNS_MODE" >&2
    head -n 40 "$STDOUT_FILE" >&2
    exit 1
  fi
else
  if ! grep -Fq '"kind": "doctor"' "$STDOUT_FILE" && ! grep -Fq '"kind":"doctor"' "$STDOUT_FILE"; then
    printf 'error: offline Linux smoke output is missing doctor JSON kind (mode=%s)\n' "$NETNS_MODE" >&2
    head -n 40 "$STDOUT_FILE" >&2
    exit 1
  fi
  if ! grep -Fq '"runtime_context"' "$STDOUT_FILE"; then
    printf 'error: offline Linux smoke output is missing runtime_context check (mode=%s)\n' "$NETNS_MODE" >&2
    head -n 40 "$STDOUT_FILE" >&2
    exit 1
  fi
fi

printf 'Linux offline sandbox smoke passed (mode=%s, exit=0): %s\n' "$NETNS_MODE" "$BIN"
