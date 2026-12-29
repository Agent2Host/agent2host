package antigravity

import (
	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/space"
)

// SessionNetwork reports the generated Antigravity network rules.
// Official model: permissions allow/ask/deny action(target)
// (https://antigravity.google/docs/permissions/).
// Deny covers read_url/execute_url/download_url plus curl/wget/nc command
// shapes. Other shell, MCP, and browser exits are not proven closed.
func SessionNetwork(run *space.ResolvedAgentRun) adapter.SessionEffect {
	if !adapter.NetworkDenied(run) {
		return adapter.EffectAsk
	}
	return adapter.EffectUnknown
}

func PermissionsCeiling(run *space.ResolvedAgentRun) adapter.CeilingResult {
	return adapter.ComparePermissions(run, adapter.SessionFacts{Network: SessionNetwork(run)})
}

func antigravityApprovalGate(string) string {
	return "equal"
}
