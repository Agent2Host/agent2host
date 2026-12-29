package codex

import (
	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/space"
)

// SessionNetwork reports the generated Codex permission profile.
// Official key: permissions.<name>.network.enabled
// (https://developers.openai.com/codex/permissions).
func SessionNetwork(run *space.ResolvedAgentRun) adapter.SessionEffect {
	if adapter.NetworkDenied(run) {
		return adapter.EffectDeny
	}
	return adapter.EffectSilent
}

func PermissionsCeiling(run *space.ResolvedAgentRun) adapter.CeilingResult {
	if run == nil {
		return adapter.ComparePermissions(run, adapter.SessionFacts{Network: adapter.EffectUnknown})
	}
	return adapter.ComparePermissions(run, adapter.SessionFacts{Network: SessionNetwork(run)})
}

// ApprovalGateVsDeclared compares the Codex approval policy with the Agent's.
// Codex has no policy that asks before every command: on-request runs
// sandboxed commands without asking. That is weaker than "always".
func ApprovalGateVsDeclared(shell string) string {
	switch shell {
	case "never", "on_boundary":
		return "equal"
	default:
		return "weaker"
	}
}
