package antigravity

import (
	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

type antigravityAdapter struct {
	look    adapter.LookPathFunc
	version adapter.VersionFunc
}

func New(look adapter.LookPathFunc, version adapter.VersionFunc) adapter.HostAdapter {
	return &antigravityAdapter{look: look, version: version}
}

func (a *antigravityAdapter) HostState() adapter.HostStateBinder { return a }

func (a *antigravityAdapter) DescribeAuth() adapter.AuthDescription {
	return adapter.AuthDescription{
		Profile: adapter.AuthProfileKey{
			Host:                adapter.HostAntigravityCLI,
			Provider:            "google",
			NativeAuthNamespace: "antigravity-cli",
		},
		// Use the user's installed Antigravity CLI login and ~/.gemini settings.
		// Do not redirect the native home.
		Topology:    adapter.AuthTopologyExternal,
		Concurrency: adapter.AuthConcurrencySafe,
	}
}

func (a *antigravityAdapter) BindForRun(adapter.AuthBindRequest) (adapter.AuthBindDirective, error) {
	return adapter.AuthBindDirective{}, nil
}

func (a *antigravityAdapter) FinalizeRun(adapter.AuthFinalizeRequest) (adapter.AuthFinalizeDirective, error) {
	return adapter.AuthFinalizeDirective{}, nil
}

func (a *antigravityAdapter) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{AdapterID: adapter.HostAntigravityCLI, HostID: adapter.HostAntigravityCLI, AdapterVersion: adapter.AdapterVersion}
}

func (a *antigravityAdapter) Probe() (adapter.ProbeResult, error) {
	return adapter.ProbeBinary(adapter.HostAntigravityCLI, "agy", a.look, a.version)
}

func (a *antigravityAdapter) Assess(run *space.ResolvedAgentRun, probe adapter.ProbeResult) (compatibility.Assessment, adapter.ControlIntent, error) {
	if run == nil {
		return compatibility.Assessment{}, adapter.ControlIntent{}, adapter.ErrNilRun
	}
	intent := antigravityIntent(run, probe)
	assess := adapter.Assess(run, probe, antigravityProfile(), intent, antigravitySecurityPolicy)
	return assess, intent, nil
}

func (a *antigravityAdapter) Project(run *space.ResolvedAgentRun, probe adapter.ProbeResult, report compatibility.Report, pctx adapter.ProjectionContext) (adapter.NativeProjectionPlan, adapter.LaunchPlan, error) {
	if err := adapter.RefuseIfNeeded(report); err != nil {
		return adapter.NativeProjectionPlan{}, adapter.LaunchPlan{}, err
	}
	if run == nil {
		return adapter.NativeProjectionPlan{}, adapter.LaunchPlan{}, adapter.ErrNilRun
	}
	files := adapter.ProjectSOPAndSkills(run, report, adapter.PrefixedSOP(SOPRel), adapter.SkillDir(SkillsDirRel), adapter.DestProjection)
	files = append(files, antigravityCardFile(run, report, pctx))
	lp := adapter.Launch(probe, "antigravity-cli:--agent")
	files, lp = projectAntigravity(run, report, files, lp)
	files = adapter.AppendSessionFileHints(files, []string{SOPRel}, run, report, true)
	lp.Secrets = antigravitySecretRefs(run, report)
	files = adapter.MarkExecutableFiles(files, run)
	np := adapter.NativeProjectionPlan{HostID: adapter.HostAntigravityCLI, Files: files, Layout: &adapter.DeliveryLayout{
		SkillDescriptions: adapter.IncludedSkillDescriptions(run, report),
		SOPRel:            AgentCardRel(run.AgentID), SkillsDir: SkillsDirRel, HintsRel: AgentCardRel(run.AgentID),
		HooksRel: HooksRel, MCPRel: AgentCardRel(run.AgentID),
	}}
	intent := antigravityIntent(run, probe)
	if err := ReconcilePlans(run, intent, report, np, lp, pctx); err != nil {
		return adapter.NativeProjectionPlan{}, adapter.LaunchPlan{}, err
	}
	return np, lp, nil
}

func antigravityProfile() adapter.Profile {
	return adapter.Profile{
		ActivationMode: "primary_native",
		SOPSupport:     "mapped", SkillSupport: "mapped", ContextSupport: "mapped",
		MCPSupport: "mapped", HookSupport: "mapped",
		IsolationScope: "agent", IsolationEnforce: "agent2host_enforced",
		// The role card turns off inherited tool servers and lists its own.
		MCPToolIsolationEnforce: "host_enforced",
		ApprovalGate:            "equal", ApprovalEnforce: "host_enforced",
		// --sandbox and enableTerminalSandbox are best-effort. Official docs say
		// both have no effect when the terminal sandbox is unavailable, and the
		// documented sandbox still allows workspace writes. Required read-only
		// or workspace sandboxes cannot be proven on this Host.
		SandboxSupport: "mapped", SandboxEnforce: "unknown",
		OutputSchemaSupport: "mapped", OutputValEnforce: "none",
	}
}

func antigravitySecurityPolicy(run *space.ResolvedAgentRun, probe adapter.ProbeResult, intent adapter.ControlIntent, p adapter.Profile) (compatibility.PolicyAssess, compatibility.PolicyAssess) {
	ceiling := PermissionsCeiling(run)
	grant, vs := adapter.PermissionPolicyFields(ceiling)
	permEnforce := adapter.PermissionsEnforcement(grant, intent)
	gate := antigravityApprovalGate(adapter.ShellExecuteDeclared(run))
	apprEnforce := adapter.ApprovalsEnforcement(gate, intent, p)

	permSupport := "mapped"
	// Network deny covers read_url/execute_url/download_url plus curl/wget/nc
	// command shapes. Other shell, MCP, and browser exits stay open.
	if ceiling != adapter.CeilingWithin || adapter.NetworkDenied(run) {
		permSupport = "approximate"
	}
	if !probe.Found {
		permSupport = "unsupported"
		grant = false
		vs = string(adapter.CeilingOvergrant)
		gate = ""
	}

	perm := compatibility.PolicyAssess{
		Support:               permSupport,
		Scope:                 "agent",
		Enforcement:           permEnforce,
		Confidence:            "documented",
		GrantSubseteqDeclared: &grant,
		CeilingVsDeclared:     vs,
	}
	appr := compatibility.PolicyAssess{
		Support:        "mapped",
		Scope:          "agent",
		Enforcement:    apprEnforce,
		Confidence:     "documented",
		GateVsDeclared: gate,
	}
	if !probe.Found {
		appr.Support = "unsupported"
	}
	return perm, appr
}

// Semantic only. Do not call reconcilePlansCommon here — Evaluation.Project owns that.
func ReconcilePlans(run *space.ResolvedAgentRun, intent adapter.ControlIntent, report compatibility.Report, np adapter.NativeProjectionPlan, lp adapter.LaunchPlan, pctx adapter.ProjectionContext) error {
	return reconcileSemanticAntigravity(run, intent, report, np, lp, pctx)
}
