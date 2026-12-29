package adapter

import (
	"errors"
	"fmt"

	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

var ErrNilRun = errors.New("adapter: nil ResolvedAgentRun")

// Outcome is Select → Probe → Assess → Evaluate → (optional) Project.
type Outcome struct {
	Risks        SessionRisks
	Report       compatibility.Report
	Plans        *Plans
	Probe        ProbeResult
	RefuseReason string
	Notices      []string
}

// Evaluation is the pipeline stopped before Project. Execute-bound
// callers apply warning policy, then Project.
type Evaluation struct {
	Risks   SessionRisks
	Adapter HostAdapter
	Probe   ProbeResult
	Report  compatibility.Report
	Intent  ControlIntent
	// RefuseReason explains a refusal that the Report has no field for.
	RefuseReason string
	// ForeignMCP are undeclared tool servers that this session has to turn off
	// by name. Only Codex needs that.
	ForeignMCP []ForeignServer
	// OutsideRole is a file that can add a role to this session. Only
	// Antigravity CLI needs that.
	OutsideRole string
	// TurnedOff is what the session turns off besides tool servers.
	TurnedOff []string
	// Notices are facts about this folder that the user should know first.
	Notices []string
}

// EvaluatePipeline runs Select → Probe → Assess → Evaluate. It does not Project.
func EvaluatePipeline(reg *Registry, hostID string, run *space.ResolvedAgentRun, pctx ProjectionContext, a2hVersion string, policy RunPolicy) (Evaluation, error) {
	a, err := reg.Select(hostID)
	if err != nil {
		return Evaluation{}, err
	}
	if run == nil {
		return Evaluation{}, ErrNilRun
	}
	probe, err := a.Probe()
	if err != nil {
		return Evaluation{}, err
	}
	assess, intent, err := a.Assess(run, probe)
	if err != nil {
		return Evaluation{}, err
	}
	req, err := compatibility.BuildRequirement(run)
	if err != nil {
		return Evaluation{}, err
	}
	env := compatibility.Envelope{
		SchemaVersion:     "agent2host/compatibility-report/v1alpha1",
		Agent2HostVersion: a2hVersion,
		Subject: compatibility.Subject{
			SystemID: run.SystemID, AgentID: run.AgentID, Revision: run.ArtifactRevision,
		},
		Host:    compatibility.HostRef{ID: probe.HostID, Version: probe.HostVersion},
		Adapter: compatibility.AdapterRef{ID: a.Descriptor().AdapterID, Version: a.Descriptor().AdapterVersion},
		Probe:   compatibility.Probe{Fingerprint: probe.Fingerprint},
	}
	if env.Subject.Revision == "" {
		env.Subject.Revision = "sha256:" + fmt.Sprintf("%064d", 0)
	}
	if env.Host.Version == "" {
		env.Host.Version = "unknown"
	}
	report := compatibility.Evaluate(env, req, assess)
	report = ApplyRunPolicy(report, probe, hostID, pctx, policy)
	ev := Evaluation{Adapter: a, Probe: probe, Report: report, Intent: intent, Risks: SessionRisksFor(run, report)}
	if probe.Found {
		ev.RefuseReason, ev.Notices = nameNotes(hostID, run, report)
	}
	if probe.Problem != "" {
		ev.RefuseReason = probe.Problem
	}
	if report.Decision == "refused" || pctx.SessionWorkRoot == "" || !probe.Found {
		return ev, nil
	}
	in := PreflightFor(run, report, probe, pctx)
	ev.ForeignMCP, err = SessionPreflight(in)
	var notices []string
	if err == nil {
		ev.TurnedOff, notices, ev.Risks.ApprovalHooks, err = sessionSwitches(in)
	}
	if err == nil && in.HostID == HostCodex {
		ev.Risks.CodexRules, err = codexRules(in, "/etc/codex")
	}
	if errors.Is(err, ErrSessionConflict) {
		ev.Report.Decision = "refused"
		ev.RefuseReason = SafeRefuseReason(err)
		return ev, nil
	}
	ev.OutsideRole = antigravityOutsideRole(in)
	ev.Notices = append(ev.Notices, notices...)
	return ev, err
}

// PreflightFor names what this run would load, from the same report that
// decides which parts are included.
func PreflightFor(run *space.ResolvedAgentRun, report compatibility.Report, probe ProbeResult, pctx ProjectionContext) PreflightInput {
	in := PreflightInput{
		HostID: probe.HostID, HostVersion: probe.HostVersion, Executable: probe.Executable, WorkRoot: pctx.SessionWorkRoot,
		UserHome: pctx.UserHome, AgentID: run.AgentID, MCPServers: IncludedMCPServerIDs(run, report),
		AskEveryCommand: ShellExecuteDeclared(run) == "always", ReadOnly: !FSWriteAllowed(run),
	}
	keep := IncludedSkills(report)
	for _, sk := range run.Skills {
		if keep[sk.ID] {
			in.SkillIDs = append(in.SkillIDs, sk.ID)
		}
	}
	return in
}

// Project emits plans for this Evaluation. Refused reports must not Project.
func (e Evaluation) Project(run *space.ResolvedAgentRun, pctx ProjectionContext) (Plans, error) {
	if e.Adapter == nil {
		return Plans{}, errors.New("adapter: empty evaluation")
	}
	pctx.ForeignMCPServers, pctx.OutsideRoles, pctx.TurnedOff = e.ForeignMCP, e.OutsideRole != "", e.TurnedOff
	run = withIncludedTools(run, e.Report)
	np, lp, err := e.Adapter.Project(run, e.Probe, e.Report, pctx)
	if err != nil {
		return Plans{}, err
	}
	lp.Risks = e.Risks
	lp.AskEveryCommand, lp.TurnedOff = ShellExecuteDeclared(run) == "always", e.TurnedOff
	if np.Files, err = CoalesceProjectionFiles(np.Files); err != nil {
		return Plans{}, err
	}
	// Sole common reconcile (Evaluate intent). Adapters and FixtureDriver must not call it.
	if err := ReconcilePlansCommon(e.Intent, e.Report, np, lp); err != nil {
		return Plans{}, err
	}
	plans := Plans{Projection: np, Launch: lp}
	if err := CheckProjectedDelivery(run, e.Report, plans); err != nil {
		return Plans{}, err
	}
	return plans, nil
}

// CheckPlans asks the Host itself whether it accepts these plans and would
// load only what the Agent declares.
func (e Evaluation) CheckPlans(plans Plans, pctx ProjectionContext) error {
	if err := LoadCheck(e.Probe, plans); err != nil {
		return err
	}
	return VerifyPlannedSession(e.Probe, plans, pctx)
}

// RunPipeline is the check path: Evaluate, then pure-Project when not refused.
// Execute-bound callers must use EvaluatePipeline + warning policy instead.
func RunPipeline(reg *Registry, hostID string, run *space.ResolvedAgentRun, pctx ProjectionContext, a2hVersion string, policy RunPolicy) (Outcome, error) {
	ev, err := EvaluatePipeline(reg, hostID, run, pctx, a2hVersion, policy)
	if err != nil {
		return Outcome{}, err
	}
	out := Outcome{Risks: ev.Risks, Report: ev.Report, Probe: ev.Probe, RefuseReason: ev.RefuseReason, Notices: ev.Notices}
	if ev.Report.Decision == "refused" {
		return out, nil
	}
	plans, err := ev.Project(run, pctx)
	if err != nil {
		if errors.Is(err, ErrDeliveryIncomplete) {
			out.Report.Decision = "refused"
			out.RefuseReason = SafeRefuseReason(err)
			return out, nil
		}
		return out, err
	}
	if err := ev.CheckPlans(plans, pctx); err != nil {
		out.Report.Decision = "refused"
		out.RefuseReason = SafeRefuseReason(err)
		return out, nil
	}
	out.Plans = &plans
	return out, nil
}
