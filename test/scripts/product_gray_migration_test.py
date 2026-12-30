#!/usr/bin/env python3
"""Unit tests for scripts/policy/product-gray-migration.py under GraySurface semantics."""

import importlib.util
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]
SCRIPT_PATH = REPO_ROOT / "scripts" / "policy" / "product-gray-migration.py"

SPEC = importlib.util.spec_from_file_location("product_gray_migration", SCRIPT_PATH)
MODULE = importlib.util.module_from_spec(SPEC)
assert SPEC is not None and SPEC.loader is not None
SPEC.loader.exec_module(MODULE)

DINGTALK_TAG_REASON = (
    "Enroll dingtalk-tag into DWS 2.0 product-level gray (internal/app/gray-products.json) "
    "so visibility follows digital_employee_visibility while preserving full Schema compatibility."
)


def write_json(path: Path, payload) -> str:
    path.write_text(json.dumps(payload, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    return str(path)


def raw_schema(product_tools: dict[str, list[str]]) -> dict:
    products = []
    tool_count = 0
    for product_id in sorted(product_tools):
        tools = [{"canonical_path": tool_id} for tool_id in product_tools[product_id]]
        tool_count += len(tools)
        products.append({"id": product_id, "tool_count": len(tools), "tools": tools})
    return {
        "kind": "schema",
        "level": "all",
        "count": len(products),
        "tool_count": tool_count,
        "products": products,
    }


def list_schema(product_counts: dict[str, int]) -> dict:
    products = [
        {"id": product_id, "tool_count": count, "schema_path": product_id}
        for product_id, count in sorted(product_counts.items())
    ]
    return {
        "kind": "schema",
        "level": "products",
        "count": len(products),
        "tool_count": sum(product_counts.values()),
        "products": products,
    }


def gray_manifest(product_ids: list[str]) -> dict:
    return {"products": {product_id: {} for product_id in sorted(product_ids)}}


def migration_manifest(entries: list[dict]) -> dict:
    return {"version": 1, "migrations": entries}


class ProductGrayMigrationTests(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.tmp = Path(self._tmp.name)

    def tearDown(self):
        self._tmp.cleanup()

    def _default_raw(self, extra=None) -> dict:
        data = {
            "calendar": ["calendar.list"],
            "dingtalk-tag": ["dingtalk-tag.create_digital_employee", "dingtalk-tag.list_digital_employees"],
            "ec": ["ec.set_list", "ec.wiki_page_get", "ec.wiki_tree"],
            "service-window": ["service-window.list"],
        }
        if extra:
            data.update(extra)
        return raw_schema(data)

    def _public_list(self, extra=None) -> dict:
        data = {
            "calendar": 1,
            "dingtalk-tag": 2,
        }
        if extra:
            data.update(extra)
        return list_schema(data)

    def _gray_tag_list(self, extra=None) -> dict:
        data = {
            "calendar": 1,
        }
        if extra:
            data.update(extra)
        return list_schema(data)

    def _write_plan_inputs(
        self,
        approved_entries,
        candidate_entries,
        base_gray,
        stable_gray,
        candidate_gray,
        base_raw,
        stable_raw,
        candidate_raw,
        base_list,
        stable_list,
        candidate_list,
    ):
        return (
            write_json(self.tmp / "approved.json", migration_manifest(approved_entries)),
            write_json(self.tmp / "candidate-manifest.json", migration_manifest(candidate_entries)),
            write_json(self.tmp / "base-gray.json", gray_manifest(base_gray)),
            write_json(self.tmp / "stable-gray.json", gray_manifest(stable_gray)),
            write_json(self.tmp / "candidate-gray.json", gray_manifest(candidate_gray)),
            write_json(self.tmp / "base-raw.json", base_raw),
            write_json(self.tmp / "stable-raw.json", stable_raw),
            write_json(self.tmp / "candidate-raw.json", candidate_raw),
            write_json(self.tmp / "base-list.json", base_list),
            write_json(self.tmp / "stable-list.json", stable_list),
            write_json(self.tmp / "candidate-list.json", candidate_list),
        )

    def test_pending_to_consumed_passes_and_excludes_only_pure_gray_products(self):
        """Simulates !412: dingtalk-tag stays in effective Schema; ec/service-window are excluded."""
        args = self._write_plan_inputs(
            approved_entries=[{"product_id": "dingtalk-tag", "state": "pending", "reason": DINGTALK_TAG_REASON}],
            candidate_entries=[{"product_id": "dingtalk-tag", "state": "consumed", "reason": DINGTALK_TAG_REASON}],
            base_gray=["ec", "service-window"],
            stable_gray=["ec", "service-window"],
            candidate_gray=["dingtalk-tag", "ec", "service-window"],
            base_raw=self._default_raw(),
            stable_raw=self._default_raw(),
            candidate_raw=self._default_raw(),
            base_list=self._public_list(),
            stable_list=self._public_list(),
            candidate_list=self._gray_tag_list(),
        )
        result = MODULE.plan_migrations(*args)
        self.assertEqual(
            result,
            {
                "base_products": [],
                "stable_products": [],
                "candidate_products": ["dingtalk-tag"],
                "all_products": ["dingtalk-tag"],
                "exclude_base_products": ["ec", "service-window"],
                "exclude_stable_products": ["ec", "service-window"],
                "exclude_candidate_products": ["ec", "service-window"],
            },
        )

    def test_pending_to_consumed_rejects_anonymous_schema_list_leak(self):
        """If dingtalk-tag still leaks in anonymous candidate schema list, plan must fail."""
        args = self._write_plan_inputs(
            approved_entries=[{"product_id": "dingtalk-tag", "state": "pending", "reason": DINGTALK_TAG_REASON}],
            candidate_entries=[{"product_id": "dingtalk-tag", "state": "consumed", "reason": DINGTALK_TAG_REASON}],
            base_gray=["ec", "service-window"],
            stable_gray=["ec", "service-window"],
            candidate_gray=["dingtalk-tag", "ec", "service-window"],
            base_raw=self._default_raw(),
            stable_raw=self._default_raw(),
            candidate_raw=self._default_raw(),
            base_list=self._public_list(),
            stable_list=self._public_list(),
            candidate_list=self._public_list(),
        )
        with self.assertRaisesRegex(ValueError, "must be hidden from anonymous candidate schema list"):
            MODULE.plan_migrations(*args)

    def test_pending_to_consumed_rejects_missing_from_schema_all(self):
        """Under GraySurface, hiding dingtalk-tag from schema --all breaks full compatibility export."""
        pruned_raw = raw_schema(
            {"calendar": ["calendar.list"], "ec": ["ec.set_list"], "service-window": ["service-window.list"]}
        )
        args = self._write_plan_inputs(
            approved_entries=[{"product_id": "dingtalk-tag", "state": "pending", "reason": DINGTALK_TAG_REASON}],
            candidate_entries=[{"product_id": "dingtalk-tag", "state": "consumed", "reason": DINGTALK_TAG_REASON}],
            base_gray=["ec", "service-window"],
            stable_gray=["ec", "service-window"],
            candidate_gray=["dingtalk-tag", "ec", "service-window"],
            base_raw=self._default_raw(),
            stable_raw=self._default_raw(),
            candidate_raw=pruned_raw,
            base_list=self._public_list(),
            stable_list=self._public_list(),
            candidate_list=self._gray_tag_list(),
        )
        with self.assertRaisesRegex(
            ValueError, "must remain present with tools in anonymous candidate schema --all under GraySurface"
        ):
            MODULE.plan_migrations(*args)

    def test_pending_to_pending_plans_pure_gray_exclusions_for_ordinary_and_ec_prs(self):
        args = self._write_plan_inputs(
            approved_entries=[{"product_id": "dingtalk-tag", "state": "pending", "reason": DINGTALK_TAG_REASON}],
            candidate_entries=[{"product_id": "dingtalk-tag", "state": "pending", "reason": DINGTALK_TAG_REASON}],
            base_gray=["ec", "service-window"],
            stable_gray=["ec", "service-window"],
            candidate_gray=["ec", "service-window"],
            base_raw=self._default_raw(),
            stable_raw=self._default_raw(),
            candidate_raw=self._default_raw(),
            base_list=self._public_list(),
            stable_list=self._public_list(),
            candidate_list=self._public_list(),
        )
        result = MODULE.plan_migrations(*args)
        self.assertEqual(
            result,
            {
                "base_products": [],
                "stable_products": [],
                "candidate_products": [],
                "all_products": [],
                "exclude_base_products": ["ec", "service-window"],
                "exclude_stable_products": ["ec", "service-window"],
                "exclude_candidate_products": ["ec", "service-window"],
            },
        )

    def test_pure_gray_product_leaking_in_anonymous_schema_list_is_rejected(self):
        """A pure gray product (ec) leaking into anonymous schema list must fail even though it is in gray-products.json."""
        args = self._write_plan_inputs(
            approved_entries=[{"product_id": "dingtalk-tag", "state": "pending", "reason": DINGTALK_TAG_REASON}],
            candidate_entries=[{"product_id": "dingtalk-tag", "state": "pending", "reason": DINGTALK_TAG_REASON}],
            base_gray=["ec", "service-window"],
            stable_gray=["ec", "service-window"],
            candidate_gray=["ec", "service-window"],
            base_raw=self._default_raw(),
            stable_raw=self._default_raw(),
            candidate_raw=self._default_raw(),
            base_list=self._public_list(),
            stable_list=self._public_list(),
            candidate_list=self._public_list(extra={"ec": 3}),
        )
        with self.assertRaisesRegex(ValueError, "'ec' must be hidden from anonymous candidate schema list"):
            MODULE.plan_migrations(*args)

    def test_pending_to_consumed_requires_gray_products_enrollment(self):
        args = self._write_plan_inputs(
            approved_entries=[{"product_id": "dingtalk-tag", "state": "pending", "reason": DINGTALK_TAG_REASON}],
            candidate_entries=[{"product_id": "dingtalk-tag", "state": "consumed", "reason": DINGTALK_TAG_REASON}],
            base_gray=["ec", "service-window"],
            stable_gray=["ec", "service-window"],
            candidate_gray=["ec", "service-window"],
            base_raw=self._default_raw(),
            stable_raw=self._default_raw(),
            candidate_raw=self._default_raw(),
            base_list=self._public_list(),
            stable_list=self._public_list(),
            candidate_list=self._gray_tag_list(),
        )
        with self.assertRaisesRegex(ValueError, "must be declared in candidate gray-products.json"):
            MODULE.plan_migrations(*args)

    def test_consumed_steady_state_and_graduation_lifecycle(self):
        # 1. Steady-state gray across base, stable, and candidate: dingtalk-tag stays in effective Schema.
        args = self._write_plan_inputs(
            approved_entries=[{"product_id": "dingtalk-tag", "state": "consumed", "reason": DINGTALK_TAG_REASON}],
            candidate_entries=[{"product_id": "dingtalk-tag", "state": "consumed", "reason": DINGTALK_TAG_REASON}],
            base_gray=["dingtalk-tag", "ec", "service-window"],
            stable_gray=["dingtalk-tag", "ec", "service-window"],
            candidate_gray=["dingtalk-tag", "ec", "service-window"],
            base_raw=self._default_raw(),
            stable_raw=self._default_raw(),
            candidate_raw=self._default_raw(),
            base_list=self._gray_tag_list(),
            stable_list=self._gray_tag_list(),
            candidate_list=self._gray_tag_list(),
        )
        self.assertEqual(
            MODULE.plan_migrations(*args),
            {
                "base_products": ["dingtalk-tag"],
                "stable_products": ["dingtalk-tag"],
                "candidate_products": ["dingtalk-tag"],
                "all_products": ["dingtalk-tag"],
                "exclude_base_products": ["ec", "service-window"],
                "exclude_stable_products": ["ec", "service-window"],
                "exclude_candidate_products": ["ec", "service-window"],
            },
        )

        # 2. Graduating on main while stable GA is still gray must retain consumed receipt.
        args = self._write_plan_inputs(
            approved_entries=[{"product_id": "dingtalk-tag", "state": "consumed", "reason": DINGTALK_TAG_REASON}],
            candidate_entries=[{"product_id": "dingtalk-tag", "state": "consumed", "reason": DINGTALK_TAG_REASON}],
            base_gray=["dingtalk-tag", "ec", "service-window"],
            stable_gray=["dingtalk-tag", "ec", "service-window"],
            candidate_gray=["ec", "service-window"],
            base_raw=self._default_raw(),
            stable_raw=self._default_raw(),
            candidate_raw=self._default_raw(),
            base_list=self._gray_tag_list(),
            stable_list=self._gray_tag_list(),
            candidate_list=self._public_list(),
        )
        self.assertEqual(
            MODULE.plan_migrations(*args),
            {
                "base_products": ["dingtalk-tag"],
                "stable_products": ["dingtalk-tag"],
                "candidate_products": [],
                "all_products": ["dingtalk-tag"],
                "exclude_base_products": ["ec", "service-window"],
                "exclude_stable_products": ["ec", "service-window"],
                "exclude_candidate_products": ["ec", "service-window"],
            },
        )

        # 3. Attempting to remove consumed receipt while stable schema list still hides it fails.
        args = self._write_plan_inputs(
            approved_entries=[{"product_id": "dingtalk-tag", "state": "consumed", "reason": DINGTALK_TAG_REASON}],
            candidate_entries=[],
            base_gray=["ec", "service-window"],
            stable_gray=["dingtalk-tag", "ec", "service-window"],
            candidate_gray=["ec", "service-window"],
            base_raw=self._default_raw(),
            stable_raw=self._default_raw(),
            candidate_raw=self._default_raw(),
            base_list=self._public_list(),
            stable_list=self._gray_tag_list(),
            candidate_list=self._public_list(),
        )
        with self.assertRaisesRegex(ValueError, "while stable schema list still hides it"):
            MODULE.plan_migrations(*args)

        # 4. Removing consumed receipt once stable schema list re-exposes the product succeeds.
        args = self._write_plan_inputs(
            approved_entries=[{"product_id": "dingtalk-tag", "state": "consumed", "reason": DINGTALK_TAG_REASON}],
            candidate_entries=[],
            base_gray=["ec", "service-window"],
            stable_gray=["ec", "service-window"],
            candidate_gray=["ec", "service-window"],
            base_raw=self._default_raw(),
            stable_raw=self._default_raw(),
            candidate_raw=self._default_raw(),
            base_list=self._public_list(),
            stable_list=self._public_list(),
            candidate_list=self._public_list(),
        )
        self.assertEqual(
            MODULE.plan_migrations(*args),
            {
                "base_products": [],
                "stable_products": [],
                "candidate_products": [],
                "all_products": [],
                "exclude_base_products": ["ec", "service-window"],
                "exclude_stable_products": ["ec", "service-window"],
                "exclude_candidate_products": ["ec", "service-window"],
            },
        )

        # 5. Re-entering gray after graduation without a new pending migration fails.
        args = self._write_plan_inputs(
            approved_entries=[{"product_id": "dingtalk-tag", "state": "consumed", "reason": DINGTALK_TAG_REASON}],
            candidate_entries=[{"product_id": "dingtalk-tag", "state": "consumed", "reason": DINGTALK_TAG_REASON}],
            base_gray=["ec", "service-window"],
            stable_gray=["dingtalk-tag", "ec", "service-window"],
            candidate_gray=["dingtalk-tag", "ec", "service-window"],
            base_raw=self._default_raw(),
            stable_raw=self._default_raw(),
            candidate_raw=self._default_raw(),
            base_list=self._public_list(),
            stable_list=self._gray_tag_list(),
            candidate_list=self._gray_tag_list(),
        )
        with self.assertRaisesRegex(ValueError, "cannot re-enter gray under an existing consumed migration"):
            MODULE.plan_migrations(*args)

    def test_unapproved_public_product_gray_hiding_is_rejected(self):
        # 1. Enrolling an unapproved public product in candidate gray-products.json fails.
        args = self._write_plan_inputs(
            approved_entries=[],
            candidate_entries=[],
            base_gray=["ec", "service-window"],
            stable_gray=["ec", "service-window"],
            candidate_gray=["calendar", "ec", "service-window"],
            base_raw=self._default_raw(),
            stable_raw=self._default_raw(),
            candidate_raw=self._default_raw(),
            base_list=self._public_list(),
            stable_list=self._public_list(),
            candidate_list=list_schema({"dingtalk-tag": 2}),
        )
        with self.assertRaisesRegex(ValueError, "unapproved public product 'calendar' cannot be enrolled"):
            MODULE.plan_migrations(*args)

        # 2. Hiding a public product from anonymous candidate schema list without gray-products.json also fails.
        args = self._write_plan_inputs(
            approved_entries=[],
            candidate_entries=[],
            base_gray=["ec", "service-window"],
            stable_gray=["ec", "service-window"],
            candidate_gray=["ec", "service-window"],
            base_raw=self._default_raw(),
            stable_raw=self._default_raw(),
            candidate_raw=self._default_raw(),
            base_list=self._public_list(),
            stable_list=self._public_list(),
            candidate_list=list_schema({"dingtalk-tag": 2}),
        )
        with self.assertRaisesRegex(ValueError, "unapproved product 'calendar' hidden from anonymous candidate schema list"):
            MODULE.plan_migrations(*args)

    def test_brand_new_gray_product_and_retired_product_are_not_falsely_blocked(self):
        # A brand-new gray product absent from base and stable does not need a public-to-gray migration.
        args = self._write_plan_inputs(
            approved_entries=[],
            candidate_entries=[],
            base_gray=["ec", "service-window"],
            stable_gray=["ec", "service-window"],
            candidate_gray=["ec", "new-gray", "service-window"],
            base_raw=self._default_raw(),
            stable_raw=self._default_raw(),
            candidate_raw=self._default_raw(extra={"new-gray": ["new-gray.run"]}),
            base_list=self._public_list(),
            stable_list=self._public_list(),
            candidate_list=self._public_list(),
        )
        self.assertEqual(
            MODULE.plan_migrations(*args),
            {
                "base_products": [],
                "stable_products": [],
                "candidate_products": [],
                "all_products": [],
                "exclude_base_products": ["ec", "service-window"],
                "exclude_stable_products": ["ec", "service-window"],
                "exclude_candidate_products": ["ec", "new-gray", "service-window"],
            },
        )

        # A product removed completely from candidate schema --all is left for schema-compat retirement checks.
        candidate_raw_without_calendar = raw_schema(
            {
                "dingtalk-tag": ["dingtalk-tag.create_digital_employee", "dingtalk-tag.list_digital_employees"],
                "ec": ["ec.set_list", "ec.wiki_page_get", "ec.wiki_tree"],
                "service-window": ["service-window.list"],
            }
        )
        args = self._write_plan_inputs(
            approved_entries=[],
            candidate_entries=[],
            base_gray=["ec", "service-window"],
            stable_gray=["ec", "service-window"],
            candidate_gray=["ec", "service-window"],
            base_raw=self._default_raw(),
            stable_raw=self._default_raw(),
            candidate_raw=candidate_raw_without_calendar,
            base_list=self._public_list(),
            stable_list=self._public_list(),
            candidate_list=list_schema({"dingtalk-tag": 2}),
        )
        self.assertEqual(
            MODULE.plan_migrations(*args),
            {
                "base_products": [],
                "stable_products": [],
                "candidate_products": [],
                "all_products": [],
                "exclude_base_products": ["ec", "service-window"],
                "exclude_stable_products": ["ec", "service-window"],
                "exclude_candidate_products": ["ec", "service-window"],
            },
        )

    def test_bootstrap_validation(self):
        manifest = write_json(
            self.tmp / "boot-manifest.json",
            migration_manifest([{"product_id": "dingtalk-tag", "state": "pending", "reason": DINGTALK_TAG_REASON}]),
        )
        base_gray = write_json(self.tmp / "base-gray.json", gray_manifest(["ec"]))
        stable_gray = write_json(self.tmp / "stable-gray.json", gray_manifest(["ec"]))
        cand_gray = write_json(self.tmp / "cand-gray.json", gray_manifest(["ec"]))
        raw = write_json(self.tmp / "raw.json", self._default_raw())
        pub_list = write_json(self.tmp / "pub-list.json", self._public_list())
        hidden_list = write_json(self.tmp / "hidden-list.json", self._gray_tag_list())

        self.assertEqual(
            MODULE.validate_bootstrap(
                manifest, base_gray, stable_gray, cand_gray, raw, raw, raw, pub_list, pub_list, pub_list
            ),
            ["dingtalk-tag"],
        )

        with self.assertRaisesRegex(ValueError, "must be listed with tools in anonymous candidate schema list"):
            MODULE.validate_bootstrap(
                manifest, base_gray, stable_gray, cand_gray, raw, raw, raw, pub_list, pub_list, hidden_list
            )

    def test_verify_enrolled_products_contracts(self):
        anon_list = write_json(self.tmp / "anon-list.json", self._gray_tag_list())
        enrolled_list = write_json(self.tmp / "enrolled-list.json", self._public_list())
        leaked_ec_list = write_json(self.tmp / "leaked-ec-list.json", self._public_list(extra={"ec": 3}))
        dropped_pub_list = write_json(self.tmp / "dropped-pub-list.json", list_schema({"dingtalk-tag": 2}))
        anon_raw = write_json(self.tmp / "anon-raw.json", self._default_raw())
        enrolled_raw = write_json(self.tmp / "enrolled-raw.json", self._default_raw())
        diverged_raw = write_json(
            self.tmp / "diverged-raw.json",
            self._default_raw(extra={"dingtalk-tag": ["dingtalk-tag.create_digital_employee", "dingtalk-tag.other_tool"]}),
        )
        shrunk_raw = write_json(
            self.tmp / "shrunk-raw.json",
            self._default_raw(extra={"dingtalk-tag": ["dingtalk-tag.create_digital_employee"]}),
        )

        self.assertEqual(
            MODULE.verify_enrolled_products(anon_list, enrolled_list, anon_raw, enrolled_raw, ["dingtalk-tag"]),
            ["dingtalk-tag"],
        )

        with self.assertRaisesRegex(ValueError, "must be hidden from anonymous schema list"):
            MODULE.verify_enrolled_products(enrolled_list, enrolled_list, anon_raw, enrolled_raw, ["dingtalk-tag"])

        with self.assertRaisesRegex(ValueError, "missing or empty in enrolled schema list"):
            MODULE.verify_enrolled_products(anon_list, anon_list, anon_raw, enrolled_raw, ["dingtalk-tag"])

        with self.assertRaisesRegex(ValueError, "exposed ungranted gray product"):
            MODULE.verify_enrolled_products(anon_list, leaked_ec_list, anon_raw, enrolled_raw, ["dingtalk-tag"])

        with self.assertRaisesRegex(ValueError, "dropped publicly visible product"):
            MODULE.verify_enrolled_products(anon_list, dropped_pub_list, anon_raw, enrolled_raw, ["dingtalk-tag"])

        with self.assertRaisesRegex(ValueError, "exceeds schema --all tools"):
            MODULE.verify_enrolled_products(anon_list, enrolled_list, anon_raw, shrunk_raw, ["dingtalk-tag"])

        with self.assertRaisesRegex(ValueError, "enrolled schema --all diverged from anonymous schema --all"):
            MODULE.verify_enrolled_products(anon_list, enrolled_list, anon_raw, diverged_raw, ["dingtalk-tag"])

    def test_exclude_gray_products_updates_counts_and_preserves_public_products(self):
        raw_path = write_json(self.tmp / "raw.json", self._default_raw())
        out_path = self.tmp / "effective.json"

        filtered = MODULE.exclude_gray_products(raw_path, ["ec", "service-window"], str(out_path))
        self.assertEqual([item["id"] for item in filtered["products"]], ["calendar", "dingtalk-tag"])
        self.assertEqual(filtered["count"], 2)
        self.assertEqual(filtered["tool_count"], 3)
        self.assertEqual(json.loads(out_path.read_text(encoding="utf-8")), filtered)

        with self.assertRaisesRegex(ValueError, "pure gray product 'missing' missing from schema --all"):
            MODULE.exclude_gray_products(raw_path, ["missing"], str(out_path))

    def test_schema_list_rejects_malformed_tool_count(self):
        bad_list = write_json(
            self.tmp / "bad-list.json",
            {
                "kind": "schema",
                "level": "products",
                "products": [{"id": "calendar", "tool_count": True}],
            },
        )
        with self.assertRaisesRegex(ValueError, "malformed product list id/tool_count"):
            MODULE.read_schema_list_products(bad_list)

    def test_cli_plan_verify_enrolled_and_exclude_gray(self):
        (
            approved,
            manifest,
            base_gray,
            stable_gray,
            cand_gray,
            base_raw,
            stable_raw,
            cand_raw,
            base_list,
            stable_list,
            cand_list,
        ) = self._write_plan_inputs(
            approved_entries=[{"product_id": "dingtalk-tag", "state": "pending", "reason": DINGTALK_TAG_REASON}],
            candidate_entries=[{"product_id": "dingtalk-tag", "state": "consumed", "reason": DINGTALK_TAG_REASON}],
            base_gray=["ec", "service-window"],
            stable_gray=["ec", "service-window"],
            candidate_gray=["dingtalk-tag", "ec", "service-window"],
            base_raw=self._default_raw(),
            stable_raw=self._default_raw(),
            candidate_raw=self._default_raw(),
            base_list=self._public_list(),
            stable_list=self._public_list(),
            candidate_list=self._gray_tag_list(),
        )
        plan_proc = subprocess.run(
            [
                sys.executable,
                "-I",
                str(SCRIPT_PATH),
                "plan",
                "--approved",
                approved,
                "--manifest",
                manifest,
                "--base-gray-products",
                base_gray,
                "--stable-gray-products",
                stable_gray,
                "--candidate-gray-products",
                cand_gray,
                "--base-raw",
                base_raw,
                "--stable-raw",
                stable_raw,
                "--candidate-raw",
                cand_raw,
                "--base-list",
                base_list,
                "--stable-list",
                stable_list,
                "--candidate-list",
                cand_list,
            ],
            capture_output=True,
            text=True,
            check=False,
        )
        self.assertEqual(plan_proc.returncode, 0, plan_proc.stderr)
        self.assertEqual(
            json.loads(plan_proc.stdout),
            {
                "base_products": [],
                "stable_products": [],
                "candidate_products": ["dingtalk-tag"],
                "all_products": ["dingtalk-tag"],
                "exclude_base_products": ["ec", "service-window"],
                "exclude_stable_products": ["ec", "service-window"],
                "exclude_candidate_products": ["ec", "service-window"],
            },
        )

        enrolled_list = write_json(self.tmp / "cli-enrolled-list.json", self._public_list())
        verify_proc = subprocess.run(
            [
                sys.executable,
                "-I",
                str(SCRIPT_PATH),
                "verify-enrolled",
                "--anonymous-list",
                cand_list,
                "--enrolled-list",
                enrolled_list,
                "--anonymous-raw",
                cand_raw,
                "--enrolled-raw",
                cand_raw,
                "--products",
                "dingtalk-tag",
            ],
            capture_output=True,
            text=True,
            check=False,
        )
        self.assertEqual(verify_proc.returncode, 0, verify_proc.stderr)

        effective_out = self.tmp / "cli-effective.json"
        exclude_proc = subprocess.run(
            [
                sys.executable,
                "-I",
                str(SCRIPT_PATH),
                "exclude-gray",
                "--raw",
                cand_raw,
                "--products",
                "ec,service-window",
                "--output",
                str(effective_out),
            ],
            capture_output=True,
            text=True,
            check=False,
        )
        self.assertEqual(exclude_proc.returncode, 0, exclude_proc.stderr)
        effective_doc = json.loads(effective_out.read_text(encoding="utf-8"))
        self.assertEqual([item["id"] for item in effective_doc["products"]], ["calendar", "dingtalk-tag"])


if __name__ == "__main__":
    unittest.main(verbosity=2)
