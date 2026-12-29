// Package grok launches Grok Build in its interactive terminal. Session state
// lives in an isolated GROK_HOME, separate from the user's installation.
package grok

import (
	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

type host struct {
	look    adapter.LookPathFunc
	version adapter.VersionFunc
}

func New(look adapter.LookPathFunc, version adapter.VersionFunc) adapter.HostAdapter {
	return &host{look: look, version: version}
}

func (h *host) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{HostID: adapter.HostGrok, AdapterID: adapter.HostGrok, AdapterVersion: adapter.AdapterVersion}
}

func (h *host) Probe() (adapter.ProbeResult, error) {
	return adapter.ProbeBinary(adapter.HostGrok, "grok", h.look, h.version)
}

func (h *host) HostState() adapter.HostStateBinder {
	return adapter.NoopHostState{Desc: adapter.AuthDescription{
		Profile:  adapter.AuthProfileKey{Host: adapter.HostGrok, Provider: "xai", NativeAuthNamespace: "grok"},
		Topology: adapter.AuthTopologyExternal, Concurrency: adapter.AuthConcurrencyUnverified,
	}}
}

func intentFor(run *space.ResolvedAgentRun, probe adapter.ProbeResult) adapter.ControlIntent {
	var c adapter.ControlIntent
	if run == nil || !probe.Found {
		return c
	}
	c.Controls = []adapter.PlannedControl{
		{Kind: adapter.ControlSandbox, Via: adapter.ViaLaunchArg, Rel: "--sandbox", Derivation: "Grok session sandbox profile"},
		{Kind: adapter.ControlPermissions, Via: adapter.ViaProjectionFile, Rel: RequirementsRel, Derivation: "Grok sandbox and tool restrictions"},
		{Kind: adapter.ControlApprovals, Via: adapter.ViaProjectionFile, Rel: RequirementsRel, Derivation: "Grok permission.ask and disabled approval bypass"},
	}
	for _, id := range adapter.SortedMCPServerIDs(run) {
		c.Controls = append(c.Controls, adapter.PlannedControl{
			Kind: adapter.ControlMCP, ID: id, Via: adapter.ViaProjectionFile, Rel: RequirementsRel,
			Derivation: "Grok managed server command list and MCPTool rules",
		})
	}
	for _, b := range adapter.IncludedHookBindings(adapter.HostGrok, run, compatibility.Report{}) {
		c.Controls = append(c.Controls, adapter.PlannedControl{
			Kind: adapter.ControlHook, ID: b.Ref, Via: adapter.ViaProjectionFile, Rel: HooksRel,
			Derivation: "Grok session hook file",
		})
	}
	adapter.AppendEnvironmentSecrets(&c, run)
	adapter.AppendMCPSecrets(&c, run)
	adapter.AppendHookSecrets(&c, run)
	adapter.MarkUnverifiedProcessEnvSecrets(&c)
	return c
}

func (h *host) Assess(run *space.ResolvedAgentRun, probe adapter.ProbeResult) (compatibility.Assessment, adapter.ControlIntent, error) {
	if run == nil {
		return compatibility.Assessment{}, adapter.ControlIntent{}, adapter.ErrNilRun
	}
	intent := intentFor(run, probe)
	profile := adapter.Profile{
		// The daemon rejects --agent and managed inference rejects a
		// replacement system prompt. Use session rules for the role.
		ActivationMode: "primary_mapped",
		SOPSupport:     "mapped", SkillSupport: "mapped", ContextSupport: "mapped",
		MCPSupport: "mapped", HookSupport: "approximate",
		IsolationScope: "agent", IsolationEnforce: "agent2host_enforced",
		MCPToolIsolationEnforce: "host_enforced",
		ApprovalEnforce:         "host_enforced",
		SandboxSupport:          "mapped", SandboxEnforce: "host_enforced",
		// --json-schema is for single-turn print mode only.
		OutputSchemaSupport: "mapped", OutputValEnforce: "none",
	}
	return adapter.Assess(run, probe, profile, intent, securityPolicy), intent, nil
}

// Grok uses a proxy for child processes on macOS. Suppressing web tools and
// checking shell commands does not establish complete network isolation.
func SessionNetwork(run *space.ResolvedAgentRun) adapter.SessionEffect {
	if adapter.NetworkDenied(run) {
		return adapter.EffectUnknown
	}
	// Grok classifies web_search as a read-only tool and permits it
	// without approval when the Agent has requested network access.
	return adapter.EffectSilent
}

func PermissionsCeiling(run *space.ResolvedAgentRun) adapter.CeilingResult {
	return adapter.ComparePermissions(run, adapter.SessionFacts{Network: SessionNetwork(run)})
}

func securityPolicy(run *space.ResolvedAgentRun, probe adapter.ProbeResult, c adapter.ControlIntent, p adapter.Profile) (compatibility.PolicyAssess, compatibility.PolicyAssess) {
	grant, vs := adapter.PermissionPolicyFields(PermissionsCeiling(run))
	// Grok reads project instructions independently of the built-in file
	// tools. A tool denylist alone cannot implement an empty read scope.
	if !adapter.FSReadAllowed(run) || !probe.Found {
		grant, vs = adapter.PermissionPolicyFields(adapter.CeilingOvergrant)
	}
	// The Bash ask rule also covers built-in read-only shortcuts. We have
	// checked recurring prompts without remembered grants on this build
	// only. Other versions cannot promise per-command approval.
	gate := "stricter"
	if adapter.ShellExecuteDeclared(run) == "always" {
		switch probe.HostVersion {
		case "grok 2.0.25 (d45bc0d81417, public 1.0.116) [unified]", "2.0.25-test":
			gate = "equal"
		default:
			gate = "weaker"
		}
	}
	perm := compatibility.PolicyAssess{
		Support: "approximate", Scope: "agent", Confidence: "documented",
		Enforcement:           adapter.PermissionsEnforcement(grant, c),
		GrantSubseteqDeclared: &grant, CeilingVsDeclared: vs,
	}
	appr := compatibility.PolicyAssess{
		Support: "mapped", Scope: "agent", Confidence: "documented",
		Enforcement: adapter.ApprovalsEnforcement(gate, c, p), GateVsDeclared: gate,
	}
	if !probe.Found {
		perm.Support, appr.Support, appr.GateVsDeclared = "unsupported", "unsupported", ""
	}
	return perm, appr
}
