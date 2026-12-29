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
//	$A2H_WORKSPACE/.agents/agents/a2h-<id>.md     (role, tool servers, Skill paths)
//	$A2H_WORKSPACE/.agents/skills/<id>/SKILL.md
//	$A2H_WORKSPACE/GEMINI.md
//	$A2H_WORKSPACE/.agents/hooks.json
//	$A2H_WORKSPACE/.repo                     (keeps the folders above out)
//
//	$A2H_PRIVATE/host-config/settings.json   (--settings, session-only)
//
// Projects and plugins can register roles, Skills and tool servers in many
// places. The role card therefore names everything this session uses, and does
// not depend on finding what else is on the machine.
const (
	HomeDirRel   = "host-config"
	SettingsRel  = HomeDirRel + "/settings.json"
	SkillsDirRel = ".agents/skills"
	HooksRel     = ".agents/hooks.json"
	SOPRel       = "GEMINI.md"
)

func AgentCardRel(agentID string) string {
	return adapter.AntigravityAgentCardRel(agentID)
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
	}, adapter.ProjectionFile{
		RelPath: adapter.AntigravityTopMarker, Class: adapter.DestProjection, FromContent: "adapter:antigravity-top-marker",
		Content: []byte("With this file, Antigravity CLI does not look for more roles, hooks and rules in the folders above.\n"),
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
		"toolPermission":          toolPermission(run),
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

// toolPermission is the preset for calls that no rule covers. An Agent that may
// run commands without asking gets the one that approves them inside the
// terminal sandbox only. A command(*) allow rule would also approve a command
// that asks to leave the sandbox, and nothing would then keep it inside the
// project or away from the network.
func toolPermission(run *space.ResolvedAgentRun) string {
	if antigravityShellApproval(run) == "never" {
		return "proceed-in-sandbox"
	}
	return "request-review"
}

// PermissionRules maps the portable declaration onto Antigravity action(target)
// rules. A tool without a rule still needs the user's answer, except for
// commands under the preset that toolPermission picks.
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
	}
	// The terminal sandbox also follows the rules for a named folder, but not
	// those with "*". Without the second rule a shell command could still change
	// or read the project.
	if !adapter.FSReadAllowed(run) {
		deny = append(deny, "read_file(*)", "read_file("+adapter.WorkingDirToken+")")
	}
	if !adapter.FSWriteAllowed(run) {
		deny = append(deny, "write_file(*)", "write_file("+adapter.WorkingDirToken+")")
	}
	// The run folder is an extra workspace. A result written there would be
	// deleted with the session, and a changed hook would no longer protect.
	deny = append(deny, "write_file("+adapter.WorkspaceToken+")")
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
//
// No permission rule covers search_web, so an Agent without network access does
// not get it. No rule covers the pictures that generate_image opens either, so
// an Agent without read access does not get that tool. Neither Agent can define
// new subagents, because each of them gets both tools. It can still start copies
// of itself.
//
// A role that the project or the user set up can bring its own tool servers.
// No setting keeps the Agent from starting such a role, so subagents are off
// while there is one.
func NativeTools(run *space.ResolvedAgentRun, outsideRoles bool) []string {
	online, reads := !adapter.NetworkDenied(run), adapter.FSReadAllowed(run)
	tools := []string{
		"read_file",
		"write_file",
		"edit_file",
		"list_dir",
		"grep_search",
		"find_by_name",
		"run_command",
		"manage_task",
		"schedule",
		"ask_question",
	}
	if reads {
		tools = append(tools, "generate_image")
	}
	if online {
		tools = append(tools, "search_web")
	}
	if !outsideRoles {
		tools = append(tools, "invoke_subagent", "send_message", "manage_subagents")
		if online && reads {
			tools = append(tools, "define_subagent")
		}
	}
	return tools
}

func antigravityAgentCard(run *space.ResolvedAgentRun, report compatibility.Report, pctx adapter.ProjectionContext) []byte {
	card, _ := buildAgentCard(run, report, pctx)
	return card
}

func buildAgentCard(run *space.ResolvedAgentRun, report compatibility.Report, pctx adapter.ProjectionContext) ([]byte, adapter.ByteRange) {
	var b strings.Builder
	// JSON is also valid YAML, so both lists stay on one line each.
	list := func(key string, value any) {
		raw, _ := json.Marshal(value)
		b.WriteString(key + ": " + string(raw) + "\n")
	}
	b.WriteString(adapter.AgentCardHeader(adapter.AntigravitySessionAgent(run.AgentID), run))
	b.WriteString("\n" + adapter.AntigravityNoForeignTools + "\n")
	if servers := antigravityCardServers(run, report); len(servers) > 0 {
		list("mcpServers", servers)
	}
	skills, skillText := antigravityCardSkills(run, report)
	if len(skills) > 0 {
		list("skills", skills)
	}
	b.WriteString("tools:\n")
	for _, tool := range NativeTools(run, pctx.OutsideRoles) {
		b.WriteString("  - ")
		b.WriteString(tool)
		b.WriteByte('\n')
	}
	b.WriteString("---\n")
	start := b.Len()
	b.WriteString("\n# ")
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
	literal := adapter.ByteRange{Start: start, End: b.Len()}
	b.WriteString(skillText)
	return []byte(b.String()), literal
}

// antigravityCardFile is the complete role card: the SOP, where the session
// files are, and which folder to work in.
func antigravityCardFile(run *space.ResolvedAgentRun, report compatibility.Report, pctx adapter.ProjectionContext) adapter.ProjectionFile {
	rel := AgentCardRel(run.AgentID)
	body, literal := buildAgentCard(run, report, pctx)
	card := []adapter.ProjectionFile{{
		RelPath: rel, Class: adapter.DestProjection, Content: body, FromContent: run.AgentSpec,
		Verbatim: []adapter.ByteRange{literal},
	}}
	card = adapter.AppendSessionFileHints(card, []string{rel}, run, report, true)
	card = adapter.AppendOwnFiles(card, []string{rel}, run, report)
	return adapter.AppendProjectFolderNote(card, rel)[0]
}

func antigravityHooks(run *space.ResolvedAgentRun, report compatibility.Report) (map[string]any, []adapter.ProjectionFile) {
	hostEvents := map[string]struct {
		name, event string
		toolEvent   bool
	}{
		adapter.HookSessionStart:   {"session-start", "SessionStart", false},
		adapter.HookBeforeToolCall: {"before-tool", "PreToolUse", true},
		adapter.HookAfterToolCall:  {"after-tool", "PostToolUse", true},
		adapter.HookAgentStop:      {"agent-stop", "Stop", false},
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
		out[adapter.AntigravityHookName(host.name)] = map[string]any{host.event: list}
	}
	if adapter.HasLimits(run) {
		out[adapter.AntigravityMessageHook] = adapter.AntigravityMessageGuard()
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
