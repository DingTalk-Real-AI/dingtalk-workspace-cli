#!/usr/bin/env python3
# Copyright 2026 Alibaba Group
# Licensed under the Apache License, Version 2.0 (the "License");

"""Run the shortcut diff profile from the same revision as the coverage gate."""

import os
from pathlib import Path
import subprocess

FULL_SCOPE = ["./internal/app", "./internal/helpers", "./internal/shortcut/..."]
PROFILE = Path("coverage-shortcut.txt")


def output(*args):
    return subprocess.check_output(args, text=True)


def in_scope(directory):
    return (
        directory in {"internal/app", "internal/helpers", "internal/shortcut"}
        or directory.startswith("internal/shortcut/")
    )


def plan():
    base = os.environ.get("COVERAGE_BASE_REF", "")
    head = os.environ.get("COVERAGE_HEAD_REF", "")
    if not base or not head or head != output("git", "rev-parse", "HEAD").strip():
        raise ValueError("coverage refs are unavailable or HEAD differs from checkout")
    base = output("git", "rev-parse", "--verify", "--end-of-options", f"{base}^{{commit}}").strip()
    subprocess.run(["git", "diff", "--quiet", "HEAD", "--"], check=True)
    # Include both sides of moves. A deleted package that cannot be mapped on
    # the candidate must fall back rather than masquerade as an unrelated diff.
    paths = subprocess.check_output([
        "git", "diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", base, head, "--",
    ])
    changed = set()
    for path in os.fsdecode(paths).split("\0"):
        directory, _, filename = path.rpartition("/")
        if filename.endswith(".go") and not filename.endswith("_test.go") and in_scope(directory):
            changed.add(directory)
    if not changed:
        return [], []

    module, = output("go", "list", "-m", "-f", "{{.Path}}").splitlines()
    owners = set(output("./scripts/ci/changed-test-packages.sh", "changed", base, head).splitlines())
    owners.update(f"{module}/{directory}" for directory in changed)
    # Ask Go for transitive dependencies of only the candidate test targets.
    # Group ordinary packages, external/internal test variants and test mains
    # by source directory. Go decorates rewritten imports as 'pkg [pkg.test]'.
    rows = output("go", "list", "-test", "-f", '{{.Dir}}{{"\\t"}}{{join .Deps "\\t"}}', *FULL_SCOPE)
    targets = set()
    for row in rows.splitlines():
        directory, dependencies = row.split("\t", 1)
        relative = Path(directory).relative_to(Path.cwd()).as_posix()
        if in_scope(relative) and (
            f"{module}/{relative}" in owners
            or any(dep.partition(" ")[0] in owners for dep in dependencies.split("\t"))
        ):
            targets.add(relative)
    if not changed.issubset(targets):
        raise ValueError("changed cross-scope packages missing from candidate dependency graph")
    return sorted("./" + path for path in changed), sorted("./" + path for path in targets)


def main():
    try:
        cover, targets = plan()
        message = (f"Shortcut coverage: {len(cover)} instrumented packages, {len(targets)} test targets."
                   if cover else "Shortcut coverage skipped: no cross-scope production Go changes.")
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        cover = targets = FULL_SCOPE
        print(f"Could not resolve supporting coverage plan: {error}", flush=True)
        message = "Shortcut coverage: falling back to full instrumentation and all test targets."
    print(message, flush=True)
    if os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a", encoding="utf-8") as summary:
            print(message, file=summary)
    if not cover:
        PROFILE.write_text("mode: atomic\n", encoding="ascii")
        return
    # Test failures must propagate, even when the plan used the fallback.
    subprocess.run([
        "go", "test", "-count=1", "-run", "^(TestAllShortcuts|TestCrossPlatformCoverage)",
        "-coverpkg=" + ",".join(cover), "-coverprofile=" + str(PROFILE), "-covermode=atomic", *targets,
    ], check=True)


if __name__ == "__main__":
    main()
