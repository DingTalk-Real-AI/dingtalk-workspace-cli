#!/usr/bin/env python3
"""Report whether an exact main-cache producer finished during the PR's wait."""

import json
import os
import subprocess
import sys
import time


def rows(api, path, key):
    for page in api(path):
        yield from page[key]


def wait_for_cache(sha, api, now, sleep, deadline):
    # Dispatch runs execute at the default branch tip, which may differ from
    # the repair/promotion target. Their concurrency groups carry the target.
    workflows = {
        f"ci-ci-push-{sha}": ("ci.yml", {"push"}, {"Coverage", "Coverage (main metadata cache)"}),
        f"coverage-baseline-repair-{sha}": (
            "coverage-baseline-repair.yml", {"repository_dispatch", "workflow_dispatch", "schedule"}, {"repair"},
        ),
        f"coverage-baseline-promotion-{sha}": ("coverage-baseline-promotion.yml", {"repository_dispatch"}, {"promote"}),
    }
    pending = {}
    for group in rows(api, "concurrency_groups?per_page=100", "concurrency_groups"):
        name = group["group_name"]
        if name.lower() not in workflows:
            continue
        workflow, events, writers = workflows[name.lower()]
        for member in rows(api, f"concurrency_groups/{name}?per_page=100", "group_members"):
            run_id = int(member["run_id"])
            run, = api(f"runs/{run_id}")
            if (run["path"] == f".github/workflows/{workflow}" and run["event"] in events
                    and run["head_branch"] == "main" and run["status"] in {"queued", "in_progress"}
                    and (run["event"] == "repository_dispatch" or run["head_sha"] == sha)):
                pending[run_id] = writers

    if not pending:
        print("No active baseline producer for this SHA.", file=sys.stderr)
        return False
    print(f"Waiting for baseline producer runs {sorted(pending)}.", file=sys.stderr)
    while pending and now() < deadline:
        for run_id, writers in list(pending.items()):
            run, = api(f"runs/{run_id}")
            jobs = [job for job in rows(api, f"runs/{run_id}/jobs?per_page=100", "jobs")
                    if job["name"] in writers]
            if any(job["status"] == "completed" and job["conclusion"] == "success" for job in jobs):
                print(f"Cache writer succeeded in run {run_id}; retrying exact restore.", file=sys.stderr)
                return True
            # A cancelled run may never have scheduled its writer.
            terminal = {job["name"] for job in jobs if job["status"] == "completed"}
            if terminal == writers or run["status"] == "completed":
                del pending[run_id]
        if pending:
            sleep(max(0, min(20, deadline - now())))
    print("Wait budget exhausted." if pending else "No remaining cache writer.", file=sys.stderr)
    return False


def main():
    deadline = time.monotonic() + 360

    def api(path):
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise TimeoutError("wait budget exhausted")
        result = subprocess.run(
            ["gh", "api", "--paginate", "--slurp", "-H", "X-GitHub-Api-Version: 2026-03-10",
             f"repos/{os.environ['GITHUB_REPOSITORY']}/actions/{path}"],
            capture_output=True, text=True, check=True, timeout=min(10, remaining),
        )
        return json.loads(result.stdout)

    retry = False
    try:
        retry = wait_for_cache(os.environ["COVERAGE_BASE_REF"], api, time.monotonic, time.sleep, deadline)
    except (OSError, subprocess.SubprocessError, ValueError, KeyError, TypeError, IndexError) as error:
        print(f"Baseline producer lookup unavailable ({type(error).__name__}); using cold shards.", file=sys.stderr)
    print("retry=true" if retry else "retry=false")


if __name__ == "__main__":
    main()
