package claude

import (
	"encoding/json"
	"strings"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

// Claude Adapter dictionary (not Source). Launch the user's installed Claude
// with its own ~/.claude settings and login. Session files live in the run
// workspace and are loaded through --add-dir:
//
//	$A2H_WORKSPACE/.claude/agents/a2h-<id>.md
//	$A2H_WORKSPACE/.claude/skills/<id>/SKILL.md
//	$A2H_WORKSPACE/CLAUDE.md
//
//	$A2H_PRIVATE/host-config/   official overlays only
//	  settings.json / mcp.json       (--settings, --mcp-config)
const (
	HomeDirRel   = "host-config"
	SettingsRel  = HomeDirRel + "/settings.json"
	MCPRel       = HomeDirRel + "/mcp.json"
	AgentsDirRel = ".claude/agents"
	SkillsDirRel = ".claude/skills"
	EnvConfig    = "CLAUDE_CONFIG_DIR"
)

func agentCardRel(run *space.ResolvedAgentRun) string {
	return AgentsDirRel + "/" + adapter.ClaudeSessionAgent(run.AgentID) + ".md"
}

func claudeIntent(run *space.ResolvedAgentRun, probe adapter.ProbeResult) adapter.ControlIntent {
	if run == nil || !probe.Found {
		return adapter.ControlIntent{}
	}
	var c adapter.ControlIntent
	c.Controls = []adapter.PlannedControl{
		{Kind: adapter.ControlSandbox, Via: adapter.ViaProjectionFile, Rel: SettingsRel, Derivation: "claude: settings.json sandbox.enabled"},
		{Kind: adapter.ControlPermissions, Via: adapter.ViaProjectionFile, Rel: SettingsRel, Derivation: "claude: settings.json permissions deny/ask/allow"},
		{Kind: adapter.ControlApprovals, Via: adapter.ViaProjectionFile, Rel: SettingsRel, Derivation: "claude: settings.json permissions ask/deny"},
	}
	adapter.AppendEnvironmentSecrets(&c, run)
	for _, sid := range adapter.SortedMCPServerIDs(run) {
		c.Controls = append(c.Controls, adapter.PlannedControl{
			Kind: adapter.ControlMCP, ID: sid, Via: adapter.ViaProjectionFile, Rel: MCPRel,
			Derivation: "claude: mcp.json server env + tool allowlist",
		})
	}
	adapter.AppendMCPSecrets(&c, run)
	if run.Hooks != nil {
		addHook := func(prefix string, entries *[]decode.HookEntry) {
			if entries == nil || len(*entries) == 0 {
				return
			}
			c.Controls = append(c.Controls, adapter.PlannedControl{
				Kind: adapter.ControlHook, ID: prefix, Via: adapter.ViaProjectionFile, Rel: SettingsRel,
				Derivation: "claude: settings.json hooks",
			})
		}
		addHook("/hooks/session_start", run.Hooks.SessionStart)
		addHook("/hooks/before_tool_call", run.Hooks.BeforeToolCall)
		addHook("/hooks/after_tool_call", run.Hooks.AfterToolCall)
		addHook("/hooks/agent_stop", run.Hooks.AgentStop)
		adapter.AppendHookSecrets(&c, run)
	}
	for i := range c.Secrets {
		if strings.HasPrefix(c.Secrets[i].Consumer, "/hooks/") {
			c.Secrets[i].Enforcement = "unknown"
		}
	}
	return c
}

func claudeSecretRefs(run *space.ResolvedAgentRun, report compatibility.Report) []adapter.SecretRef {
	refs := adapter.SecretRefs(run, report)
	for i := range refs {
		if strings.HasPrefix(refs[i].Consumer, "/hooks/") {
			refs[i].DeliverProcessEnv = true
		}
	}
	return refs
}

func projectClaude(run *space.ResolvedAgentRun, report compatibility.Report, files []adapter.ProjectionFile, lp adapter.LaunchPlan, pctx adapter.ProjectionContext, fence bool) ([]adapter.ProjectionFile, adapter.LaunchPlan) {
	settings, mcpJSON, extra := claudeHostFiles(run, report, pctx, fence)
	files = append(files, extra...)
	// Replace the sole agent card. Omit a tools list so Claude keeps its
	// native tools; Agent scope stays in settings.json permission rules.
	cardRel := agentCardRel(run)
	replaced := false
	for i, f := range files {
		if f.RelPath == cardRel {
			files[i].Content = claudeAgentCard(run)
			replaced = true
			break
		}
	}
	if !replaced {
		files = append(files, adapter.ProjectionFile{
			RelPath: cardRel, Class: adapter.DestProjection, Content: claudeAgentCard(run), FromContent: run.AgentSpec,
		})
	}
	files = append(files, adapter.ProjectionFile{
		RelPath: SettingsRel, Class: adapter.DestHostPrivate, Content: settings, FromContent: "adapter:claude-settings",
	})
	files = append(files, adapter.ProjectionFile{
		RelPath: MCPRel, Class: adapter.DestHostPrivate, Content: mcpJSON, FromContent: "adapter:claude-mcp",
	})
	overlayDir := adapter.PrivateToken + "/" + HomeDirRel
	settingsPath := overlayDir + "/settings.json"
	args := []string{
		"--agent", adapter.ClaudeSessionAgent(run.AgentID),
		"--settings", settingsPath,
		"--add-dir", adapter.WorkspaceToken,
	}
	if denied := claudeDisallowedTools(run); denied != "" {
		args = append(args, "--disallowedTools", denied)
	}
	// Also for an Agent without tool servers: otherwise Claude Code loads the
	// project's and the user's servers.
	lp.Args = append(args, "--strict-mcp-config", "--mcp-config", overlayDir+"/mcp.json")
	return files, lp
}

func claudeHostFiles(run *space.ResolvedAgentRun, report compatibility.Report, pctx adapter.ProjectionContext, fence bool) (settings, mcpJSON []byte, extras []adapter.ProjectionFile) {
	deny, ask, allow := claudePermissionRules(run, report, pctx, fence)
	sandbox := map[string]any{
		"enabled":                  true,
		"failIfUnavailable":        true,
		"allowUnsandboxedCommands": false,
	}
	// Network deny must close the sandbox egress, not only the built-in web tools.
	// Allow leaves sandbox.network unset so Claude's permission mode can admit hosts.
	// The denied domains also cover the connections that the Monitor tool opens
	// itself.
	if adapter.NetworkDenied(run) {
		sandbox["network"] = map[string]any{
			"strictAllowlist": true,
			"allowedDomains":  []string{},
			"deniedDomains":   []string{"*"},
		}
	}
	// Claude Code default autoAllowBashIfSandboxed=true skips bare ask:["Bash"]
	// for sandboxed commands (sandbox substitutes for the whole-tool prompt).
	// When Source requires a Shell ask floor, disable that substitution so the
	// projected ask rule is effective. See code.claude.com/docs/en/permissions.
	if claudeShellAskFloor(run) {
		sandbox["autoAllowBashIfSandboxed"] = false
	}
	filesystem := map[string]any{"denyWrite": claudeDenyWrite(run)}
	denyRead, allowRead := claudeShellReads(run, pctx)
	if len(denyRead) > 0 {
		filesystem["denyRead"] = denyRead
	}
	if len(allowRead) > 0 {
		filesystem["allowRead"] = allowRead
	}
	sandbox["filesystem"] = filesystem
	permissions := map[string]any{
		"defaultMode": "default",
		"deny":        deny,
		"ask":         ask,
		"allow":       allow,
	}
	if fence {
		permissions["blockWritesOutsideWorkingDirectories"] = true
	}
	set := map[string]any{"sandbox": sandbox, "permissions": permissions}
	hooks, hookFiles := claudeHooks(run, report)
	if !adapter.FSWriteAllowed(run) {
		hooks[claudeWorktreeEvent] = claudeWorktreeGuard()
	}
	if len(hooks) > 0 {
		set["hooks"] = hooks
		// The user's or the project's settings can turn all hooks off.
		set["disableAllHooks"] = false
	}
	extras = append(extras, hookFiles...)
	// The user's or the project's settings can turn a Skill off by its name.
	if skills := claudeSkillSwitches(run, report); len(skills) > 0 {
		set["skillOverrides"] = skills
	}
	if len(pctx.TurnedOff) > 0 {
		plugins := map[string]bool{}
		for _, id := range pctx.TurnedOff {
			plugins[id] = false
		}
		set["enabledPlugins"] = plugins
	}
	settings, _ = json.MarshalIndent(set, "", "  ")
	settings = append(settings, '\n')

	servers := map[string]any{}
	for _, sid := range adapter.IncludedMCPServerIDs(run, report) {
		srv := run.MCPServers[sid]
		packed := adapter.PackedFilesFromMCP(srv.Files)
		cmd, args := adapter.BindWorkspaceArgv(srv.Command, srv.Args, packed)
		entry := map[string]any{"command": cmd}
		if len(args) > 0 {
			entry["args"] = args
		}
		if len(srv.Environment) > 0 {
			env := map[string]string{}
			for _, b := range srv.Environment {
				env[b.ValueFrom.Environment] = adapter.SecretPlaceholder(b.ValueFrom.Environment)
			}
			entry["env"] = env
		}
		servers[sid] = entry
		for _, f := range srv.Files {
			extras = append(extras, adapter.File(f, run, f, nil))
		}
	}
	mcpJSON, _ = json.MarshalIndent(map[string]any{"mcpServers": servers}, "", "  ")
	mcpJSON = append(mcpJSON, '\n')
	return settings, mcpJSON, extras
}

func claudeSkillSwitches(run *space.ResolvedAgentRun, report compatibility.Report) map[string]string {
	keep, out := adapter.IncludedSkills(report), map[string]string{}
	for _, sk := range run.Skills {
		if keep[sk.ID] {
			out[sk.ID] = "on"
		}
	}
	return out
}

// claudeShellReads is the sandbox's read fence for shell commands. The Read,
// Glob and Grep rules do not cover those. Known denyRead bugs exist; this is
// partial protection, not a workspace whitelist.
func claudeShellReads(run *space.ResolvedAgentRun, pctx adapter.ProjectionContext) (deny, allow []string) {
	if adapter.ClaudeShouldDenyHomeReads(pctx) {
		deny, allow = []string{"~/"}, []string{"."}
	}
	if !adapter.FSReadAllowed(run) {
		deny, allow = append(deny, adapter.WorkingDirToken), nil
	}
	return deny, allow
}

// claudeDenyWrite lists what shell commands may not change. Permission rules
// only stop the file tools. The session's own folder is always in the list:
// Claude Code opens it with --add-dir, and a changed hook script would no longer
// protect anything.
func claudeDenyWrite(run *space.ResolvedAgentRun) []string {
	if adapter.FSWriteAllowed(run) {
		return []string{adapter.WorkspaceToken}
	}
	return []string{adapter.WorkspaceToken, adapter.WorkingDirToken}
}

// claudeWriteFence reports whether this Claude Code has the setting that keeps
// the file tools inside the session's folders, whatever any settings file
// allows. Without it, the rules "Write" and "Edit" cover every path.
func claudeWriteFence(version string) bool {
	return adapter.HostVersionAtLeast(version, 2, 1, 314)
}

const claudeWorktreeEvent = "WorktreeCreate"

// claudeWorktreeGuard stops new worktrees for an Agent without write access. A
// worktree is a folder in the project. Claude Code creates it without asking
// and outside the sandbox, also for a subagent that the project defines.
func claudeWorktreeGuard() []any {
	return []any{map[string]any{"hooks": []any{map[string]any{
		"type": "command", "command": adapter.BlockingHook("this Agent has no write access."),
	}}}}
}

func claudeShellApproval(run *space.ResolvedAgentRun) string {
	if run != nil && run.Approvals != nil && run.Approvals.ShellExecute != nil {
		return *run.Approvals.ShellExecute
	}
	return "on_boundary"
}

// claudeShellAskFloor is true when Source wants a Host Shell approval gate
// (always or on_boundary). never → false.
func claudeShellAskFloor(run *space.ResolvedAgentRun) bool {
	switch claudeShellApproval(run) {
	case "always", "on_boundary":
		return true
	default:
		return false
	}
}

// claudeOutsideTools act on the user's browser, screen and editor. Claude Code
// (2.1.358) adds these tool servers to a session itself, and --strict-mcp-config
// does not stop it. It asked nothing before it used the browser for an Agent
// without network access.
var claudeOutsideTools = []string{"mcp__claude-in-chrome", "mcp__computer-use", "mcp__ide__executeCode"}

func claudePermissionRules(run *space.ResolvedAgentRun, report compatibility.Report, pctx adapter.ProjectionContext, fence bool) (deny, ask, allow []string) {
	deny = append([]string{}, claudeOutsideTools...)
	ask = []string{}
	allow = []string{}
	if adapter.HasLimits(run) {
		// Claude Code sends messages to the user's other sessions without
		// asking, also to those on other machines and in the cloud.
		deny = append(deny, "SendMessage", "ListAgents")
	}
	// Network deny is approximate: WebFetch/WebSearch + common curl/wget/nc Bash
	// shapes. Other shell/MCP/browser exits may remain open — adapter.Assess must not
	// overclaim complete isolation.
	if adapter.NetworkDenied(run) {
		deny = append(deny,
			"WebFetch", "WebSearch", "Artifact", "RemoteTrigger",
			"Bash(curl *)", "Bash(wget *)", "Bash(nc *)", "Bash(ncat *)",
		)
		// This server publishes pages on the web. An Agent's own server with the
		// name takes its place.
		if _, own := run.MCPServers["claude-artifacts"]; !own {
			deny = append(deny, "mcp__claude-artifacts")
		}
	} else {
		allow = append(allow, "WebFetch", "WebSearch")
	}
	switch claudeShellApproval(run) {
	case "always", "on_boundary":
		ask = append(ask, "Bash", "PowerShell")
	case "never":
		allow = append(allow, "Bash")
	}
	// Filesystem → Claude Read/Write/Edit/Glob/Grep. V0 has no FS approval field;
	// in-scope working_directory maps to Host allow; empty scope → deny.
	if adapter.FSReadAllowed(run) {
		allow = append(allow, "Read", "Glob", "Grep")
	} else {
		deny = append(deny, "Read", "Glob", "Grep", "LSP")
	}
	if adapter.FSWriteAllowed(run) {
		if fence {
			allow = append(allow, "Write", "Edit")
		} else {
			// Edit rules also cover the other tools that write files.
			allow = append(allow, "Edit(./**)")
		}
		deny = append(deny, "Edit(/"+adapter.GlobToken(adapter.WorkspaceToken)+"/**)")
	} else {
		deny = append(deny, "Write", "Edit", "NotebookEdit")
	}
	// Allow only declared MCP tools. Do not deny mcp__<id>__*: Host deny
	// wins across scopes and would hide the allowlisted tools too.
	for _, sid := range adapter.IncludedMCPServerIDs(run, report) {
		for _, tool := range run.MCPServers[sid].Tools {
			allow = append(allow, adapter.ClaudeToolName(sid, tool.Name))
		}
	}
	if adapter.ClaudeShouldDenyHomeReads(pctx) {
		deny = append(deny, adapter.ClaudeHomeReadDenyRule)
	}
	return deny, ask, allow
}

func claudeDisallowedTools(run *space.ResolvedAgentRun) string {
	if !adapter.NetworkDenied(run) {
		return ""
	}
	return "WebFetch,WebSearch"
}

func claudeAgentCard(run *space.ResolvedAgentRun) []byte {
	var b strings.Builder
	b.WriteString("---\nname: ")
	b.WriteString(adapter.YAMLScalar(adapter.ClaudeSessionAgent(run.AgentID)))
	b.WriteString("\ndescription: ")
	b.WriteString(adapter.YAMLScalar(run.Description))
	b.WriteString("\n---\n\n# ")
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
	return []byte(b.String())
}

func claudeHooks(run *space.ResolvedAgentRun, report compatibility.Report) (map[string]any, []adapter.ProjectionFile) {
	hostEvents := map[string]string{
		adapter.HookSessionStart:   "SessionStart",
		adapter.HookBeforeToolCall: "PreToolUse",
		adapter.HookAfterToolCall:  "PostToolUse",
		adapter.HookAgentStop:      "Stop",
	}
	bindings := adapter.IncludedHookBindings(adapter.HostClaudeCode, run, report)
	out := map[string]any{}
	for _, b := range bindings {
		// Command hooks have no env field in Claude Code. They inherit the
		// Host process environment, see claudeSecretRefs.
		entry := map[string]any{"type": "command", "command": b.Command}
		event := hostEvents[b.Event]
		groups, _ := out[event].([]any)
		out[event] = append(groups, map[string]any{"hooks": []any{entry}})
	}
	return out, adapter.HookFiles(run, bindings)
}
