# Supported hosts and limitations

This page defines the public alpha boundary: which native hosts are supported, how to read a compatibility result, and what Agent2Host does not yet promise.

## Supported hosts

| Host | Agent2Host id | Executable | Historically verified family |
| --- | --- | --- | --- |
| Claude Code | `claude-code` | `claude` | `2.1.*` |
| Kiro | `kiro` | `kiro-cli` | `2.20.*`, `2.21.*` |
| Codex | `codex` | `codex` | `0.149.*`, `0.180.*` |
| Antigravity CLI | `antigravity-cli` | `agy` | none yet |

Agent2Host does not install, authenticate, or update these hosts. Install and sign in to at least one before running `a2h check` or `a2h run`.

`check` and `run` inspect the installed Host itself: required launch flags, every registered writing that Host still accepts, and whether the generated config can be loaded. Agent2Host then selects one writing automatically. The user chooses the Agent and the Host; the user does not choose a config format. A version outside the historically verified family is a warning, not an automatic refusal. If no registered writing can express the Agent declaration, Agent2Host refuses to start.

Registered writings in this source tree:

| Host | Writings, newest first | Selected when |
| --- | --- | --- |
| Claude Code | `settings.json` | `--settings` and the other required launch flags are present |
| Codex | permission profile, then legacy `sandbox_mode` | permission profile if `--ask-for-approval` exists; otherwise legacy `--sandbox` |
| Kiro | V3 agent JSON + `sandbox.json`, then V2 agent JSON | V3 on CLI 3.x; V2 on CLI 2.x |
| Antigravity CLI | session `settings.json` | `--agent`, `--settings`, `--add-dir`, `--sandbox`, `--mode`, and `--no-server` are present |

