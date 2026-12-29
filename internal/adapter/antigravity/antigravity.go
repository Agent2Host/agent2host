package antigravity

import (
	"encoding/json"
	"strings"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

// Antigravity CLI Adapter dictionary (not Source). Launch the user's installed
// agy with its own ~/.gemini login and settings. Session files live in the run
// workspace and are loaded through --add-dir:
//
//	$A2H_WORKSPACE/.agents/agents/<id>/agent.md   (role, tool servers, Skill paths)
//	$A2H_WORKSPACE/.agents/skills/<id>/SKILL.md
//	$A2H_WORKSPACE/GEMINI.md
//	$A2H_WORKSPACE/.agents/hooks.json
//
//	$A2H_PRIVATE/host-config/settings.json   (--settings, session-only)
//
// Projects and plugins can register roles, Skills and tool servers in many
// places. The role card therefore names everything this session uses, and does
// not depend on finding what else is on the machine.
const (
	HomeDirRel   = "host-config"
	SettingsRel  = HomeDirRel + "/settings.json"
	AgentsDirRel = ".agents/agents"
	SkillsDirRel = ".agents/skills"
	HooksRel     = ".agents/hooks.json"
	SOPRel       = "GEMINI.md"
)

func AgentCardRel(agentID string) string {
	return AgentsDirRel + "/" + agentID + "/agent.md"
}

func antigravityIntent(run *space.ResolvedAgentRun, probe adapter.ProbeResult) adapter.ControlIntent {
	if run == nil || !probe.Found {
		return adapter.ControlIntent{}
	}
	var c adapter.ControlIntent
	c.Controls = []adapter.PlannedControl{
		{Kind: adapter.ControlSandbox, Via: adapter.ViaLaunchArg, Rel: "--sandbox", Derivation: "antigravity: --sandbox + settings enableTerminalSandbox"},
		{Kind: adapter.ControlPermissions, Via: adapter.ViaProjectionFile, Rel: SettingsRel, Derivation: "antigravity: settings.json permissions deny/ask/allow"},
		{Kind: adapter.ControlApprovals, Via: adapter.ViaProjectionFile, Rel: SettingsRel, Derivation: "antigravity: settings.json permissions ask/deny command(*)"},
	}
	adapter.AppendEnvironmentSecrets(&c, run)
	for _, sid := range adapter.SortedMCPServerIDs(run) {
		c.Controls = append(c.Controls, adapter.PlannedControl{
			Kind: adapter.ControlMCP, ID: sid, Via: adapter.ViaProjectionFile, Rel: AgentCardRel(run.AgentID),
			Derivation: "antigravity: role card mcpServers + enabledTools, inheritMcp false",
		})
	}
	adapter.AppendMCPSecrets(&c, run)
	if run.Hooks != nil {
		addHook := func(prefix string, entries *[]decode.HookEntry) {
			if entries == nil || len(*entries) == 0 {
				return
			}
			c.Controls = append(c.Controls, adapter.PlannedControl{
				Kind: adapter.ControlHook, ID: prefix, Via: adapter.ViaProjectionFile, Rel: HooksRel,
				Derivation: "antigravity: .agents/hooks.json",
			})
		}
		addHook("/hooks/session_start", run.Hooks.SessionStart)
		addHook("/hooks/before_tool_call", run.Hooks.BeforeToolCall)
		addHook("/hooks/after_tool_call", run.Hooks.AfterToolCall)
		addHook("/hooks/agent_stop", run.Hooks.AgentStop)
		adapter.AppendHookSecrets(&c, run)
	}
	adapter.MarkUnverifiedProcessEnvSecrets(&c)
	return c
}

func projectAntigravity(run *space.ResolvedAgentRun, report compatibility.Report, files []adapter.ProjectionFile, lp adapter.LaunchPlan) ([]adapter.ProjectionFile, adapter.LaunchPlan) {
	settings, hooksJSON, extra := antigravityHostFiles(run, report)
	files = append(files, extra...)
	files = append(files, adapter.ProjectionFile{
		RelPath: SettingsRel, Class: adapter.DestHostPrivate, Content: settings, FromContent: "adapter:antigravity-settings",
	})
	if len(hooksJSON) > 0 {
		files = append(files, adapter.ProjectionFile{
			RelPath: HooksRel, Class: adapter.DestProjection, Content: hooksJSON, FromContent: "adapter:antigravity-hooks",
		})
	}
	// Keep accept-edits for read-only runs. Write denial stays in permissions.
	// Do not switch to plan mode without evidence that plan leaves command
	// and MCP behavior unchanged.
	lp.Args = adapter.AntigravityLaunchArgs(run.AgentID)
	return files, lp
}

func antigravityHostFiles(run *space.ResolvedAgentRun, report compatibility.Report) (settings, hooksJSON []byte, extras []adapter.ProjectionFile) {
	deny, ask, allow := PermissionRules(run, report)
	set := map[string]any{
		"toolPermission":          "request-review",
		"enableTerminalSandbox":   true,
		"allowNonWorkspaceAccess": false,
		"agentMode":               adapter.AntigravityExpectedMode,
		"permissions": map[string]any{
			"deny":  deny,
			"ask":   ask,
			"allow": allow,
		},
	}
	settings, _ = json.MarshalIndent(set, "", "  ")
	settings = append(settings, '\n')

	for _, sid := range adapter.IncludedMCPServerIDs(run, report) {
		for _, f := range run.MCPServers[sid].Files {
			extras = append(extras, adapter.File(f, run, f, nil))
		}
	}
	hooks, hookFiles := antigravityHooks(run, report)
	extras = append(extras, hookFiles...)
	if len(hooks) > 0 {
		hooksJSON, _ = json.MarshalIndent(hooks, "", "  ")
		hooksJSON = append(hooksJSON, '\n')
	}
	return settings, hooksJSON, extras
}

// cardServer is one entry of the role card's mcpServers list. agy 1.6.3 reads
// this list only with a name field in each entry, not as a map.
type cardServer struct {
	Name         string   `json:"name"`
	Command      string   `json:"command"`
	Args         []string `json:"args,omitempty"`
	EnabledTools []string `json:"enabledTools,omitempty"`
}

func antigravityCardServers(run *space.ResolvedAgentRun, report compatibility.Report) []cardServer {
	var out []cardServer
	for _, sid := range adapter.IncludedMCPServerIDs(run, report) {
		srv := run.MCPServers[sid]
		cmd, args := adapter.BindWorkspaceArgv(srv.Command, srv.Args, adapter.PackedFilesFromMCP(srv.Files))
		out = append(out, cardServer{Name: sid, Command: cmd, Args: args, EnabledTools: mcpEnabledTools(srv.Tools)})
	}
	return out
}

// antigravityCardSkills lists the session's Skill folders for the card's head,
// and the same Skills as text. A Skill named in the head wins over one with the
// same name that the project registers elsewhere. The text covers two cases the
// head does not: a plugin's Skill with the same name is listed next to ours, and
// agy 1.6.3 lists no Skills at all when its service does not answer at the start.
func antigravityCardSkills(run *space.ResolvedAgentRun, report compatibility.Report) (dirs []string, text string) {
	keep := adapter.IncludedSkills(report)
	for _, sk := range run.Skills {
		if !keep[sk.ID] {
			continue
		}
		dir := adapter.WorkspaceToken + "/" + SkillsDirRel + "/" + sk.ID
		dirs = append(dirs, dir)
		text += "- " + sk.ID + ": " + strings.Join(strings.Fields(sk.Description), " ") + " File: " + dir + "/SKILL.md\n"
	}
	if text != "" {
		text = "\n## This agent's own Skills\n\nIf another Skill has the same name, use the file listed here.\n\n" + text
	}
	return dirs, text
}

func mcpEnabledTools(tools []space.ResolvedTool) []string {
	var out []string
	for _, tool := range tools {
		if tool.Name != "" {
			out = append(out, tool.Name)
		}
	}
	return out
}

func antigravityShellApproval(run *space.ResolvedAgentRun) string {
	return adapter.ShellExecuteDeclared(run)
}

// PermissionRules maps the portable declaration onto Antigravity action(target)
// rules. A tool without a rule still needs the user's answer.
func PermissionRules(run *space.ResolvedAgentRun, report compatibility.Report) (deny, ask, allow []string) {
	deny = []string{}
	ask = []string{}
	allow = []string{}
	if adapter.NetworkDenied(run) {
		deny = append(deny,
			"read_url(*)", "execute_url(*)", "download_url(*)",
			"command(curl)", "command(wget)", "command(nc)", "command(ncat)",
		)
	}
	switch antigravityShellApproval(run) {
	case "always", "on_boundary":
		ask = append(ask, "command(*)")
	case "never":
		allow = append(allow, "command(*)")
	}
	if !adapter.FSReadAllowed(run) {
		deny = append(deny, "read_file(*)")
	}
	if !adapter.FSWriteAllowed(run) {
		deny = append(deny, "write_file(*)")
	} else {
		// The run folder is an extra workspace. A result written there would be
		// deleted with the session.
		deny = append(deny, "write_file("+adapter.WorkspaceToken+")")
	}
	for _, sid := range adapter.IncludedMCPServerIDs(run, report) {
		for _, tool := range run.MCPServers[sid].Tools {
			allow = append(allow, "mcp("+sid+"/"+tool.Name+")")
		}
	}
	return deny, ask, allow
}

// NativeTools are Antigravity CLI tool names for custom agent.md.
// A custom agent must list tools explicitly: omitting the field left
// agy 1.6.2 unable to run commands or write files. MCP tools come from the
// card's mcpServers; listing call_mcp_tool, list_resources, or read_resource
// fails executor construction on agy 1.6.2.
func NativeTools() []string {
	return []string{
		"read_file",
		"write_file",
		"edit_file",
		"list_dir",
		"grep_search",
		"find_by_name",
		"run_command",
		"search_web",
		"manage_task",
		"schedule",
		"invoke_subagent",
		"define_subagent",
		"send_message",
		"manage_subagents",
		"ask_question",
		"generate_image",
	}
}

func antigravityAgentCard(run *space.ResolvedAgentRun, report compatibility.Report) []byte {
	var b strings.Builder
	// JSON is also valid YAML, so both lists stay on one line each.
	list := func(key string, value any) {
		raw, _ := json.Marshal(value)
		b.WriteString(key + ": " + string(raw) + "\n")
	}
	b.WriteString("---\nname: ")
	b.WriteString(adapter.YAMLScalar(adapter.AntigravitySessionAgent(run.AgentID)))
	b.WriteString("\ndescription: ")
	b.WriteString(adapter.YAMLScalar(run.Description))
	b.WriteString("\n" + adapter.AntigravityNoForeignTools + "\n")
	if servers := antigravityCardServers(run, report); len(servers) > 0 {
		list("mcpServers", servers)
	}
	skills, skillText := antigravityCardSkills(run, report)
	if len(skills) > 0 {
		list("skills", skills)
	}
	b.WriteString("tools:\n")
	for _, tool := range NativeTools() {
		b.WriteString("  - ")
		b.WriteString(tool)
		b.WriteByte('\n')
	}
	b.WriteString("---\n\n# ")
	b.WriteString(adapter.DisplayName(run))
	b.WriteByte('\n')
	if body := adapter.CopyContent(run, run.SOP); len(body) > 0 {
		b.WriteByte('\n')
		b.Write(body)
		if body[len(body)-1] != '\n' {
			b.WriteByte('\n')
		}
	} else if run.Description != "" {
		b.WriteString("\n")
		b.WriteString(run.Description)
		b.WriteByte('\n')
	}
	b.WriteString(skillText)
	return []byte(b.String())
}

// antigravityCardFile is the complete role card: the SOP, where the session
// files are, and which folder to work in.
func antigravityCardFile(run *space.ResolvedAgentRun, report compatibility.Report) adapter.ProjectionFile {
	rel := AgentCardRel(run.AgentID)
	card := []adapter.ProjectionFile{{
		RelPath: rel, Class: adapter.DestProjection, Content: antigravityAgentCard(run, report), FromContent: run.AgentSpec,
	}}
	card = adapter.AppendSessionFileHints(card, []string{rel}, run, report)
	return adapter.AppendProjectFolderNote(card, rel)[0]
}

func antigravityHooks(run *space.ResolvedAgentRun, report compatibility.Report) (map[string]any, []adapter.ProjectionFile) {
	hostEvents := map[string]struct {
		name, event string
		toolEvent   bool
	}{
		adapter.HookSessionStart:   {"a2h-session-start", "SessionStart", false},
		adapter.HookBeforeToolCall: {"a2h-before-tool", "PreToolUse", true},
		adapter.HookAfterToolCall:  {"a2h-after-tool", "PostToolUse", true},
		adapter.HookAgentStop:      {"a2h-agent-stop", "Stop", false},
	}
	bindings := adapter.IncludedHookBindings(adapter.HostAntigravityCLI, run, report)
	handlers := map[string][]any{}
	for _, b := range bindings {
		var handler any = map[string]any{"type": "command", "command": b.Command}
		// Official hooks.json: SessionStart and Stop take handler objects
		// directly. PreToolUse and PostToolUse wrap handlers in matcher groups.
		if hostEvents[b.Event].toolEvent {
			handler = map[string]any{"matcher": "*", "hooks": []any{handler}}
		}
		handlers[b.Event] = append(handlers[b.Event], handler)
	}
	out := map[string]any{}
	for event, list := range handlers {
		host := hostEvents[event]
		out[host.name] = map[string]any{host.event: list}
	}
	return out, adapter.HookFiles(run, bindings)
}

func antigravitySecretRefs(run *space.ResolvedAgentRun, report compatibility.Report) []adapter.SecretRef {
	refs := adapter.SecretRefs(run, report)
	for i := range refs {
		if !adapter.HostProcessConsumer(refs[i].Consumer) {
			refs[i].DeliverProcessEnv = true
		}
	}
	return refs
}
