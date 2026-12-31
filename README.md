# Agent2Host

**Write your agent once. Run it in Claude Code, Codex, Kiro, Antigravity CLI, or Grok Build CLI. Before it starts, see which of its rules that host can keep.**

An agent is more than a prompt. It has a procedure, skills, tools, hooks, and limits on what it may touch. Every host wants those in a different format and enforces them differently. Agent2Host keeps them in one folder, translates them for the host you pick, and tells you what does not carry over.

## One Agent, five hosts, three different answers

`ops-desk/deploy-guard` is an example Agent in this repository. It reviews deployments and must not change anything, so it requires a read-only sandbox. We ran `a2h check` on it for every supported host:

| Host | Answer | Why |
| --- | --- | --- |
| Codex | Ready to run | The required sandbox is available. Command rules you saved in Codex can still bypass it. |
| Claude Code | Review limits | Some tools may still reach the network. |
| Grok Build CLI | Review limits | Programs that ignore proxy settings can still connect. The project needs your trust. |
| Kiro | **Cannot run** | It cannot provide the required sandbox. |
| Antigravity CLI | **Cannot run** | The required sandbox cannot be verified. |

```text
$ a2h check ops-desk/deploy-guard --host kiro --project ~/projects/shop
Project  "/Users/you/projects/shop"
Cannot run ops-desk/deploy-guard in Kiro.
Kiro cannot provide the required sandbox.
```

A copied prompt or skill has no such check. These answers come from alpha.7 on macOS with Codex 0.180.0, Claude Code 2.1.358, Grok 2.0.25, Kiro 2.21.0, and Antigravity CLI 1.6.6. Your host versions and settings can change them, so run `check` on your own machine.

## Why use it

- **One definition.** Procedure, skills, context, MCP tools, hooks, and permissions live in one folder that you can put under version control.
- **No silent downgrade.** If a host cannot meet a required rule, Agent2Host refuses to start it. If a limit cannot be verified, it says so first.
- **Your host stays yours.** You keep its interface, your login, and your model choice. Session files are temporary, and Agent2Host does not write them into your own host folders.
- **The Agent you checked is the Agent you run.** `register` stores an exact snapshot. Later edits have no effect until you register again.

Use it if you move between hosts, share an agent with people who use a different one, or need to know whether a limit really holds. If you only want to open one host and talk, you do not need it.

## What it is not

