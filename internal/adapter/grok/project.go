package grok

import (
	"fmt"
	"path"
	"strings"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

const (
	ConfigRel       = adapter.GrokHomeRel + "/config.toml"
	RequirementsRel = adapter.GrokHomeRel + "/requirements.toml"
	InstructionsRel = adapter.GrokHomeRel + "/rules/a2h.md"
	HooksRel        = adapter.GrokHomeRel + "/hooks/a2h.json"
	SkillsDirRel    = adapter.GrokHomeRel + "/skills"
)

// The daemon and managed inference both load home rules. A dedicated
// GROK_HOME keeps this rule local to the session.
func sessionFiles(run *space.ResolvedAgentRun, report compatibility.Report) []adapter.ProjectionFile {
	files := adapter.ProjectSOPAndSkills(run, report, adapter.PrefixedSOP(InstructionsRel), adapter.SkillDir(SkillsDirRel), adapter.DestProjection)
	if !adapter.SOPIncluded(report) || run.SOP == "" {
		files = append(files, adapter.ProjectionFile{RelPath: InstructionsRel, Class: adapter.DestProjection})
	}
	files = adapter.BannerSOPFiles(files, InstructionsRel, run)
	keep := adapter.IncludedSkills(report)
	for i := range files {
		f := &files[i]
		if f.RelPath != InstructionsRel {
			continue
		}
		if !adapter.FSWriteAllowed(run) {
			f.Content = append(f.Content, "\n\nThe project folder "+adapter.WorkingDirToken+" is read-only. Report proposed changes in your response.\n"...)
		}
		// Link the session Skills from the role as well as the native catalog.
		if len(keep) > 0 {
			f.Content = append(f.Content, "\n\n## Skills for this agent\n"...)
			for _, sk := range run.Skills {
				if !keep[sk.ID] {
					continue
				}
				start := len(f.Content)
				f.Content = append(f.Content, "- "+sk.ID+": "+strings.Join(strings.Fields(sk.Description), " ")+"\n"...)
				f.Preserve(start, len(f.Content))
				f.Content = append(f.Content, "  "+adapter.WorkspaceToken+"/"+adapter.SkillDir(SkillsDirRel)(sk.ID)+"\n"...)
			}
		}
		break
	}
	files = adapter.AppendSessionFileHints(files, []string{InstructionsRel}, run, report, true)
	files = adapter.AppendOwnFiles(files, []string{InstructionsRel}, run, report)
	if adapter.FSWriteAllowed(run) {
		return adapter.AppendProjectFolderNote(files, InstructionsRel)
	}
	return files
}

func launch(run *space.ResolvedAgentRun, probe adapter.ProbeResult, report compatibility.Report) adapter.LaunchPlan {
	lp := adapter.Launch(probe, "grok:rules")
	lp.ReadOnly = !adapter.FSWriteAllowed(run)
	lp.Args = []string{
		"--sandbox", "a2h", "--permission-mode", "default",
		"--no-memory", "--no-leader", "--no-subagents",
	}
	// Disable independent execution and MCP resource channels. The only
	// portable MCP surface is the explicit set of tools for each server.
	remove := []string{"Execute", "SendFeedback", "ListMcpResources", "FetchMcpResource"}
	if adapter.NetworkDenied(run) {
		lp.Args = append(lp.Args, "--disable-web-search")
		remove = append(remove, "XSearch")
	}
	if adapter.NetworkDenied(run) || !adapter.FSWriteAllowed(run) || !adapter.FSReadAllowed(run) {
		remove = append(remove, "GenerateImage", "GenerateVideo")
	}
	if !adapter.FSWriteAllowed(run) {
		// In the unified CLI, capitalized Write is a display name. The
		// lower-case tool ID and StrReplace cover both versions of the editor.
		remove = append(remove, "Delete", "write", "StrReplace", "EditNotebook", "search_replace")
	}
	lp.Args = append(lp.Args, "--disallowed-tools", strings.Join(remove, ","))
	lp.Env = map[string]string{
		"HOME":           adapter.PrivateToken + "/" + adapter.GrokUserHomeRel,
		"GROK_HOME":      adapter.WorkspaceToken + "/" + adapter.GrokHomeRel,
		"GROK_AUTH_PATH": adapter.UserHomeToken + "/.grok/auth.json",
		"GROK_WORKFLOWS": "0", "GROK_SHARED_DAEMON": "0", "GROK_REMEMBER_TOOL_APPROVALS": "0",
	}
	lp.Secrets = adapter.SecretRefs(run, report)
	for i := range lp.Secrets {
		if !adapter.HostProcessConsumer(lp.Secrets[i].Consumer) {
			lp.Secrets[i].DeliverProcessEnv = true
		}
	}
	return lp
}

func (h *host) Project(run *space.ResolvedAgentRun, probe adapter.ProbeResult, report compatibility.Report, pctx adapter.ProjectionContext) (adapter.NativeProjectionPlan, adapter.LaunchPlan, error) {
	if err := adapter.RefuseIfNeeded(report); err != nil {
		return adapter.NativeProjectionPlan{}, adapter.LaunchPlan{}, err
	}
	if run == nil {
		return adapter.NativeProjectionPlan{}, adapter.LaunchPlan{}, adapter.ErrNilRun
	}
	// Keep user-provided files out of the native config tree, even when
	// their names differ only by case on a case-insensitive filesystem.
	for rel := range run.Content {
		first, _, _ := strings.Cut(path.Clean(rel), "/")
		if strings.EqualFold(first, adapter.GrokHomeRel) {
			return adapter.NativeProjectionPlan{}, adapter.LaunchPlan{}, fmt.Errorf("%w: %s is reserved for Grok session files", adapter.ErrDeliveryIncomplete, adapter.GrokHomeRel)
		}
	}
	files := sessionFiles(run, report)
	config, err := controlFiles(run, report, pctx.TurnedOff)
	if err != nil {
		return adapter.NativeProjectionPlan{}, adapter.LaunchPlan{}, err
	}
	files = append(files, config...)
	for _, id := range adapter.IncludedMCPServerIDs(run, report) {
		for _, name := range run.MCPServers[id].Files {
			files = append(files, adapter.File(name, run, name, nil))
		}
	}
	bindings := adapter.IncludedHookBindings(adapter.HostGrok, run, report)
	files = append(files, adapter.HookFiles(run, bindings)...)
	np := adapter.NativeProjectionPlan{
		HostID: adapter.HostGrok,
		Files:  adapter.MarkExecutableFiles(files, run),
		Layout: &adapter.DeliveryLayout{
			SOPRel: InstructionsRel, HintsRel: InstructionsRel, SkillsDir: SkillsDirRel,
			SkillDescriptions: adapter.IncludedSkillDescriptions(run, report),
			HooksRel:          HooksRel, MCPRel: RequirementsRel,
		},
	}
	lp := launch(run, probe, report)
	if err := ReconcilePlans(run, intentFor(run, probe), report, np, lp, pctx); err != nil {
		return adapter.NativeProjectionPlan{}, adapter.LaunchPlan{}, err
	}
	return np, lp, nil
}
