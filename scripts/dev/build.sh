#!/bin/sh
set -eu

"$(dirname "$0")/../policy/check-runtime-payload.sh" --allow-unsupported-tools

cgo_enabled="${CGO_ENABLED:-1}"
host_os="$(uname -s)"
target_os="${GOOS:-}"
if [ -z "$target_os" ]; then
  case "$host_os" in
    Darwin) target_os=darwin ;;
    Linux) target_os=linux ;;
    MINGW*|MSYS*|CYGWIN*) target_os=windows ;;
    *) target_os="" ;;
  esac
fi

cgo_ldflags="${CGO_LDFLAGS:-}"
# Hide static archive symbols (such as vendored OpenSSL inside libsafechat.a)
# from .dynsym on Linux CGO builds without leaking ELF flags to macOS/Windows.
if [ "$target_os" = "linux" ] && [ "$cgo_enabled" != "0" ]; then
  if [ -z "$cgo_ldflags" ]; then
    cgo_ldflags="$(go env CGO_LDFLAGS)"
  fi
  case " $cgo_ldflags " in
    *" -Wl,--exclude-libs,ALL "*|*" -Wl,--exclude-libs=ALL "*) ;;
    *) cgo_ldflags="${cgo_ldflags:+$cgo_ldflags }-Wl,--exclude-libs,ALL" ;;
  esac
fi

if [ -n "$cgo_ldflags" ]; then
  CGO_ENABLED="$cgo_enabled" CGO_LDFLAGS="$cgo_ldflags" go build -buildmode=pie -trimpath -ldflags="-s -w" -o dws ./cmd
else
  CGO_ENABLED="$cgo_enabled" go build -buildmode=pie -trimpath -ldflags="-s -w" -o dws ./cmd
fi

case "$host_os" in
  Darwin) runtime_os=darwin ;;
  Linux) runtime_os=linux ;;
  MINGW*|MSYS*|CYGWIN*) runtime_os=windows ;;
  *) printf 'Runtime payload is unavailable for this platform.\n'; exit 0 ;;
esac

case "$(uname -m)" in
  x86_64|amd64) runtime_arch=amd64 ;;
  arm64|aarch64) runtime_arch=arm64 ;;
  *) printf 'Runtime payload is unavailable for this architecture.\n'; exit 0 ;;
esac

"$(dirname "$0")/../build/attach-runtime-payload.sh" "$runtime_os" "$runtime_arch" dws