It is not a chat app, a model, or a skill marketplace. It runs **one Agent per session**. It does not install the hosts or sign you in. It also cannot make every host equally strict: an ordinary session [may read files outside your project](docs/reference/hosts-and-limits.md#filesystem-read-limitation).

This is a public alpha, not a stable 1.0. The current release is `0.1.0-alpha.7`. See the [release notes](CHANGELOG.md).

```text
Folder on disk
    → register (snapshot on this machine)
    → check one named agent on one host
    → that host opens in the declared work root
```

## Before you start

1. You are on macOS or Linux. Real host sessions have been tested on macOS only; see [Install on Linux](docs/getting-started/install.md#linux).
2. You've installed and signed in to at least one of `claude`, `kiro-cli`, `codex`, `agy`, or `grok`.
3. You can use a normal terminal.

`a2h help` and `a2h <command> --help` print usage.

| Host | Id | Executable |
| --- | --- | --- |
| Claude Code | `claude-code` | `claude` |
| Kiro | `kiro` | `kiro-cli` |
| Codex | `codex` | `codex` |
| Antigravity CLI | `antigravity-cli` | `agy` |
| Grok Build CLI | `grok` | `grok` |

## Install

Homebrew is the recommended path. It installs only the Agent2Host binary.

```bash
brew install agent2host/tap/a2h
which a2h
a2h version
a2h help
```

Later: `brew update && brew upgrade a2h`.

Without Homebrew, download the archive for your machine from the [Releases page](https://github.com/agent2host/agent2host/releases). Copy the newest tag from that page, then:

| Machine | Archive suffix |
| --- | --- |
| Apple Silicon Mac | `darwin-arm64.tar.gz` |
| Intel Mac | `darwin-amd64.tar.gz` |
| Linux x86_64 | `linux-amd64.tar.gz` |
| Linux arm64 | `linux-arm64.tar.gz` |

```bash
# Paste the latest tag from the Releases page, then:
TAG=
mkdir -p "$HOME/bin"
curl -fL -o /tmp/a2h.tgz \
  "https://github.com/agent2host/agent2host/releases/download/${TAG}/a2h-${TAG}-darwin-arm64.tar.gz"
tar -xzf /tmp/a2h.tgz -C "$HOME/bin"
echo 'export PATH="$HOME/bin:$PATH"' >> ~/.zshrc
source ~/.zshrc
which a2h
a2h version
```

Linux: use the matching archive and add `$HOME/bin` in `~/.bashrc`. Every release also publishes `SHA256SUMS` for the same tag.

To build from source you need Go 1.22 or newer. After `go build -o a2h ./cmd/a2h` the binary is only in the current directory and prints `0.0.0-dev`. Use `./a2h` unless you copy it onto your `PATH`.

## Use it

Install first, then pick one path.

### 1. Try a bundled example

The folders under `test/systems/` are runnable examples. They are in the git clone, not in the release tarball.

```bash
git clone https://github.com/agent2host/agent2host.git
cd agent2host
a2h register ./test/systems/dev-studio
a2h list
a2h inspect dev-studio/release-notes
a2h check dev-studio/release-notes --host claude-code --project /absolute/path/to/a/project
a2h run dev-studio/release-notes --host claude-code --project /absolute/path/to/a/project
```

If you built from source here and did not copy `a2h` to `$HOME/bin`, use `./a2h`. Also available: `ops-desk`, `research-lab`.

When `run` is allowed, you talk to the host, not to a second Agent2Host window.

For **Grok Build CLI**, sign in with `grok` first. Check that `a2h help` lists `grok`. If your installed release predates this host, build from this checkout and use `./a2h`. Use an interactive terminal and an existing project you trust. This example needs read-only access, so its project must be outside system temporary folders.

```bash
a2h check dev-studio/release-notes --host grok --project /absolute/path/to/project
a2h run dev-studio/release-notes --host grok --project /absolute/path/to/project
```

Agent2Host asks separately whether to trust the project for this session. Review the trust scope before agreeing. Trust can cover the whole Git repository, including the main checkout of a linked worktree. `--accept-warnings` leaves this decision to you.

Read [Grok's session limits](docs/reference/hosts-and-limits.md#grok-build-cli) before using sensitive files. On macOS, Grok's network controls rely on proxy settings that some programs ignore.

### 2. Register a folder you already have

```bash
a2h register /absolute/path/to/your-agent-system
a2h list
a2h inspect <system-id>/<agent-id>
a2h check <system-id>/<agent-id> --host claude-code
a2h run <system-id>/<agent-id> --host claude-code
```

The name you run is **`system-id/agent-id` from the JSON**, not the folder name. After you register `./test/systems/dev-studio`, you run `dev-studio/release-notes`. `list` and `inspect` show the ids. `ops-desk/deploy-guard` shows a refusal: it requires a read-only sandbox that Agent2Host cannot prove on Kiro and Antigravity CLI.

`register` stores a snapshot and leaves your source files unchanged. Register the folder again to pick up edits. If a Skill already has [YAML frontmatter](docs/reference/source-format.md#skill-frontmatter), Agent2Host builds a fresh header from `system.json` for the session copy.

### 3. Write your own

An Agent System is one folder. JSON declares structure. Markdown declares behavior. Extra JSON keys are rejected. Do not put passwords, tokens, or `.env` files in this folder.

New systems use `agent2host/v1alpha2` and must declare `work_root`. Minimum that runs:

```text
demo-system/
├── system.json
├── agents/
│   └── demo.agent.json
└── sops/
    └── demo.sop.md
```

`system.json`:

```json
{
  "schema_version": "agent2host/v1alpha2",
  "kind": "AgentSystem",
  "id": "demo-system",
  "name": "Demo System",
  "version": "0.1.0",
  "agents": ["./agents/demo.agent.json"],
  "work_root": { "mode": "invocation" }
}
```

`agents/demo.agent.json` (agent files stay on `v1alpha1`):

```json
{
  "schema_version": "agent2host/v1alpha1",
  "kind": "Agent",
  "id": "demo",
  "name": "Demo Agent",
  "description": "A minimal Agent2Host example.",
  "sop": "./sops/demo.sop.md"
}
```

`sops/demo.sop.md` is ordinary Markdown. Then `a2h register ./demo-system` and run `demo-system/demo`. Skills, context, MCP, hooks, and permissions: [`docs/guides/write-your-first-system.md`](docs/guides/write-your-first-system.md) and [`docs/guides/add-capabilities.md`](docs/guides/add-capabilities.md). Those files are in the clone.

## Work root

The host does **not** work in the folder you registered from. `system.json` chooses one mode:

- **`invocation`** — `--project <dir>` if you pass it (that directory must already exist), otherwise the directory you are in. Used by `dev-studio`.
- **`fixed`** — a folder under the user's home from `path_from_home` (for example `Documents/notes` → `~/Documents/notes`). `run` cannot change it. `--project` is an error. `check` never creates a missing folder. `run` prints the absolute path and creates it only after the host is allowed to start.

Older systems still on `v1alpha1` with no `work_root` are treated as `invocation` for compatibility.

## What `check` and `run` tell you

`check` shows the project folder, whether the Agent can start, and any limits to review. Add `--verbose` to `check` or `run` for technical details.

In a terminal, `run` groups risks into one question. Review it if commands can change files outside the requested limits, tools could share credentials, or a hook might approve actions for you. A different way of loading the role or more frequent command approvals alone need no extra question on a tested version. A missing required safeguard blocks startup. See the [CLI reference](docs/reference/cli.md#run) for scripts and JSON output.

Codex can remember commands you previously allowed. Matching commands may run outside its sandbox without asking. Personal rules alone get a reminder. Review any [project or system rules](docs/guides/permissions-and-safety.md#shell-approvals) before confirming.

Agent2Host does not guarantee that every supported host can strictly limit what the agent may read. An ordinary `run` may allow reads outside the work root. If you need that guarantee, pass `--require-strict-read`. If Agent2Host cannot prove the limit holds, it refuses to start.

## Commands

```bash
a2h help
a2h run --help
a2h register ./path/to/demo-system
a2h list
a2h inspect demo-system/demo
a2h check demo-system/demo --host claude-code [--project dir]
a2h run demo-system/demo --host claude-code [--project dir]
a2h remove demo-system
a2h clean
a2h version
```

Registered systems live under `~/.a2h/` by default. For a separate trial, use a dedicated directory such as `--home ~/.a2h-trial` or set `A2H_HOME`. Choose a [work root](docs/guides/work-roots.md) outside that data directory. Preview cleanup of recognized run leftovers and expired records with `a2h clean --dry-run`.

## More detail in this repository

These pages are files in the clone under `docs/`. They are not required to finish install and the first `run` above. The same pages are also at https://agent2host.github.io/agent2host/. Use the clone if you are offline; do not treat the website as the only manual.

- [Install (other platforms, checksums, source)](docs/getting-started/install.md)
- [First run](docs/getting-started/first-run.md)
- [Write a System](docs/guides/write-your-first-system.md)
- [Skills, context, MCP, hooks, secrets](docs/guides/add-capabilities.md)
- [Permissions](docs/guides/permissions-and-safety.md)
- [Work roots](docs/guides/work-roots.md)
- [CLI](docs/reference/cli.md)
- [Format](docs/reference/source-format.md)
- [Hosts and limits](docs/reference/hosts-and-limits.md)

## License

Apache License 2.0. See [LICENSE](LICENSE).
