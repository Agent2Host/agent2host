# Permissions and safety

Agent2Host lets an Agent System state what an Agent may do, when an authorized shell command must be confirmed, and whether a technical sandbox is mandatory. You write one portable declaration; the selected adapter translates it into that host's native controls.

The host keeps its own native tools. Agent2Host does not give the Agent a second, shorter tool list. The Agent declaration controls scope: which files may be read or written, whether network is allowed, when shell commands must be confirmed, and whether a sandbox is required.

## Three controls, three questions

Do not collapse these objects into one idea:

| Object | Question it answers | Example |
| --- | --- | --- |
| `permissions` | Is the action authorized, and where? | May this Agent write in the work root? |
| `approvals` | Must an already-authorized shell command pass a host confirmation first? | Ask before each shell command. |
| `sandbox` | Is a technical isolation mechanism required? | Refuse to run unless a read-only sandbox exists. |

Permission always comes first. A prompt cannot expand a denied permission. If writing outside the declared scope is not authorized, the correct result is denial—not a prompt that permanently grants broader access.

## Filesystem permissions

The current format has one portable scope: `working_directory`. It means the [resolved work root](work-roots.md) for this run, not the Agent System source folder and not Agent Space.

### Read and write the work root

```json
"permissions": {
  "filesystem": {
    "read": ["working_directory"],
    "write": ["working_directory"]
  },
  "network": { "default": "deny" }
}
```

This authorizes reading user data and changing files within the work root.

In the current format, `write` is one complete mutation permission. It includes:

- creating files and folders;
- modifying, appending to, or truncating files;
- renaming and moving files;
- changing file metadata;
- deleting files and folders.

For a rename or move, both the source and destination must be inside the authorized write scope. `write` does not grant read access outside the declared read scope.

!!! important "There is no portable edit-without-delete mode yet"
    Agent2Host currently cannot express “allow create and edit, but deny delete.” A native host may apply an extra restriction, but an Agent System cannot depend on that behavior across all hosts.

### Read only

```json
"permissions": {
  "filesystem": {
    "read": ["working_directory"],
    "write": []
  },
  "network": { "default": "deny" }
}
```

Use this for review, audit, or analysis that must not change user files.

### No user-file access

```json
"permissions": {
  "filesystem": {
    "read": [],
    "write": []
  },
  "network": { "default": "deny" }
}
```

This concerns user data. The host may still need to read its own executable, libraries, and runtime files in order to start.

