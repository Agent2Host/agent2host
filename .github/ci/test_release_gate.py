"""Exercise the release decision offline. No tokens, sleeps or live API calls."""

import contextlib
import io
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import release_gate as gate


REPO = "example/agent2host"
SHA = "a" * 40


def run(number=1, **updates):
    return {
        "id": 100 + number, "run_number": number, "run_attempt": 1,
        "repository": {"full_name": REPO}, "head_repository": {"full_name": REPO},
        "path": ".github/workflows/test.yml", "event": "push", "head_branch": "main",
        "head_sha": SHA, "status": "completed", "conclusion": "success", **updates,
    }


def jobs(number=1):
    return [{
        "run_id": 100 + number, "head_sha": SHA, "name": name,
        "status": "completed", "conclusion": "success",
        "labels": ["macos-latest" if name == "macos-build" else "ubuntu-latest"],
        "steps": [{"name": step, "status": "completed", "conclusion": "success"}
                  for step in sorted(steps)],
    } for name, steps in gate.REQUIRED.items()]


def page(key, rows):
    return json.dumps({key: rows, "total_count": len(rows)})


def runs(*items):
    return page("workflow_runs", items)


class GateTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.output = Path(tmp.name) / "output"
        self.now = 0
        stack = contextlib.ExitStack()
        self.addCleanup(stack.close)
        stack.enter_context(contextlib.redirect_stdout(io.StringIO()))
        stack.enter_context(patch.dict(os.environ, {
            "GITHUB_REPOSITORY": REPO, "GITHUB_SHA": SHA,
            "GITHUB_REF": "refs/tags/v0.1.0-alpha.8", "GITHUB_OUTPUT": str(self.output),
        }, clear=True))
        stack.enter_context(patch.object(gate.time, "sleep", self.advance))
        stack.enter_context(patch.object(gate.time, "monotonic", lambda: self.now))
        self.gh = stack.enter_context(patch.object(gate.subprocess, "check_output"))

    def advance(self, seconds):
        self.now += seconds

    def assert_blocked(self, *responses):
        self.gh.side_effect = responses
        with self.assertRaises(gate.Blocked):
            gate.main()
        self.assertFalse(self.output.exists())

    def test_wait_then_reuse_only_main_push_for_same_sha(self):
        self.gh.side_effect = [
            runs(), runs(run(status="queued", conclusion=None)),
            runs(run(status="in_progress", conclusion=None)), runs(run()),
            page("jobs", jobs()), runs(run()),
        ]
        gate.main()
        self.assertEqual(self.output.read_text(), "mode=reuse\n")
        self.assertEqual(self.now, 3 * gate.POLL_SECONDS)
        for i, call in enumerate(self.gh.call_args_list):
            endpoint = ("runs/101/jobs?filter=latest&per_page=100" if i == 4 else
                        f"workflows/test.yml/runs?event=push&branch=main&head_sha={SHA}&per_page=100")
            self.assertEqual(call.args[0], ["gh", "api", f"repos/{REPO}/actions/{endpoint}"])

    def test_tag_only_uses_full_suite_after_grace(self):
        self.gh.return_value = runs()
        gate.main()
        self.assertEqual(self.now, gate.DISCOVERY_SECONDS)
        self.assertEqual(self.output.read_text(), "mode=test\n")

    def test_pending_timeout_never_falls_back(self):
        with patch.object(gate, "WAIT_SECONDS", gate.DISCOVERY_SECONDS * 2):
            self.gh.return_value = runs(run(status="waiting", conclusion=None))
            with self.assertRaises(gate.Blocked):
                gate.main()
        self.assertFalse(self.output.exists())

    def test_wrong_source(self):
        for key, value in [
            ("event", "pull_request"), ("event", "workflow_dispatch"), ("head_branch", "other"),
            ("head_sha", "b" * 40), ("path", ".github/workflows/release.yml"),
            ("repository", {"full_name": "other/repo"}), ("head_repository", {"full_name": "fork/repo"}),
        ]:
            with self.subTest(key=key, value=value):
                self.assert_blocked(runs(run(**{key: value})))

    def test_never_reuse_older_green_run(self):
        for result in ("failure", "cancelled", "skipped", "timed_out", "neutral", None):
            with self.subTest(result=result):
                self.assert_blocked(runs(run(2, conclusion=result), run()))
        pending = runs(run(), run(2, status="queued", conclusion=None))
        self.assert_blocked(pending, runs())
        self.assert_blocked(pending, runs(run()))
        self.assert_blocked(pending, runs(run(2, id=333)))
        self.assert_blocked(runs(run(run_attempt=2, status="pending", conclusion=None)), runs(run()))
        self.assert_blocked(runs(run()), page("jobs", jobs()), runs(run(run_attempt=2)))

    def test_jobs_must_be_complete_and_successful(self):
        passed = runs(run())
        for i, job in enumerate(jobs()):
            with self.subTest(job=job["name"]):
                self.assert_blocked(passed, page("jobs", jobs()[:i] + jobs()[i + 1:]))
                for key, value in (("run_id", 222), ("head_sha", "b" * 40), ("status", "queued"),
                                   ("labels", ["self-hosted"]),
                                   ("conclusion", "skipped"), ("conclusion", "failure")):
                    changed = jobs()
                    changed[i][key] = value
                    self.assert_blocked(passed, page("jobs", changed))
                for step in range(len(job["steps"])):
                    changed = jobs()
                    changed[i]["steps"][step]["conclusion"] = "skipped"
                    self.assert_blocked(passed, page("jobs", changed))
        self.assert_blocked(passed, page("jobs", jobs() + jobs()[:1]))
        changed = jobs()
        next(j for j in changed if j["name"] == "macos-build")["labels"] = ["ubuntu-latest"]
        self.assert_blocked(passed, page("jobs", changed))

    def test_missing_or_incomplete_response_is_not_a_cache_miss(self):
        self.assert_blocked('{"total_count": 1, "workflow_runs": []}')
        self.assert_blocked('{"total_count": false, "workflow_runs": []}')
        self.assert_blocked(runs(run()), '{"total_count": 7, "jobs": []}')
        for field in ("id", "run_number", "run_attempt"):
            self.assert_blocked(runs(run(**{field: None})))
        for payload, error in (("bad json", ValueError), ("{}", KeyError)):
            self.gh.side_effect = [payload]
            with self.assertRaises(error):
                gate.main()
            self.assertFalse(self.output.exists())
        for error in (subprocess.CalledProcessError(1, "gh"), subprocess.TimeoutExpired("gh", 30)):
            self.gh.side_effect = error
            with self.assertRaises(type(error)):
                gate.main()
            self.assertFalse(self.output.exists())

    def test_invalid_ref_never_queries_or_publishes(self):
        for ref in ("refs/heads/main", "refs/tags/v0.1.0-alpha.", "refs/tags/v0.1.0-alpha.7-test"):
            os.environ["GITHUB_REF"] = ref
            self.assert_blocked()
        self.gh.assert_not_called()

    def test_missing_commit_never_queries_or_publishes(self):
        os.environ["GITHUB_SHA"] = ""
        self.assert_blocked()
        self.gh.assert_not_called()
