package kiro

import (
	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

type kiroAdapter struct {
	look    adapter.LookPathFunc
	version adapter.VersionFunc
}

func New(look adapter.LookPathFunc, version adapter.VersionFunc) adapter.HostAdapter {
	return &kiroAdapter{look: look, version: version}
}

func (a *kiroAdapter) HostState() adapter.HostStateBinder { return a }

func (a *kiroAdapter) DescribeAuth() adapter.AuthDescription {
	return adapter.AuthDescription{
		Profile: adapter.AuthProfileKey{
			Host:                adapter.HostKiro,
			Provider:            "kiro",
			NativeAuthNamespace: "external-session",
		},
		Topology:       adapter.AuthTopologyExternal,
		Concurrency:    adapter.AuthConcurrencySafe,
		ExecSecretEnvs: []string{"KIRO_API_KEY"},
	}
}

func (a *kiroAdapter) BindForRun(adapter.AuthBindRequest) (adapter.AuthBindDirective, error) {
	return adapter.AuthBindDirective{}, nil
}

func (a *kiroAdapter) FinalizeRun(adapter.AuthFinalizeRequest) (adapter.AuthFinalizeDirective, error) {
	return adapter.AuthFinalizeDirective{}, nil
}

func (a *kiroAdapter) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{AdapterID: adapter.HostKiro, HostID: adapter.HostKiro, AdapterVersion: adapter.AdapterVersion}
}

func (a *kiroAdapter) Probe() (adapter.ProbeResult, error) {
	return adapter.ProbeBinary(adapter.HostKiro, "kiro-cli", a.look, a.version)
}

func (a *kiroAdapter) Assess(run *space.ResolvedAgentRun, probe adapter.ProbeResult) (compatibility.Assessment, adapter.ControlIntent, error) {
	if run == nil {
		return compatibility.Assessment{}, adapter.ControlIntent{}, adapter.ErrNilRun
	}
	intent := kiroIntent(run, probe)
	assess := adapter.Assess(run, probe, kiroProFile(probe), intent, kiroSecurityPolicy)
	assess = kiroAssessSOP(assess, probe)
	return assess, intent, nil
}

func (a *kiroAdapter) Project(run *space.ResolvedAgentRun, probe adapter.ProbeResult, report compatibility.Report, pctx adapter.ProjectionContext) (adapter.NativeProjectionPlan, adapter.LaunchPlan, error) {
	if err := adapter.RefuseIfNeeded(report); err != nil {
		return adapter.NativeProjectionPlan{}, adapter.LaunchPlan{}, err
	}
	if run == nil {
		return adapter.NativeProjectionPlan{}, adapter.LaunchPlan{}, adapter.ErrNilRun
	}
	files := adapter.ProjectSOPAndSkills(run, report, adapter.PrefixedSOP(SOPRel), adapter.SkillDir(SkillsDirRel), adapter.DestNativeHome)
	files = adapter.AppendSessionFileHints(files, []string{SOPRel}, run, report, true)
	files = adapter.AppendOwnFiles(files, []string{SOPRel}, run, report)
	lp := adapter.Launch(probe, "kiro:--agent")
	files, lp = projectKiro(run, report, files, lp, probe.Capabilities, pctx)
	lp.Secrets = kiroSecretRefs(run, report)
	files = adapter.MarkExecutableFiles(files, run)
	np := adapter.NativeProjectionPlan{HostID: adapter.HostKiro, Files: files, Layout: &adapter.DeliveryLayout{
		SkillDescriptions: adapter.IncludedSkillDescriptions(run, report),
		SkillClass:        adapter.DestNativeHome,
		SOPRel:            SOPRel, SkillsDir: SkillsDirRel, HintsRel: AgentsDirRel + "/" + run.AgentID + ".json",
		HooksRel: AgentsDirRel + "/" + run.AgentID + ".json", MCPRel: AgentsDirRel + "/" + run.AgentID + ".json",
	}}
	intent := kiroIntent(run, probe)
	if err := ReconcilePlans(run, intent, report, np, lp, pctx); err != nil {
		return adapter.NativeProjectionPlan{}, adapter.LaunchPlan{}, err
	}
	return np, lp, nil
}

func kiroSecretRefs(run *space.ResolvedAgentRun, report compatibility.Report) []adapter.SecretRef {
	refs := adapter.SecretRefs(run, report)
	for i := range refs {
		if !adapter.HostProcessConsumer(refs[i].Consumer) {
			refs[i].DeliverProcessEnv = true
		}
	}
	return refs
}

func kiroProFile(probe adapter.ProbeResult) adapter.Profile {
	sandboxSupport, sandboxEnforce := "unsupported", "none"
	if probe.Capabilities.Dialect == adapter.DialectKiroAgentJSONV3 {
		sandboxSupport, sandboxEnforce = "mapped", "unknown"
	}
	return adapter.Profile{
		ActivationMode: "primary_native",
		SOPSupport:     "mapped", SkillSupport: "mapped", ContextSupport: "mapped",
		MCPSupport: "mapped", HookSupport: "mapped",
		IsolationScope: "agent", IsolationEnforce: "agent2host_enforced",
		MCPToolIsolationEnforce: "host_enforced",
		ApprovalGate:            "equal", ApprovalEnforce: "host_enforced",
		// CLI 2.x has no OS sandbox. CLI 3.x reads sandbox.json, but no real
		// session has shown that it is enforced, so it stays unknown.
		SandboxSupport: sandboxSupport, SandboxEnforce: sandboxEnforce,
		OutputSchemaSupport: "mapped", OutputValEnforce: "none",
	}
}

func kiroSecurityPolicy(run *space.ResolvedAgentRun, probe adapter.ProbeResult, intent adapter.ControlIntent, p adapter.Profile) (compatibility.PolicyAssess, compatibility.PolicyAssess) {
	ceiling := PermissionsCeiling(run)
	grant, vs := adapter.PermissionPolicyFields(ceiling)
	permEnforce := adapter.PermissionsEnforcement(grant, intent)
	gate := kiroApprovalGateVsDeclared(adapter.ShellExecuteDeclared(run))
	apprEnforce := adapter.ApprovalsEnforcement(gate, intent, p)

	permSupport := "approximate"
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
	return reconcileSemanticKiro(run, intent, report, np, lp, pctx)
}
