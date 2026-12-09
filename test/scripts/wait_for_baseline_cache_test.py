"""Offline Actions API and clock fixtures for the baseline probe."""

import io
import os
from pathlib import Path
import runpy
import subprocess
import unittest
from contextlib import redirect_stderr, redirect_stdout
from unittest.mock import patch

SCRIPT = Path(__file__).resolve().parents[2] / "scripts/ci/wait-for-baseline-cache.py"
probe = runpy.run_path(str(SCRIPT))
SHA = "a" * 40
OTHER = "b" * 40


class WaitTest(unittest.TestCase):
    def setUp(self):
        self.seconds = 0
        self.sleeps = []
        self.group = f"ci-CI-push-{SHA}"
        self.run = dict(path=".github/workflows/ci.yml", event="push", head_sha=SHA,
                        head_branch="main", status="in_progress")
        self.jobs = [{"name": "Coverage", "status": "queued", "conclusion": None}]

    def sleep(self, delay):
        self.seconds += delay
        self.sleeps.append(delay)

    def api(self, path):
        if path == "concurrency_groups?per_page=100":
            return [{"concurrency_groups": [{"group_name": self.group}]}]
        if path == f"concurrency_groups/{self.group}?per_page=100":
            return [{"group_members": [{"run_id": 123}]}]
        if path == "runs/123":
            return [self.run]
        if path == "runs/123/jobs?per_page=100":
            return [{"jobs": []}, {"jobs": self.jobs}]
        self.fail(f"unexpected API request {path}")

    def wait(self, api=None):
        return probe["wait_for_cache"](SHA, api or self.api, lambda: self.seconds, self.sleep, 360)

    def test_no_producer(self):
        self.assertFalse(self.wait(lambda _: [{"concurrency_groups": []}]))
        self.assertEqual(self.sleeps, [])

    def test_writer_succeeds_while_run_is_active(self):
        def api(path):
            if self.seconds == 20:
                self.jobs = [dict(name="Coverage (main metadata cache)", status="completed", conclusion="success")]
            return self.api(path)
        self.assertTrue(self.wait(api))
        self.assertEqual(self.sleeps, [20])

    def test_dispatch_uses_payload_target_group(self):
        for workflow, writer in [("repair", "repair"), ("promotion", "promote")]:
            with self.subTest(workflow=workflow):
                self.run.update(path=f".github/workflows/coverage-baseline-{workflow}.yml",
                                head_sha=OTHER, event="repository_dispatch")
                self.jobs = [dict(name=writer, status="completed", conclusion="success")]
                self.group = f"coverage-baseline-{workflow}-{SHA}"
                self.assertTrue(self.wait())
                self.group = f"coverage-baseline-{workflow}-{OTHER}"
                self.assertFalse(self.wait())
        self.assertEqual(self.sleeps, [])

    def test_dispatcher_and_unrelated_push_do_not_wait(self):
        self.run["head_sha"] = OTHER
        self.assertFalse(self.wait())
        self.group = f"coverage-baseline-repair-{SHA}"
        self.run.update(path=".github/workflows/coverage-baseline-repair.yml", event="workflow_run")
        self.assertFalse(self.wait())
        self.assertEqual(self.sleeps, [])

    def test_writers_fail(self):
        self.jobs = [dict(name="Coverage", status="completed", conclusion="failure"),
                     dict(name="Coverage (main metadata cache)", status="completed", conclusion="skipped")]
        self.assertFalse(self.wait())
        self.assertEqual(self.sleeps, [])

    def test_run_cancelled_before_writer_exists(self):
        states = iter(["queued", "completed"])
        self.jobs = []
        def api(path):
            if path == "runs/123":
                self.run["status"] = next(states)
            return self.api(path)
        self.assertFalse(self.wait(api))
        self.assertEqual(self.sleeps, [])

    def test_api_denied_falls_back_without_sleep(self):
        output = io.StringIO()
        with patch.dict(os.environ, COVERAGE_BASE_REF=SHA, GITHUB_REPOSITORY="owner/repo"), \
             patch("subprocess.run", side_effect=subprocess.CalledProcessError(1, "gh")), \
             patch("time.sleep") as sleep, redirect_stdout(output), redirect_stderr(io.StringIO()):
            probe["main"]()
        self.assertEqual(output.getvalue(), "retry=false\n")
        sleep.assert_not_called()

    def test_deadline_includes_query_time(self):
        def api(path):
            if path == "runs/123/jobs?per_page=100":
                self.seconds += 1
            return self.api(path)
        self.assertFalse(self.wait(api))
        self.assertEqual(self.seconds, 360)
        self.assertEqual(self.sleeps[:-1], [20] * 17)
        self.assertEqual(self.sleeps[-1], 2)


if __name__ == "__main__":
    unittest.main()
