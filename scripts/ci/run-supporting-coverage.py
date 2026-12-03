#!/usr/bin/env python3
# Copyright 2026 Alibaba Group
# Licensed under the Apache License, Version 2.0 (the "License");

"""Run the shortcut diff profile from the same revision as the coverage gate."""

from concurrent.futures import ThreadPoolExecutor
import os
from pathlib import Path
import subprocess
from tempfile import TemporaryDirectory

FULL_SCOPE = ["./internal/app", "./internal/helpers", "./internal/shortcut/..."]
CI = Path(__file__).resolve().parent
APP = "./internal/app"
SUPPORTING = "^(TestAllShortcuts|TestCrossPlatformCoverage)"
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
        return [], [], "", False

    module, = output("go", "list", "-m", "-f", "{{.Path}}").splitlines()
    # Only consumers of instrumented packages can contribute to this profile.
    owners = {f"{module}/{directory}" for directory in changed}
    # Ask Go for transitive dependencies of only the candidate test targets.
    # Group ordinary packages, external/internal test variants and test mains
    # by source directory. Go decorates rewritten imports as 'pkg [pkg.test]'.
    rows = output("go", "list", "-test", "-f", '{{.Dir}}{{"\\t"}}{{join .Deps "\\t"}}', *FULL_SCOPE)
    targets = set()
    cross_package = False
    for row in rows.splitlines():
        directory, dependencies = row.split("\t", 1)
        relative = Path(directory).relative_to(Path.cwd()).as_posix()
        if not in_scope(relative):
            continue
        package = f"{module}/{relative}"
        imported = owners.intersection(dep.partition(" ")[0] for dep in dependencies.split("\t"))
        if package in owners or imported:
            targets.add(relative)
        # Two changed packages can still contribute to each other's diff.
        if imported - {package}:
            cross_package = True
    if not changed.issubset(targets):
        raise ValueError("changed cross-scope packages missing from candidate dependency graph")
    cover = sorted("./" + path for path in changed)
    return cover, sorted("./" + path for path in targets), module, cross_package


def run_tests(cover, targets, profile, pattern=SUPPORTING):
    subprocess.run([
        "go", "test", "-count=1", "-run", pattern, "-coverpkg=" + ",".join(cover),
        "-coverprofile=" + str(profile), "-covermode=atomic", *targets,
    ], check=True)


def covered_by_fast_targets(cover, module):
    args = ["go", "run", str(CI.parent / "policy/coverage-gate/main.go"), "--changed-only", "--scope-buildable",
            "--base-ref", os.environ["COVERAGE_BASE_REF"], "--module", module,
            "--diff-profile", str(PROFILE)]
    for package in cover:
        args.extend(["--changed-package", package])
    try:
        return subprocess.run(args).returncode == 0
    except OSError as error:
        print(f"Could not check supporting profile: {error}", flush=True)
        return False


def add_app_coverage(cover):
    # Discover actual names so schema tests and new prefix matches are included
    # exactly once, with the same partition ownership as the full app suite.
    rows = subprocess.check_output(
        [CI / "run-app-race-tests.sh", "list-supporting", APP],
        env={**os.environ, "DWS_APP_TEST_ROOT": str(Path.cwd())}, text=True)
    partitions = {}
    for row in rows.splitlines():
        partition, test = row.split()
        partitions.setdefault(partition, []).append(test)
    if not partitions:
        return
    with TemporaryDirectory(dir=PROFILE.parent) as scratch:
        def run_partition(item):
            name, tests = item
            profile = Path(scratch) / (name + ".txt")
            run_tests(cover, [APP], profile, "^(" + "|".join(tests) + ")$")
            return profile

        with ThreadPoolExecutor(max_workers=2) as pool:
            profiles = list(pool.map(run_partition, partitions.items()))
        merged = Path(scratch) / "merged.txt"
        subprocess.run([CI / "merge-coverage-profiles.sh", merged, PROFILE, *profiles], check=True)
        merged.replace(PROFILE)


def report(message):
    print(message, flush=True)
    if os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a", encoding="utf-8") as summary:
            print(message, file=summary)


def main():
    try:
        cover, targets, module, cross_package = plan()
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        report(f"Could not resolve supporting coverage plan: {error}. Running full scope.")
        run_tests(FULL_SCOPE, FULL_SCOPE, PROFILE)
        return
    if not cross_package:
        report("Shortcut coverage skipped: no cross-package consumer of changed production code.")
        PROFILE.write_text("mode: atomic\n", encoding="ascii")
        return

    fast_targets = [package for package in targets if package != APP]
    report(f"Shortcut coverage: {len(cover)} instrumented packages, {len(fast_targets)} fast targets.")
    run_tests(cover, fast_targets, PROFILE)
    if APP in targets and not covered_by_fast_targets(cover, module):
        report("Collecting partitioned app coverage for the remaining changed statements.")
        add_app_coverage(cover)


if __name__ == "__main__":
    main()
