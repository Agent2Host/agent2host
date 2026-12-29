# CLI reference

Run `a2h help` for the command overview, or `a2h <command> --help` for one command. These are the user-facing commands in the current alpha.

```text
a2h [--home <directory>] [--json] <command> ...
```

## Global options

| Option | Meaning |
| --- | --- |
| `--home <directory>` | Use a different local Agent Space instead of `~/.a2h`. |
| `A2H_HOME` | Environment-variable alternative to `--home`. |
| `--json` | Print machine-readable output where that command supports it. |

Use `--verbose` on `check` or `run` for technical details in the terminal. `--json` and `--verbose` cannot be combined.

Use the same `--home` value consistently for `register`, `list`, `check`, and `run`. A separately chosen home is a separate local registry.

`--home` takes precedence over `A2H_HOME`. Agent2Host uses the chosen directory directly, so `--home ~/.a2h-trial` puts the registry under `~/.a2h-trial/space/`. The directory may be new, empty, or an existing Agent2Host home. Its only permitted top-level entries are the directories `space/`, `runs/`, `records/`, `quarantine/`, `auth-profiles/`, legacy `host-auth/`, and a regular macOS `.DS_Store` file. Symbolic links in place of these entries are refused.

If the directory contains anything else, choose an empty directory or a dedicated subdirectory such as `<directory>/.a2h`. Agent2Host stops before changing the directory. For both `check` and `run`, the [work root](../guides/work-roots.md) must be outside the resolved Agent2Host home. Neither restriction has an override.

An empty value for `--home`, `--host`, or `--project`, for example from an unset variable in a script, is a usage error. An empty `A2H_HOME` counts as not set.

## Register

```bash
a2h register <system-source-directory>
```

Validates the System and records a pinned snapshot. Run it again after changing any referenced source file.

