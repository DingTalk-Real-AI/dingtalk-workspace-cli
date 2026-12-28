#!/bin/sh
set -eu

# Verify that Linux ELF binaries do not export forbidden OpenSSL symbols in
# .dynsym. Uses nm -D, readelf --dyn-syms, or objdump -T (GNU or LLVM
# variants) and fails closed if no compatible ELF symbol inspector is available.

usage() {
  printf 'usage: %s <linux-elf-binary>...\n' "$0" >&2
  exit 2
}

[ "$#" -gt 0 ] || usage

FORBIDDEN_REGEX='^(OPENSSL_|EVP_|CRYPTO_|BIO_|X509_|SSL_|ERR_|ASN1_|BN_)'

tool_supports_flag() {
  cmd="$1"
  flag="$2"
  command -v "$cmd" >/dev/null 2>&1 || return 1
  "$cmd" --help 2>&1 | grep -Fq -- "$flag"
}

select_tool() {
  forced="${DWS_LINUX_DYNSYM_TOOL:-}"
  if [ -n "$forced" ]; then
    case "$forced" in
      nm|llvm-nm|readelf|llvm-readelf|objdump|llvm-objdump)
        command -v "$forced" >/dev/null 2>&1 || {
          printf 'error: requested ELF symbol tool not found: %s\n' "$forced" >&2
          return 1
        }
        printf '%s\n' "$forced"
        return 0
        ;;
      *)
        printf 'error: unsupported DWS_LINUX_DYNSYM_TOOL: %s\n' "$forced" >&2
        return 1
        ;;
    esac
  fi

  if tool_supports_flag nm --dynamic; then
    printf '%s\n' nm
    return 0
  fi
  if tool_supports_flag llvm-nm --dynamic; then
    printf '%s\n' llvm-nm
    return 0
  fi
  if tool_supports_flag readelf --dyn-syms; then
    printf '%s\n' readelf
    return 0
  fi
  if tool_supports_flag llvm-readelf --dyn-syms; then
    printf '%s\n' llvm-readelf
    return 0
  fi
  if tool_supports_flag objdump --dynamic-syms; then
    printf '%s\n' objdump
    return 0
  fi
  if tool_supports_flag llvm-objdump --dynamic-syms; then
    printf '%s\n' llvm-objdump
    return 0
  fi

  printf 'error: no compatible Linux ELF dynamic symbol inspector found (need nm -D, llvm-nm, readelf, llvm-readelf, objdump -T, or llvm-objdump)\n' >&2
  return 1
}

extract_defined_exports() {
  tool="$1"
  binary="$2"
  case "$tool" in
    nm|llvm-nm)
      raw="$("$tool" -D --defined-only --extern-only "$binary")" || return 1
      printf '%s\n' "$raw" | awk '
        NF >= 2 {
          name = $NF
          sub(/@.*/, "", name)
          if (name != "") print name
        }
      '
      ;;
    readelf|llvm-readelf)
      raw="$("$tool" --dyn-syms -W "$binary")" || return 1
      printf '%s\n' "$raw" | awk '
        $1 ~ /^[0-9]+:$/ && NF >= 8 {
          bind = $5
          vis = $6
          ndx = $7
          name = $8
          if (ndx == "UND") next
          if (bind != "GLOBAL" && bind != "WEAK") next
          if (vis == "HIDDEN" || vis == "INTERNAL") next
          sub(/@.*/, "", name)
          if (name != "") print name
        }
      '
      ;;
    objdump|llvm-objdump)
      raw="$("$tool" -T "$binary")" || return 1
      printf '%s\n' "$raw" | awk '
        /^[0-9a-fA-F]+[[:space:]]/ {
          if ($0 ~ /\*UND\*/) next
          if ($0 ~ /[[:space:]]\.(hidden|internal)[[:space:]]/) next
          flags = substr($0, index($0, " ") + 1, 7)
          if (flags ~ /l/ && flags !~ /[gwu]/) next
          name = $NF
          sub(/@.*/, "", name)
          if (name != "") print name
        }
      '
      ;;
    *)
      printf 'error: unsupported ELF symbol tool: %s\n' "$tool" >&2
      return 1
      ;;
  esac
}

TOOL="$(select_tool)" || exit 1

for binary in "$@"; do
  [ -f "$binary" ] || {
    printf 'error: ELF binary not found: %s\n' "$binary" >&2
    exit 1
  }
  exports="$(extract_defined_exports "$TOOL" "$binary")" || {
    printf 'error: failed to inspect dynamic symbols of %s using %s\n' "$binary" "$TOOL" >&2
    exit 1
  }
  matches="$(printf '%s\n' "$exports" | grep -E "$FORBIDDEN_REGEX" || true)"
  if [ -n "$matches" ]; then
    count="$(printf '%s\n' "$matches" | wc -l | tr -d '[:space:]')"
    sample="$(printf '%s\n' "$matches" | head -n 10 | tr '\n' ' ' | sed 's/[[:space:]]*$//')"
    printf 'error: %s exports %s forbidden OpenSSL symbol(s) in .dynsym (via %s): %s\n' \
      "$binary" "$count" "$TOOL" "$sample" >&2
    printf 'hint: link Linux CGO binaries with -Wl,--exclude-libs,ALL and single-token CC wrappers\n' >&2
    exit 1
  fi
  printf 'Linux .dynsym check passed (%s): %s (0 forbidden OpenSSL exports)\n' "$TOOL" "$binary"
done
