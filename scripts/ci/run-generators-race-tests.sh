#!/bin/sh
set -eu

# Exact names only. New tests (including new schema tests) always get -race.
GENERATOR_SCHEMA_SERIAL_PATTERN='^(TestCrossPlatformCoverageMainGeneratesCatalogToTemporaryFile|TestCrossPlatformCoverageGenerateSchemaCatalogResolvesBuildExactlyOnce)$'

usage() {
	printf 'usage: %s verify <catalog-package> | run <packages...>\n' "$0" >&2
	exit 2
}

verify() {
	"$(dirname "$0")/verify-race-partitions.sh" "$1" "$GENERATOR_SCHEMA_SERIAL_PATTERN" 2 generators
}

stage() {
	label=$1
	shift
	start=$(date +%s)
	"$@"
	printf 'generators stage %s: %ss\n' "$label" "$(($(date +%s) - start))"
}

[ "$#" -ge 2 ] || usage
mode=$1
shift
case "$mode" in
	verify) [ "$#" -eq 1 ] || usage; verify "$1"; exit ;;
	run) ;;
	*) usage ;;
esac

catalog_package=''
# Keep subpackages in the positional arguments, preserving argument boundaries.
for package do
	shift
	case "$package" in
		*/internal/generator/cmd_schema_catalog) [ -z "$catalog_package" ] || usage; catalog_package=$package ;;
		*) set -- "$@" "$package" ;;
	esac
done
if [ -z "$catalog_package" ]; then
	exec go test -v -race -count=1 -timeout=12m "$@"
fi

stage verify verify "$catalog_package"
stage schema-serial go test -v -count=1 -timeout=10m -run "$GENERATOR_SCHEMA_SERIAL_PATTERN" "$catalog_package"
stage race go test -v -race -count=1 -timeout=12m -skip "$GENERATOR_SCHEMA_SERIAL_PATTERN" "$catalog_package"
if [ "$#" -gt 0 ]; then
	stage subpackages go test -v -race -count=1 -timeout=10m "$@"
fi
