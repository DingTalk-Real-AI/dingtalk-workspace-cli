#!/usr/bin/env python3
"""Validate product-level gray migrations and project effective GA Schema under GraySurface.

In open-source DWS, GraySurface keeps `dws schema --all` account-independent
(all products, including products enrolled in internal/app/gray-products.json,
remain present with their complete tool contracts), while anonymous
`dws schema list` hides ungranted gray products.

This helper aligns open-source `schema-compatibility` with internal `Prune`
semantics without weakening any public GA protection:
  1. Pure gray products (declared in internal/app/gray-products.json and not
     migrated from historical GA via approved-product-gray-migrations-v1.json,
     such as `ec` and `service-window`) must remain hidden from anonymous
     `dws schema list` and intact in `dws schema --all`, and are excluded from
     the effective GA Schema compared by `schema-compat` so gray-only parameter
     evolution is not blocked by GA backwards-compatibility rules.
  2. Historically public GA products moving into gray (such as `dingtalk-tag`)
     must follow two-stage approval in approved-product-gray-migrations-v1.json:
       - pending: not yet in gray-products.json; publicly listed in anonymous
         `dws schema list` and `dws schema --all` across base, stable, and
         candidate.
       - consumed: enrolled in gray-products.json, hidden from anonymous
         `dws schema list`, preserved with full tools in `dws schema --all`,
         re-exposed (without leaking other ungranted gray products) when
         granted that product's offline gray fixture (`verify-enrolled`), and
         retained in the effective Schema compared by `schema-compat` so all
         tools and historical parameter migrations stay enforced.
  3. Unapproved enrollment of any historically public product into
     gray-products.json or unapproved hiding from anonymous `dws schema list`
     fails closed.
"""

import argparse
import copy
import json
import re
from pathlib import Path

PRODUCT_ID_RE = re.compile(r"^[a-z][a-z0-9-]*$")


