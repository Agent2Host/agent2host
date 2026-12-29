# Native hosts and compatibility

Agent2Host is intentionally not another agent host. Claude Code, Kiro, Codex, and Antigravity CLI each have their own configuration models, session interfaces, tool approval behavior, and version-specific features. Agent2Host prepares a selected Agent for one of them and launches that host's own process.

## What stays native

After `a2h run`, the host owns the conversation and model interaction:

- Claude Code remains Claude Code.
- Kiro remains Kiro.
- Codex remains Codex.
- Antigravity CLI remains Antigravity CLI.

Agent2Host does not add a unified chat window or pretend that every host has identical controls.

Each host also keeps its own native tools. Agent2Host does not replace that tool set with a portable short list. The Agent System declares access scope—files, network, shell confirmation, and sandbox—and Agent2Host writes those limits into the selected host.

`a2h run` starts the Claude Code, Kiro, Codex, or Antigravity CLI already installed on this machine, with that installation's own login and settings. There are three exceptions: a session uses only the MCP servers its Agent declares; settings in the project folder that would turn off the Agent's own hooks and Skills or widen its limits do not apply to it; and [some built-in tools and plugins](../reference/hosts-and-limits.md#other-current-limitations) that could go around those limits are off. Claude and Antigravity keep their usual native homes. Codex keeps `~/.codex` for login and user config, starts in the approved project, and loads this session's skills from a per-run `HOME` under the run-private directory. Kiro keeps the real user home for login, and loads this session's agents and skills from a per-run `KIRO_HOME` under the run-private directory. The Agent SOP and the declared scope are added for that session only.

Kiro and Codex can run two Agent2Host sessions at the same time for the same user, including different projects, the same role name, or the same `A2H_HOME`. Each session loads only its own temporary agent or skill files. If a destination already exists or a parent is a symbolic link, startup stops and reports the conflicting path. Agent2Host leaves the existing file in place. A run is refused when the host could use an Agent or Skill with the same name from the project instead of the session's own. Codex turns such a Skill of the project off for the session.

On exit, and also when you close the terminal window, Agent2Host removes the session's temporary files, which are all inside the Agent2Host home. When you stop Agent2Host with `kill` or a time limit in a script, it ends the Host first. It does not write session files into your own host folders. After a forced shutdown, the next `a2h run` attempts to [recover recognized run directories](../reference/cli.md#clean-local-leftovers). If Agent2Host is killed with `kill -9` and the Host is still running, the SOP and temporary files stay in place until the Host ends.

## Why `check` exists

An Agent System can request a sandbox, a network default, shell approval behavior, a working directory boundary, MCP tools, hooks, or a named-Agent presentation. A host may support some of those requests differently, may not support one, or may not have enough verified evidence for Agent2Host to promise that a restriction is active.

Run `check` before `run`:

```bash
a2h check system-id/agent-id --host kiro
```

The result is one of:

| Result | What Agent2Host does |
| --- | --- |
| Allowed | Lets the session start. |
| Allowed with warnings | Lets it start only after an interactive confirmation, or `--accept-warnings` for a non-interactive call. |
| Refused | Does not start the host. |

## A warning is not an invisible fallback

Warnings mean Agent2Host found a difference or could not verify a requested restriction. It does not silently claim that every host behaves the same. Read the text printed before accepting a run.

The specific limits and verified Host-version ranges for this alpha are listed in [Supported hosts and limitations](../reference/hosts-and-limits.md).
