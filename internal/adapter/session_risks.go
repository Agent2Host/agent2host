package adapter

import (
	"strings"

	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

// SessionRisks captures decisions that the compatibility report alone cannot
// express. The CLI binds consent to these facts, never to the displayed text.
// Only a fingerprint of external approval settings goes into the launch plan.
type SessionRisks struct {
	KiroShell         bool       `json:"kiro_shell,omitempty"`
	SharedCredentials bool       `json:"shared_credentials,omitempty"`
	ApprovalHooks     string     `json:"approval_hooks,omitempty"`
	CodexRules        CodexRules `json:"codex_rules,omitempty"`
}

// A personal command rule is an existing user choice. Bind it to this
// launch and show it, but do not ask again solely because of that choice.
func (r SessionRisks) RequiresConfirmation() bool {
	if rules := r.CodexRules; rules.User && !rules.Project && !rules.System {
		r.CodexRules = CodexRules{}
	}
	return r != (SessionRisks{})
}

// SessionRisksFor collects the facts known before inspecting local settings.
func SessionRisksFor(run *space.ResolvedAgentRun, r compatibility.Report) SessionRisks {
	if r.Decision == "refused" {
		return SessionRisks{}
	}
	return SessionRisks{
		KiroShell:         r.Host.ID == HostKiro && r.Security.Sandbox.Support == "unsupported" && ShellExecuteDeclared(run) == "never",
		SharedCredentials: sharesCredentials(r),
	}
}

// A session warning must never expose credential names or values.
func sharesCredentials(report compatibility.Report) bool {
	keep := IncludedMCPServers(report)
	hooks := IncludedHooks(report)
	for _, item := range report.Security.SecretIsolation.Items {
		if item.Enforcement != "unknown" || item.Scope != "agent" {
			continue
		}
		if id, ok := strings.CutPrefix(item.Consumer, "/mcp_servers/"); ok {
			if len(report.Capabilities.MCP.Items) > 0 && !keep[id] {
				continue
			}
		} else if strings.HasPrefix(item.Consumer, "/hooks/") {
			if len(report.Capabilities.Hooks.Items) > 0 && !hooks[item.Consumer] {
				continue
			}
		} else {
			continue
		}
		return true
	}
	return false
}
