package kiro

import (
	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/space"
)

// SessionNetwork reports the generated Kiro network scope.
// Native web tools stay available. Denied network blocks web_fetch/web_search
// URLs and adds CLI 2.x deniedCommands for curl/wget/nc/ncat command shapes.
// Those rules are full-string matches for the generated command forms only.
// Other shell, MCP, and absolute-path exits are not proven closed.
func SessionNetwork(run *space.ResolvedAgentRun) adapter.SessionEffect {
	if !adapter.NetworkDenied(run) {
		return adapter.EffectSilent
	}
	return adapter.EffectUnknown
}

func PermissionsCeiling(run *space.ResolvedAgentRun) adapter.CeilingResult {
	if run == nil {
		return adapter.ComparePermissions(run, adapter.SessionFacts{Network: adapter.EffectUnknown})
	}
	return adapter.ComparePermissions(run, adapter.SessionFacts{Network: SessionNetwork(run)})
}

func kiroApprovalGateVsDeclared(string) string {
	return "equal"
}
