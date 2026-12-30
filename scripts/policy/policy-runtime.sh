#!/bin/sh

# Shared runtime workspace for policy helpers that compile and execute Go
# programs. Callers may override DWS_POLICY_TMPDIR and GOTMPDIR.
policy_prepare_runtime() {
	policy_root="$1"
	DWS_POLICY_TMPDIR="${DWS_POLICY_TMPDIR:-$policy_root/.worktrees/policy-tmp}"
	mkdir -p "$DWS_POLICY_TMPDIR/go"
	DWS_POLICY_TMPDIR="$(CDPATH= cd -- "$DWS_POLICY_TMPDIR" && pwd)"
	export DWS_POLICY_TMPDIR

	if [ -z "${GOTMPDIR:-}" ]; then
		GOTMPDIR="$DWS_POLICY_TMPDIR/go"
	fi
	mkdir -p "$GOTMPDIR"
	GOTMPDIR="$(CDPATH= cd -- "$GOTMPDIR" && pwd)"
	export GOTMPDIR
}

policy_runtime_mktemp_dir() {
	prefix="$1"
	mktemp -d "$DWS_POLICY_TMPDIR/${prefix}.XXXXXX"
}

# Product-level public-to-gray Schema migration ledger and pure-gray exclusion.
# The base owns both the approved ledger and validation helper, as well as the
# gray fixture seeder. Under open-source GraySurface semantics, `dws schema --all`
# stays complete and account-independent while anonymous `dws schema list` hides
# gray products. Pure gray products (in gray-products.json, not migrated from
# historical GA) are validated for anonymous `schema list` hiding and excluded
# from GA `schema-compat` comparisons (matching internal Prune), while approved
# public-to-gray migrations remain in effective Schema and are additionally
# verified with enrolled gray fixtures.
policy_locate_product_gray_migration() {
	product_gray_helper="scripts/policy/product-gray-migration.py"
	product_gray_manifest="scripts/policy/interface-migrations/approved-product-gray-migrations-v1.json"
	product_gray_products="internal/app/gray-products.json"
	product_gray_approval=false
	product_gray_bootstrap=false
	if commit_path_exists "$BASE_COMMIT" "$product_gray_helper" ||
		commit_path_exists "$BASE_COMMIT" "$product_gray_manifest"; then
		if ! commit_path_is_regular_file "$BASE_COMMIT" "$product_gray_helper" ||
			! commit_path_is_regular_file "$BASE_COMMIT" "$product_gray_manifest" ||
			! commit_path_is_regular_file "$BASE_COMMIT" "$product_gray_products" ||
			! commit_path_is_regular_file "$CANDIDATE_COMMIT" "$product_gray_helper" ||
			! commit_path_is_regular_file "$CANDIDATE_COMMIT" "$product_gray_manifest" ||
			! commit_path_is_regular_file "$CANDIDATE_COMMIT" "$product_gray_products"; then
			printf '%s\n' 'incomplete product gray migration approval on base or candidate' >&2
			return 2
		fi
		product_gray_approval=true
	elif commit_path_exists "$CANDIDATE_COMMIT" "$product_gray_helper" ||
		commit_path_exists "$CANDIDATE_COMMIT" "$product_gray_manifest"; then
		if ! commit_path_is_regular_file "$CANDIDATE_COMMIT" "$product_gray_helper" ||
			! commit_path_is_regular_file "$CANDIDATE_COMMIT" "$product_gray_manifest" ||
			! commit_path_is_regular_file "$BASE_COMMIT" "$product_gray_products" ||
			! commit_path_is_regular_file "$CANDIDATE_COMMIT" "$product_gray_products"; then
			printf '%s\n' 'incomplete pending product gray migration declaration' >&2
			return 2
		fi
		product_gray_bootstrap=true
	fi
}

