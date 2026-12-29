# Release notes

## Unreleased

- Startup messages now group session limits into one question. Grok asks only for project trust when that is the only decision.
- Codex warns when saved rules may let commands run outside the sandbox without asking. Personal rules alone get a reminder. Project and system rules that may grant access require confirmation.
- **Scripts upgrading from alpha.6** may now stop with exit code `1` even when the compatibility report says `allowed`. This can happen when tools share credentials, Kiro commands can exceed file limits, or local settings can approve actions. Review the messages from `a2h check` on stderr. Pass `--accept-warnings` to `a2h run` only if you accept those limits. It cannot override a refusal or grant Grok project trust.
