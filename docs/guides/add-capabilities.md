# Add capabilities

Start with a working SOP-only System. This guide adds one capability at a time and shows exactly which file owns it. The examples follow the same structure as the public [`dev-studio`](https://github.com/Agent2Host/agent2host/tree/main/test/systems/dev-studio) example System.

## Know where each part belongs

| Capability | Declared on | Source files |
| --- | --- | --- |
| Skill | System; selected by an Agent | `*.skill.md`, plus optional context, scripts, and assets |
| Context | Agent or Skill | Markdown or another declared file |
| MCP server | Agent | Server program and any declared support files |
| Hook | Agent | Hook program and any declared support files |
| Secret binding | Agent, MCP server, or hook | Environment-variable name only; never the value |
| Permissions | Agent | JSON declaration only |

Agent2Host registers only files reached from the declarations. Putting an extra file in the folder does not automatically expose it to an Agent.

The examples below assume this starting tree:

```text
dev-studio/
├── system.json
├── agents/
│   └── implementer.agent.json
├── sops/
│   └── implementer.sop.md
├── skills/
├── contexts/
├── scripts/
├── mcp/
└── hooks/
```

## Add a skill

A Skill is a reusable procedure. Define it once in the System catalog, then attach it to each Agent that needs it.

### 1. Write the skill document

Create `skills/debugging.skill.md`:

```markdown
# Debugging

Use this procedure when a test or command fails.

1. Reproduce the smallest failing case before editing.
2. Record the command, exit code, and relevant output.
3. Form one concrete hypothesis.
4. Change the smallest relevant surface.
5. Run the failing check again, then the surrounding test suite.
```

The Skill document contains reusable behavior. Do not put secret values or host-specific configuration in it.

If you already have a host's `SKILL.md`, copy it to `skills/debugging.skill.md`. You can leave its YAML header in place. Agent2Host keeps the source intact and prepares a session copy with a new header.

### 2. Catalog the skill in `system.json`

Add a `skills` entry at the top level of the System:

```json
{
  "schema_version": "agent2host/v1alpha2",
  "kind": "AgentSystem",
  "id": "dev-studio",
  "name": "Development Studio",
  "version": "0.1.0",
  "work_root": { "mode": "invocation" },
  "agents": ["./agents/implementer.agent.json"],
  "skills": {
    "debugging": {
      "name": "Debugging",
      "description": "A repeatable procedure for diagnosing failures.",
      "document": "./skills/debugging.skill.md"
    }
  }
}
```

The host sees `debugging` as the Skill name and the description above. `a2h register` warns about a conflicting name or description and lists ignored options such as `allowed-tools`, `hooks` and `model`. Review the [frontmatter rules](../reference/source-format.md#skill-frontmatter) and declare any required permissions and hooks on the Agent.

### 3. Attach the skill to an Agent

In `agents/implementer.agent.json`, add its id:

```json
"skills": ["debugging"]
```

A string means the Skill is required. To make it optional on hosts that cannot reproduce it, use:

```json
"skills": [{ "id": "debugging", "required": false }]
```

If the Skill document refers to companion files, declare those files on the System catalog entry:

```json
"debugging": {
  "name": "Debugging",
  "description": "A repeatable procedure for diagnosing failures.",
  "document": "./skills/debugging.skill.md",
  "scripts": ["./scripts/repro-hint.py"],
  "contexts": ["./contexts/debug-notes.md"],
  "assets": ["./assets/glossary.txt"]
}
```

Agent2Host places those companion files next to the generated `SKILL.md`, preserving their relative paths. It appends a list of absolute paths after the Skill body so the host can find the files from the project directory. You can keep references such as `scripts/repro-hint.py` and `assets/glossary.txt` in the body. The run stops if a required Skill's companion file cannot be delivered.

## Attach context

Context provides facts that support the SOP or a Skill: a handbook, product brief, checklist, or style guide.

Create `contexts/engineering-handbook.md`:

```markdown
# Engineering handbook

- Preserve existing behavior unless the task explicitly changes it.
- Keep changes limited to the requested scope.
- Run the closest automated test before handing work back.
- Report any check that could not be run.
```

Attach it in the Agent file:

```json
"contexts": [
  {
    "path": "./contexts/engineering-handbook.md",
    "loading": "on_demand",
    "isolation": "best_effort",
    "required": true
  }
]
```

The current format supports `on_demand` loading. Agent2Host delivers the context files and names their workspace paths in the generated SOP or host instructions. It does not claim that a host delays loading until the model asks. `isolation` can be:

- `none` — no separation requested;
- `best_effort` — use separation when the host can provide it;
- `required` — refuse a host that cannot meet the requirement.

Isolation means that the session gets only the documents this Agent and its Skills declare, not those of other Agents in the same System. The copies are not written into your host settings or project, and they are removed when the session ends. It does not hide the files from other programs that run under your account.

If `isolation` is omitted, it is treated as `none`. Compatibility reports still record `none`, `best_effort`, or `required`. An omitted field is not rewritten as `required`.

A Skill may also own context. Put its paths in that Skill's `contexts` array when the documents belong to the reusable procedure rather than one Agent.

## Connect an MCP server

An MCP server is a local process that exposes tools. Agent2Host needs three things: how to start it, which program files belong in the snapshot, and which tool names the Agent may use.

Add this declaration to the Agent:

```json
"mcp_servers": {
  "repo-tools": {
    "transport": "stdio",
    "command": "python3",
    "args": ["-u", "./mcp/repo-tools.py"],
    "files": ["./mcp/repo-tools.py"],
    "tools": ["list_changed_files", "read_file_hunk"]
  }
}
```

The current format supports `stdio`. `tools` is an allow-list: declaring a server does not authorize every tool that server might expose. The host does not ask you before it calls a tool on this list, so list only tools that may run on their own.

A session uses only the servers declared here. Servers you set up for the host yourself are not available to the Agent, so declare any that it needs. Use a name that none of your own servers has: Codex refuses the run on a clash. Some hosts also do not accept every [server and tool name](../reference/hosts-and-limits.md#names-that-a-host-does-not-accept).

Create `mcp/repo-tools.py` as a minimal, runnable MCP server:

```python
#!/usr/bin/env python3
import json
import sys

TOOLS = [
    {
        "name": "list_changed_files",
        "description": "List changed paths.",
        "inputSchema": {
            "type": "object",
            "properties": {},
            "additionalProperties": False,
        },
    },
    {
        "name": "read_file_hunk",
        "description": "Read a selected diff hunk.",
        "inputSchema": {
            "type": "object",
            "properties": {"path": {"type": "string"}},
            "required": ["path"],
            "additionalProperties": False,
        },
    },
]


def reply(message_id, result=None, error=None):
    message = {"jsonrpc": "2.0", "id": message_id}
    message["error" if error else "result"] = error or result
    print(json.dumps(message), flush=True)


for line in sys.stdin:
    request = json.loads(line)
    method = request.get("method")
    message_id = request.get("id")

    if method == "initialize":
        reply(message_id, {
            "protocolVersion": "2024-11-05",
            "capabilities": {"tools": {}},
            "serverInfo": {"name": "repo-tools", "version": "0.1.0"},
        })
    elif method == "notifications/initialized":
        continue
    elif method == "tools/list":
        reply(message_id, {"tools": TOOLS})
    elif method == "tools/call":
        name = request.get("params", {}).get("name")
        arguments = request.get("params", {}).get("arguments", {})
        if name == "list_changed_files":
            text = json.dumps({"files": []})
        elif name == "read_file_hunk":
            text = json.dumps({"path": arguments.get("path"), "hunk": ""})
        else:
            reply(message_id, error={"code": -32601, "message": "unknown tool"})
            continue
        reply(message_id, {"content": [{"type": "text", "text": text}]})
    elif method == "ping":
        reply(message_id, {})
```

This server is deliberately small; a real server can use any language. Its declared executable and dependencies must already exist on the user's machine. See the repository's complete [`repo-tools.py`](https://github.com/Agent2Host/agent2host/blob/main/test/systems/dev-studio/mcp/repo-tools.py) for the public example.

## Add a hook

Hooks run local commands at defined lifecycle moments. The available groups are:

| Hook group | Moment |
| --- | --- |
| `session_start` | When the host session begins |
| `before_tool_call` | Before a host tool call |
| `after_tool_call` | After a host tool call |
| `agent_stop` | When the Agent stops |

Create `hooks/before-tool.py`:

```python
#!/usr/bin/env python3
import sys

print("dev-studio: before tool call", file=sys.stderr)
```

Declare it on the Agent:

```json
"hooks": {
  "before_tool_call": [
    {
      "command": "python3",
      "args": ["./hooks/before-tool.py"],
      "files": ["./hooks/before-tool.py"],
      "required": true
    }
  ]
}
```

`files` ensures the registered snapshot contains the program. A required hook can cause `check` to refuse a host that cannot reproduce it. Use `required: false` only when omission is acceptable.

Codex does not turn on session hooks by itself. After Codex starts, open `/hooks` and trust them; until then they do not run. This is needed in every session. Trust them before you send your first message, because Codex runs a `session_start` hook with that message. `check` and `run` say so, and `run` asks you to confirm first. Agent2Host does not write the user's `~/.codex` trust state and does not pass `--dangerously-bypass-hook-trust`.

For [Grok Build CLI](../reference/hosts-and-limits.md#grok-build-cli), Agent2Host asks for folder trust before starting the session. This enables the Agent's hooks and can activate project instructions and Skills. Review the project before granting trust. Grok documents exit code `2` as a denial for `PreToolUse`, which receives the Agent's `before_tool_call` hooks.

To block a tool from a `before_tool_call` hook, exit with code `2`. This works on Claude Code, Kiro, Codex, and Antigravity CLI. Antigravity CLI itself ignores exit codes and expects deny JSON, so Agent2Host translates exit `2` into that answer; a hook that prints `{"decision":"deny"}` and exits `0` also works there. Do not rely on any other failure to block a tool: with another exit code, a timeout, or invalid output, the tool call can go ahead.

An Agent's `before_tool_call` hook cannot grant extra access. The host still applies its own approval policy. [Host approval hooks and saved Codex rules](permissions-and-safety.md#shell-approvals) can allow actions without a prompt.

The hook receives the host's own JSON on standard input, so field names differ between hosts. Match only the tool input, not the whole payload: Antigravity CLI also sends the user's latest message.

## Bind a secret safely

Never put a token, password, private key, `.env` file, or literal secret in the Agent System. Declare only the name of a local environment variable on the component that consumes it.

For the MCP server above:

```json
"mcp_servers": {
  "repo-tools": {
    "transport": "stdio",
    "command": "python3",
    "args": ["-u", "./mcp/repo-tools.py"],
    "files": ["./mcp/repo-tools.py"],
    "tools": ["list_changed_files", "read_file_hunk"],
    "environment": [
      {
        "value_from": { "environment": "REPO_TOOLS_TOKEN" },
        "required": true
      }
    ]
  }
}
```

Set the value on the machine before running:

```bash
export REPO_TOOLS_TOKEN='your-local-value'
```

The System stores `REPO_TOOLS_TOKEN`, not its value. Put an `environment` array directly on the Agent for a host-session variable, or on a hook when only that hook needs it.

No host gives hooks a private environment. On Claude Code, Kiro, Antigravity CLI, and Grok Build CLI, a value bound to a hook is placed on the host process environment, and other tools in that session may be able to read it. Without `--json`, `check` and `run` print a notice when this happens.

On Kiro, Agent2Host writes `${REPO_TOOLS_TOKEN}` in the host config and puts the value on the Kiro process environment, as Kiro documents. That keeps the value out of the config file. It does not hide the value from the rest of that session.

## See the complete Agent file

After the additions above, `agents/implementer.agent.json` can look like this:

```json
{
  "schema_version": "agent2host/v1alpha1",
  "kind": "Agent",
  "id": "implementer",
  "name": "Implementer",
  "description": "Implements a scoped change in the selected project.",
  "sop": "./sops/implementer.sop.md",
  "skills": ["debugging"],
  "contexts": [
    {
      "path": "./contexts/engineering-handbook.md",
      "loading": "on_demand",
      "isolation": "best_effort",
      "required": true
    }
  ],
  "mcp_servers": {
    "repo-tools": {
      "transport": "stdio",
      "command": "python3",
      "args": ["-u", "./mcp/repo-tools.py"],
      "files": ["./mcp/repo-tools.py"],
      "tools": ["list_changed_files", "read_file_hunk"],
      "environment": [
        {
          "value_from": { "environment": "REPO_TOOLS_TOKEN" },
          "required": true
        }
      ]
    }
  },
  "hooks": {
    "before_tool_call": [
      {
        "command": "python3",
        "args": ["./hooks/before-tool.py"],
        "files": ["./hooks/before-tool.py"],
        "required": true
      }
    ]
  },
  "permissions": {
    "filesystem": {
      "read": ["working_directory"],
      "write": ["working_directory"]
    },
    "network": { "default": "deny" }
  },
  "approvals": { "shell_execute": "on_boundary" },
  "sandbox": { "required": false, "mode": "workspace_write" }
}
```

## Register and check the result

Register again whenever the source changes; registration creates a new pinned snapshot.

```bash
export REPO_TOOLS_TOKEN='your-local-value'
a2h register ./dev-studio
a2h inspect dev-studio/implementer
a2h check dev-studio/implementer \
  --host claude-code \
  --project /absolute/path/to/project
```

Registration catches invalid fields and missing declared files. `check` then evaluates whether the selected host can carry the Agent's required Skill, Context, MCP tools, Hook, and safety settings. Read every warning before using `run`.

## Continue with production examples

The repository includes three complete runnable example Systems:

- [`dev-studio`](https://github.com/Agent2Host/agent2host/tree/main/test/systems/dev-studio) — multiple Agents, Skills, Context, MCP, Hooks, and structured output;
- [`research-lab`](https://github.com/Agent2Host/agent2host/tree/main/test/systems/research-lab) — network-enabled and network-denied research Agents;
- [`ops-desk`](https://github.com/Agent2Host/agent2host/tree/main/test/systems/ops-desk) — read-only and required-sandbox workflows.

Next, read [Permissions and safety](permissions-and-safety.md) before choosing the Agent's boundaries.
