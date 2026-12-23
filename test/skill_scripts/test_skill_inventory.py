"""Keep packaged Python files and their declared purposes in sync."""

import csv
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
INVENTORY = ROOT / "scripts/policy/skill-python-entries.csv"
PURPOSES = {"remote_read", "write", "export_task", "local_tool", "shared_module"}
STATUSES = {"pending_migration", "compatibility", "extension_candidate", "retained"}


def check_inventory(files, rows):
    packaged = set(files)
    for path in sorted(packaged):
        name = Path(path).name
        if name.startswith("test_") or name.endswith("_test.py"):
            raise ValueError(f"test in production Skill tree: {path}")

    registered = set()
    for path, product, purpose, status in rows:
        if path in registered:
            raise ValueError(f"duplicate entry: {path}")
        if not product or not path.startswith(f"skills/multi/dingtalk-{product}/"):
            raise ValueError(f"wrong product: {path} ({product})")
        if purpose not in PURPOSES or status not in STATUSES:
            raise ValueError(f"invalid purpose or status: {path} ({purpose}, {status})")
        registered.add(path)

    if packaged != registered:
        raise ValueError(
            f"unregistered: {sorted(packaged - registered)}, "
            f"missing files: {sorted(registered - packaged)}"
        )


class SkillInventoryTest(unittest.TestCase):
    def test_packaged_files_match_inventory(self):
        files = (path.relative_to(ROOT).as_posix()
                 for path in (ROOT / "skills/multi").rglob("*.py") if path.is_file())
        with INVENTORY.open(encoding="utf-8", newline="") as stream:
            rows = csv.reader(stream)
            self.assertEqual(next(rows), ["path", "product", "purpose", "status"])
            check_inventory(files, rows)

    def test_registration_cannot_whitelist_tests(self):
        for name in ("test_new.py", "new_test.py"):
            with self.subTest(name=name), self.assertRaisesRegex(ValueError, "test in production"):
                path = f"skills/multi/dingtalk-misc/nested/{name}"
                check_inventory([path], [(path, "misc", "local_tool", "retained")])

    def test_rejects_drift_in_both_directions_and_duplicates(self):
        path = "skills/multi/dingtalk-misc/scripts/example.py"
        row = (path, "misc", "remote_read", "retained")
        with self.assertRaisesRegex(ValueError, "unregistered: .*example.py"):
            check_inventory([path], [])
        with self.assertRaisesRegex(ValueError, "missing files: .*example.py"):
            check_inventory([], [row])
        with self.assertRaisesRegex(ValueError, "duplicate entry"):
            check_inventory([path], [row, row])

    def test_rejects_inconsistent_metadata(self):
        path = "skills/multi/dingtalk-misc/scripts/example.py"
        for product, purpose, status in (
            ("todo", "remote_read", "retained"),
            ("misc", "", "retained"),
            ("misc", "remote_read", "unknown"),
        ):
            with self.subTest(row=(product, purpose, status)), self.assertRaises(ValueError):
                check_inventory([path], [(path, product, purpose, status)])


if __name__ == "__main__":
    unittest.main()
