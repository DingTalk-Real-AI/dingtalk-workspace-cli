#!/usr/bin/env python3
"""Regression tests for OA preflight projection and native approval recipes."""

import importlib.util
import json
import re
import shlex
import subprocess
import sys
import unittest
from pathlib import Path


sys.dont_write_bytecode = True

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "skills" / "multi" / "dingtalk-misc" / "scripts" / "oa_create_preflight.py"
OA_ROOT = ROOT / "skills" / "multi" / "dingtalk-misc" / "references"
REPORT_REFERENCE = OA_ROOT / "report.md"


def load_script(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    if spec is None or spec.loader is None:
        raise RuntimeError(f"cannot load {path}")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


PREFLIGHT = load_script("oa_create_preflight", SCRIPT)


class OAFormProjectionTest(unittest.TestCase):
    def test_projects_items_without_exposing_raw_template_metadata(self):
        schema = {
            "title": "日常报销",
            "largeUnusedMetadata": "x" * 20_000,
            "items": [
                {
                    "children": [
                        {
                            "componentName": "TextField",
                            "props": {
                                "label": "系统金额",
                                "id": "hidden",
                                "hideInDesigner": True,
                            },
                        },
                        {
                            "componentName": "DDSelectField",
                            "props": {
                                "label": "费用类型",
                                "id": "type",
                                "required": True,
                                "options": [
                                    {"key": "one", "value": "交通费"},
                                    {"key": "two", "value": "住宿费"},
                                ],
                            },
                        },
                        {
                            "componentName": "TableField",
                            "props": {"label": "报销明细", "id": "table"},
                            "children": [
                                {
                                    "componentName": "MoneyField",
                                    "props": {"label": "金额", "required": True},
                                },
                                {
                                    "componentName": "CascadeField",
                                    "props": {"label": "费用类型", "required": True},
                                },
                                {
                                    "componentName": "TextNote",
                                    "props": {"label": "提示"},
                                },
                            ],
                        },
                        {
                            "componentName": "DDHolidayField",
                            "props": {"label": "请假时间", "required": True},
                        },
                    ]
                }
            ],
        }
        payload = {
            "success": True,
            "result": {"content": json.dumps(schema, ensure_ascii=False)},
        }

        projected = PREFLIGHT.project_form_schema(payload, "PROC-1")

        self.assertEqual("PROC-1", projected["processCode"])
        self.assertEqual(["费用类型", "报销明细", "请假时间"], [
            field["name"] for field in projected["fields"]
        ])
        self.assertEqual(["交通费", "住宿费"], projected["fields"][0]["options"])
        self.assertEqual("table_rows_json_string", projected["fields"][1]["valueKind"])
        self.assertEqual("金额", projected["fields"][1]["children"][0]["name"])
        self.assertEqual("decimal_string", projected["fields"][1]["children"][0]["valueKind"])
        self.assertEqual(
            ["CascadeField"],
            [blocker["componentName"] for blocker in projected["blockers"]],
        )
        holiday = projected["fields"][2]
        self.assertEqual("supported", holiday["support"])
        self.assertEqual("holiday_suite_request", holiday["valueKind"])
        self.assertTrue(projected["needsComponentReference"])
        encoded = json.dumps(projected, ensure_ascii=False)
        self.assertNotIn("largeUnusedMetadata", encoded)
        self.assertNotIn("系统金额", encoded)
        self.assertNotIn("提示", encoded)
        self.assertLess(len(encoded), 2_500)

    def test_attendance_suite_projection_keeps_required_request_fields(self):
        payload = {
            "success": True,
            "result": {
                "content": {
                    "items": [
                        {
                            "componentName": "DDHolidayField",
                            "props": {
                                "id": "holiday-1",
                                "label": ["开始时间", "结束时间"],
                                "required": True,
                                "attendTypeLabel": "请假类型",
                                "options": [
                                    {
                                        "name": "年假",
                                        "leaveCode": "leave-1",
                                        "unit": "day",
                                        "bizType": "annual_leave",
                                    }
                                ],
                            },
                        },
                        {
                            "componentName": "DDBizSuite",
                            "props": {
                                "id": "suite-1",
                                "bizType": "attendance.supply",
                            },
                            "children": [
                                {
                                    "componentName": "DDDateField",
                                    "props": {
                                        "id": "date-1",
                                        "label": "补卡时间",
                                        "required": True,
                                        "format": "yyyy-MM-dd HH:mm",
                                        "bizAlias": "userCheckTime",
                                    },
                                }
                            ],
                        },
                    ]
                }
            },
        }

        projected = PREFLIGHT.project_form_schema(payload)

        self.assertEqual([], projected["blockers"])
        holiday, supply = projected["fields"]
        self.assertEqual("leave-1", holiday["options"][0]["leaveCode"])
        self.assertEqual("请假类型", holiday["attendTypeLabel"])
        self.assertEqual("supply_suite_request", supply["valueKind"])
        self.assertEqual("补卡时间", supply["children"][0]["name"])
        self.assertEqual("userCheckTime", supply["children"][0]["bizAlias"])

    def _overtime_suite(self):
        def field(component, alias, label):
            return {
                "componentName": component,
                "props": {"id": alias + "-1", "bizAlias": alias, "label": label, "required": True},
            }

        suite = field("DDBizSuite", "overtime", "加班")
        suite["props"]["bizType"] = "attendance.batchovertime"
        detail = field("TableField", "everyDayDuration", "明细")
        detail["props"]["children"] = [
            field("DDDateField", "overtimeDate", "加班时间"),
            field("NumberField", "overtimeDuration", "加班时长"),
        ]
        suite["children"] = [
            field("InnerContactField", "partner", "加班人"),
            field("DDDateField", "startTime", "开始时间"),
            field("DDDateField", "finishTime", "结束时间"),
            field("NumberField", "duration", "总时长"),
            detail,
        ]
        return suite

    def _project_suite(self, suite):
        payload = {"success": True, "result": {"content": {"items": [suite]}}}
        return PREFLIGHT.project_form_schema(payload)

    def test_overtime_suite_keeps_nested_request_fields(self):
        suite = self._overtime_suite()
        projected = self._project_suite(suite)
        (overtime,) = projected["fields"]
        self.assertEqual("supported", overtime["support"])
        self.assertEqual("overtime_suite_request", overtime["valueKind"])
        self.assertEqual([], projected["blockers"])
        self.assertFalse(projected["needsComponentReference"])
        self.assertEqual(8, projected["fieldCount"])
        self.assertEqual("partner", overtime["children"][0]["bizAlias"])
        detail = overtime["children"][-1]
        self.assertEqual("everyDayDuration", detail["bizAlias"])
        self.assertEqual(
            ["overtimeDate", "overtimeDuration"],
            [child["bizAlias"] for child in detail["children"]],
        )

    def test_overtime_suite_honors_child_visibility_and_direct_table_children(self):
        suite = self._overtime_suite()
        suite["props"]["childFieldVisible"] = {"partner": False, "duration": "false"}
        detail = suite["children"][-1]
        detail["children"] = detail["props"].pop("children")
        projected = self._project_suite(suite)
        self.assertEqual([], projected["blockers"])
        self.assertEqual(
            ["startTime", "finishTime", "duration", "everyDayDuration"],
            [child["bizAlias"] for child in projected["fields"][0]["children"]],
        )

    def test_overtime_suite_rejects_legacy_or_incomplete_templates(self):
        for missing in ("everyDayDuration", "overtimeDuration", "startTime", "partner"):
            with self.subTest(missing=missing):
                suite = self._overtime_suite()
                fields = suite["children"]
                if missing == "overtimeDuration":
                    fields = fields[-1]["props"]["children"]
                fields[:] = [f for f in fields if f["props"]["bizAlias"] != missing]
                projected = self._project_suite(suite)
                self.assertEqual("unknown", projected["fields"][0]["support"])
                self.assertNotIn("valueKind", projected["fields"][0])
                self.assertEqual("加班", projected["blockers"][0]["name"])

    def test_overtime_required_labels_still_block(self):
        for nested in (False, True):
            with self.subTest(nested=nested):
                suite = self._overtime_suite()
                field = suite["children"][-1]["props"]["children"][0] if nested else suite
                del field["props"]["label"]
                projected = self._project_suite(suite)
                self.assertTrue(projected["needsComponentReference"])
                self.assertTrue(any(b.get("missingLabel") for b in projected["blockers"]))

    def test_overtime_request_needs_suite_and_nested_ids(self):
        for target in ("suite", "duration", "column"):
            with self.subTest(target=target):
                suite = self._overtime_suite()
                fields = suite["children"]
                item = {
                    "suite": suite,
                    "duration": fields[3],
                    "column": fields[-1]["props"]["children"][0],
                }[target]
                del item["props"]["id"]
                self.assertTrue(self._project_suite(suite)["blockers"])

    def test_overtime_requires_visible_correctly_typed_fields(self):
        suite = self._overtime_suite()
        suite["props"]["childFieldVisible"] = {"startTime": False}
        self.assertTrue(self._project_suite(suite)["blockers"])

        suite = self._overtime_suite()
        detail = suite["children"][-1]
        detail["children"] = []
        self.assertEqual([], self._project_suite(suite)["blockers"])
        detail["children"] = [detail["props"]["children"][0]]
        self.assertTrue(self._project_suite(suite)["blockers"])
        detail["componentName"] = "TextField"
        self.assertTrue(self._project_suite(suite)["blockers"])

    def test_overtime_compensation_needs_a_key_only_when_visible(self):
        suite = self._overtime_suite()
        props = {"bizAlias": "compensation", "label": "加班补偿"}
        suite["children"].append({"componentName": "DDSelectField", "props": props})
        self.assertTrue(self._project_suite(suite)["blockers"])
        props["hidden"] = True
        self.assertEqual([], self._project_suite(suite)["blockers"])
        props.update(hidden=False, id="compensation-1")
        self.assertEqual([], self._project_suite(suite)["blockers"])

    def test_overtime_unknown_required_detail_still_blocks(self):
        suite = self._overtime_suite()
        suite["children"][-1]["props"]["children"].append({
            "componentName": "UnknownField",
            "props": {"label": "额外明细", "required": True},
        })
        projected = self._project_suite(suite)
        self.assertEqual(["额外明细"], [b["name"] for b in projected["blockers"]])

    def test_unknown_optional_overtime_variant_still_blocks(self):
        suite = self._overtime_suite()
        suite["props"].update(bizType="attendance.batchovertime.other", required=False)
        projected = self._project_suite(suite)
        self.assertEqual("unknown", projected["fields"][0]["support"])
        self.assertEqual("DDBizSuite", projected["blockers"][0]["componentName"])

    def test_date_range_uses_first_label_and_preserves_labels(self):
        payload = {
            "success": True,
            "result": {
                "content": {
                    "items": [
                        {
                            "componentName": "DDDateRangeField",
                            "props": {
                                "label": ["开始时间", "结束时间"],
                                "format": "yyyy-MM-dd HH:mm",
                            },
                        }
                    ]
                }
            }
        }
        field = PREFLIGHT.project_form_schema(payload)["fields"][0]
        self.assertEqual("开始时间", field["name"])
        self.assertEqual(["开始时间", "结束时间"], field["labels"])
        self.assertEqual("date_range_json_array_string", field["valueKind"])

    def test_unknown_unlabelled_business_suite_is_a_blocker(self):
        payload = {
            "success": True,
            "result": {
                "content": {
                    "items": [
                        {
                            "componentName": "DDBizSuite",
                            "props": {
                                "id": "suite-1",
                                "bizType": "alitrip.business",
                                "required": False,
                            },
                            "children": [
                                {
                                    "componentName": "TextField",
                                    "props": {"label": "出发城市"},
                                }
                            ],
                        }
                    ]
                }
            }
        }

        projected = PREFLIGHT.project_form_schema(payload)

        self.assertEqual("alitrip.business", projected["fields"][0]["name"])
        self.assertEqual("unknown", projected["fields"][0]["support"])
        self.assertEqual(
            ["DDBizSuite"],
            [blocker["componentName"] for blocker in projected["blockers"]],
        )
        self.assertEqual([], projected["optionalUnavailable"])
        self.assertTrue(projected["needsComponentReference"])

    def test_required_unlabelled_controls_fail_closed(self):
        payload = {
            "success": True,
            "result": {
                "content": {
                    "items": [
                        {
                            "componentName": "TenantWidget",
                            "props": {"required": True},
                        },
                        {
                            "componentName": "SignatureField",
                            "props": {"id": "signature-1", "required": True},
                        },
                        {
                            "componentName": "TextField",
                            "props": {"id": "text-1", "required": True},
                        },
                        {
                            "componentName": "HiddenTenantWidget",
                            "props": {"id": "hidden-1", "required": True, "hidden": True},
                        },
                        {
                            "componentName": "CalculateField",
                            "props": {"id": "calculated-1", "required": True},
                        },
                    ]
                }
            }
        }

        projected = PREFLIGHT.project_form_schema(payload)

        self.assertEqual(
            ["TenantWidget", "signature-1", "text-1"],
            [field["name"] for field in projected["fields"]],
        )
        self.assertEqual(
            ["unknown", "client_only", "supported"],
            [field["support"] for field in projected["fields"]],
        )
        self.assertTrue(
            all(field["missingLabel"] for field in projected["fields"])
        )
        self.assertEqual(
            ["TenantWidget", "signature-1", "text-1"],
            [blocker["name"] for blocker in projected["blockers"]],
        )
        self.assertTrue(
            all(blocker["missingLabel"] for blocker in projected["blockers"])
        )
        self.assertTrue(projected["needsComponentReference"])

    def test_template_agnostic_vehicle_and_item_forms(self):
        templates = {
            "用车申请": [
                {
                    "componentName": "DDDateRangeField",
                    "props": {"label": ["用车日期", "返回日期"]},
                },
                {
                    "componentName": "TableField",
                    "props": {"label": "车辆明细"},
                    "children": [
                        {
                            "componentName": "NumberField",
                            "props": {"label": "数量（辆）"},
                        }
                    ],
                },
            ],
            "物品领用": [
                {
                    "componentName": "TextField",
                    "props": {"label": "物品用途"},
                },
                {
                    "componentName": "TableField",
                    "props": {"label": "物品明细"},
                    "children": [
                        {
                            "componentName": "TextField",
                            "props": {"label": "物品名称"},
                        },
                        {
                            "componentName": "NumberField",
                            "props": {"label": "数量"},
                        },
                    ],
                },
            ],
        }

        for title, items in templates.items():
            with self.subTest(title=title):
                payload = {
                    "success": True,
                    "result": {
                        "content": json.dumps({"title": title, "items": items})
                    }
                }
                projected = PREFLIGHT.project_form_schema(payload, "PROC-generic")
                self.assertEqual(title, projected["title"])
                self.assertEqual([], projected["blockers"])
                self.assertFalse(projected["needsComponentReference"])
                self.assertNotIn(title, SCRIPT.read_text(encoding="utf-8"))

    def test_contact_and_photo_value_kinds_match_wire_contract(self):
        """InnerContactField 单选也传单元素数组；DDPhotoField 接受 URL 或 mediaIdV2。"""
        payload = {
            "success": True,
            "result": {
                "content": {
                    "items": [
                        {
                            "componentName": "InnerContactField",
                            "props": {"id": "contact-1", "label": "联系人", "required": True},
                        },
                        {
                            "componentName": "DDPhotoField",
                            "props": {"id": "photo-1", "label": "证据图片", "required": True},
                        },
                    ]
                }
            },
        }

        projected = PREFLIGHT.project_form_schema(payload)

        self.assertEqual([], projected["blockers"])
        contact, photo = projected["fields"]
        self.assertEqual("supported", contact["support"])
        self.assertEqual("user_id_json_array", contact["valueKind"])
        self.assertEqual("supported", photo["support"])
        self.assertEqual("url_or_media_id_json_array_string", photo["valueKind"])

    def test_failed_schema_exits_nonzero_and_cannot_continue_to_create(self):
        payload = {
            "success": False,
            "errorMsg": "schema unavailable",
            "requestId": "schema-request-1",
            "result": {
                "processCode": "PROC-PARTIAL",
                "errorCode": "SCHEMA_READ_FAILED",
                "errorMessage": "模板读取失败",
                "content": {"title": "缓存模板", "items": []},
            },
        }

        completed = subprocess.run(
            [sys.executable, str(SCRIPT), "form-schema"],
            input=json.dumps(payload, ensure_ascii=False),
            capture_output=True,
            text=True,
            check=False,
        )
        projected = json.loads(completed.stdout)

        self.assertNotEqual(0, completed.returncode)
        self.assertFalse(projected["success"])
        self.assertEqual("form_schema_failed", projected["error"]["reason"])
        self.assertEqual(
            "模板读取失败",
            projected["error"]["server"]["result"]["errorMessage"],
        )
        self.assertEqual(
            "schema-request-1",
            projected["error"]["server"]["response"]["requestId"],
        )
        self.assertNotIn("fields", projected)
        self.assertNotIn("blockers", projected)


class OAForecastProjectionTest(unittest.TestCase):
    def test_projects_standard_target_select_roles_without_node_reference(self):
        payload = {
            "success": True,
            "result": {
                "forecastSuccess": True,
                "processCode": "PROC-1",
                "userId": "self-user",
                "staticWorkflow": True,
                "workflowActivityRuleVOs": [
                    {
                        "activityName": "审批人",
                        "activityType": "target_select",
                        "targetSelect": True,
                        "largeUnusedMetadata": "x" * 10_000,
                        "workflowActor": {
                            "actorKey": "manual-approver",
                            "actorType": "approver",
                            "required": True,
                            "allowedMulti": False,
                        },
                    },
                    {
                        "activityName": "抄送人",
                        "activityType": "target_select",
                        "targetSelect": True,
                        "workflowActor": {
                            "actorKey": "manual-notifier",
                            "actorType": "notifier",
                            "required": False,
                            "allowedMulti": True,
                        },
                    },
                ],
            },
        }

        projected = PREFLIGHT.project_forecast(payload)

        self.assertFalse(projected["needsNodeReference"])
        self.assertEqual(
            ["approver", "notifier"],
            [item["actorType"] for item in projected["targetSelections"]],
        )
        self.assertNotIn("largeUnusedMetadata", json.dumps(projected))

    def test_failed_forecast_exits_nonzero_and_cannot_continue_to_create(self):
        payload = {
            "success": True,
            "dingOpenErrcode": 0,
            "errorMsg": "ok",
            "requestId": "request-1",
            "result": {
                "forecastSuccess": False,
                "processCode": "PROC-FAILED",
                "errorCode": "FORM_VALUE_INVALID",
                "errorMessage": "金额字段不完整",
                "workflowActivityRuleVOs": [],
            },
        }

        completed = subprocess.run(
            [sys.executable, str(SCRIPT), "forecast"],
            input=json.dumps(payload, ensure_ascii=False),
            capture_output=True,
            text=True,
            check=False,
        )
        projected = json.loads(completed.stdout)

        self.assertNotEqual(0, completed.returncode)
        self.assertFalse(projected["success"])
        self.assertFalse(projected["forecastSuccess"])
        self.assertEqual("forecast_failed", projected["error"]["reason"])
        self.assertEqual(
            "金额字段不完整",
            projected["error"]["server"]["result"]["errorMessage"],
        )
        self.assertEqual(
            "request-1",
            projected["error"]["server"]["response"]["requestId"],
        )
        self.assertNotIn("nodes", projected)
        self.assertNotIn("targetSelections", projected)

    def test_preserves_error_envelope(self):
        payload = {"error": {"reason": "business_error", "message": "系统错误"}}
        self.assertIs(payload, PREFLIGHT.project_forecast(payload))
        self.assertIs(payload, PREFLIGHT.project_form_schema(payload))


class OAPendingReviewTest(unittest.TestCase):
    def setUp(self):
        text = (OA_ROOT / "oa.md").read_text(encoding="utf-8")
        self.recipe = text.split("### 待处理审批及完整上下文\n", 1)[1].split("\n### ", 1)[0]
        self.commands = [
            shlex.split(line) for line in self.recipe.splitlines() if line.startswith("dws ")
        ]

    def test_unwraps_detail_result(self):
        self.assertIn(
            ["dws", "oa", "approval", "detail", "--instance-id", "<processInstanceId>", "--format", "json"],
            self.commands,
        )
        # Exercise the field path taught by the recipe against a wrapped response.
        path = re.search(r"`([\w.]*formComponentValues)`", self.recipe)
        self.assertIsNotNone(path)
        value = {"result": {"formComponentValues": [{"name": "金额"}]}}
        for key in path.group(1).split("."):
            value = value[key]
        self.assertEqual([{"name": "金额"}], value)

    def test_native_list_pending_passes_query_and_paired_milliseconds(self):
        commands = [args for args in self.commands if args[:3] == ["dws", "oa", "+list-pending"]]
        self.assertEqual(1, len(commands))
        args = commands[0][3:]
        flags = dict(zip(args[::2], args[1::2]))
        self.assertEqual(len(args), 2 * len(flags))
        self.assertEqual("补卡", flags["--query"])
        self.assertEqual("json", flags["--format"])
        self.assertEqual(("1", "20"), (flags["--page"], flags["--limit"]))
        for flag in ("--start", "--end"):
            self.assertRegex(flags[flag], r"^[1-9]\d{12}$")
        self.assertEqual(
            7 * 24 * 60 * 60 * 1000, int(flags["--end"]) - int(flags["--start"]) + 1
        )


class OAReferenceContractTest(unittest.TestCase):
    def test_report_template_projection_matches_cli_envelope(self):
        text = REPORT_REFERENCE.read_text(encoding="utf-8")
        self.assertIn("[.items[] |", text)
        self.assertNotIn("[.result[] |", text)

    def test_create_examples_do_not_embed_confirmation_bypass(self):
        text = (OA_ROOT / "oa-create.md").read_text(encoding="utf-8")
        shell_fences = re.findall(r"```bash\n(.*?)```", text, flags=re.DOTALL)
        create_examples = [fence for fence in shell_fences if "create-instance" in fence]

        self.assertTrue(create_examples)
        for command in create_examples:
            self.assertNotIn("--yes", command)

    def test_create_confirmation_is_an_exact_two_phase_gate(self):
        text = (OA_ROOT / "oa-create.md").read_text(encoding="utf-8")
        for required in [
            "确认前禁止调用 `create-instance`",
            "存储示例和待确认调用都不得预置 `--yes`",
            "同一条精确调用中动态追加一个 `--yes` 并执行一次",
            "任一参数变化都回到确认前，不得沿用旧确认",
        ]:
            self.assertIn(required, text)

    def test_references_only_use_schema_visible_form_search(self):
        text = "\n".join(
            path.read_text(encoding="utf-8")
            for path in [
                OA_ROOT / "oa.md",
                OA_ROOT / "oa-create.md",
                OA_ROOT / "oa" / "oa-process-nodes.md",
            ]
        )
        for unsupported in [
            "dws oa approval search-forms",
            "dws oa approval append-task",
            "dws oa approval ding-info",
            "dws oa approval revert-activities",
            "dws oa approval revert-task",
            "directAppointedApprovers",
        ]:
            self.assertNotIn(unsupported, text)
        self.assertIn("dws oa +search-forms", text)

    def test_personal_overview_uses_real_page_flags_and_separate_calls(self):
        text = (OA_ROOT / "oa.md").read_text(encoding="utf-8")
        for source in ["list-submitted", "list-executed", "list-cc"]:
            self.assertIn(f"{source} --page 1 --limit 20", text)
        self.assertIn("不能用 `&&` 合成一次大输出", text)
        self.assertIn("`hasMore=true`", text)

    def test_approval_semantics_cannot_fall_back_to_report(self):
        skill = (OA_ROOT.parent / "SKILL.md").read_text(encoding="utf-8")
        report = (OA_ROOT / "report.md").read_text(encoding="utf-8")
        self.assertIn("本次任务不得执行 `dws report`", skill)
        self.assertIn("`--to-user-ids` 表示日志收件人", report)
        self.assertIn("OA 没有同名模板也不能用 Report 替代", report)

    def test_readback_evidence_boundaries_are_explicit(self):
        oa = (OA_ROOT / "oa.md").read_text(encoding="utf-8")
        create = (OA_ROOT / "oa-create.md").read_text(encoding="utf-8")
        attachments = (OA_ROOT / "oa-attachments.md").read_text(encoding="utf-8")
        self.assertIn("同一响应中的二元组", oa)
        self.assertIn("只有 `taskId` 也不能证明", oa)
        self.assertIn("请求 payload 不能替代回读", create)
        self.assertIn("附件未验证", attachments)


if __name__ == "__main__":
    unittest.main()
