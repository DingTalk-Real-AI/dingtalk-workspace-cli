#!/bin/sh
set -eu

# Exact names only. New tests (including new schema tests) always get -race.
CLI_SCHEMA_SERIAL_PATTERN='^(TestCrossPlatformCoverageProductionSchemaSourcePipeline|TestCrossPlatformCoverageLoadTypedSchemaCatalogSuccess|TestCrossPlatformCoverageSchemaCatalogSnapshotLoadRoundTrip|TestCrossPlatformCoverageAssembleSchemaCatalogFromRootAndMaterialize|TestCrossPlatformCoverageUncertainAllAndOverviewFallbacks|TestCrossPlatformCoverageSchemaCacheBuildResultRoundTrip|TestSchemaAllReturnsCompleteDeliveryLeafSchemas|TestCrossPlatformCoverageRepairFallbackSerializesConcurrentPublishers|TestCrossPlatformCoveragePublishGeneratedResultBranches|TestCrossPlatformCoverageRepairWithIsolatedBuilderBranches|TestCrossPlatformCoverageDeliverySchemaPayloadAndResolveMetaFactory|TestCrossPlatformCoverageUncertainColdCacheUsesIsolatedBuilder|TestCrossPlatformCoverageRepairUncertainSwitchesToUserCacheOnOpenError|TestCrossPlatformCoverageUncertainRuntimePublishesThroughBuilder|TestCrossPlatformCoverageSchemaCacheBuildResultValidationErrors)$'

usage() {
	printf 'usage: %s verify <cli-package> | run <packages...>\n' "$0" >&2
	exit 2
}

verify() {
	"$(dirname "$0")/verify-race-partitions.sh" "$1" "$CLI_SCHEMA_SERIAL_PATTERN" 15 cli
}

stage() {
	label=$1
	shift
	start=$(date +%s)
	"$@"
	printf 'cli stage %s: %ss\n' "$label" "$(($(date +%s) - start))"
}

[ "$#" -ge 2 ] || usage
mode=$1
shift
case "$mode" in
	verify) [ "$#" -eq 1 ] || usage; verify "$1"; exit ;;
	run) ;;
	*) usage ;;
esac

cli_package=''
# Keep subpackages in the positional arguments, preserving argument boundaries.
for package do
	shift
	case "$package" in
		*/internal/cli) [ -z "$cli_package" ] || usage; cli_package=$package ;;
		*) set -- "$@" "$package" ;;
	esac
done
if [ -z "$cli_package" ]; then
	exec go test -v -race -count=1 -timeout=12m "$@"
fi

stage verify verify "$cli_package"
workdir=$(mktemp -d)
trap 'rm -rf "$workdir"' EXIT
root=$(CDPATH='' cd -- "$(dirname "$0")/../.." && pwd)
export DWS_CLI_TEST_SCHEMA_DUMP_DIR="$workdir/schema_catalog"
stage schema-dump go run ./internal/generator/cmd_schema_catalog -root "$root" \
	-output "$DWS_CLI_TEST_SCHEMA_DUMP_DIR" -meta-index "$workdir/schema_meta_index.gob"
stage schema-serial go test -v -count=1 -timeout=10m -run "$CLI_SCHEMA_SERIAL_PATTERN" "$cli_package"
stage race go test -v -race -count=1 -timeout=12m -skip "$CLI_SCHEMA_SERIAL_PATTERN" "$cli_package"
if [ "$#" -gt 0 ]; then
	stage subpackages go test -v -race -count=1 -timeout=10m "$@"
fi
