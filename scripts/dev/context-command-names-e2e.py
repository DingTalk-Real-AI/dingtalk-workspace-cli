#!/usr/bin/env python3
# Copyright 2026 Alibaba Group
# Licensed under the Apache License, Version 2.0 (the "License");

"""Check EC Help, Schema, dry-run, local memory linking and SPEC using a built dws binary."""

import argparse
import hashlib
import json
import os
import shlex
import subprocess
import tempfile
from pathlib import Path


def require(condition, message):
    if not condition:
        raise AssertionError(message)


def check(binary, directory):
    config = directory / "config"
    proxy = "http://127.0.0.1:1"
    # Inherit no profile, credentials, or remote endpoint overrides.
    env = {
        "PATH": os.defpath,
        "DWS_CONFIG_DIR": str(config),
        "DWS_SCHEMA_CACHE_DIR": str(directory / "schema"),
        "DWS_NO_UPDATE_CHECK": "1",
        "DO_NOT_TRACK": "1",
        "GOMEMLIMIT": "256MiB",
        "HTTP_PROXY": proxy,
        "HTTPS_PROXY": proxy,
        "ALL_PROXY": proxy,
    }
    if "SystemRoot" in os.environ:
        env["SystemRoot"] = os.environ["SystemRoot"]

    def run(*args, exit_code=0):
        result = subprocess.run(
            [str(binary), *args], cwd=directory, env=env, stdin=subprocess.DEVNULL,
            capture_output=True, text=True, encoding="utf-8", timeout=60,
        )
        require(result.returncode == exit_code, (
            f"{shlex.join(args)}: expected exit {exit_code}, got {result.returncode}\n"
            f"{result.stdout}\n{result.stderr}"
        ))
        return result.stdout

    def request(*args, exit_code=0):
        return json.loads(run(*args, "--format", "json", exit_code=exit_code))

    (directory / "sources.json").write_text(
        '[{"sourceType":"DOCUMENT","platform":"DINGTALK","sourceIds":["fixture-doc"]}]', encoding="utf-8",
    )
    (directory / "recommendations.json").write_text("[]", encoding="utf-8")
    body = directory / "article.md"
    body.write_text("# Synthetic fixture\n", encoding="utf-8")
    scope = "--context-set set-a"
    page = f"{scope} --page-id page-a"
    fixture = Path(__file__).resolve().parents[2] / "internal/app/testdata/context_command_names.json"
    cases = json.loads(fixture.read_text(encoding="utf-8"))

    # Verify the public inventory as a set so an extra/omitted path fails too.
    catalog = request("schema", "ec", "--compact")["product"]
    expected = {"ec " + case["primary"] for case in cases if not case.get("hidden")}
    actual = {tool["cli_path"] for tool in catalog["tools"] if tool["cli_path"].startswith("ec ")}
    require(actual == expected, f"EC Schema inventory drift: missing={expected - actual}, extra={actual - expected}")

    for case in cases:
        primary, removed, arguments = case["primary"], case.get("removed", []), case["arguments"]
        canonical = f"ec {primary}"
        if not case.get("hidden"):
            schema = request("schema", "--cli-path", canonical)
            require(schema["cli_path"] == canonical and not schema.get("is_alias") and not schema.get("aliases"),
                    f"wrong primary Schema: {canonical}")
        args = ["ec", *primary.split()]
        help_text = run(*args, "--help")
        require("Usage:" in help_text and f"ec {primary} [flags]" in help_text, f"expected leaf help for {canonical}")
        if arguments is not None:
            result = request(*args, *arguments, "--dry-run")
            require(result["ok"] and result["outcome"] == "success" and result.get("dry_run") is True,
                    f"expected non-executing preview for {canonical}: {result}")
        for path in removed:
            old_path = f"ec {path}"
            run(*old_path.split(), *(arguments or []), "--dry-run", "--format", "json", exit_code=3)
            run("schema", "--cli-path", old_path, "--format", "json", exit_code=3)
        print(f"PASS {canonical} ({len(removed)} former paths rejected)", flush=True)

    schema = request("schema", "ec.ask")
    require(schema["cli_path"] == "ec search" and not schema.get("is_alias"), "stable ec.ask identity lost the primary Schema")
    rejection = request("ec", "rm", *scope.split(), exit_code=3)
    require(rejection["error"]["subtype"] == "confirmation_required", "confirmation lost for ec rm")
    local = request("ec", "source", "validate", "--sources-file", "sources.json", "--local-only")
    require(local["data"] == {"availabilityChecked": False, "count": 1, "validationLevel": "LOCAL_ONLY"},
            "local source validation changed")
    missing = request("ec", "wiki", "task", "status", *page.split(), "--dry-run", exit_code=3)
    require(missing["error"]["subtype"] == "missing_required_flags" and "--task-id" in missing["error"]["message"],
            "wiki task status accepted a missing task ID")
    task_flags = [*page.split(), "--task-id", "task-a", "--dry-run"]
    task = request("ec", "wiki", "task", "status", *task_flags)
    require(task["data"] == request("ec", "read", *task_flags)["data"], "Wiki task payload differs for ec read")

    context_home = config / "context"
    memory_command = ("ec", "memory", "link")
    for cli_flag, mode in (("--check", "check"), ("--dry-run", "dry_run")):
        preview = request(*memory_command, cli_flag)["data"]
        require(preview["mode"] == mode and not preview["localMemoryReady"] and not context_home.exists(),
                f"init {cli_flag} modified configuration")
    initialized = request(*memory_command)["data"]
    require(initialized["localMemoryReady"] and initialized["hostMemoryStatus"] == "agent_action_required", "init receipt")
    readme = context_home / "README.md"
    memory = context_home / "MEMORY.md"
    for path, key in ((readme, "readmePath"), (memory, "memoryPath")):
        require(Path(initialized[key]).resolve() == path.resolve(), f"init returned wrong {key}")
        content = path.read_text(encoding="utf-8")
        require("dws ec spec ls" in content and "dws ec spec read" in content, f"missing SPEC routing in {path.name}")
    example = memory.read_bytes() + b"\nsynthetic preference\n"
    memory.write_bytes(example)
    readme.unlink()
    request(*memory_command)
    require(readme.is_file() and memory.read_bytes() == example, "init did not repair missing files or preserve existing memory")
    require(request(*memory_command, "--check")["data"]["localMemoryReady"], "memory readiness did not persist")

    expected_scenarios = {
        "create-enterprise-space": 4,
        "create-team-space": 4,
        "create-personal-space": 4,
        "knowledge-retrieval": 3,
        "summarize-public-url": 4,
    }
    page = request("ec", "spec", "ls", "--page-size", "1")
    first_cursor = page["meta"]["pagination"]["next_token"]
    seen = set()
    for index in range(len(expected_scenarios)):
        item, = page["data"]["items"]
        scenario_id = item["id"]
        require(scenario_id in expected_scenarios and scenario_id not in seen, f"SPEC inventory: {scenario_id}")
        seen.add(scenario_id)
        # Follow the command emitted by the directory instead of rebuilding it.
        detail = json.loads(run(*shlex.split(item["readCommand"])[1:]))["data"]
        digest = hashlib.sha256(detail["specMarkdown"].encode("utf-8")).hexdigest()
        require(digest == item["specSha256"] == detail["specSha256"] and
                len(detail["workflow"]) == expected_scenarios[scenario_id], f"incomplete SPEC: {scenario_id}")
        for step in detail["workflow"]:
            for command in step["commands"]:
                command_args = shlex.split(command)[1:]
                if "--help" not in command_args and "-h" not in command_args:
                    command_args.append("--help")
                require("Usage:" in run(*command_args), f"unusable SPEC command: {command}")
        pagination = page["meta"]["pagination"]
        last_page = index == len(expected_scenarios) - 1
        require(pagination["endpoint_exhausted"] == last_page, "unexpected SPEC pagination")
        if not last_page:
            page = request("ec", "spec", "ls", "--page-size", "1", "--cursor", pagination["next_token"])
    bad_cursor = request("ec", "spec", "ls", "--page-size", "2", "--cursor", first_cursor, exit_code=3)
    require("dws ec spec ls --format json" in bad_cursor["error"]["actions"], "invalid cursor recovery drift")
    print("PASS memory link/check/repair, five SPECs with pagination and help, destructive confirmation", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", type=Path, default=Path("./dws"))
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="dws-ec-e2e-") as temporary:
        check(args.binary.resolve(strict=True), Path(temporary))
