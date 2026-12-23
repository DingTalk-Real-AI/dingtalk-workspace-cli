#!/bin/sh
set -eu

# Discover production Go packages changed by the candidate and buildable on
# the current native runner, then generate and enforce their coverage profile.

ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)"
BASE_REF=""
PROFILE=""
TIMEOUT="${COVERAGE_PLATFORM_TIMEOUT:-10m}"

usage() {
	printf '%s\n' "usage: $0 --base-ref <ref> --profile <file>" >&2
}

while [ "$#" -gt 0 ]; do
	case "$1" in
	--base-ref)
		[ "$#" -ge 2 ] || { usage; exit 2; }
		BASE_REF="$2"
		shift 2
		;;
	--profile)
		[ "$#" -ge 2 ] || { usage; exit 2; }
		PROFILE="$2"
		shift 2
		;;
	-h|--help)
		usage
		exit 0
		;;
	*)
		printf 'error: unknown argument: %s\n' "$1" >&2
		usage
		exit 2
		;;
	esac
done

[ -n "$BASE_REF" ] && [ -n "$PROFILE" ] || { usage; exit 2; }
cd "$ROOT"
. "$ROOT/scripts/policy/policy-runtime.sh"
policy_prepare_runtime "$ROOT"

git rev-parse --verify --quiet "${BASE_REF}^{commit}" >/dev/null || {
	printf 'error: coverage base ref is not available locally: %s\n' "$BASE_REF" >&2
	exit 2
}

TMP_ROOT="$(policy_runtime_mktemp_dir dws-platform-coverage)"
LIST_BIN_DIR=""
PACKAGES="$TMP_ROOT/packages"
SORTED_PACKAGES="$TMP_ROOT/packages.sorted"
TEST_PACKAGES="$TMP_ROOT/test-packages"
DEPENDENCIES="$TMP_ROOT/dependencies"
PLATFORM_TEST_PATTERN='^(TestAllShortcuts|TestCrossPlatformCoverage)'
goos=""

remove_dir_tolerant() {
	_target_dir="$1"
	[ -n "$_target_dir" ] && [ -e "$_target_dir" ] || return 0
	_attempt=0
	while [ "$_attempt" -lt 3 ]; do
		if rm -rf "$_target_dir" 2>/dev/null; then
			return 0
		fi
		_attempt=$((_attempt + 1))
		sleep 1
	done
	if rm -rf "$_target_dir" 2>/dev/null; then
		return 0
	fi
	if [ "$goos" = windows ]; then
		return 0
	fi
	rm -rf "$_target_dir"
}

cleanup() {
	_rc=$?
	trap - EXIT HUP INT TERM
	remove_dir_tolerant "${LIST_BIN_DIR:-}" || true
	remove_dir_tolerant "${TMP_ROOT:-}" || true
	exit "$_rc"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

goos="$(go env GOOS)"
goexe="$(go env GOEXE)"
if [ "$goos" = windows ] && [ -n "${GOTMPDIR:-}" ] && [ -d "$GOTMPDIR" ]; then
	LIST_BIN_DIR="$(mktemp -d "$GOTMPDIR/dws-platform-coverage-list.XXXXXX")"
else
	LIST_BIN_DIR="$TMP_ROOT/list-bins"
	mkdir -p "$LIST_BIN_DIR"
fi

list_package_platform_tests() {
	_pkg="$1"
	_idx="$2"
	_out_file="$3"
	_err_file="$4"
	: >"$_out_file"
	: >"$_err_file"
	_pkg_dir="$(go list -f '{{.Dir}}' "$_pkg" 2>"$_err_file")" || return 1
	_list_bin="$LIST_BIN_DIR/pkg-${_idx}.test${goexe}"
	# Compile the test binary into a managed temp directory and run -test.list
	# directly instead of `go test -list`. On Windows, `go test -list` runs a
	# short-lived temporary *.test.exe and immediately unlinks it without retry,
	# racing with real-time security scanners.
	if ! go test -c -o "$_list_bin" "$_pkg" >"$_out_file" 2>"$_err_file"; then
		if [ -s "$_out_file" ]; then
			cat "$_out_file" >>"$_err_file"
		fi
		return 1
	fi
	if [ ! -f "$_list_bin" ]; then
		# Packages with no buildable test files exit 0 without creating a binary.
		: >"$_out_file"
		return 0
	fi
	if ! (cd "$_pkg_dir" && "$_list_bin" "-test.list=$PLATFORM_TEST_PATTERN") </dev/null >"$_out_file" 2>"$_err_file"; then
		if [ -s "$_out_file" ]; then
			cat "$_out_file" >>"$_err_file"
		fi
		return 1
	fi
	return 0
}
: >"$PACKAGES"
: >"$TEST_PACKAGES"
git -c core.quotepath=false diff --name-only --diff-filter=ACMR "$BASE_REF" -- '*.go' >"$TMP_ROOT/changes"
: >"$TMP_ROOT/platform-files"
	while IFS= read -r file; do
		case "$file" in
		*_test.go|test/*) continue ;;
		esac
		if [ "$goos" = windows ]; then
			case "$file" in
				*_windows.go|*_windows_*.go|*_unix.go|*_unix_*.go) ;;
				*) if ! grep -Eq '^[[:space:]]*//go:build[[:space:]]|runtime\.GOOS' "$file"; then continue; fi ;;
			esac
		elif [ "$goos" = darwin ]; then
			case "$file" in
				*_darwin.go|*_darwin_*.go|*_unix.go|*_unix_*.go) ;;
				*) if ! grep -Eq '^[[:space:]]*//go:build[[:space:]]|runtime\.GOOS' "$file"; then continue; fi ;;
			esac
		fi
		directory="$(dirname -- "$file")"
		package="./$directory"
		[ "$directory" = "." ] && package="."
		active_files="$(go list -e -f '{{range .GoFiles}}{{.}}{{"\n"}}{{end}}{{range .CgoFiles}}{{.}}{{"\n"}}{{end}}' "$package")"
		if printf '%s\n' "$active_files" | grep -Fqx -- "$(basename -- "$file")"; then
			printf '%s\n' "$package"
			printf '%s\n' "$file" >>"$TMP_ROOT/platform-files"
		fi
	done <"$TMP_ROOT/changes" >"$PACKAGES"

