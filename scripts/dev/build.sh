#!/bin/sh
set -eu

"$(dirname "$0")/../policy/check-runtime-payload.sh" --allow-unsupported-tools

# go env CGO_ENABLED can be 0 merely because no C compiler was found.
# Only an explicit opt-out may replace SafeChat with its stub. Read the
# selected GOENV file as data, never as shell code.
cgo_enabled="${CGO_ENABLED:-}"
if [ -z "$cgo_enabled" ]; then
  cgo_enabled=1
  goenv="$(go env GOENV)"
  if [ "$goenv" != off ] && [ -f "$goenv" ]; then
    while IFS= read -r line || [ -n "$line" ]; do
      case "$line" in
        CGO_ENABLED=0) cgo_enabled=0 ;;
        CGO_ENABLED=*) cgo_enabled=1 ;;
      esac
    done < "$goenv"
  fi
fi
case "$cgo_enabled" in
  0|1) export CGO_ENABLED="$cgo_enabled" ;;
  *) printf 'error: CGO_ENABLED must be 0 or 1\n' >&2; exit 1 ;;
esac

# Recognize the Zig driver (including absolute paths and target arguments)
# and the single-token Zig Linux wrappers used by the release toolchain.
is_zig() {
  case " $1 " in
    *" zig "*|*"/zig "*|*" zig-cc "*|*"/zig-cc "*|*" zig-c++ "*|*"/zig-c++ "*|*zig-cc-linux-*|*zig-cxx-linux-*) return 0 ;;
    *) return 1 ;;
  esac
}

target_os="${GOOS:-$(go env GOOS)}"
if [ "$target_os" = linux ] && [ "$cgo_enabled" = 1 ]; then
  cc="${CC:-$(go env CC)}"
  cxx="${CXX:-$(go env CXX)}"
  if is_zig "$cc" || is_zig "$cxx"; then
    # Go may select either driver for the external link. Prefix the original
    # command so Go retains target flags and handles its own argument quoting.
    filter="$(CDPATH= cd -- "$(dirname "$0")" && pwd)/zig-filter.sh"
    export CC="\"$filter\" $cc" CXX="\"$filter\" $cxx"
  else
    # Hide vendored static archives without affecting non-ELF targets.
    flags="${CGO_LDFLAGS:-$(go env CGO_LDFLAGS)}"
    case " $flags " in
      *" -Wl,--exclude-libs,ALL "*|*" -Wl,--exclude-libs=ALL "*) ;;
      *) flags="${flags:+$flags }-Wl,--exclude-libs,ALL" ;;
    esac
    export CGO_LDFLAGS="$flags"
  fi
fi

go build -buildmode=pie -trimpath -ldflags="-s -w" -o dws ./cmd

case "$(uname -s)" in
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