def unique_object(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError(f"duplicate JSON key {key!r}")
        result[key] = value
    return result


def load_json(path):
    return json.loads(Path(path).read_text(encoding="utf-8"), object_pairs_hook=unique_object)


def read_manifest(path):
    data = load_json(path)
    if (
        not isinstance(data, dict)
        or set(data) != {"version", "migrations"}
        or type(data["version"]) is not int
        or data["version"] != 1
        or not isinstance(data["migrations"], list)
    ):
        raise ValueError("invalid product gray migration manifest")

    entries = {}
    ordered_ids = []
    for item in data["migrations"]:
        if (
            not isinstance(item, dict)
            or set(item) != {"product_id", "state", "reason"}
            or not all(isinstance(value, str) for value in item.values())
        ):
            raise ValueError("product gray migration entry requires exact product_id, state, and reason strings")
        product_id = item["product_id"]
        state = item["state"]
        reason = item["reason"]
        if not PRODUCT_ID_RE.fullmatch(product_id):
            raise ValueError(f"invalid product_id {product_id!r}")
        if state not in ("pending", "consumed"):
            raise ValueError(f"invalid state {state!r} for product {product_id!r}")
        if not reason or reason.strip() != reason:
            raise ValueError(f"invalid reason for product {product_id!r}")
        if product_id in entries:
            raise ValueError(f"duplicate product_id {product_id!r}")
        entries[product_id] = item
        ordered_ids.append(product_id)

    if ordered_ids != sorted(ordered_ids):
        raise ValueError("product gray migrations must be sorted by product_id")
    return entries


def read_gray_products(path):
    data = load_json(path)
    if (
        not isinstance(data, dict)
        or set(data) != {"products"}
        or not isinstance(data["products"], dict)
    ):
        raise ValueError(f"invalid gray-products manifest {path}")
    return set(data["products"].keys())


def read_raw_schema_products(path):
    data = load_json(path)
    if (
        not isinstance(data, dict)
        or data.get("kind") != "schema"
        or not isinstance(data.get("products"), list)
    ):
        raise ValueError(f"invalid raw schema payload {path}")
    products = {}
    for item in data["products"]:
        if not isinstance(item, dict):
            raise ValueError(f"malformed product entry in {path}")
        product_id = item.get("id")
        tools = item.get("tools")
        if not isinstance(product_id, str) or not product_id or not isinstance(tools, list):
            raise ValueError(f"malformed product id/tools in {path}")
        if product_id in products:
            raise ValueError(f"duplicate product {product_id!r} in {path}")
        products[product_id] = item
    return data, products


def read_schema_list_products(path):
    data = load_json(path)
    if (
        not isinstance(data, dict)
        or data.get("kind") != "schema"
        or data.get("level") != "products"
        or not isinstance(data.get("products"), list)
    ):
        raise ValueError(f"invalid schema list payload {path}")
    products = {}
    for item in data["products"]:
        if not isinstance(item, dict):
            raise ValueError(f"malformed product list entry in {path}")
        product_id = item.get("id")
        tool_count = item.get("tool_count")
        if (
            not isinstance(product_id, str)
            or not product_id
            or type(tool_count) is not int
            or tool_count < 0
        ):
            raise ValueError(f"malformed product list id/tool_count in {path}")
        if product_id in products:
            raise ValueError(f"duplicate product {product_id!r} in {path}")
        products[product_id] = item
    return data, products


def require_public(product_id, raw_products, list_products, label):
    raw_entry = raw_products.get(product_id)
    if raw_entry is None or not raw_entry.get("tools"):
        raise ValueError(f"{product_id!r} must be present with tools in anonymous {label} schema --all")
    list_entry = list_products.get(product_id)
    if list_entry is None or list_entry["tool_count"] <= 0:
        raise ValueError(f"{product_id!r} must be listed with tools in anonymous {label} schema list")


def require_gray_hidden(product_id, raw_products, list_products, label):
    if product_id in list_products:
        raise ValueError(f"{product_id!r} must be hidden from anonymous {label} schema list")
    raw_entry = raw_products.get(product_id)
    if raw_entry is None or not raw_entry.get("tools"):
        raise ValueError(
            f"{product_id!r} must remain present with tools in anonymous {label} schema --all under GraySurface"
        )


def validate_unapproved_gray_hiding(
    base_gray,
    stable_gray,
    candidate_gray,
    base_raw,
    stable_raw,
    candidate_raw,
    base_list,
    stable_list,
    candidate_list,
    approved_candidate_gray,
):
    for product_id in sorted(candidate_gray - base_gray):
        if product_id in approved_candidate_gray:
            continue
        was_public = (
            product_id in base_list
            or product_id in stable_list
            or (product_id in base_raw and product_id not in base_gray)
            or (product_id in stable_raw and product_id not in stable_gray)
        )
        if was_public:
            raise ValueError(
                f"unapproved public product {product_id!r} cannot be enrolled in candidate gray-products.json "
                f"without a base-approved pending migration"
            )

    historical_public = set(base_list) | set(stable_list)
    for product_id in sorted(historical_public):
        if product_id in approved_candidate_gray:
            continue
        if product_id not in candidate_raw:
            continue
        cand_list_entry = candidate_list.get(product_id)
        if cand_list_entry is None or cand_list_entry["tool_count"] <= 0:
            raise ValueError(
                f"unapproved product {product_id!r} hidden from anonymous candidate schema list; "
                f"declare a pending migration in approved-product-gray-migrations-v1.json first"
            )


def validate_pending_entry(
    product_id,
    base_gray,
    candidate_gray,
    base_raw,
    stable_raw,
    candidate_raw,
    base_list,
    stable_list,
    candidate_list,
):
    if product_id in base_gray or product_id in candidate_gray:
        raise ValueError(f"pending product gray migration {product_id!r} must not be enrolled in gray-products.json yet")
    require_public(product_id, base_raw, base_list, "base")
    require_public(product_id, stable_raw, stable_list, "stable")
    require_public(product_id, candidate_raw, candidate_list, "candidate")


def validate_bootstrap(
    manifest_path,
    base_gray_path,
    stable_gray_path,
    candidate_gray_path,
    base_raw_path,
    stable_raw_path,
    candidate_raw_path,
    base_list_path,
    stable_list_path,
    candidate_list_path,
):
    candidate = read_manifest(manifest_path)
    base_gray = read_gray_products(base_gray_path)
    stable_gray = read_gray_products(stable_gray_path)
    candidate_gray = read_gray_products(candidate_gray_path)
    _, base_raw = read_raw_schema_products(base_raw_path)
    _, stable_raw = read_raw_schema_products(stable_raw_path)
    _, candidate_raw = read_raw_schema_products(candidate_raw_path)
    _, base_list = read_schema_list_products(base_list_path)
    _, stable_list = read_schema_list_products(stable_list_path)
    _, candidate_list = read_schema_list_products(candidate_list_path)

    for product_id, entry in candidate.items():
        if entry["state"] != "pending":
            raise ValueError(f"new product gray migration declaration {product_id!r} must start pending")
        validate_pending_entry(
            product_id,
            base_gray,
            candidate_gray,
            base_raw,
            stable_raw,
            candidate_raw,
            base_list,
            stable_list,
            candidate_list,
        )

    validate_unapproved_gray_hiding(
        base_gray,
        stable_gray,
        candidate_gray,
        base_raw,
        stable_raw,
        candidate_raw,
        base_list,
        stable_list,
        candidate_list,
        approved_candidate_gray=set(),
    )
    return sorted(candidate.keys())


def plan_migrations(
    approved_path,
    manifest_path,
    base_gray_path,
    stable_gray_path,
    candidate_gray_path,
    base_raw_path,
    stable_raw_path,
    candidate_raw_path,
    base_list_path,
    stable_list_path,
    candidate_list_path,
):
    approved = read_manifest(approved_path)
    candidate = read_manifest(manifest_path)
    base_gray = read_gray_products(base_gray_path)
    stable_gray = read_gray_products(stable_gray_path)
    candidate_gray = read_gray_products(candidate_gray_path)
    _, base_raw = read_raw_schema_products(base_raw_path)
    _, stable_raw = read_raw_schema_products(stable_raw_path)
    _, candidate_raw = read_raw_schema_products(candidate_raw_path)
    _, base_list = read_schema_list_products(base_list_path)
    _, stable_list = read_schema_list_products(stable_list_path)
    _, candidate_list = read_schema_list_products(candidate_list_path)

    base_products = []
    stable_products = []
    candidate_products = []

    remaining_candidate = dict(candidate)
    for product_id, approved_entry in approved.items():
        next_entry = remaining_candidate.pop(product_id, None)
        approved_state = approved_entry["state"]

        if next_entry is None:
            if approved_state != "consumed":
                raise ValueError(f"cannot remove pending product gray migration {product_id!r}")
            # Cleanup is allowed ONLY once candidate is public AND stable (GA)
            # also exposes the product in anonymous discovery (`schema list`);
            # otherwise the receipt would disappear before GA catches up.
            if product_id in candidate_gray:
                raise ValueError(f"graduated product {product_id!r} must be removed from candidate gray-products.json")
            require_public(product_id, candidate_raw, candidate_list, "candidate")
            if product_id not in stable_list:
                raise ValueError(
                    f"cannot remove consumed product gray migration {product_id!r} while stable schema list still hides it; "
                    f"keep state='consumed' until GA re-exposes the product"
                )
            require_public(product_id, stable_raw, stable_list, "stable")
            if product_id in base_gray:
                require_gray_hidden(product_id, base_raw, base_list, "base")
                base_products.append(product_id)
            else:
                require_public(product_id, base_raw, base_list, "base")
            continue

        if next_entry["reason"] != approved_entry["reason"]:
            raise ValueError(f"candidate changed the base-owned product gray migration declaration for {product_id!r}")

        next_state = next_entry["state"]
        if approved_state == "pending" and next_state == "pending":
            validate_pending_entry(
                product_id,
                base_gray,
                candidate_gray,
                base_raw,
                stable_raw,
                candidate_raw,
                base_list,
                stable_list,
                candidate_list,
            )
        elif approved_state == "pending" and next_state == "consumed":
            if product_id in base_gray:
                raise ValueError(f"pending product gray migration {product_id!r} is already in base gray-products.json")
            require_public(product_id, base_raw, base_list, "base")
            require_public(product_id, stable_raw, stable_list, "stable")
            if product_id not in candidate_gray:
                raise ValueError(
                    f"consumed product gray migration {product_id!r} must be declared in candidate gray-products.json"
                )
            require_gray_hidden(product_id, candidate_raw, candidate_list, "candidate")
            candidate_products.append(product_id)
        elif approved_state == "consumed" and next_state == "pending":
            raise ValueError(f"cannot revert consumed product gray migration {product_id!r} to pending")
        else:
            # consumed -> consumed covers four valid post-consumption phases:
            # 1. Still gray in base and candidate (steady-state gray).
            # 2. Graduating on main (base gray -> candidate public) while
            #    retaining the consumed receipt (required while GA is still gray).
            # 3. Post-graduation ordinary PRs (base public, candidate public)
            #    while GA is still gray — keeps verifying stable enrolled discovery.
            # 4. Retained receipt after GA also re-exposes the product (zero
            #    enrolled checks until a cleanup PR removes the entry).
            # Re-entering gray after graduation (base public -> candidate gray)
            # without a new pending approval is rejected.
            base_is_gray = product_id in base_gray
            candidate_is_gray = product_id in candidate_gray
            if base_is_gray:
                require_gray_hidden(product_id, base_raw, base_list, "base")
            else:
                require_public(product_id, base_raw, base_list, "base")
            if candidate_is_gray:
                require_gray_hidden(product_id, candidate_raw, candidate_list, "candidate")
            else:
                require_public(product_id, candidate_raw, candidate_list, "candidate")
            if not base_is_gray and candidate_is_gray:
                raise ValueError(
                    f"graduated product {product_id!r} cannot re-enter gray under an existing consumed migration; "
                    f"clean up after GA catches up and open a new pending migration"
                )
            if base_is_gray:
                base_products.append(product_id)
            if candidate_is_gray:
                candidate_products.append(product_id)
            if product_id not in stable_list:
                require_gray_hidden(product_id, stable_raw, stable_list, "stable")
                stable_products.append(product_id)
            else:
                require_public(product_id, stable_raw, stable_list, "stable")

    for product_id, entry in remaining_candidate.items():
        if entry["state"] != "pending":
            raise ValueError(f"candidate-added product gray migration {product_id!r} must start pending")
        validate_pending_entry(
            product_id,
            base_gray,
            candidate_gray,
            base_raw,
            stable_raw,
            candidate_raw,
            base_list,
            stable_list,
            candidate_list,
        )

    validate_unapproved_gray_hiding(
        base_gray,
        stable_gray,
        candidate_gray,
        base_raw,
        stable_raw,
        candidate_raw,
        base_list,
        stable_list,
        candidate_list,
        approved_candidate_gray=set(candidate_products),
    )

    # Pure gray products (declared in gray-products.json, not migrated from
    # historical GA via approved-product-gray-migrations-v1.json) are excluded
    # from GA schema-compat checks just like internal Prune, AFTER strictly
    # proving they are hidden from anonymous schema list and intact in
    # schema --all.
    exclude_base = sorted(base_gray - set(base_products))
    exclude_stable = sorted(stable_gray - set(stable_products))
    exclude_candidate = sorted(candidate_gray - set(candidate_products))

    for product_id in exclude_base:
        require_gray_hidden(product_id, base_raw, base_list, "base")
    for product_id in exclude_stable:
        require_gray_hidden(product_id, stable_raw, stable_list, "stable")
    for product_id in exclude_candidate:
        require_gray_hidden(product_id, candidate_raw, candidate_list, "candidate")

    all_products = sorted(set(base_products) | set(stable_products) | set(candidate_products))
    return {
        "base_products": sorted(base_products),
        "stable_products": sorted(stable_products),
        "candidate_products": sorted(candidate_products),
        "all_products": all_products,
        "exclude_base_products": exclude_base,
        "exclude_stable_products": exclude_stable,
        "exclude_candidate_products": exclude_candidate,
    }


def parse_product_ids(product_ids, command_name):
    requested = []
    seen = set()
    for raw_id in product_ids:
        product_id = raw_id.strip()
        if not product_id or not PRODUCT_ID_RE.fullmatch(product_id):
            raise ValueError(f"invalid {command_name} product_id {raw_id!r}")
        if product_id in seen:
            raise ValueError(f"duplicate {command_name} product_id {product_id!r}")
        seen.add(product_id)
        requested.append(product_id)
    if not requested:
        raise ValueError(f"{command_name} requires at least one product_id")
    return requested


def verify_enrolled_products(
    anonymous_list_path,
    enrolled_list_path,
    anonymous_raw_path,
    enrolled_raw_path,
    product_ids,
):
    requested = parse_product_ids(product_ids, "verify-enrolled")

    _, anon_list_products = read_schema_list_products(anonymous_list_path)
    _, enrolled_list_products = read_schema_list_products(enrolled_list_path)
    anon_raw_doc, anon_raw_products = read_raw_schema_products(anonymous_raw_path)
    enrolled_raw_doc, enrolled_raw_products = read_raw_schema_products(enrolled_raw_path)

    for product_id in requested:
        if product_id in anon_list_products:
            raise ValueError(f"product {product_id!r} must be hidden from anonymous schema list")
        enrolled_list_entry = enrolled_list_products.get(product_id)
        if enrolled_list_entry is None or enrolled_list_entry["tool_count"] <= 0:
            raise ValueError(f"consumed product gray migration {product_id!r} missing or empty in enrolled schema list")
        anon_raw_entry = anon_raw_products.get(product_id)
        if anon_raw_entry is None or not anon_raw_entry.get("tools"):
            raise ValueError(f"consumed product gray migration {product_id!r} missing or empty in anonymous schema --all")
        enrolled_raw_entry = enrolled_raw_products.get(product_id)
        if enrolled_raw_entry is None or not enrolled_raw_entry.get("tools"):
            raise ValueError(f"consumed product gray migration {product_id!r} missing or empty in enrolled schema --all")
        if enrolled_list_entry["tool_count"] > len(enrolled_raw_entry["tools"]):
            raise ValueError(
                f"consumed product gray migration {product_id!r} enrolled schema list tool_count "
                f"({enrolled_list_entry['tool_count']}) exceeds schema --all tools ({len(enrolled_raw_entry['tools'])})"
            )

    missing_public = sorted(set(anon_list_products) - set(enrolled_list_products))
    if missing_public:
        raise ValueError(
            f"enrolled schema list dropped publicly visible product(s): {', '.join(missing_public)}"
        )

    unexpected_exposed = sorted(set(enrolled_list_products) - set(anon_list_products) - set(requested))
    if unexpected_exposed:
        raise ValueError(
            f"enrolled schema list exposed ungranted gray product(s): {', '.join(unexpected_exposed)}"
        )

    if anon_raw_doc != enrolled_raw_doc:
        raise ValueError("enrolled schema --all diverged from anonymous schema --all under GraySurface")

    return sorted(requested)


def exclude_gray_products(raw_path, product_ids, output_path):
    excluded = set(parse_product_ids(product_ids, "exclude-gray"))
    raw_doc, raw_products = read_raw_schema_products(raw_path)

    for product_id in sorted(excluded):
        if product_id not in raw_products:
            raise ValueError(f"pure gray product {product_id!r} missing from schema --all")

    filtered = copy.deepcopy(raw_doc)
    kept_products = [item for item in filtered["products"] if item["id"] not in excluded]
    filtered["products"] = kept_products
    if "count" in filtered:
        filtered["count"] = len(kept_products)
    if "tool_count" in filtered:
        filtered["tool_count"] = sum(len(item["tools"]) for item in kept_products)

    Path(output_path).write_text(json.dumps(filtered, ensure_ascii=False) + "\n", encoding="utf-8")
    return filtered


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    subparsers = parser.add_subparsers(dest="command", required=True)

    boot = subparsers.add_parser("bootstrap")
    for flag in (
        "manifest",
        "base-gray-products",
        "stable-gray-products",
        "candidate-gray-products",
        "base-raw",
        "stable-raw",
        "candidate-raw",
        "base-list",
        "stable-list",
        "candidate-list",
    ):
        boot.add_argument(f"--{flag}", required=True)

    plan = subparsers.add_parser("plan")
    for flag in (
        "approved",
        "manifest",
        "base-gray-products",
        "stable-gray-products",
        "candidate-gray-products",
        "base-raw",
        "stable-raw",
        "candidate-raw",
        "base-list",
        "stable-list",
        "candidate-list",
    ):
        plan.add_argument(f"--{flag}", required=True)

    verify = subparsers.add_parser("verify-enrolled")
    for flag in ("anonymous-list", "enrolled-list", "anonymous-raw", "enrolled-raw", "products"):
        verify.add_argument(f"--{flag}", required=True)

    exclude = subparsers.add_parser("exclude-gray")
    for flag in ("raw", "products", "output"):
        exclude.add_argument(f"--{flag}", required=True)

    args = parser.parse_args()
    try:
        if args.command == "bootstrap":
            validate_bootstrap(
                args.manifest,
                args.base_gray_products,
                args.stable_gray_products,
                args.candidate_gray_products,
                args.base_raw,
                args.stable_raw,
                args.candidate_raw,
                args.base_list,
                args.stable_list,
                args.candidate_list,
            )
        elif args.command == "plan":
            result = plan_migrations(
                args.approved,
                args.manifest,
                args.base_gray_products,
                args.stable_gray_products,
                args.candidate_gray_products,
                args.base_raw,
                args.stable_raw,
                args.candidate_raw,
                args.base_list,
                args.stable_list,
                args.candidate_list,
            )
            print(json.dumps(result, ensure_ascii=False))
        elif args.command == "verify-enrolled":
            product_ids = [part for part in args.products.split(",")]
            verify_enrolled_products(
                args.anonymous_list,
                args.enrolled_list,
                args.anonymous_raw,
                args.enrolled_raw,
                product_ids,
            )
        else:
            product_ids = [part for part in args.products.split(",")]
            exclude_gray_products(args.raw, product_ids, args.output)
    except (OSError, ValueError, KeyError, TypeError) as error:
        parser.exit(2, f"product gray migration: {error}\n")


if __name__ == "__main__":
    main()
