# Release notes

## 0.1.0-alpha.7 (2026-12-29)

- Startup messages now group session limits into one question. Grok asks only for project trust when that is the only decision.
- Codex warns when saved rules may let commands run outside the sandbox without asking. Personal rules alone get a reminder. Project and system rules that may grant access require confirmation.
- **Scripts upgrading from alpha.6** may now stop with exit code `1` even when the compatibility report says `allowed`. This can happen when tools share credentials, Kiro commands can exceed file limits, or local settings can approve actions. Review the messages from `a2h check` on stderr. Pass `--accept-warnings` to `a2h run` only if you accept those limits. It cannot override a refusal or grant Grok project trust.

[Full notes for alpha.7](https://github.com/Agent2Host/agent2host/releases/tag/v0.1.0-alpha.7)

## 0.1.0-alpha.6 (2026-12-29)

- Grok Build CLI is the fifth supported host. `run` asks separately before it trusts a project for the session.
- Grok sessions keep selected Git settings, including your identity, global ignores, standard Git LFS filters, hooks, and line endings.
- An invalid output schema now reports `SRC-OUT-META`. An external schema reference that cannot be loaded reports `SRC-OUT-REF`.

[Full notes for alpha.6](https://github.com/Agent2Host/agent2host/releases/tag/v0.1.0-alpha.6)

## 0.1.0-alpha.5 (2026-12-28)

- Antigravity CLI is a supported host.
- Skill documents can keep their YAML frontmatter. The session copy takes its identity from `system.json`, and `register` warns about conflicts and ignored fields.
- Text such as `$A2H_HOME` in your files reaches the host unchanged. The delivered content is checked against the registered snapshot.
- Cleanup and recovery leave directories and files alone when Agent2Host does not recognize them.
- **Before upgrading:** `--home` must name a new, empty, or existing Agent2Host data directory.

[Full notes for alpha.5](https://github.com/Agent2Host/agent2host/releases/tag/v0.1.0-alpha.5)

## 0.1.0-alpha.1 to 0.1.0-alpha.4 (September to December 2026)

First public builds, for Claude Code, Kiro, and Codex. See the [release list](https://github.com/Agent2Host/agent2host/releases).
