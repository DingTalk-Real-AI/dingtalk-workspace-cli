#!/bin/sh
set -eu
set -f

# Called from the candidate repository root. Keep the platform test selection
# and cross-package instrumentation intact while releasing app command trees
# held by process-global registries between small, fresh test processes.
[ "$#" -ge 4 ] || {
	printf 'usage: %s <profile> <coverpkg> <timeout> <package>...\n' "$0" >&2
	exit 2
}
profile="$1"
coverpkg="$2"
timeout="$3"
shift 3
# A failed batch must not leave a previous invocation's complete profile usable.
rm -f "$profile"
tools_dir="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
scratch_root="${RUNNER_TEMP:-${TMPDIR:-${GOTMPDIR:-.}}}"
scratch_root="$(CDPATH= cd -- "$scratch_root" && pwd -P)"
scratch="$(mktemp -d "$scratch_root/dws-platform-tests.XXXXXX")"
scratch="$(CDPATH= cd -- "$scratch" && pwd -P)"
mkdir -p "$scratch/gocover"
goexe=""
cleanup() {
	_rc=$?
	trap - EXIT HUP INT TERM
	if [ -n "${scratch:-}" ] && [ -e "$scratch" ]; then
		_attempt=0
		while [ "$_attempt" -lt 3 ]; do
			if rm -rf "$scratch" 2>/dev/null; then
				break
			fi
			_attempt=$((_attempt + 1))
			sleep 1
		done
		if [ -e "$scratch" ]; then
			rm -rf "$scratch" 2>/dev/null || [ "$goexe" = ".exe" ] || rm -rf "$scratch"
		fi
	fi
	exit "$_rc"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
goexe="$(go env GOEXE)"
pattern='^(TestAllShortcuts|TestCrossPlatformCoverage)'
app_package=''
helpers_package=''
: > "$scratch/packages"
for package in "$@"; do
	case "$package" in
		./internal/app|*/internal/app) app_package="$package" ;;
		./internal/helpers|*/internal/helpers) helpers_package="$package" ;;
		*) printf '%s\n' "$package" >> "$scratch/packages" ;;
	esac
done

set --
while IFS= read -r package; do
	set -- "$@" "$package"
done < "$scratch/packages"
if [ "$#" -gt 0 ]; then
	go test -count=1 -timeout="$timeout" -run "$pattern" \
		-coverpkg="$coverpkg" -coverprofile="$scratch/packages.txt" -covermode=atomic "$@"
fi

run_batched_coverage() {
	batch_package="$1"
	batch_name="$2"
	batch_size="$3"
	shift 3
	# Discover on this OS, then include every selected top-level test exactly
	# once. Exact anchors also avoid accidentally rerunning prefix neighbours.
	batch_binary=""
	if [ "$goexe" = ".exe" ]; then
		# Reuse the instrumented binary like app below. Windows may still
		# hold the EXE when go test tries to unlink it after a passing batch.
		batch_dir="$(go list -f '{{.Dir}}' "$batch_package")"
		batch_binary="$scratch/$batch_name.test$goexe"
		compile_rc=0
		go test -c -o "$batch_binary" -coverpkg="$coverpkg" -covermode=atomic "$batch_package" \
			>"$scratch/$batch_name-compile.out" || compile_rc=$?
		if [ "$compile_rc" -ne 0 ]; then
			if [ -s "$scratch/$batch_name-compile.out" ]; then
				cat "$scratch/$batch_name-compile.out" >&2
			fi
			return "$compile_rc"
		fi
		if [ -f "$batch_binary" ]; then
			coverage_dir="$(cygpath -am "$scratch")"
			(cd "$batch_dir" && GOCOVERDIR="$coverage_dir/gocover" "$batch_binary" "-test.list=$pattern") </dev/null > "$scratch/$batch_name.list"
		else
			batch_binary=""
			: > "$scratch/$batch_name.list"
		fi
	else
		go test -list "$pattern" "$batch_package" > "$scratch/$batch_name.list"
	fi
	awk -v size="$batch_size" '/^(TestAllShortcuts|TestCrossPlatformCoverage)/ {
		if (count % size == 0) {
			if (count) print ")$"
			printf "^("
		} else printf "|"
		printf "%s", $1
		count++
	}
	END { if (count) print ")$"; else print "^$" }' "$scratch/$batch_name.list" > "$scratch/$batch_name.batches"
	batch=0
	while IFS= read -r batch_pattern; do
		batch=$((batch + 1))
		printf 'native %s coverage batch %s: %s\n' "$batch_name" "$batch" "$batch_pattern"
		if [ -n "$batch_binary" ]; then
			(cd "$batch_dir" && GOCOVERDIR="$coverage_dir/gocover" "$batch_binary" -test.v -test.count=1 "-test.timeout=$timeout" \
				-test.paniconexit0 "-test.run=$batch_pattern" "-test.coverprofile=$coverage_dir/$batch_name-$batch.txt") </dev/null
			test -s "$scratch/$batch_name-$batch.txt"
		else
			go test -count=1 -timeout="$timeout" -run "$batch_pattern" \
				-coverpkg="$coverpkg" -coverprofile="$scratch/$batch_name-$batch.txt" -covermode=atomic "$@" "$batch_package"
		fi
	done < "$scratch/$batch_name.batches"
}

if [ -n "$helpers_package" ]; then
	# Thousands of helpers tests can exceed a package-wide ten-minute timeout
	# on Windows. Keep that timeout per batch; -v records individual durations
	# so a slow test can be distinguished from cumulative suite time.
	run_batched_coverage "$helpers_package" helpers 100 -v
fi
if [ -n "$app_package" ]; then
	# Build the instrumented executable once. Run it in the package directory
	# like go test, using a fresh process and profile for each batch.
	app_dir="$(go list -f '{{.Dir}}' "$app_package")"
	app_binary="$scratch/app.test$goexe"
	coverage_dir="$scratch"
	case "$app_binary" in
		*.exe) coverage_dir="$(cygpath -am "$scratch")" ;;
	esac
	go test -c -coverpkg="$coverpkg" -covermode=atomic -o "$app_binary" "$app_package"
	(cd "$app_dir" && GOCOVERDIR="$coverage_dir/gocover" "$app_binary" "-test.list=$pattern") </dev/null > "$scratch/list"

	# Exact anchors keep every selected top-level test in just one batch.
	awk '/^(TestAllShortcuts|TestCrossPlatformCoverage)/ {
		if (count % 12 == 0) {
			if (count) print ")$"
			printf "^("
		} else printf "|"
		printf "%s", $1
		count++
	}
	END { if (count) print ")$"; else print "^$" }' "$scratch/list" > "$scratch/batches"
	batch=0
	while IFS= read -r batch_pattern; do
		batch=$((batch + 1))
		printf 'native app coverage batch %s: %s\n' "$batch" "$batch_pattern"
		# Match go test's flag formatting and empty stdin. The batch file
		# supplies the shell loop and must not be visible to the test binary.
		(cd "$app_dir" && GOCOVERDIR="$coverage_dir/gocover" "$app_binary" -test.count=1 "-test.timeout=$timeout" \
			-test.paniconexit0 "-test.run=$batch_pattern" "-test.coverprofile=$coverage_dir/app-$batch.txt") </dev/null
	done < "$scratch/batches"
fi

# Only publish a complete union after every package/batch passes. Preserve
# uncovered blocks and use the existing atomic-profile merge implementation.
set +f
sh "$tools_dir/merge-coverage-profiles.sh" "$profile" "$scratch"/*.txt