sort -u "$PACKAGES" >"$SORTED_PACKAGES"
set --
COVERPKG=""
FIRST_PACKAGE=""
while IFS= read -r package; do
	if [ -n "$package" ]; then
		set -- "$@" "$package"
		[ -n "$FIRST_PACKAGE" ] || FIRST_PACKAGE="$package"
		if [ -z "$COVERPKG" ]; then
			COVERPKG="$package"
		else
			COVERPKG="$COVERPKG,$package"
		fi
	fi
done <"$SORTED_PACKAGES"

if [ "$#" -eq 0 ]; then
	printf '%s\n' 'mode: atomic' >"$PROFILE"
else
	printf 'native changed coverage packages:'
	printf ' %s' "$@"
	printf '\n'
	pkg_index=0
	for package in "$@"; do
		pkg_index=$((pkg_index + 1))
		list_out="$TMP_ROOT/list.out"
		list_err="$TMP_ROOT/list.err"
		if ! list_package_platform_tests "$package" "$pkg_index" "$list_out" "$list_err"; then
			printf 'error: failed to list tests for %s\n' "$package" >&2
			if [ -s "$list_err" ]; then
				cat "$list_err" >&2
			fi
			exit 1
		fi
		if grep -Eq "$PLATFORM_TEST_PATTERN" "$list_out"; then
			printf '%s\n' "$package" >>"$TEST_PACKAGES"
		fi
	done
	set --
	while IFS= read -r package; do
		[ -n "$package" ] && set -- "$@" "$package"
	done <"$TEST_PACKAGES"
	if [ "$#" -eq 0 ]; then
		# Keep a valid zero-coverage profile so the fail-closed gate can report
		# the missing coverage when no explicit platform test exists.
		set -- "$FIRST_PACKAGE"
	fi
	go list -deps "$@" >"$DEPENDENCIES"
	module="$(go list -m -f '{{.Path}}')"
	while IFS= read -r package; do
		[ -n "$package" ] || continue
		case "$package" in
		.) import_path="$module" ;;
		./*) import_path="$module/${package#./}" ;;
		*) import_path="$package" ;;
		esac
		if ! grep -Fqx -- "$import_path" "$DEPENDENCIES"; then
			printf '%s\n' "$package" >>"$TEST_PACKAGES"
		fi
	done <"$SORTED_PACKAGES"
	sort -u "$TEST_PACKAGES" >"$TEST_PACKAGES.sorted"
	set --
	while IFS= read -r package; do
		[ -n "$package" ] && set -- "$@" "$package"
	done <"$TEST_PACKAGES.sorted"
	printf 'native coverage test packages:'
	printf ' %s' "$@"
	printf '\n'
	# The shortcut integration harness lives in internal/shortcut/builtin but
	# executes code from every product package. Cross-package instrumentation is
	# required for those real executions to count toward the owning source file.
	#
	# Platform runners execute packages that declare an exhaustive shortcut
	# harness or explicit cross-platform tests, plus changed packages outside
	# those packages' dependency graph. All changed production packages remain
	# instrumented via coverpkg, so unexercised statements still count as
	# uncovered while redundant zero-test driver binaries are avoided.
	sh ./scripts/ci/run-platform-coverage-tests.sh "$PROFILE" "$COVERPKG" "$TIMEOUT" "$@"
fi

if [ "$goos" = windows ]; then
	if [ ! -s "$SORTED_PACKAGES" ]; then
		printf '%s\n' 'No buildable platform-sensitive production files'
		exit 0
	fi
	set -- --changed-only --scope-buildable --base-ref "$BASE_REF" --module "$(go list -m)" --diff-profile "$PROFILE"
	while IFS= read -r package; do
		[ "$package" != . ] || package=./.
		set -- "$@" --changed-package "$package"
	done <"$SORTED_PACKAGES"
	while IFS= read -r file; do set -- "$@" --changed-file "$file"; done <"$TMP_ROOT/platform-files"
	checker="$LIST_BIN_DIR/coverage-gate${goexe}"
	go build -o "$checker" ./scripts/policy/coverage-gate
	"$checker" "$@"
	exit $?
fi
if [ "$goos" = darwin ]; then
	if [ ! -s "$SORTED_PACKAGES" ]; then
		printf '%s\n' 'No buildable platform-sensitive production files'
		exit 0
	fi
	set -- --base-ref "$BASE_REF" --changed-only --scope-buildable --diff-profile "$PROFILE"
	while IFS= read -r package; do
		[ "$package" != . ] || package=./.
		set -- "$@" --changed-package "$package"
	done <"$SORTED_PACKAGES"
	while IFS= read -r file; do set -- "$@" --changed-file "$file"; done <"$TMP_ROOT/platform-files"
	./scripts/policy/check-coverage-gate.sh "$@"
	exit $?
fi
./scripts/policy/check-coverage-gate.sh \
	--base-ref "$BASE_REF" \
	--changed-only \
	--scope-buildable \
	--diff-profile "$PROFILE"