policy_resolve_stable_gray_products() {
	if commit_path_is_regular_file "$STABLE_COMMIT" "$product_gray_products"; then
		STABLE_GRAY_PRODUCTS="$STABLE_WORKTREE/$product_gray_products"
		return 0
	fi
	if commit_path_exists "$STABLE_COMMIT" "$product_gray_products"; then
		printf '%s\n' 'stable gray-products.json must be a regular file' >&2
		return 2
	fi
	STABLE_GRAY_PRODUCTS="$TMP_ROOT/empty-stable-gray-products.json"
	printf '%s\n' '{"products":{}}' >"$STABLE_GRAY_PRODUCTS"
}

policy_capture_anonymous_schema_list() {
	schema_list_bin="$1"
	schema_list_home="$2"
	schema_list_config="$3"
	schema_list_out="$4"
	mkdir -p "$schema_list_home" "$schema_list_config"
	HOME="$schema_list_home" DWS_DISABLE_KEYCHAIN=1 DWS_CONFIG_DIR="$schema_list_config" \
		DWS_KEYCHAIN_DIR="$schema_list_config/keychain" DO_NOT_TRACK=1 DWS_AUDIT=0 DWS_LANG=zh \
		"$schema_list_bin" schema list --format json >"$schema_list_out"
}

policy_verify_enrolled_product_gray() {
	enrolled_label="$1"
	enrolled_bin="$2"
	anon_list="$3"
	anon_raw="$4"
	enrolled_products="$5"
	enrolled_list="$TMP_ROOT/${enrolled_label}-enrolled-schema-list.json"
	enrolled_raw="$TMP_ROOT/${enrolled_label}-enrolled-schema.json"
	HOME="$GRAY_HOME" DWS_DISABLE_KEYCHAIN=1 DWS_CONFIG_DIR="$GRAY_CONFIG" \
		DWS_KEYCHAIN_DIR="$GRAY_CONFIG/keychain" DO_NOT_TRACK=1 DWS_AUDIT=0 DWS_LANG=zh \
		"$enrolled_bin" schema list --format json >"$enrolled_list" || return $?
	HOME="$GRAY_HOME" DWS_DISABLE_KEYCHAIN=1 DWS_CONFIG_DIR="$GRAY_CONFIG" \
		DWS_KEYCHAIN_DIR="$GRAY_CONFIG/keychain" DO_NOT_TRACK=1 DWS_AUDIT=0 DWS_LANG=zh \
		"$enrolled_bin" schema --all --format json >"$enrolled_raw" || return $?
	python3 -I "$BASE_WORKTREE/$product_gray_helper" verify-enrolled \
		--anonymous-list "$anon_list" --enrolled-list "$enrolled_list" \
		--anonymous-raw "$anon_raw" --enrolled-raw "$enrolled_raw" \
		--products "$enrolled_products"
}

