#!/bin/sh
set -eu

# Verify that the shipped binary can render help for every public top-level
# command with isolated local state and no network access. Interface Integrity
# checks the complete tree; this smoke test checks the compiled artifact.

ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)"
BIN="${DWS_BIN:-$ROOT/dws}"
BASELINE="$ROOT/test/fixtures/cli-interface-baseline.txt"

if [ ! -x "$BIN" ]; then
  printf 'error: dws binary not found at %s (run make build first)\n' "$BIN" >&2
  exit 1
fi
if [ ! -f "$BASELINE" ]; then
  printf 'error: interface baseline missing at %s\n' "$BASELINE" >&2
  exit 1
fi

SNAPSHOT_HOME="$(mktemp -d)"
SNAPSHOT_BIN="$(mktemp)"
CURRENT="$(mktemp)"
trap 'rm -rf "$CURRENT" "$SNAPSHOT_HOME" "$SNAPSHOT_BIN"' EXIT

cd "$ROOT"
export DWS_CONFIG_DIR="$SNAPSHOT_HOME/.dws" DWS_DISABLE_KEYCHAIN=1
go build -o "$SNAPSHOT_BIN" ./scripts/policy/interface-baseline
HOME="$SNAPSHOT_HOME" DWS_DISABLE_KEYCHAIN=1 DWS_LANG=zh "$SNAPSHOT_BIN" >"$CURRENT"

root_commands() {
  awk '
    /^\[root\]$/ {
      in_root = 1
      next
    }
    /^\[/ {
      if (in_root) {
        exit
      }
      next
    }
    in_root {
      line = $0
      sub(/^[[:space:]]*/, "", line)
      if (line ~ /^commands:[[:space:]]*/) {
        sub(/^commands:[[:space:]]*/, "", line)
        gsub(/,[[:space:]]*/, " ", line)
        print line
        found = 1
        exit
      }
    }
    END {
      if (!found) {
        exit 1
      }
    }
  ' "$1"
}

baseline_commands="$(root_commands "$BASELINE")" || {
  printf 'error: no root commands found in interface baseline\n' >&2
  exit 1
}
current_commands="$(root_commands "$CURRENT")" || {
  printf 'error: no root commands found in current interface contract\n' >&2
  exit 1
}
if [ "$baseline_commands" != "$current_commands" ]; then
  printf 'error: interface baseline root commands are stale (run make update-interface-baseline)\n' >&2
  printf '  baseline: %s\n  current:  %s\n' "$baseline_commands" "$current_commands" >&2
  exit 1
fi

# DWS_DISABLE_KEYCHAIN=1 routes the DEK to a file (the Linux scheme) instead of
# the macOS system Keychain. Without it, running the binary under this fresh
# HOME triggers a GUI Keychain authorization prompt that blocks the
# non-interactive smoke test indefinitely. Linux CI already uses the file DEK.
capture_help() {
  HOME="$SNAPSHOT_HOME" DWS_KEYCHAIN_DIR="$DWS_CONFIG_DIR/keychain" DO_NOT_TRACK=1 DWS_AUDIT=0 DWS_LANG=zh "$BIN" "$@" --help 2>&1
}

root_help="$(capture_help)" || {
  printf 'error: dws --help exited non-zero\n%s\n' "$root_help" >&2
  exit 1
}

run_command_help() {
  output="$(capture_help "$@")" || {
    printf 'error: dws %s --help exited non-zero\n%s\n' "$*" "$output" >&2
    return 1
  }
  if [ "$output" = "$root_help" ]; then
    printf 'error: dws %s --help resolved to root help instead of command-specific help\n' "$*" >&2
    return 1
  fi
  usage_line="$(printf '%s\n' "$output" | awk '/^Usage:$/ { getline; print; exit }')"
  expected_usage="  dws $*"
  case "$usage_line" in
    "$expected_usage"|"$expected_usage "*) ;;
    *)
      printf 'error: dws %s --help reported unexpected usage identity: %s\n' "$*" "$usage_line" >&2
      return 1
      ;;
  esac
}

# Cobra currently treats an unknown command followed by --help as root help
# with exit status 0. Keep a negative case here so exit status alone can never
# make the smoke check pass for a command that did not resolve.
unknown_command="__dws_cli_smoke_unknown_command__"
if run_command_help "$unknown_command" >/dev/null 2>&1; then
  printf 'error: unknown command %s unexpectedly produced command-specific help\n' "$unknown_command" >&2
  exit 1
fi

gray_products="$(jq -r '.products | keys[]' "$ROOT/internal/app/gray-products.json")"
is_gray_product() {
  for gray_product in $gray_products; do
    if [ "$1" = "$gray_product" ]; then
      return 0
    fi
  done
  return 1
}

count=0
for command in $current_commands; do
  if ! is_gray_product "$command"; then
    run_command_help "$command"
    count=$((count + 1))
  fi
done

# Gray products stay in the declaration tree. Help is filtered separately from dispatch.
gray_count=0
for gray_product in $gray_products; do
  if printf '%s\n' "$root_help" | grep -Eq "^[[:space:]]+${gray_product}[[:space:]]" ||
    run_command_help "$gray_product" >/dev/null 2>&1; then
    printf 'error: dws help must hide %s without a gray grant\n' "$gray_product" >&2
    exit 1
  fi
  denied_status=0
  case "$gray_product" in
    ec)
      denied="$(HOME="$SNAPSHOT_HOME" DWS_KEYCHAIN_DIR="$DWS_CONFIG_DIR/keychain" DO_NOT_TRACK=1 DWS_AUDIT=0 \
        "$BIN" ec ls --mock --format json)" || denied_status=$?
      ;;
    service-window)
      denied="$(HOME="$SNAPSHOT_HOME" DWS_KEYCHAIN_DIR="$DWS_CONFIG_DIR/keychain" DO_NOT_TRACK=1 DWS_AUDIT=0 \
        "$BIN" service-window my accounts --mock --format json)" || denied_status=$?
      ;;
    dingtalk-tag)
      denied="$(HOME="$SNAPSHOT_HOME" DWS_KEYCHAIN_DIR="$DWS_CONFIG_DIR/keychain" DO_NOT_TRACK=1 DWS_AUDIT=0 \
        "$BIN" dingtalk-tag connect list --mock --format json)" || denied_status=$?
      ;;
    *)
      printf 'error: missing offline mock smoke invocation for gray product %s\n' "$gray_product" >&2
      exit 1
      ;;
  esac
  if [ "$denied_status" -ne 3 ] || ! printf '%s\n' "$denied" | jq -e '.error.type == "validation" and .error.subtype == "gray_not_enabled" and .error.execution_started == false' >/dev/null; then
    printf 'error: offline %s execution must fail closed without a gray grant\n' "$gray_product" >&2
    exit 1
  fi
  gray_count=$((gray_count + 1))
done
DWS_CONFIG_DIR="$SNAPSHOT_HOME/gray-fixture"
mkdir "$DWS_CONFIG_DIR"
DWS_EC_GRAY_TEST_CONFIG_DIR="$DWS_CONFIG_DIR" go test -count=1 ./internal/app -run '^TestContextWriteGrayPolicyFixture$'
root_help="$(capture_help)"
for gray_product in $gray_products; do
  run_command_help "$gray_product"
done

printf 'CLI smoke check: ok (root + %s public top-level commands + %s gray products)\n' "$count" "$gray_count"
