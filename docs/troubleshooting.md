# Troubleshooting

## `a2h: command not found`

The binary is not on your shell's `PATH`, or you built from source and are trying to invoke `a2h` instead of `./a2h`.

```bash
which a2h
echo "$PATH"
```

For a release install on macOS/zsh:

```bash
echo 'export PATH="$HOME/bin:$PATH"' >> ~/.zshrc
source ~/.zshrc
```

For a source build in the repository directory, use:

```bash
./a2h version
```

## The host is missing or not signed in

Agent2Host does not install or authenticate the host. Confirm its executable works first:

```bash
claude --version
kiro-cli --version
codex --version
agy --version
grok --version
```

Run only the command for the host you chose. Complete its own sign-in flow, then return to `a2h check`.

## Grok Build CLI does not start

Check `a2h help` for the `grok` host id and `command -v grok` for the executable. If the id is absent, your Agent2Host binary predates Grok support. Use a build that lists this host. If Grok needs a login, open `grok` in your usual terminal and sign in there. Use `a2h run … --host grok` in an interactive terminal. Agent2Host asks for project trust separately from the warning prompt. Pressing Enter at the trust prompt cancels the run.

For a configuration conflict, review the file named by `check` or choose a different work root. A read-only project must be outside `/tmp`, `/var/tmp`, and the system temporary directory. For a sandbox error, check the [Linux prerequisites](getting-started/install.md#linux). See [Grok Build CLI](reference/hosts-and-limits.md#grok-build-cli) for folder trust and permission limits.

## Grok suggests a resume command after exit

Agent2Host removes the temporary Grok home and local session data on exit. The suggested command cannot reopen that session. Use `a2h run` to start a fresh one.

## My `system.json` is rejected

`register` checks the folder against the published format. The first error is often a missing required field.

New systems must use `"schema_version": "agent2host/v1alpha2"` and include `work_root`, for example `"work_root": { "mode": "invocation" }`. Agent files stay on `agent2host/v1alpha1`.

A typical raw error looks like:

```text
jsonschema validation failed with 'urn:agent2host:schema:source:v1alpha2:system#'
- at '': missing property 'work_root'
```

That means `system.json` is missing `work_root`. Extra JSON keys are also rejected. Copy the minimum files in [Create your first Agent System](guides/write-your-first-system.md).

## `system-id/agent-id` is not found

The run name comes from JSON, not the source folder name. `check dev-studio --host claude-code` is incomplete; the name is `dev-studio/release-notes`. Inspect the registered snapshot:

```bash
a2h list
a2h inspect <system-id>/<agent-id>
```

If you registered into a separate home, include the same `--home` flag on these commands.

## Agent2Host refuses my data directory or project

If the error mentions an unexpected entry under `--home`, keep your files in place and choose a separate directory such as `--home ~/.a2h-trial`. Register the System there and use that same home for subsequent commands. The [CLI reference](reference/cli.md#global-options) lists the allowed entries.

If the error mentions a work root inside Agent2Host home, switch to a project outside that directory. For a fixed archive, check `work_root.path_from_home` in the System definition. A symbolic link into Agent2Host home also counts as an internal path.

## I changed my System, but the host still sees the old instructions

Registration stores a snapshot. Register the source folder again:

```bash
a2h register /absolute/path/to/your-agent-system
```

Then use `a2h inspect` to confirm the active revision.

## The host opened the wrong folder

First inspect the System's work-root mode:

```bash
a2h inspect <system-id>/<agent-id>
```

- `invocation` uses `--project` or the directory where you invoke `a2h`.
- `fixed` uses `path_from_home` under the current user's home directory. `--project` cannot override it.

Read [Choose a work root](guides/work-roots.md) for the full model.

## A fixed work root was not created

`check` deliberately never creates it. `run` creates a missing fixed root only after the host is allowed to start and you accept any warning prompt. A refusal or a declined warning leaves no new directory.

## `check` warns or refuses

Check the project path and read the stated limits. Repeat the same `check` command with `--verbose` for details. The [JSON report](reference/cli.md#check) can show `allowed_with_warnings` even when a terminal run needs no extra confirmation. For example, the host may ask for approval more often than the Agent requires.

A JSON result of `allowed` can still require a decision about session risks. Read stderr to see the reason. If approval settings changed while you were deciding, run `check` again and review the current settings before starting.

A refusal means the selected host cannot satisfy a required condition for this Agent. `check` and `run` print the reason, such as required output validation, a name conflict, or a sandbox the host cannot guarantee.

Try a different supported host only if that is appropriate for the Agent, or adjust the Agent System's declared requirement deliberately. Do not remove a boundary merely to make a warning disappear.

See [Supported hosts and limitations](reference/hosts-and-limits.md).

## `session conflict`

Something in your project or host settings has the same name as part of the Agent, and the host could use it instead. The message names the file or server. Rename or move it, or use another project folder.

## `rename it, or use another Host`

The host does not accept the name of a Skill or a tool, or has something of its own with that name. The message says which one. Rename it in the Agent System, and in the program of the tool server if it is a tool. See [Names that a host does not accept](reference/hosts-and-limits.md#names-that-a-host-does-not-accept).

## `Claude Code could not list its plugins`

Before a session, Agent2Host asks Claude Code which plugins it would load, because a plugin can approve what the Agent may not do. Run `claude plugin list` in the same folder to see the reason. A slow or offline machine can also cause it; try again.

## Claude Code asks about a directory I do not know

`~/.a2h/runs/<run-id>/workspace` is Agent2Host's temporary folder for this session. It holds the Agent's instructions and Skills and is removed when the session ends. Choose *Yes, add it* to go on; *No, exit* ends the session. The question comes back in every session.

## My Codex hooks do not run

Codex keeps session hooks off until you trust them. Open `/hooks` in the session and trust them before you send your first message. A new session needs this again.

## `git push` over SSH fails in a Codex session

Codex sessions cannot read `~/.ssh`. Push from your own terminal.

## A run left temporary files behind

The next `a2h run` or `a2h clean` attempts to recover recognized workspaces under the same Agent2Host home. If the Host process of an interrupted run is still alive, its files stay until it ends. Recovery leaves unrecognized directories in place, even when their names look like run IDs.

Start safely:

```bash
a2h clean --dry-run
```

Run `a2h clean` to recover the listed workspaces and remove expired records. If recovery reports a workspace set aside in quarantine, preview `a2h clean --quarantine --dry-run` before using `a2h clean --quarantine`. Check the [cleanup scopes](reference/cli.md#clean-local-leftovers) before removing saved host state.

## I used `\~/.a2h-trial` and now there is a folder named `~`

The backslash prevented your shell from expanding `~`. Use either of these forms next time:

```bash
a2h --home ~/.a2h-trial list
a2h --home "$HOME/.a2h-trial" list
```