Before launch, Agent2Host checks each generated `SKILL.md` locally. Its [YAML header](source-format.md#skill-frontmatter) must contain exactly the Skill ID as `name` and the catalog description as `description`. A missing file, malformed header, extra field or mismatched value stops the launch. This check verifies the files Agent2Host prepared. It does not ask the host to list recognized Skills or establish that a model will use them.

## Compatibility results

| Result | Meaning | What `run` does |
| --- | --- | --- |
| Allowed | The selected host can start the Agent without a compatibility warning. | Starts. |
| Allowed with warnings | It can start, but Agent2Host found a difference or cannot verify one or more restrictions. | Interactive runs require confirmation; scripts need `--accept-warnings`. |
| Refused | A required condition is unavailable, or the host is known to allow an action the Agent did not authorize without an effective prompt. | Does not start. |

An unverified restriction is not treated as a security guarantee. Agent2Host tells you that it cannot prove the restriction and lets you decide whether to continue.

## Running Antigravity CLI from a script

`a2h run … --host antigravity-cli` opens an interactive session. Run it in a terminal where you can answer prompts. A script can open the same interface if the process has a usable terminal. A scheduled job or CI worker often has none.

On macOS with `agy` 1.6.4, launching without a controlling terminal produced `error opening TTY`. The interface never opened, yet both `agy` and `a2h` exited with code 0. If you see that error, try again in a terminal. An exit code of 0 alone cannot confirm that the Agent completed a task.

For unattended work, Antigravity CLI offers [headless mode](https://antigravity.google/docs/cli/headless/) through `agy --print` (`-p`). The current Agent2Host launcher does not select this mode or forward `--print`. `a2h run --json` changes the report format. `--accept-warnings` accepts Agent2Host warnings. Neither supplies a terminal or answers the host's own prompts. Calling `agy` directly skips Agent2Host's preparation of the registered Agent and its restrictions.

## When a long SOP exceeds the Codex command limit

If `a2h check` or `a2h run` reports `argument list too long` for Codex, check the size of the Agent's `*.sop.md` file. Agent2Host passes the instructions to Codex in a command-line setting. The operating system limits how much text a process can receive this way. Other arguments, encoding and the environment can affect how much room remains.

The generated TOML configuration and the Codex `-c` command-line setting carry the same `developer_instructions`. Both preserve [literal path tokens](../concepts/lifecycle.md#what-reaches-the-host) in the SOP and use absolute paths in the file references that Agent2Host adds.

Registration accepts individual files up to 16 MiB and a total of 64 MiB of included files. A shorter SOP can still exceed the command limit. In a macOS test, a 1,296,000-byte SOP registered successfully. Codex 0.180.0 failed the launch check. Claude Code 2.1.358, Kiro 2.21.0 and Antigravity CLI 1.6.4 use files for the SOP and passed that check. This test did not measure how much text each model actually used.

Keep essential instructions in the SOP. Move reference material into [context files](../guides/add-capabilities.md#attach-context) and reusable procedures into [Skills](../guides/add-capabilities.md#add-a-skill). Register the edited folder again, then repeat `a2h check <system-id>/<agent-id> --host codex` for the same project.

## Filesystem-read limitation

Agent2Host does not guarantee that every supported host can strictly limit what the agent may read. An ordinary `run` may allow reads outside the work root. Agent2Host prints a notice when that limit matters.

If you need that guarantee, pass `--require-strict-read`. If Agent2Host cannot prove the limit holds, it refuses to start:

```bash
a2h run system-id/agent-id \
  --host codex \
  --require-strict-read
```

## Native tools and Agent scope

Claude Code, Kiro, Codex, and Antigravity CLI keep their own native tools. Agent2Host does not shrink that tool set to a portable short list. The Agent declaration controls scope: filesystem, network, shell confirmation, and sandbox.

Launch uses the host already installed and signed in on this machine. Agent2Host does not point Claude at a separate `CLAUDE_CONFIG_DIR`, Codex at a separate `CODEX_HOME`, or Antigravity CLI at a separate Gemini home. Codex keeps `CODEX_HOME` on the user's `~/.codex` and points `HOME` at this run's private session directory so two sessions do not share temporary skills. Kiro keeps the real user home for login and points `KIRO_HOME` at this run's private session directory so two sessions do not share temporary agents or skills.

## Permission-mapping limitation

Claude Code, Kiro, Codex, and Antigravity CLI expose different native controls. Agent2Host maps one portable declaration into each host, but does not claim that their prompts, sandboxes, or permission interfaces are identical.

Possible outcomes include:

- the host enforces the requested restriction;
- the host asks before the relevant action;
- the host is known to allow an unrequested action silently, so Agent2Host refuses;
- Agent2Host cannot verify the effect, so it warns and makes no guarantee.

Read [Permissions and safety](../guides/permissions-and-safety.md) before defining a sensitive Agent.

## Other current limitations

- Included Skill scripts, contexts, and assets are projected next to that Skill's `SKILL.md`, so relative references in the Skill body keep working. The generated `SKILL.md` also lists each file by its full path. Included output schemas are written into the run workspace, and the generated SOP or host instructions name the schema path. Delivering a schema is a format requirement. It is not host-enforced output validation.
- Context files stay in the run workspace. Claude Code, Codex, and Antigravity CLI receive those workspace paths in the generated instructions. Kiro lists the same files as `file://` resources. `on_demand` is the only current loading value; Agent2Host delivers the files and does not claim a host delays loading.
- Codex may show its standard interface instead of a native named-Agent view.
- Codex CLI (seen with 0.149.1 and 0.180.0) loads the Agent's hooks for the session, but keeps them off until you open `/hooks` in that session and trust them. Every session needs this again, because the trusted text includes the session's own folder. Agent2Host reports these hooks as an approximate match, so `check` and `run` warn and `run` asks you to confirm; scripts need `--accept-warnings`. Trusted hooks take effect in the session that is already open. Codex runs a `session_start` hook when you send your first message, so trust the hooks before that; otherwise it does not run. Agent2Host does not write trust into `~/.codex` and does not pass `--dangerously-bypass-hook-trust`.
- In its window, Claude Code (seen with 2.1.357) asks in every session whether to add the directory `runs/<run-id>/workspace` in your Agent2Host home. That is the session's temporary folder. *No, exit* is the answer it suggests, and it ends the session. Agent2Host does not answer for you and does not write trust into `~/.claude.json`.
- Claude Code omits `--setting-sources`, so Claude still loads user, project, and local settings. Official Claude Code docs say `--settings` is a command-line layer above those files, and list keys such as `permissions.allow` merge across scopes instead of replacing them. `--strict-mcp-config` is the MCP isolation control: it keeps only built-in servers and `--mcp-config`. Agent2Host does not claim that session settings erase every user or project hook or permission rule. A `permissions.deny` rule of yours or of the project always applies. It can take a tool or a Skill away from the Agent.
- Settings in the project folder do not turn off the Agent's own hooks, Skills, and MCP servers, and do not widen its limits. The project's own hooks still run on Claude Code and Antigravity CLI, with your rights and outside these limits, so start a session only in a project that you trust. The session sets these values itself:
    - Claude Code: `disableAllHooks` is `false` when the Agent has hooks or no write access, `skillOverrides` turns the Agent's Skills on, and `--strict-mcp-config` is there even when the Agent has no servers. If you turned all hooks off in your own settings, your other hooks also run in such a session. The sandbox is on and `allowUnsandboxedCommands` is `false`, so sandbox exceptions in the project, such as `excludedCommands`, do not apply. Exceptions in your own `~/.claude/settings.json` can still apply.
    - Kiro: the launch names the engine, so `chat.agentEngine` in the project does not change it. On CLI 2.x this is `v2` in a terminal, and `v1` when the input comes from a pipe or a file. The session agent names each Skill file.
    - Codex: the permission profile has a name that exists only once, `approvals_reviewer` stays `user`, and `features.hooks` is on when the Agent has hooks. Codex reads `.codex/config.toml` only in a project that you trust.
    - Antigravity CLI: the role card and the session's settings file hold the limits. In our tests, settings files in the project did not change them. The session's hooks get new names in each run, so a hooks file of the project cannot turn them off by name.
- On Claude Code, a `PermissionRequest` hook from your settings, the project, or a plugin can answer an approval question before you see it. When Agent2Host finds such a hook, it refuses an Agent with `shell_execute: "always"` and names the file. For other Agents, `check` and `run` print a notice. The search covers settings files, Skills, commands, Agents, and plugins. A plugin with such a hook does not refuse an `always` Agent; it is turned off for the session.
- On Claude Code 2.1.286 and later, a plugin can bring program code that runs inside Claude Code. Such code can approve a command before any question, let a call through that the Agent's own hook blocks, or add tools. Claude Code has no switch for the code alone, so the session turns off every plugin that has it, including plugins that you installed yourself. `check` and `run` name those that were on. Your other plugins stay on, and nothing changes outside the session.
- When an Agent has no network access, the host's own web search is off too, on all four hosts. On Claude Code this also covers cloud tasks, published pages, and connections that the monitor tool opens itself.
- Claude Code has built-in tools that work outside the project folder: your Chrome browser, control of the computer, and running code in an IDE. They are off in every session of an Agent.
- On Claude Code and Antigravity CLI, a built-in message tool also reaches your other sessions, and the host does not ask you about it. Another session can do what this Agent may not do. So an Agent with limits cannot write to your other sessions. An Agent has limits when it has no network, read, or write access, or `shell_execute: "always"`. On Claude Code, `SendMessage` and `ListAgents` are off for such an Agent; it can still start subagents and get their results, but it cannot write to a subagent again later. On Antigravity CLI, a check of Agent2Host runs before each message and lets through only those between the Agent and its own subagents.
- A Codex window (0.180.0) adds tools of its own that start, read, rename, or archive your other tasks and create Git worktrees without asking. They are off in a session of an Agent.
- Codex does not end the commands that it runs when it is stopped. Agent2Host ends them when the session ends.
- On Claude Code 2.1.314 and later, the file tools refuse to write outside the project folder. Older versions ask you first. The Agent cannot change the session's own files, such as hook scripts, with a file tool or a shell command. An Agent without write access cannot create Git worktrees: a hook of Agent2Host stops them, also for a subagent that the project defines.
- Antigravity CLI documents `--json-schema` for print-mode structured output. Agent2Host does not currently pass that flag, and interactive enforcement is unproven. Required output validation therefore still refuses.
- Context isolation keeps other information out of the session. The session receives only the documents that the selected Agent and its Skills declare. Documents of other Agents in the same System are not delivered. Nothing is written into the host's own settings or into your project, and the copies are removed when the session ends. On these terms all four hosts meet `isolation: "required"`. It is not protection against other programs that run under your account: they can still read the files while the session runs.
- If a context omits `isolation`, Agent2Host treats it as `none`.
- A session uses only the MCP servers that the Agent declares. To use one of your own servers, declare it in the Agent System. Claude Code always starts with `--strict-mcp-config`, and the Kiro session agent sets `includeMcpJson` to false. On Codex, Agent2Host turns plugins and apps off for the session, asks `codex mcp list --json` which other servers would load, turns each of them off, and then asks again with the exact launch arguments. It also turns off the servers in the project's own `.codex/config.toml`, because Codex loads that file as soon as you trust the folder. If the answer differs from the Agent's declaration, the session does not start. On Antigravity CLI, the session's role card lists the Agent's servers and sets `inheritMcp: false`, so servers from your global, project, and plugin settings are not started, for the Agent or for its subagents.
- A tool that is not in the Agent's `tools` list can still be listed in a Claude Code session, but calling it needs your approval.
- MCP tools that the Agent declares run without asking you on all four hosts.
- An Agent with write access changes files in the project folder without asking you for each file. On Kiro CLI 2.x, Agent2Host allows the project folder only, and a check before each file write stops paths that look like they are in the project but lead out of it, such as `../` or a link. Kiro asks you before it writes a file anywhere else. The check covers the file-writing tool, not shell commands.
- On Kiro CLI 2.x, a tool that an Agent must not use is blocked by a check of Agent2Host before the tool runs, because Kiro itself would only ask you about it. Without network access this covers web search, web fetch, and the AWS tool. Without write access it covers the changes that the code tool can make. Without read access it covers all file-reading tools.
- On Kiro CLI 2.x, an Agent can start only copies of itself as subagents. They have the same limits and hooks. An Agent with `shell_execute: "always"` gets no subagents, because Kiro lets you approve the commands of several subagents at once. The older background tool `delegate` is always blocked: the agent that it starts runs every tool without asking.
- Kiro starts its default agent when it cannot use an agent file. Before each start, `check` and `run` therefore let Kiro CLI 2.x validate the generated file, and refuse if it does not accept it.
- On Codex, a server outside the Agent with the same name as a declared server refuses the run, because the host could use the wrong one.
- If the project folder already has a Skill with the same name, Claude Code and Kiro could use that one instead of the session's. `check` and `run` then refuse and name the file. This includes parent folders where the host looks there, and your own Claude Code Skills. On Codex, the other Skill is turned off for the session, also one of your own or one that comes with Codex, and `check` and `run` name it.
- An Agent with the same name in the project refuses the run on Kiro only. On Claude Code and Antigravity CLI, the session's role has a name that starts with `a2h-` or ends with the number of the run, and Codex gets the role as text.
- Hosts keep some names for themselves. When a required Skill or tool has such a name, `check` and `run` refuse and say which one to rename. An optional one is left out with a notice. See [Names that a host does not accept](#names-that-a-host-does-not-accept).
- On Antigravity CLI, the session's own Agent and Skills win: the role has a name and a file of its own, and its card lists the Skills by full path. An `exclude` list in the project does not hide them. Only a Skill with the same name in an Antigravity CLI plugin is listed next to the session's, so `check` and `run` refuse in that case. A plugin that is turned off does not count. A plugin that a file such as `plugins.json` registers from another folder is not looked up; there, the role card tells the model which file to use.
- When Antigravity CLI 1.6.3 cannot reach its own service while it starts, it can run without the Agent's MCP servers and hooks and shows no error. It then also leaves out its own list of Skills; the role card names the Agent's Skills, so the model still finds them. We saw this in several test sessions while the service was unstable. The file-write and network limits still held in the sessions where we checked them. Do not rely on a hook as the only protection there; the check of messages to your other sessions is a hook too. If the tools are missing, start the session again.
- Antigravity CLI still loads the user's global skills and hooks.
- On Antigravity CLI, a role from your project, your own settings, or a plugin can bring its own tool servers, and no setting keeps the Agent from starting such a role as a subagent. When Agent2Host finds one, or a file that can register one (`agents.json`, `plugins.json`, or a personal folder set in the project's `.gemini/config.json`), this session's Agent gets no subagent tools. `check` and `run` name the file. Otherwise the Agent can start copies of itself. It can define new subagents only when it has both network access and read access, because each of those gets web search and the image tool.
- On Antigravity CLI, an Agent without read access does not get the `generate_image` tool. That tool can open any picture by its path, and no permission rule covers it. An Agent without network access keeps it: the tool runs on Google's servers, as the model itself does.
- On Antigravity CLI, MCP and hook secret values are placed on that run's host process environment so they are not written into model-readable config. Those values are shared with the host session; Agent2Host does not claim they are hidden from the session or isolated between tools.
- To block a tool, a `before_tool_call` hook exits with code `2` on Claude Code, Kiro, Codex, and Antigravity CLI. Agent2Host translates that code into Antigravity CLI's deny JSON. Any other failure, including a timeout, can let the tool call go ahead.
- Claude Code has no environment setting for command hooks. Agent2Host places hook secret values on the Claude Code process environment, so other tools in that session may be able to read them. MCP secrets stay in the session's MCP config.
- Antigravity CLI sees the session's temporary folder as a second workspace. Agent2Host names your project folder in the instructions and blocks the file-writing tools in the temporary folder, so results are not lost when the session ends. Its terminal sandbox follows the same rule for shell commands.
- The first time you open a project folder in Antigravity CLI, it asks whether you trust the folder. After you trust it, end that session and start it again. In our test with 1.6.4 on macOS, the first session did not count the project as a workspace: the terminal sandbox blocked a shell command that wrote to the project, and the model asked to run it outside the sandbox. The next session in the same folder wrote to the project inside the sandbox.
- On Antigravity CLI, commands of an Agent with `shell_execute: "never"` run without a question only inside the terminal sandbox. A command that asks to leave the sandbox needs your approval, because outside it nothing keeps the command in the project folder or away from the network.
- Network deny on Antigravity CLI covers documented URL actions and common curl/wget/nc command shapes. In our tests its terminal sandbox also blocked a Python program, including for an Agent that allows network access. Other exits are not proven closed.
- On Kiro CLI 2.x, `toolsSettings.shell.deniedCommands` are full-string regular expressions anchored with `\A` and `\z`. Agent2Host denies `curl`, `wget`, `nc`, and `ncat` as bare commands, with arguments, with surrounding whitespace, and at common absolute paths. This blocks some common commands. It does not take the session offline. Other shells, MCP tools, wrappers, and unlisted paths can still reach the network; a Python program did in our tests.
- Agent2Host cannot prove that the Antigravity CLI sandbox is active. Official docs say `--sandbox` and `enableTerminalSandbox` have no effect when the terminal sandbox is unavailable. In our tests with 1.6.3 on macOS it kept shell commands inside the project folder, and those of a read-only Agent could not change the project. `check` and `run` refuse a required read-only or workspace sandbox on this Host. `--accept-warnings` cannot waive that refusal. When the sandbox is not required, Agent2Host still passes `--sandbox` as a best-effort request.
- Real sessions with the four hosts have been tested on macOS only, on Apple Silicon. On Linux, Agent2Host itself is tested on `arm64` and `amd64`, with stand-ins for the hosts: start checks, refusals, terminal handling, and clean-up. How each host's own sandbox behaves on Linux is not tested. Claude Code needs [two extra packages](../getting-started/install.md#linux) there.
- Kiro CLI 3.x has not been tested in real sessions. Agent2Host reports its sandbox as unknown, so a required sandbox refuses there. Kiro asks you before each file write there, because the check that keeps writes in the project folder has only been tested on 2.x.
- Codex has no setting that asks before every command. `shell_execute: "always"` therefore refuses on Codex.
- On Kiro CLI 2.x, shell commands can read and change files even for an Agent without that access, in the project folder and elsewhere. See [Read-only Agents and shell commands](../guides/permissions-and-safety.md#read-only-agents-and-shell-commands).
- A completed `run` does not carry the host's chat history into a later run. When a session ends, a host can show its own command to resume the conversation, such as `claude --resume`. A conversation that you resume that way runs without the Agent's files and limits.
- Arbitrary native-host arguments are not forwarded.
- Agent2Host does not manage model selection, accounts, host installation, or host upgrades.
- Compatibility is checked at launch time; it is not continuous monitoring of the host after launch.
- On Kiro, MCP and hook secret values are placed on that run's host process environment so they are not written into model-readable config. Agent2Host does not claim those values are hidden from the session or isolated between tools.
- On Codex, Agent2Host sends MCP variable names through `env_vars` and values through the host process environment. The generated configuration and `-c` arguments contain only the names. Other tools in the session may have access to the values.
- Host inspection commands such as `--version`, `--help`, Codex `features list`, and Kiro `agent validate` stop after 8 seconds and run with a minimal environment and do not inherit Agent secrets or unrelated Host auth tokens. Codex `features list` also receives the same `-c` overrides used at launch, including the permission filesystem table as one TOML inline table. Launch passes only the selected Host's native auth variables, plus explicitly authorized Agent secrets.
- Codex 0.149.1 treats quotes in a dotted `-c` key as part of the key name. Agent2Host therefore passes `permissions.<profile>.filesystem` as a single inline-table `-c` value so special paths such as `:workspace_roots` are not dropped. It does not use `:minimal`: on macOS, that entry together with any `deny` entry makes the system temporary folders writable.
- Codex 0.149.1 rejects `--add-dir` when the effective permission profile is not writable. Agent2Host omits `--add-dir` for `read_only`, empty filesystem write, and deny. Writable launches pass `--add-dir $A2H_WORKDIR` for the approved work root. Session cwd is the approved project, including `--project` and a fixed work root, so relative writes stay in that project after exit. Read-only launches keep the original `-c` permission profile, including `extends = ":read-only"`. SOP stays in `developer_instructions`. User skills in `~/.codex/skills` still load. Session skills load from a per-run `HOME` under the run-private directory; Agent2Host also links the user's existing `~/.agents/skills` into that session home, except names this run projects. Work-root project skills are discovered from the approved cwd. Ordinary Codex reads remain wider than a strict-read guarantee, so `--require-strict-read` still refuses.
- Codex can record a project as trusted in `~/.codex/config.toml` when a writable session starts there for the first time. Codex writes that entry, not Agent2Host, and it stays after the session ends.
- Two Codex sessions can run together because each run has its own session `HOME` and `.agents/skills`. `CODEX_HOME` stays on the user's `~/.codex` so the existing login is kept. Agent2Host does not point Codex at a separate Codex home. User skill directories under `~/.agents/skills` are linked even when the skill folder itself is a symlink. The session `HOME` does not copy the user's Codex config or credentials; child tools that look under `HOME` therefore do not see `~/.codex/config.toml`. Login still uses `CODEX_HOME`. Projected context files stay in the run workspace; Codex `developer_instructions` names those absolute workspace paths because cwd is the approved project.
- Because Codex session `HOME` is private, tools that keep credentials or config under `HOME`, including `gh`, `npm`, and `cargo`, do not automatically see the files in the real user home. Agent2Host links your Git settings into the session (`.gitconfig`, `.gitignore_global`, and `config`, `ignore`, and `attributes` from `.config/git`). It does not link `.config/git/credentials`. If you put a token inside `.gitconfig` itself, the session can read it.
- Codex sessions cannot read your `~/.ssh` folder. Git over SSH, such as `git push` to a `git@` address, therefore fails inside the session. Run it yourself outside the session. This is not a strict read limit: other private folders such as `~/.aws` and `~/.gnupg` stay readable.
- Required environment bindings that collide with protected launch keys such as `HOME`, `PATH`, `CODEX_HOME`, `KIRO_HOME`, or `CLAUDE_CONFIG_DIR`, or with variables that make programs load extra code or other settings, such as `BASH_ENV`, `LD_AUDIT`, `PYTHONSTARTUP`, `XDG_CONFIG_HOME`, or `GIT_SSH_COMMAND`, refuse the run. Optional collisions are omitted. Agent2Host does not silently drop a required binding and then claim it took effect. Secret wipe skips values shorter than 8 characters so ordinary words are not stripped from unrelated files; those short values can remain in leftover files until the workspace is deleted.
- Codex `features list` also parses compact `-cKEY=VALUE` and `-c=KEY=VALUE`. Agent2Host accepts only spaced `-c KEY=VALUE` pairs that match the generated config.
- Antigravity CLI launch arguments must match the generated plan exactly, including rejecting single-dash aliases such as `-add-dir` and `-settings`. `--mode` and settings `agentMode` must both be `accept-edits`.

## Names that a host does not accept

A host can drop a Skill or a tool, or use its own instead, without showing an error. `check` and `run` therefore look for these names first. The lists come from Claude Code 2.1.358, Kiro CLI 2.21.0, and Antigravity CLI 1.6.4; a later version can have more.

| Host | Skills | Tool servers | Tools |
| --- | --- | --- | --- |
| Claude Code | `claude-api`, `clear`, `eval-builder`, `loop`, `mcp`, `plugin`, `reload-plugins`, `ship`, `steward` | `claude-code-remote`, `claude-in-chrome`, `computer-use`, `ide`, `workspace` | At most 128 characters for `mcp__<server>__<tool>`. Characters other than letters, digits, `_`, and `-` count as `_`, and two tools of one server must still differ then. |
| Kiro CLI 2.x | — | `builtin` | At most 64 characters. Not the name of a Kiro tool, such as `read`, `write`, `shell`, `code`, `grep`, or `session`, and not the same name on two servers. Only letters, digits, and `_` count. |
| Antigravity CLI | — | — | Only letters, digits, `_`, and `-`, and at most 64 characters for `mcp_<server>_<tool>`. |
| Codex | — | — | No limit known. |

Only the tools in an Agent's `tools` list count, not the others that a server offers.

## What a warning does not mean

An allowed result is not a claim that all hosts behave identically. A warning is not a failed installation. A refusal does not mean the Agent System is invalid; it means the selected host cannot safely start that Agent under the current rules.
