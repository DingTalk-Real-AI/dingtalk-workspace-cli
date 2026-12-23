#!/usr/bin/env python3
"""Validate and project approved public-to-gray product Schema migrations.

An approved entry allows a historically GA public product to move into
internal/app/gray-products.json (so anonymous `dws schema --all` hides it)
while splicing the binary's real enrolled-gray Schema for ONLY the approved
product(s) back into the compatibility comparison against main and GA.

Unapproved anonymous removals, broken enrolled contracts, and consumed
parameter migration regressions remain hard failures in schema-compat.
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


def require_public(product_id, products, label):
    entry = products.get(product_id)
    if entry is None or not entry.get("tools"):
        raise ValueError(f"{product_id!r} must be present with tools in anonymous {label} Schema")


def require_hidden(product_id, products, label):
    if product_id in products:
        raise ValueError(f"{product_id!r} must be hidden from anonymous {label} Schema")


def validate_pending_entry(product_id, base_gray, candidate_gray, base_anon, stable_anon, candidate_anon):
    if product_id in base_gray or product_id in candidate_gray:
        raise ValueError(f"pending product gray migration {product_id!r} must not be enrolled in gray-products.json yet")
    require_public(product_id, base_anon, "base")
    require_public(product_id, stable_anon, "stable")
    require_public(product_id, candidate_anon, "candidate")


def validate_bootstrap(manifest_path, base_gray_path, candidate_gray_path, base_raw, stable_raw, candidate_raw):
    candidate = read_manifest(manifest_path)
    base_gray = read_gray_products(base_gray_path)
    candidate_gray = read_gray_products(candidate_gray_path)
    _, base_anon = read_raw_schema_products(base_raw)
    _, stable_anon = read_raw_schema_products(stable_raw)
    _, candidate_anon = read_raw_schema_products(candidate_raw)

    for product_id, entry in candidate.items():
        if entry["state"] != "pending":
            raise ValueError(f"new product gray migration declaration {product_id!r} must start pending")
        validate_pending_entry(product_id, base_gray, candidate_gray, base_anon, stable_anon, candidate_anon)
    return sorted(candidate.keys())


def plan_migrations(approved_path, manifest_path, base_gray_path, candidate_gray_path, base_raw, stable_raw, candidate_raw):
    approved = read_manifest(approved_path)
    candidate = read_manifest(manifest_path)
    base_gray = read_gray_products(base_gray_path)
    candidate_gray = read_gray_products(candidate_gray_path)
    _, base_anon = read_raw_schema_products(base_raw)
    _, stable_anon = read_raw_schema_products(stable_raw)
    _, candidate_anon = read_raw_schema_products(candidate_raw)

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
            # also exposes the product anonymously; otherwise the next ordinary
            # PR after graduation would lose GA history and fail consumed
            # parameter migrations against a still-gray GA tag.
            if product_id in candidate_gray:
                raise ValueError(f"graduated product {product_id!r} must be removed from candidate gray-products.json")
            require_public(product_id, candidate_anon, "candidate")
            if product_id not in stable_anon:
                raise ValueError(
                    f"cannot remove consumed product gray migration {product_id!r} while stable Schema still hides it; "
                    f"keep state='consumed' until GA re-exposes the product"
                )
            require_public(product_id, stable_anon, "stable")
            if product_id in base_gray:
                require_hidden(product_id, base_anon, "base")
                base_products.append(product_id)
            else:
                require_public(product_id, base_anon, "base")
            continue

        if next_entry["reason"] != approved_entry["reason"]:
            raise ValueError(f"candidate changed the base-owned product gray migration declaration for {product_id!r}")

        next_state = next_entry["state"]
        if approved_state == "pending" and next_state == "pending":
            validate_pending_entry(product_id, base_gray, candidate_gray, base_anon, stable_anon, candidate_anon)
        elif approved_state == "pending" and next_state == "consumed":
            if product_id in base_gray:
                raise ValueError(f"pending product gray migration {product_id!r} is already in base gray-products.json")
            require_public(product_id, base_anon, "base")
            require_public(product_id, stable_anon, "stable")
            if product_id not in candidate_gray:
                raise ValueError(f"consumed product gray migration {product_id!r} must be declared in candidate gray-products.json")
            require_hidden(product_id, candidate_anon, "candidate")
            candidate_products.append(product_id)
        elif approved_state == "consumed" and next_state == "pending":
            raise ValueError(f"cannot revert consumed product gray migration {product_id!r} to pending")
        else:
            # consumed -> consumed covers four valid post-consumption phases:
            # 1. Still gray in base and candidate (steady-state gray).
            # 2. Graduating on main (base gray -> candidate public) while
            #    retaining the consumed receipt (required while GA is still gray).
            # 3. Post-graduation ordinary PRs (base public, candidate public)
            #    while GA is still gray — keeps splicing stable.
            # 4. Retained receipt after GA also re-exposes the product (zero
            #    splicing until a cleanup PR removes the entry).
            # Re-entering gray after graduation (base public -> candidate gray)
            # without a new pending approval is rejected.
            base_is_gray = product_id in base_gray
            candidate_is_gray = product_id in candidate_gray
            if base_is_gray:
                require_hidden(product_id, base_anon, "base")
            else:
                require_public(product_id, base_anon, "base")
            if candidate_is_gray:
                require_hidden(product_id, candidate_anon, "candidate")
            else:
                require_public(product_id, candidate_anon, "candidate")
            if not base_is_gray and candidate_is_gray:
                raise ValueError(
                    f"graduated product {product_id!r} cannot re-enter gray under an existing consumed migration; "
                    f"clean up after GA catches up and open a new pending migration"
                )
            if base_is_gray:
                base_products.append(product_id)
            if candidate_is_gray:
                candidate_products.append(product_id)
            if product_id not in stable_anon:
                stable_products.append(product_id)
            else:
                require_public(product_id, stable_anon, "stable")

    for product_id, entry in remaining_candidate.items():
        if entry["state"] != "pending":
            raise ValueError(f"candidate-added product gray migration {product_id!r} must start pending")
        validate_pending_entry(product_id, base_gray, candidate_gray, base_anon, stable_anon, candidate_anon)

    all_products = sorted(set(base_products) | set(stable_products) | set(candidate_products))
    return {
        "base_products": sorted(base_products),
        "stable_products": sorted(stable_products),
        "candidate_products": sorted(candidate_products),
        "all_products": all_products,
    }


def splice_enrolled_products(anonymous_path, enrolled_path, product_ids, output_path):
    requested = []
    seen = set()
    for raw_id in product_ids:
        product_id = raw_id.strip()
        if not product_id or not PRODUCT_ID_RE.fullmatch(product_id):
            raise ValueError(f"invalid splice product_id {raw_id!r}")
        if product_id in seen:
            raise ValueError(f"duplicate splice product_id {product_id!r}")
        seen.add(product_id)
        requested.append(product_id)
    if not requested:
        raise ValueError("splice requires at least one approved product_id")

    anon_doc, anon_products = read_raw_schema_products(anonymous_path)
    _, enrolled_products = read_raw_schema_products(enrolled_path)

    merged = copy.deepcopy(anon_doc)
    merged_products = list(merged["products"])
    for product_id in requested:
        if product_id in anon_products:
            raise ValueError(f"product {product_id!r} is already present in anonymous Schema")
        enrolled_entry = enrolled_products.get(product_id)
        if enrolled_entry is None or not enrolled_entry.get("tools"):
            raise ValueError(f"consumed product gray migration {product_id!r} missing or empty in enrolled Schema")
        merged_products.append(copy.deepcopy(enrolled_entry))

    merged_products.sort(key=lambda item: item["id"])
    merged["products"] = merged_products
    if "count" in merged:
        merged["count"] = len(merged_products)
    if "tool_count" in merged:
        merged["tool_count"] = sum(len(item["tools"]) for item in merged_products)

    Path(output_path).write_text(json.dumps(merged, ensure_ascii=False) + "\n", encoding="utf-8")
    return merged


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    subparsers = parser.add_subparsers(dest="command", required=True)

    boot = subparsers.add_parser("bootstrap")
    for flag in ("manifest", "base-gray-products", "candidate-gray-products", "base-raw", "stable-raw", "candidate-raw"):
        boot.add_argument(f"--{flag}", required=True)

    plan = subparsers.add_parser("plan")
    for flag in ("approved", "manifest", "base-gray-products", "candidate-gray-products", "base-raw", "stable-raw", "candidate-raw"):
        plan.add_argument(f"--{flag}", required=True)

    splice = subparsers.add_parser("splice")
    for flag in ("anonymous", "enrolled", "products", "output"):
        splice.add_argument(f"--{flag}", required=True)

    args = parser.parse_args()
    try:
        if args.command == "bootstrap":
            validate_bootstrap(
                args.manifest,
                args.base_gray_products,
                args.candidate_gray_products,
                args.base_raw,
                args.stable_raw,
                args.candidate_raw,
            )
        elif args.command == "plan":
            result = plan_migrations(
                args.approved,
                args.manifest,
                args.base_gray_products,
                args.candidate_gray_products,
                args.base_raw,
                args.stable_raw,
                args.candidate_raw,
            )
            print(json.dumps(result, ensure_ascii=False))
        else:
            product_ids = [part for part in args.products.split(",")]
            splice_enrolled_products(args.anonymous, args.enrolled, product_ids, args.output)
    except (OSError, ValueError, KeyError, TypeError) as error:
        parser.exit(2, f"product gray migration: {error}\n")


if __name__ == "__main__":
    main()