policy_prepare_product_gray_migration() {
	[ "$product_gray_approval" = true ] || return 0
	product_gray_plan="$TMP_ROOT/product-gray-plan.json"
	product_gray_plan_help="$TMP_ROOT/product-gray-plan-help.txt"
	python3 -I "$BASE_WORKTREE/$product_gray_helper" plan --help >"$product_gray_plan_help" 2>&1 || return $?

	product_gray_uses_list=false
	if grep -Eq '(^|[[:space:]])--base-list([[:space:]=]|$)' "$product_gray_plan_help"; then
		product_gray_uses_list=true
		policy_resolve_stable_gray_products || return $?
		BASE_LIST="$TMP_ROOT/base-schema-list.json"
		STABLE_LIST="$TMP_ROOT/stable-schema-list.json"
		CANDIDATE_LIST="$TMP_ROOT/candidate-schema-list.json"
		policy_capture_anonymous_schema_list "$BASE_BIN" "$TMP_ROOT/base-anon-list-home" "$TMP_ROOT/base-anon-list-config" "$BASE_LIST" || return $?
		policy_capture_anonymous_schema_list "$STABLE_BIN" "$TMP_ROOT/stable-anon-list-home" "$TMP_ROOT/stable-anon-list-config" "$STABLE_LIST" || return $?
		policy_capture_anonymous_schema_list "$CANDIDATE_BIN" "$TMP_ROOT/candidate-anon-list-home" "$TMP_ROOT/candidate-anon-list-config" "$CANDIDATE_LIST" || return $?
		python3 -I "$BASE_WORKTREE/$product_gray_helper" plan \
			--approved "$BASE_WORKTREE/$product_gray_manifest" \
			--manifest "$CANDIDATE_WORKTREE/$product_gray_manifest" \
			--base-gray-products "$BASE_WORKTREE/$product_gray_products" \
			--stable-gray-products "$STABLE_GRAY_PRODUCTS" \
			--candidate-gray-products "$CANDIDATE_WORKTREE/$product_gray_products" \
			--base-raw "$BASE_RAW" --stable-raw "$STABLE_RAW" --candidate-raw "$CANDIDATE_RAW" \
			--base-list "$BASE_LIST" --stable-list "$STABLE_LIST" --candidate-list "$CANDIDATE_LIST" \
			>"$product_gray_plan" || return $?
	else
		python3 -I "$BASE_WORKTREE/$product_gray_helper" plan \
			--approved "$BASE_WORKTREE/$product_gray_manifest" \
			--manifest "$CANDIDATE_WORKTREE/$product_gray_manifest" \
			--base-gray-products "$BASE_WORKTREE/$product_gray_products" \
			--candidate-gray-products "$CANDIDATE_WORKTREE/$product_gray_products" \
			--base-raw "$BASE_RAW" --stable-raw "$STABLE_RAW" --candidate-raw "$CANDIDATE_RAW" \
			>"$product_gray_plan" || return $?
	fi

	if [ "$product_gray_uses_list" = true ]; then
		product_gray_exclude_base="$(python3 -I -c 'import json, sys; print(",".join(json.load(open(sys.argv[1], encoding="utf-8")).get("exclude_base_products", [])))' "$product_gray_plan")" || return $?
		product_gray_exclude_stable="$(python3 -I -c 'import json, sys; print(",".join(json.load(open(sys.argv[1], encoding="utf-8")).get("exclude_stable_products", [])))' "$product_gray_plan")" || return $?
		product_gray_exclude_candidate="$(python3 -I -c 'import json, sys; print(",".join(json.load(open(sys.argv[1], encoding="utf-8")).get("exclude_candidate_products", [])))' "$product_gray_plan")" || return $?

		if [ -n "$product_gray_exclude_base" ]; then
			EFFECTIVE_BASE_RAW="$TMP_ROOT/base-effective-schema.json"
			python3 -I "$BASE_WORKTREE/$product_gray_helper" exclude-gray \
				--raw "$BASE_RAW" --products "$product_gray_exclude_base" --output "$EFFECTIVE_BASE_RAW" || return $?
		fi
		if [ -n "$product_gray_exclude_stable" ]; then
			EFFECTIVE_STABLE_RAW="$TMP_ROOT/stable-effective-schema.json"
			python3 -I "$BASE_WORKTREE/$product_gray_helper" exclude-gray \
				--raw "$STABLE_RAW" --products "$product_gray_exclude_stable" --output "$EFFECTIVE_STABLE_RAW" || return $?
		fi
		if [ -n "$product_gray_exclude_candidate" ]; then
			EFFECTIVE_CANDIDATE_RAW="$TMP_ROOT/candidate-effective-schema.json"
			python3 -I "$BASE_WORKTREE/$product_gray_helper" exclude-gray \
				--raw "$CANDIDATE_RAW" --products "$product_gray_exclude_candidate" --output "$EFFECTIVE_CANDIDATE_RAW" || return $?
		fi
	fi

	product_gray_all="$(python3 -I -c 'import json, sys; print(",".join(json.load(open(sys.argv[1], encoding="utf-8"))["all_products"]))' "$product_gray_plan")" || return $?
	[ -n "$product_gray_all" ] || return 0

	product_gray_base="$(python3 -I -c 'import json, sys; print(",".join(json.load(open(sys.argv[1], encoding="utf-8"))["base_products"]))' "$product_gray_plan")" || return $?
	product_gray_stable="$(python3 -I -c 'import json, sys; print(",".join(json.load(open(sys.argv[1], encoding="utf-8"))["stable_products"]))' "$product_gray_plan")" || return $?
	product_gray_candidate="$(python3 -I -c 'import json, sys; print(",".join(json.load(open(sys.argv[1], encoding="utf-8"))["candidate_products"]))' "$product_gray_plan")" || return $?

	GRAY_HOME="$TMP_ROOT/product-gray-home"
	GRAY_CONFIG="$TMP_ROOT/product-gray-config"
	mkdir -p "$GRAY_HOME" "$GRAY_CONFIG"
	(
		cd "$BASE_WORKTREE"
		DWS_DISABLE_KEYCHAIN=1 \
		DWS_CONFIG_DIR="$GRAY_CONFIG" \
		DWS_KEYCHAIN_DIR="$GRAY_CONFIG/keychain" \
		DWS_EC_GRAY_TEST_CONFIG_DIR="$GRAY_CONFIG" \
		DWS_GRAY_POLICY_PRODUCTS="$product_gray_all" \
			go test -count=1 ./internal/app -run '^TestContextWriteGrayPolicyFixture$' >/dev/null
	) || return $?

	if [ "$product_gray_uses_list" = true ]; then
		if [ -n "$product_gray_base" ]; then
			policy_verify_enrolled_product_gray "base" "$BASE_BIN" "$BASE_LIST" "$BASE_RAW" "$product_gray_base" || return $?
		fi
		if [ -n "$product_gray_stable" ]; then
			policy_verify_enrolled_product_gray "stable" "$STABLE_BIN" "$STABLE_LIST" "$STABLE_RAW" "$product_gray_stable" || return $?
		fi
		if [ -n "$product_gray_candidate" ]; then
			policy_verify_enrolled_product_gray "candidate" "$CANDIDATE_BIN" "$CANDIDATE_LIST" "$CANDIDATE_RAW" "$product_gray_candidate" || return $?
		fi
		return 0
	fi

	# Compatibility fallback while the merge-base still holds the pre-GraySurface
	# helper that splices enrolled schema --all output.
	if [ -n "$product_gray_base" ]; then
		BASE_ENROLLED_RAW="$TMP_ROOT/base-enrolled-schema.json"
		EFFECTIVE_BASE_RAW="$TMP_ROOT/base-effective-schema.json"
		HOME="$GRAY_HOME" DWS_DISABLE_KEYCHAIN=1 DWS_CONFIG_DIR="$GRAY_CONFIG" \
			DWS_KEYCHAIN_DIR="$GRAY_CONFIG/keychain" DO_NOT_TRACK=1 DWS_AUDIT=0 DWS_LANG=zh \
			"$BASE_BIN" schema --all --format json >"$BASE_ENROLLED_RAW" || return $?
		python3 -I "$BASE_WORKTREE/$product_gray_helper" splice \
			--anonymous "$BASE_RAW" --enrolled "$BASE_ENROLLED_RAW" \
			--products "$product_gray_base" --output "$EFFECTIVE_BASE_RAW" || return $?
	fi
	if [ -n "$product_gray_stable" ]; then
		STABLE_ENROLLED_RAW="$TMP_ROOT/stable-enrolled-schema.json"
		EFFECTIVE_STABLE_RAW="$TMP_ROOT/stable-effective-schema.json"
		HOME="$GRAY_HOME" DWS_DISABLE_KEYCHAIN=1 DWS_CONFIG_DIR="$GRAY_CONFIG" \
			DWS_KEYCHAIN_DIR="$GRAY_CONFIG/keychain" DO_NOT_TRACK=1 DWS_AUDIT=0 DWS_LANG=zh \
			"$STABLE_BIN" schema --all --format json >"$STABLE_ENROLLED_RAW" || return $?
		python3 -I "$BASE_WORKTREE/$product_gray_helper" splice \
			--anonymous "$STABLE_RAW" --enrolled "$STABLE_ENROLLED_RAW" \
			--products "$product_gray_stable" --output "$EFFECTIVE_STABLE_RAW" || return $?
	fi
	if [ -n "$product_gray_candidate" ]; then
		CANDIDATE_ENROLLED_RAW="$TMP_ROOT/candidate-enrolled-schema.json"
		EFFECTIVE_CANDIDATE_RAW="$TMP_ROOT/candidate-effective-schema.json"
		HOME="$GRAY_HOME" DWS_DISABLE_KEYCHAIN=1 DWS_CONFIG_DIR="$GRAY_CONFIG" \
			DWS_KEYCHAIN_DIR="$GRAY_CONFIG/keychain" DO_NOT_TRACK=1 DWS_AUDIT=0 DWS_LANG=zh \
			"$CANDIDATE_BIN" schema --all --format json >"$CANDIDATE_ENROLLED_RAW" || return $?
		python3 -I "$BASE_WORKTREE/$product_gray_helper" splice \
			--anonymous "$CANDIDATE_RAW" --enrolled "$CANDIDATE_ENROLLED_RAW" \
			--products "$product_gray_candidate" --output "$EFFECTIVE_CANDIDATE_RAW" || return $?
	fi
}