Registration warnings appear on stderr. With `--json`, the result also includes a `warnings` array with an `id` and `detail` for each warning. A [Skill frontmatter warning](source-format.md#skill-frontmatter) tells you which fields the session copy will replace or discard. It does not block registration or require `--accept-warnings`.

## List and inspect

```bash
a2h list
a2h inspect <system-id>/<agent-id>
```

`list` shows registered Systems. `inspect` shows the selected Agent in the active snapshot, including its System version, revision, work-root mode, and attached skills.

## Check

```bash
a2h check <system-id>/<agent-id> \
  --host <claude-code|kiro|codex|antigravity-cli|grok> \
  [--project <existing-directory>] \
  [--require-strict-read] \
  [--verbose]
```

Shows the project path, whether the Agent can start, and any limits to review. Agent2Host may run host inspection commands and validate temporary configuration files. It leaves no running session. A refusal prints the reason on stderr.

For scripts, `a2h --json check` writes the compatibility report to stdout. Session notices go to stderr. A different way of loading the role can produce `allowed_with_warnings` even when the terminal skips that question. An `allowed` report can still need confirmation for this session. Check the exit code of `run`.

`--project` is valid only when the System uses current-project work-root mode. `--require-strict-read` asks Agent2Host to refuse unless it can make the stronger filesystem-read promise; see [Supported hosts and limitations](hosts-and-limits.md).

## Run

```bash
a2h run <system-id>/<agent-id> \
  --host <claude-code|kiro|codex|antigravity-cli|grok> \
  [--project <existing-directory>] \
  [--require-strict-read] \
  [--verbose] \
  [--accept-warnings] \
  [--trust-grok-project]
```

Prepares the native host for one Agent and starts it in the resolved work root.

- `--project` applies only to current-project mode.
- `run` exits with code `1` when a name conflict could cause the host to load a resource from outside the session. This applies to Agent names on Kiro, Skill names on Claude Code, Kiro, or Grok Build CLI, and MCP server names on Codex. `check` reports the same conflict.
- `--require-strict-read` refuses launch unless the stronger read-boundary requirement holds.
- `--verbose` shows technical details at startup and the outcome when the session ends.
- `--accept-warnings` accepts compatibility warnings and session limits for this run. It cannot override a refusal, grant project trust, or approve the host's tool calls.
- `--trust-grok-project` applies only to `run --host grok`. It grants [Grok folder trust](hosts-and-limits.md#grok-build-cli) for this session. Without it, Agent2Host shows the scope and asks a separate question, even with `--accept-warnings`. Press Enter to cancel. Trust can cover the whole Git repository, including the main checkout of a linked worktree. Grok requires an interactive terminal even with both flags.

Agent2Host groups session limits into one question. It asks before starting if Kiro commands can cross file boundaries without asking, tools may share credentials, a hook can answer approval requests, or project or system rules may let Codex run commands outside its sandbox. Your personal Codex rules alone get a reminder without an extra question. A change to the reviewed approval settings during startup stops the launch.

**Upgrading from alpha.6** — Some scripts that started without confirmation now exit with code `1` even when the compatibility report says `allowed`. Run `check` and read the session limits on stderr. Add `--accept-warnings` to `run` only if you accept those limits.

The following rules apply to session limits and `allowed_with_warnings` reports.

| Mode | What to expect |
| --- | --- |
| Interactive terminal | Review the limits and confirm before starting. On a tested version, a different way of loading the role or extra command approvals alone need no extra question. |
| Interactive terminal with `--json` | Confirm the limits or pass `--accept-warnings`, including for those two differences. |
| Non-interactive run, with or without `--json` | Pass `--accept-warnings` or the command exits with code `1`. The host may still require a terminal. |

The current alpha does **not** forward arbitrary native-host arguments. Do not append `-- <host arguments>`; the command rejects them intentionally.

## Remove a System

```bash
a2h remove <system-id>
```

Removes the registered snapshot and cleans up recognized records and inactive run directories associated with that System. The original Agent System folder, user files in a work root, and saved host sign-in state stay in place.

## Clean local leftovers

```bash
a2h clean [--runtime] [--quarantine] [--host-state --host <id>] [--dry-run]
```

Use `a2h clean` to handle leftover local run material after an interrupted or incomplete cleanup. Start with `--dry-run` to see paths before deletion.

| Scope | What it removes |
| --- | --- |
| `--runtime` (default) | Recoverable leftovers from inactive runs and expired run records. Registered Systems, quarantine, and saved host state stay in place. |
| `--quarantine` | Recognized inactive run directories previously set aside after a recovery failure. |
| `--host-state --host <id>` | Agent2Host's saved sign-in profile for that host. Other profiles and the host's own login stay in place. |

The next `run` and `clean --runtime` both recover interrupted sessions. Recovery checks for a real directory under `runs/` with a 16-digit hexadecimal ID and a recognized run marker, lock pair, or legacy directory structure. It can recover a crash even if no run record was written. It leaves live sessions, sessions still starting, and unrecognized directories alone. If recovery cannot safely clear secrets and remove an inactive workspace, it sets the workspace aside in `quarantine/` and reports it.

Runtime cleanup keeps up to the 1,000 newest records from the last 30 days. Only regular `records/<run-id>.json` files with matching IDs and valid Agent2Host run data count. Ordinary JSON files, malformed records, and symbolic links are skipped.

## Version

```bash
a2h version
```

Prints the CLI version, commit, and build time. Release binaries report their release version; local source builds report `0.0.0-dev`.

## Exit status

For scripts, the stable broad outcomes are:

| Code | Meaning |
| --- | --- |
| `0` | Completed successfully. |
| `1` | The launch was refused or warnings were not accepted. |
| `2` | Command syntax or option usage was invalid. |
| `3` | A required local condition was missing or invalid. |
| `4` | The host process started but exited unsuccessfully. |
| `70` | Agent2Host itself encountered an internal failure. |
