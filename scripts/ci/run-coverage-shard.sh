#!/bin/sh
set -eu
set -f

usage() {
	printf '%s\n' \
		"usage: $0 run <app|cli|generators|helpers|remaining> <output-profile>" \
		"       $0 run-scoped <app|cli|generators|helpers|remaining> <base-ref> <head-ref> <output-profile>" \
		"       $0 list-app-partitions <app|cli|generators|helpers|remaining>" >&2
	exit 2
}

TOOLS_ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)"
ROOT="${DWS_COVERAGE_ROOT:-$TOOLS_ROOT}"

app_partitions_for_shard() {
	case "$1" in
		app) printf '%s\n' 'c-a-l c-s-z c-p-r a-b c-other s-z-example-fuzz' ;;
		generators) printf '%s\n' 'd-r c-m-o' ;;
		helpers) printf '%s\n' 'schema' ;;
		cli) printf '%s\n' '' ;;
		remaining) printf '%s\n' '' ;;
		*)
			printf 'unknown coverage shard: %s\n' "$1" >&2
			exit 2
			;;
	esac
}

mode="${1:-}"
shard="${2:-}"
[ -n "$shard" ] || usage
app_partitions="$(app_partitions_for_shard "$shard")"
base_ref=""
head_ref=""

case "$mode" in
	list-app-partitions)
		[ "$#" -eq 2 ] || usage
		printf '%s\n' "$app_partitions"
		exit 0
		;;
	run)
		[ "$#" -eq 3 ] || usage
		case "$3" in
			/*) output="$3" ;;
			*) output="$(pwd)/$3" ;;
		esac
		;;
	run-scoped)
		[ "$#" -eq 5 ] || usage
		base_ref="$3"
		head_ref="$4"
		case "$5" in
			/*) output="$5" ;;
			*) output="$(pwd)/$5" ;;
		esac
		;;
	*) usage ;;
esac

scratch_root="${RUNNER_TEMP:-${TMPDIR:-.}}"
workdir="$(mktemp -d "$scratch_root/dws-coverage-shard.XXXXXX")"
trap 'rm -rf "$workdir"' EXIT HUP INT TERM

if [ "$mode" = run-scoped ]; then
	changed_output="$(
		DWS_TEST_PACKAGES_ROOT="$ROOT" \
			"$TOOLS_ROOT/scripts/ci/changed-test-packages.sh" \
			changed-coverage "$base_ref" "$head_ref"
	)"
	if [ -z "$changed_output" ]; then
		printf 'mode: atomic\n' > "$output"
		exit 0
	fi
	coverpkg="$(printf '%s\n' "$changed_output" | paste -sd, -)"

	impacted_raw="$workdir/impacted-raw"
	impacted_all="$workdir/impacted-all"
	DWS_TEST_PACKAGES_ROOT="$ROOT" \
		"$TOOLS_ROOT/scripts/ci/changed-test-packages.sh" \
		list "$base_ref" "$head_ref" > "$impacted_raw"
	LC_ALL=C sort -u "$impacted_raw" > "$impacted_all"

	profiles=''
	if [ "$shard" != app ]; then
		shard_scope_raw="$workdir/shard-scope-raw"
		shard_scope="$workdir/shard-scope"
		DWS_TEST_PACKAGES_ROOT="$ROOT" \
			"$TOOLS_ROOT/scripts/ci/test-packages.sh" \
			list-scoped-coverage "$shard" > "$shard_scope_raw"
		LC_ALL=C sort -u "$shard_scope_raw" > "$shard_scope"
		package_output="$(LC_ALL=C comm -12 "$impacted_all" "$shard_scope")"
		if [ -n "$package_output" ]; then
			package_profile="$workdir/coverage-packages-$shard.txt"
			package_parallelism=1
			if [ "$shard" = remaining ]; then
				package_parallelism=2
			fi
			cd "$ROOT"
			# Package paths cannot contain shell whitespace. Parallelism stays
			# bounded inside this hosted runner to control CPU and memory pressure.
			# shellcheck disable=SC2086
			go test -count=1 -p "$package_parallelism" \
				-coverpkg="$coverpkg" \
				-coverprofile="$package_profile" \
				-covermode=atomic \
				$package_output
			profiles="$profiles $package_profile"
		fi
	fi

	if [ -n "$app_partitions" ]; then
		app_scope_raw="$workdir/app-scope-raw"
		app_scope="$workdir/app-scope"
		DWS_TEST_PACKAGES_ROOT="$ROOT" \
			"$TOOLS_ROOT/scripts/ci/test-packages.sh" \
			list-scoped-coverage app > "$app_scope_raw"
		LC_ALL=C sort -u "$app_scope_raw" > "$app_scope"
		impacted_app="$(LC_ALL=C comm -12 "$impacted_all" "$app_scope")"
		if [ -n "$impacted_app" ]; then
			app_package_count="$(printf '%s\n' "$impacted_app" | wc -l | tr -d ' ')"
			[ "$app_package_count" -eq 1 ] || {
				printf 'app coverage shard must contain exactly one package\n' >&2
				exit 1
			}
			for partition in $app_partitions; do
				partition_profile="$workdir/coverage-app-$partition.txt"
				DWS_APP_TEST_ROOT="$ROOT" \
				DWS_COVERAGE_COVERPKG="$coverpkg" \
					"$TOOLS_ROOT/scripts/ci/run-app-race-tests.sh" \
					coverage "$impacted_app" "$partition_profile" "$partition"
				profiles="$profiles $partition_profile"
			done
		fi
	fi

	if [ -z "$profiles" ]; then
		printf 'mode: atomic\n' > "$output"
		exit 0
	fi

	# shellcheck disable=SC2086
	"$TOOLS_ROOT/scripts/ci/merge-coverage-profiles.sh" "$output" $profiles
	exit 0
fi

package_output="$(
	DWS_TEST_PACKAGES_ROOT="$ROOT" \
		"$TOOLS_ROOT/scripts/ci/test-packages.sh" list-coverage "$shard"
)"
[ -n "$package_output" ] || {
	printf 'coverage package shard is empty: %s\n' "$shard" >&2
	exit 1
}

app_package="$(
	DWS_TEST_PACKAGES_ROOT="$ROOT" \
		"$TOOLS_ROOT/scripts/ci/test-packages.sh" list-coverage app
)"
app_package_count="$(printf '%s\n' "$app_package" | wc -l | tr -d ' ')"
[ "$app_package_count" -eq 1 ] || {
	printf 'app coverage shard must contain exactly one package\n' >&2
	exit 1
}

profiles=''
if [ "$shard" != app ]; then
	package_profile="$workdir/coverage-packages-$shard.txt"
	package_parallelism=1
	if [ "$shard" = remaining ]; then
		# The remaining set contains independent long-running packages. Let two
		# package test binaries overlap on this runner instead of serializing
		# both long tails; this does not request another Actions runner.
		package_parallelism=2
	fi
	cd "$ROOT"
	# Package paths cannot contain shell whitespace. Parallelism stays bounded
	# inside this hosted runner to control CPU and memory pressure.
	# shellcheck disable=SC2086
	go test -count=1 -p "$package_parallelism" \
		-coverprofile="$package_profile" \
		-covermode=atomic \
		$package_output
	profiles="$profiles $package_profile"
fi

for partition in $app_partitions; do
	partition_profile="$workdir/coverage-app-$partition.txt"
	DWS_APP_TEST_ROOT="$ROOT" \
		"$TOOLS_ROOT/scripts/ci/run-app-race-tests.sh" \
		coverage "$app_package" "$partition_profile" "$partition"
	profiles="$profiles $partition_profile"
done

# shellcheck disable=SC2086
"$TOOLS_ROOT/scripts/ci/merge-coverage-profiles.sh" "$output" $profiles
