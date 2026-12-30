#!/usr/bin/env python3
"""Behavior checks for the AITable import scripts."""

from __future__ import annotations

import importlib.util
import json
import os
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock


ROOT = Path(__file__).resolve().parents[2]
MULTI_SCRIPT = (
    ROOT
    / "skills"
    / "multi"
    / "dingtalk-aitable"
    / "scripts"
    / "aitable_import_via_task.py"
)
SPEC = importlib.util.spec_from_file_location("aitable_import_via_task", MULTI_SCRIPT)
assert SPEC is not None and SPEC.loader is not None
MODULE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MODULE)


class AITableImportViaTaskTest(unittest.TestCase):
    def test_initial_import_delegates_to_canonical_shortcut(self) -> None:
        args = MODULE.build_parser().parse_args(
            [
                "base12345",
                "records.xlsx",
                "--table-id",
                "table12345",
                "--header-row",
                "2",
                "--field-mapping",
                '{"目标":"源列"}',
                "--timeout",
                "15",
                "--confirmed",
            ]
        )
        command = MODULE.build_dws_command(args)
        self.assertEqual(["dws", "aitable", "+import-file"], command[:3])
        self.assertIn("--base-id", command)
        self.assertIn("--file", command)
        self.assertIn("--yes", command)
        self.assertNotIn("+import-upload", command)
        self.assertNotIn("+import-data", command)

    def test_resume_delegates_with_same_import_id_only(self) -> None:
        args = MODULE.build_parser().parse_args(
            ["legacyBase", "--resume-import-id", "import123", "--confirmed"]
        )
        command = MODULE.build_dws_command(args)
        self.assertEqual(1, command.count("+import-file"))
        self.assertEqual("import123", command[command.index("--resume-import-id") + 1])
        self.assertNotIn("--base-id", command)
        self.assertNotIn("--file", command)

    def test_resume_rejects_initial_import_options(self) -> None:
        cases = [
            ["legacyBase", "records.csv"],
            ["legacyBase", "--table-id", "table123"],
            ["legacyBase", "--header-row", "2"],
            ["legacyBase", "--src-sheet-name", "Sheet1"],
            ["legacyBase", "--field-mapping", '{"目标":"源列"}'],
        ]
        for extra in cases:
            with self.subTest(extra=extra):
                args = MODULE.build_parser().parse_args(
                    extra + ["--resume-import-id", "import123", "--confirmed"]
                )
                with self.assertRaisesRegex(ValueError, "续等模式只允许"):
                    MODULE.build_dws_command(args)

    def test_confirmation_and_initial_file_are_required(self) -> None:
        missing_confirmation = MODULE.build_parser().parse_args(
            ["base12345", "records.csv"]
        )
        with self.assertRaisesRegex(ValueError, "--confirmed"):
            MODULE.build_dws_command(missing_confirmation)

        missing_file = MODULE.build_parser().parse_args(
            ["base12345", "--confirmed"]
        )
        with self.assertRaisesRegex(ValueError, "文件路径"):
            MODULE.build_dws_command(missing_file)

    def test_main_replaces_process_without_parsing_dws_output(self) -> None:
        argv = [str(MULTI_SCRIPT), "base12345", "records.csv", "--confirmed"]
        with mock.patch.object(sys, "argv", argv), mock.patch.object(
            MODULE.os, "execvp"
        ) as execvp:
            MODULE.main()
        command = execvp.call_args.args[1]
        self.assertEqual(command[0], execvp.call_args.args[0])
        self.assertEqual(["dws", "aitable", "+import-file"], command[:3])


class AITableImportRecordsTest(unittest.TestCase):
    def setUp(self):
        spec = importlib.util.spec_from_file_location(
            "import_records", MULTI_SCRIPT.with_name("import_records.py")
        )
        self.script = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.script)
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        workspace = mock.patch.dict(os.environ, OPENCLAW_WORKSPACE=tmp.name)
        workspace.start()
        self.addCleanup(workspace.stop)
        self.script.run_dws = mock.Mock(return_value={"success": True})

    def sent_records(self):
        self.script.run_dws.assert_called_once()
        args = self.script.run_dws.call_args.args[0]
        return json.loads(args[args.index("--records") + 1])

    def test_json_preserves_cell_values_in_both_input_shapes(self):
        cells = {"code": "000123", "label": "false", "text": "  A  ",
                 "number": 42, "checked": False, "empty": "", "missing": None}
        path = self.root / "records.json"
        path.write_text(json.dumps([{"cells": cells}, cells]), encoding="utf-8")
        self.assertTrue(self.script.import_from_json("base", "table", str(path)))
        self.assertEqual(self.sent_records(), [{"cells": cells}, {"cells": cells}])

    def test_json_rejects_empty_record_before_sending_any_batch(self):
        path = self.root / "records.json"
        path.write_text('[{"code":"000123"},{"cells":{}}]', encoding="utf-8")
        self.assertFalse(self.script.import_from_json("base", "table", str(path), 1))
        self.script.run_dws.assert_not_called()

    def test_csv_still_infers_numbers_and_booleans(self):
        path = self.root / "records.csv"
        path.write_text("code,label,text,empty\n000123,false,  A  ,\n", encoding="utf-8")
        self.assertTrue(self.script.import_from_csv("base", "table", str(path)))
        self.assertEqual(self.sent_records(), [{"cells": {"code": 123, "label": False, "text": "A"}}])


if __name__ == "__main__":
    unittest.main()
