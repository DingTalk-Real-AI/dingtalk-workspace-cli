#!/bin/sh
set -eu

# Compiler launcher for local Linux builds. Zig 0.15.2 rejects --exclude-libs
# and Go can fall back to -rdynamic after its export-symbol probe. Filter at
# the driver boundary so even options added by cmd/link are handled.
for arg do
  shift
  case "$arg" in
    -rdynamic) continue ;;
    -Wl,*)
      rest="${arg#-Wl,},"
      keep=
      while [ -n "$rest" ]; do
        token="${rest%%,*}"
        rest="${rest#*,}"
        case "$token" in
          --export-dynamic|-E|--exclude-libs=*) continue ;;
          --exclude-libs) rest="${rest#*,}"; continue ;;
        esac
        keep="$keep,$token"
      done
      [ -n "$keep" ] || continue
      arg="-Wl$keep"
      ;;
  esac
  set -- "$@" "$arg"
done
exec "$@"
