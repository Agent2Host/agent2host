# Native hosts and compatibility

Agent2Host opens a named Agent in the host you choose. Claude Code, Kiro, Codex, Antigravity CLI, and Grok Build CLI each have their own configuration, tools, approval prompts, and version-specific features.

## What stays native

After `a2h run`, you work in the host's own interface. The host handles the conversation, model, and native tools. The Agent System declares the file, network, shell, and sandbox limits for the session. Agent2Host configures the selected MCP servers and disables [tools and plugins](../reference/hosts-and-limits.md#other-current-limitations) that could bypass the Agent's limits.

| Host | Where the session gets its settings |
| --- | --- |
| Claude Code and Antigravity CLI | Both keep their usual home directories and receive additional session files. |
| Codex | `~/.codex` supplies login and user configuration. A temporary `HOME` holds the session's Skills. |
| Kiro | The user home supplies login. A temporary `KIRO_HOME` holds the Agent and Skills. |
| [Grok Build CLI](../reference/hosts-and-limits.md#grok-build-cli) | Grok can reuse the saved login. Temporary `HOME` and `GROK_HOME` directories hold session settings, instructions, and Skills. |

Kiro and Codex can run two Agent2Host sessions at the same time for the same user, including different projects, the same role name, or the same `A2H_HOME`. Each session loads only its own temporary agent or skill files. If a destination already exists or a parent is a symbolic link, startup stops and reports the conflicting path. Agent2Host leaves the existing file in place. A run is refused when the host could use an Agent or Skill with the same name from the project instead of the session's own. Codex turns such a Skill of the project off for the session.

On exit, and also when you close the terminal window, Agent2Host removes the session's temporary files, which are all inside the Agent2Host home. When you stop Agent2Host with `kill` or a time limit in a script, it ends the Host first. It does not write session files into your own host folders. After a forced shutdown, the next `a2h run` attempts to [recover recognized run directories](../reference/cli.md#clean-local-leftovers). If Agent2Host is killed with `kill -9` and the Host is still running, the SOP and temporary files stay in place until the Host ends.

## Why `check` exists

An Agent System can request a sandbox, a network default, shell approval behavior, a working directory boundary, MCP tools, hooks, or a named-Agent presentation. A host may support some of those requests differently, may not support one, or may not have enough verified evidence for Agent2Host to promise that a restriction is active.

Run `check` before `run`:

```bash
a2h check system-id/agent-id --host kiro
```

The compatibility report describes the host. Agent2Host also checks the settings for this session.

| Result | What Agent2Host does |
| --- | --- |
| Allowed | The Agent is compatible. Local settings can still require confirmation. |
| Allowed with warnings | Shows the limits to review before starting. Non-interactive runs require `--accept-warnings`. |
| Refused | Does not start the host. |

## When you need to confirm

For example, a host can load the Agent's instructions through session rules or ask for approval more often than the Agent requires. If these are the only differences, a regular terminal run skips the extra startup question. The host still handles tool approvals.

Agent2Host asks once about the limits for this run. These can include incomplete network restrictions, shared tool credentials or existing hooks that may approve commands. Grok asks separately for project trust when needed. See the [CLI reference](../reference/cli.md#run) for confirmation rules in scripts and JSON mode.

The specific limits and verified Host-version ranges for this alpha are listed in [Supported hosts and limitations](../reference/hosts-and-limits.md).
