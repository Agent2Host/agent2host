"""Reuse a successful push to main for the tag's commit, or request a full test run."""

import json
import os
import re
import subprocess
import sys
import time

POLL_SECONDS = 20
DISCOVERY_SECONDS = 60  # A branch push and its tag may arrive together.
WAIT_SECONDS = 40 * 60
WORKFLOW_PATH = ".github/workflows/test.yml"

# A green workflow alone can include skipped jobs or steps. Check the actual work.
REQUIRED = {
    "test": {
        "Release gate tests", "Source schema fixtures", "Compatibility report fixtures",
        "Official systems hygiene", "Go format", "Go vet", "Go tests", "Go race",
    },
    "macos-build": {"Native build", "Go tests", "Print version"},
    **{f"compile ({system}, {arch})": {"Cross-compile"}
       for system in ("linux", "darwin") for arch in ("amd64", "arm64")},
}


class Blocked(Exception):
    """The release cannot use this evidence."""


def api(path, key):
    raw = subprocess.check_output(["gh", "api", path], timeout=30)
    data = json.loads(raw)
    rows = data[key]
    # Refuse incomplete pages rather than overlooking a newer run or failed job.
    if (not isinstance(rows, list) or type(data["total_count"]) is not int
            or data["total_count"] != len(rows)):
        raise Blocked(f"Incomplete GitHub response for {key}.")
    return rows


def verify_jobs(jobs, run_id, sha):
    by_name = {job["name"]: job for job in jobs}
    if len(by_name) != len(jobs) or not REQUIRED.keys() <= by_name.keys():
        raise Blocked("Missing or duplicate test jobs. Check test.yml and rerun the full suite.")
    for job in jobs:
        if (job["run_id"] != run_id or job["head_sha"] != sha
                or job["status"] != "completed" or job["conclusion"] != "success"):
            raise Blocked("A job failed, was skipped, or belongs to another run.")
    for name, required in REQUIRED.items():
        runner = "macos-latest" if name == "macos-build" else "ubuntu-latest"
        if by_name[name]["labels"] != [runner]:
            raise Blocked(f"Expected {name} to run on {runner}.")
        steps = {s["name"] for s in by_name[name]["steps"]
                 if s["status"] == "completed" and s["conclusion"] == "success"}
        if not required <= steps:
            raise Blocked(f"Missing successful steps in {name}: {sorted(required - steps)}")


def latest_run(repo, sha):
    url = (f"repos/{repo}/actions/workflows/test.yml/runs"
           f"?event=push&branch=main&head_sha={sha}&per_page=100")
    runs = api(url, "workflow_runs")
    if not runs:
        return None
    for run in runs:
        if any(type(run[k]) is not int or run[k] <= 0 for k in ("id", "run_number", "run_attempt")):
            raise Blocked("Invalid main test run identity.")
    # Never filter by success. A newer failed or pending run supersedes an old green one.
    run = max(runs, key=lambda r: r["run_number"])
    if (run["repository"]["full_name"] != repo or run["head_repository"]["full_name"] != repo
            or run["path"] != WORKFLOW_PATH or run["event"] != "push"
            or run["head_branch"] != "main" or run["head_sha"] != sha):
        raise Blocked("The test run does not match this repository, main push and commit.")
    return run


def decide(repo, sha):
    start = time.monotonic()
    seen = None
    while time.monotonic() - start < WAIT_SECONDS:
        run = latest_run(repo, sha)
        if run is None:
            if seen is not None:
                raise Blocked("The main test run disappeared while waiting.")
            if time.monotonic() - start >= DISCOVERY_SECONDS:
                print("No main test run found. Run the complete suite for this tag.")
                return "test"
        else:
            run_id = run["id"]
            if seen and (run["run_number"] < seen["run_number"]
                         or (run["run_number"] == seen["run_number"] and run_id != seen["id"])
                         or (run_id == seen["id"] and run["run_attempt"] < seen["run_attempt"])):
                raise Blocked("GitHub returned stale or inconsistent test results.")
            if not seen or seen["id"] != run_id:
                server = os.environ.get("GITHUB_SERVER_URL", "https://github.com")
                print(f"Checking {server}/{repo}/actions/runs/{run_id} for {sha}", flush=True)
            seen = run
            if run["status"] == "completed":
                if run["conclusion"] != "success":
                    raise Blocked(f"Main run {run_id} did not pass. Fix or rerun it before retrying release.")
                url = f"repos/{repo}/actions/runs/{run_id}/jobs?filter=latest&per_page=100"
                verify_jobs(api(url, "jobs"), run_id, sha)
                # A rerun may have started while we were reading the jobs.
                current = latest_run(repo, sha)
                if not current or any(current[k] != run[k] for k in ("id", "run_attempt", "status", "conclusion")):
                    raise Blocked("Main tests changed during verification. Retry after they pass.")
                print(f"Reusing main run {run_id}, including native macOS tests.")
                return "reuse"
            if run["status"] not in {"queued", "in_progress", "pending", "requested", "waiting"}:
                raise Blocked("Unknown main test status.")
        time.sleep(POLL_SECONDS)
    raise Blocked("Main tests are still pending. Retry release once they pass.")


def main():
    if not re.fullmatch(r"refs/tags/v0\.1\.0-alpha\.[0-9]+", os.environ["GITHUB_REF"]):
        raise Blocked("Expected a numeric alpha release tag.")
    if not re.fullmatch(r"[0-9a-f]{40}", os.environ["GITHUB_SHA"]):
        raise Blocked("Expected a full commit SHA.")
    mode = decide(os.environ["GITHUB_REPOSITORY"], os.environ["GITHUB_SHA"])
    with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
        print(f"mode={mode}", file=output)


if __name__ == "__main__":
    try:
        main()
    except (Blocked, KeyError, TypeError, ValueError, OSError, subprocess.SubprocessError) as exc:
        sys.exit(f"Release blocked: {exc}")
