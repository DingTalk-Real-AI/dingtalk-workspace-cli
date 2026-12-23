"""Exercise the byte limits without editing the production Skill tree."""

import sys
import tempfile
import unittest
from pathlib import Path

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parents[2] / "scripts/policy"))
import skill_context_budget as budget


class SkillContextBudgetTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.multi = Path(temp.name)
        self.limits = {
            self.multi / f"dingtalk-{name}/SKILL.md": limit
            for name, limit in budget.ROOT_MAX_BYTES.items()
        }
        self.limits[self.multi / budget.RUNTIME_CONTRACT] = budget.RUNTIME_MAX_BYTES
        for path, limit in self.limits.items():
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(b"x" * limit)

    def test_each_limit_accepts_exact_bytes_and_rejects_one_more(self):
        self.assertEqual(budget.check_budgets(self.multi), 16)
        for path, limit in self.limits.items():
            with self.subTest(path=path):
                # The number of characters is below the limit, but the byte count is not.
                path.write_bytes(b"x" * (limit - 2) + "字".encode())
                with self.assertRaisesRegex(ValueError, "skill context budget exceeded") as caught:
                    budget.check_budgets(self.multi)
                self.assertIn(str(path), str(caught.exception))
                path.write_bytes(b"x" * limit)

    def test_existing_caps(self):
        for name, limit in {"chat": 9500, "aisearch": 9000, "doc": 12000, "event": 10000}.items():
            self.assertEqual(budget.ROOT_MAX_BYTES[name], limit)
        self.assertEqual(budget.RUNTIME_MAX_BYTES, 3000)

    def test_new_root_needs_a_budget(self):
        extra = self.multi / "dingtalk-new/SKILL.md"
        extra.parent.mkdir()
        extra.touch()
        with self.assertRaisesRegex(ValueError, "missing skill context budget"):
            budget.check_budgets(self.multi)

    def test_missing_root_fails(self):
        (self.multi / "dingtalk-chat" / "SKILL.md").unlink()
        with self.assertRaises(FileNotFoundError):
            budget.check_budgets(self.multi)


if __name__ == "__main__":
    unittest.main()