policy_check_pending_product_gray_migration() {
	[ "$product_gray_bootstrap" = true ] || return 0
	# Run only after the existing base-owned comparators pass. A bootstrap PR
	# may only declare pending products that are still public everywhere.
	product_gray_boot_help="$TMP_ROOT/product-gray-bootstrap-help.txt"
	python3 -I "$CANDIDATE_WORKTREE/$product_gray_helper" bootstrap --help >"$product_gray_boot_help" 2>&1 || return $?
	if grep -Eq '(^|[[:space:]])--base-list([[:space:]=]|$)' "$product_gray_boot_help"; then
		policy_resolve_stable_gray_products || return $?
		BASE_BOOT_LIST="$TMP_ROOT/base-bootstrap-schema-list.json"
		STABLE_BOOT_LIST="$TMP_ROOT/stable-bootstrap-schema-list.json"
		CANDIDATE_BOOT_LIST="$TMP_ROOT/candidate-bootstrap-schema-list.json"
		policy_capture_anonymous_schema_list "$BASE_BIN" "$TMP_ROOT/base-boot-list-home" "$TMP_ROOT/base-boot-list-config" "$BASE_BOOT_LIST" || return $?
		policy_capture_anonymous_schema_list "$STABLE_BIN" "$TMP_ROOT/stable-boot-list-home" "$TMP_ROOT/stable-boot-list-config" "$STABLE_BOOT_LIST" || return $?
		policy_capture_anonymous_schema_list "$CANDIDATE_BIN" "$TMP_ROOT/candidate-boot-list-home" "$TMP_ROOT/candidate-boot-list-config" "$CANDIDATE_BOOT_LIST" || return $?
		python3 -I "$CANDIDATE_WORKTREE/$product_gray_helper" bootstrap \
			--manifest "$CANDIDATE_WORKTREE/$product_gray_manifest" \
			--base-gray-products "$BASE_WORKTREE/$product_gray_products" \
			--stable-gray-products "$STABLE_GRAY_PRODUCTS" \
			--candidate-gray-products "$CANDIDATE_WORKTREE/$product_gray_products" \
			--base-raw "$1" --stable-raw "$2" --candidate-raw "$3" \
			--base-list "$BASE_BOOT_LIST" --stable-list "$STABLE_BOOT_LIST" --candidate-list "$CANDIDATE_BOOT_LIST"
	else
		python3 -I "$CANDIDATE_WORKTREE/$product_gray_helper" bootstrap \
			--manifest "$CANDIDATE_WORKTREE/$product_gray_manifest" \
			--base-gray-products "$BASE_WORKTREE/$product_gray_products" \
			--candidate-gray-products "$CANDIDATE_WORKTREE/$product_gray_products" \
			--base-raw "$1" --stable-raw "$2" --candidate-raw "$3"
	fi
}