The host's file-reading tools are off for such an Agent. On Claude Code, Kiro and Antigravity CLI, Agent2Host embeds the Agent's own Skill documents and readable UTF-8 Context text directly in the instructions. The [original text and literal path tokens](../concepts/lifecycle.md#what-reaches-the-host) survive this step. Each Skill uses its [catalog header](../reference/source-format.md#skill-frontmatter). On Codex the Agent can read its session copies with a shell command.

Only Kiro can give write access without read access. On Grok Build CLI, `check` and `run` refuse an empty `read` list because Grok can load project instructions independently of its file tools. On Claude Code, Codex, and Antigravity CLI, an empty read list also disables writing.

## Network permission

Network is an explicit allow-or-deny choice:

```json
"network": { "default": "allow" }
```

Use `allow` when the Agent's work requires web search, remote APIs, package registries, or a networked MCP server.

```json
"network": { "default": "deny" }
```

Use `deny` when network access is not part of the Agent's job. It also turns off the host's own web search. Denying network does not automatically mean every possible exit is proven blocked. If a host blocks some known web and shell paths but Agent2Host cannot verify complete coverage, `check` allows the launch with an explicit unverified warning and makes no network-isolation guarantee.

In our tests, `deny` stopped both `curl` and a Python program on Claude Code, Codex, and Antigravity CLI. On Kiro CLI 2.x it stopped `curl` only; the Python program still reached the network, so do not treat a Kiro session as offline. `allow` does not turn off a host's own sandbox: Claude Code asks before it contacts a new site and blocked a server on the same machine, and Antigravity CLI blocked shell network access completely.

On [Grok Build CLI](../reference/hosts-and-limits.md#grok-build-cli), `allow` can let Grok search the web without asking. The `deny` setting turns off web search and requests network restrictions for child processes. On macOS, those restrictions use proxy settings. Programs can ignore them, and local connections can still work. Grok documents stronger restrictions on Linux. Agent2Host has not verified them in a real Linux session.

## Read-only Agents and shell commands

An empty `filesystem.write` list or `sandbox.mode: "read_only"` stops the host's file-writing tools on every host. When the two disagree, the stricter one applies. An empty `filesystem.read` list stops the file-reading tools. Shell commands are a separate path:

| Host | Can a shell command change project files for a read-only Agent, or read them for an Agent without read access? |
| --- | --- |
| Claude Code | The sandbox blocks it. |
| Codex | The sandbox blocks it by default. A saved rule or trusted approval hook can let a command run outside the sandbox without asking you. |
| Antigravity CLI | No, while its terminal sandbox works. The sandbox blocked it in our tests with 1.6.3 on macOS. On a machine without that sandbox, each command asks first, and one that you approve is not limited. |
| Grok Build CLI | Agent2Host requests a sandbox that denies project writes. Agent2Host refuses read-only projects in writable temporary folders. An Agent with no read access cannot start. |
| Kiro CLI 2.x | Yes, once the command is allowed to run. Keep `shell_execute` at `on_boundary` so that the host asks first. |

On Kiro CLI 2.x a shell command can also write outside the project, including the session's own files such as hook scripts. With `shell_execute: "never"`, `check` shows the risk and `run` asks you to accept it before starting, even if the Agent allows network access. Agent2Host has not been tested in real sessions on Kiro CLI 3.x.

## Writing outside the project folder

`"write": ["working_directory"]` covers the project folder. When the Agent tries to write a file somewhere else, the hosts answer differently:

| Host | File-writing tools | Shell commands |
| --- | --- | --- |
| Claude Code | Refused from version 2.1.314 on. Older versions ask you first. | The sandbox blocks it, except in Claude Code's own temporary folder, `/tmp/claude-<user id>`. |
| Codex | Requests approval, or refuses when `shell_execute` is `never`. | A saved rule or trusted approval hook can let a command write outside the project without asking you. |
| Kiro CLI 2.x | Asks you first. | Not limited, once the command is allowed to run. |
| Antigravity CLI | Asks you first. | The terminal sandbox blocks it, except in the system's temporary folders, `~/.cache`, and `~/Library/Caches`. A command that asks to leave the sandbox needs your approval. |
| Grok Build CLI | Subject to the session sandbox and Grok's approval rules. | The profile permits writes to temporary directories and parts of the Grok session directory. A Git worktree can also need write access to the parent repository's Git data. |

The exceptions come from the hosts' own sandboxes (seen on macOS with Claude Code 2.1.358 and Antigravity CLI 1.6.4). They also apply to a read-only Agent.

Changes to a session's own files, such as hook scripts, can require host approval. On Codex and Claude Code, an approval hook can answer before you see the question. On Claude Code, an Agent without write access cannot create Git worktrees either, because a worktree is a new folder in the project.

## Shell approvals

`approvals.shell_execute` controls the minimum confirmation behavior for shell commands that are already within the Agent's permissions.

| Value | Meaning |
| --- | --- |
| `always` | Every authorized shell execution must pass an effective host confirmation. |
| `on_boundary` | Shell remains subject to the host's approval system; the host may keep a standing allow-list for ordinary in-scope commands. |
| `never` | The Agent System does not require a shell confirmation for authorized commands. |

Example:

```json
"approvals": { "shell_execute": "on_boundary" }
```

`always` is the strictest request. If a host cannot guarantee a separate confirmation before every shell execution, `check` refuses that host rather than weakening the request silently. Codex is such a host: it has no setting that asks before every command. On Claude Code, a `PermissionRequest` hook in your settings or the project can answer the question for you, so `check` refuses an `always` Agent while there is such a hook and names the file. A plugin with such a hook is turned off for the session. `never` removes the Agent2Host requirement; a host or organization policy may still ask more often.

When you tell Codex to allow similar commands in the future, it can save that choice in `~/.codex/rules/`. It still applies in Agent2Host. A matching command may change files outside the project without asking, even for a read-only Agent. Personal rules alone get a reminder. If the project or system supplies rules that could allow commands, review them before confirming. Agent2Host leaves the rules in place.

If a local approval hook is detected on Codex or Claude Code, review the warning before starting. Accepting this risk leaves the hook in place. If tool credentials could also be visible to other tools in this session, Agent2Host explains both risks together. See [host settings and limits](../reference/hosts-and-limits.md).

Grok Build CLI supports `always` only on the specific build tested for per-command prompts. Check the full output of `grok --version` against `grok 2.0.25 (d45bc0d81417, public 1.0.116) [unified]`. Agent2Host refuses `always` on other builds. Agent2Host asks Grok to confirm shell commands in all three modes, including `on_boundary` and `never`. A command blocked by a permission rule can be rejected without prompting. Grok can also ask before editing a file.

## Sandbox requirement

Sandbox settings describe whether technical isolation is mandatory and which portable mode the Agent requests.

### Optional workspace-write sandbox

```json
"sandbox": {
  "required": false,
  "mode": "workspace_write"
}
```

This is the default. Agent2Host still maps filesystem and network permissions, but the absence of a host sandbox does not refuse the run by itself.

### Required read-only sandbox

```json
"sandbox": {
  "required": true,
  "mode": "read_only"
}
```

This tells Agent2Host to refuse rather than fall back to an unsandboxed or writable session. A confirmation prompt cannot waive a required sandbox.

On Antigravity CLI, Agent2Host cannot currently prove a required read-only or workspace sandbox, although it held in our tests. Official docs say `--sandbox` has no effect when the terminal sandbox is unavailable on that machine. `check` and `run` refuse that requirement, and `--accept-warnings` does not waive it. When the sandbox is not required, Agent2Host still asks the host to enable it.

Grok Build CLI receives a session sandbox profile. Its `workspace_write` setting follows the effective write permission. Grok refuses to start if it cannot apply the profile. Use a project outside the system's temporary directories and install [bubblewrap on Linux](../getting-started/install.md#linux).

The public format supports `read_only` and `workspace_write`. It intentionally does not accept a full-access or bypass mode.

## Defaults when fields are omitted

Omitting `permissions`, `approvals`, and `sandbox` is exactly equivalent to this baseline:

```json
{
  "permissions": {
    "filesystem": {
      "read": ["working_directory"],
      "write": ["working_directory"]
    },
    "network": { "default": "deny" }
  },
  "approvals": { "shell_execute": "on_boundary" },
  "sandbox": {
    "required": false,
    "mode": "workspace_write"
  }
}
```

These defaults are convenient, but explicit declarations are easier for another person to review. For a production System, write the intended boundaries in the Agent file.

## Complete policy examples

### Offline project editor

Reads and changes the selected project, does not request network access, and uses ordinary host approval behavior:

```json
"permissions": {
  "filesystem": {
    "read": ["working_directory"],
    "write": ["working_directory"]
  },
  "network": { "default": "deny" }
},
"approvals": { "shell_execute": "on_boundary" },
"sandbox": { "required": false, "mode": "workspace_write" }
```

The public [`dev-studio/implementer`](https://github.com/Agent2Host/agent2host/blob/main/test/systems/dev-studio/agents/implementer.agent.json) uses this shape.

### Network-enabled researcher

Reads and writes the work root and explicitly authorizes network access:

```json
"permissions": {
  "filesystem": {
    "read": ["working_directory"],
    "write": ["working_directory"]
  },
  "network": { "default": "allow" }
},
"approvals": { "shell_execute": "on_boundary" },
"sandbox": { "required": false, "mode": "workspace_write" }
```

See the complete [`research-lab/web-researcher`](https://github.com/Agent2Host/agent2host/blob/main/test/systems/research-lab/agents/web-researcher.agent.json) declaration.

### Read-only deployment review

Requires a technical read-only sandbox and refuses a host that cannot provide it:

```json
"permissions": {
  "filesystem": {
    "read": ["working_directory"],
    "write": []
  },
  "network": { "default": "deny" }
},
"approvals": { "shell_execute": "on_boundary" },
"sandbox": { "required": true, "mode": "read_only" }
```

See the complete [`ops-desk/deploy-guard`](https://github.com/Agent2Host/agent2host/blob/main/test/systems/ops-desk/agents/deploy-guard.agent.json) declaration.

### Confirm every shell command

```json
"approvals": { "shell_execute": "always" }
```

Use this only when the workflow truly requires a host-enforced confirmation before every shell execution. It is expected to refuse hosts that offer only a broader “ask when needed” policy.

## How `check` decides

For an action the Agent did not authorize, Agent2Host distinguishes three cases:

| Observed host behavior | Result |
| --- | --- |
| The host is known to perform it without an effective prompt. | Refused. |
| The host is known to deny it or ask effectively before it. | Allowed for that restriction. |
| Agent2Host cannot verify the behavior. | Allowed with an unverified warning; no guarantee is made. |

For an action the Agent did authorize, the host must make it usable—either directly or after an effective prompt. A requested capability that the host cannot provide is refused.

Always run `check` against the actual host and installed version:

```bash
a2h check system-id/agent-id --host claude-code --project /path/to/project
```

## How native hosts differ

Mature hosts expose similar ideas with different configuration languages:

- [Claude Code permissions](https://code.claude.com/docs/en/permissions) use native `allow`, `ask`, and `deny` rules, with denial taking precedence.
- [Codex configuration](https://developers.openai.com/codex/config-reference/) separates approval policy from sandbox and network settings.
- [Kiro custom-agent configuration](https://kiro.dev/docs/cli/custom-agents/configuration-reference/) documents Kiro's own tool and permission model.
- [Antigravity CLI permissions](https://antigravity.google/docs/permissions/) use native `allow`, `ask`, and `deny` `action(target)` rules, with denial taking precedence.
- [Grok Build CLI](../reference/hosts-and-limits.md#grok-build-cli) combines native tool restrictions, a sandbox profile, and folder trust. The CLI's bundled user guide covers sandbox profiles in chapter 18 and permissions in chapter 22.

Agent2Host follows the same separation of authorization, confirmation, and technical boundaries, but you **do not** copy those native JSON or TOML fields into an Agent System. Use Agent2Host's portable fields; the adapter generates host configuration for the current run.

The public alpha was historically verified against Claude Code `2.1.*`, Kiro `2.20.*` and `2.21.*`, and Codex `0.149.*` and `0.180.*`. Antigravity CLI and Grok Build CLI have no historically verified version families yet. Launch admission depends on capabilities discovered from the installed Host. Kiro's latest documentation may describe fields newer than the adapter emits, so it is design context—not a promise that the current adapter emits every latest field.

Read [Supported hosts and limitations](../reference/hosts-and-limits.md) for the current guarantees and known gaps.
