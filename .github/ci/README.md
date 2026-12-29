# Alpha release checks

Push the commit to `main` before tagging it. For the shortest release run, wait
for [test.yml](../workflows/test.yml) to pass, then tag that exact commit.
Branch pushes, pull requests and non-release tags still run the full suite.

[release.yml](../workflows/release.yml) handles `v0.1.0-alpha.<number>` tags.
Its read-only verification job looks up the latest `main` push for the tag's
commit in this repository.

| Main test result | Release behavior |
| --- | --- |
| Passed | Check the jobs, runner labels and individual steps before reusing the result. |
| Queued or running | Wait up to 40 minutes, then stop if still pending. |
| No matching run after 60 seconds | Call the complete test workflow once, including native macOS tests. |
| Failed, cancelled, incomplete, or unavailable due to an API error | Stop before packaging. |

The release job alone has write access. It checks the tag and checkout against
the tested commit immediately before creating the GitHub release.

If a Mac runner times out, rerun the failed main checks, wait for them to pass,
then retry the release workflow. For a tag-only run, rerun the failed tests in
the release workflow. No new tag is needed.

Keep `REQUIRED` and the expected runner labels in [release_gate.py](release_gate.py)
in sync with the job names, matrix and step names in `test.yml`. Run the offline
decision tests from the repository root with
`python3 -B -m unittest discover -s .github/ci -v`.
