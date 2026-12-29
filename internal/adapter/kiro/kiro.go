package kiro

import (
	"encoding/json"
	"fmt"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

// Kiro Adapter dictionary (not Source). Launch the user's installed Kiro
// with its own login. Session agent files live in a per-run KIRO_HOME under
// the run-private directory so concurrent sessions do not share ~/.kiro.
//
//	$A2H_PRIVATE/kiro-home/agents/<id>.json
//	$A2H_PRIVATE/kiro-home/skills/<id>/SKILL.md
//	$A2H_WORKSPACE/kiro-home/projection/sop.md
//
// SOP body is embedded in the agent prompt. Contexts stay under the workspace
// root and are referenced via file://$A2H_WORKSPACE/…. Local Kiro CLI has
// no OS sandbox — Assess stays unsupported/none; required:true refuses.
const (
	HomeDirRel     = "kiro-home"
	SessionHomeRel = adapter.KiroSessionHomeRel
	AgentsDirRel   = "agents"
	SkillsDirRel   = "skills"
	SettingsRel    = HomeDirRel + "/settings/cli.json"
	SandboxRel     = "settings/sandbox.json"
	SOPRel         = HomeDirRel + "/projection/sop.md"
	EnvHome        = "KIRO_HOME"
)

func SessionHomeToken() string {
	return adapter.PrivateToken + "/" + SessionHomeRel
}

func kiroIntent(run *space.ResolvedAgentRun, probe adapter.ProbeResult) adapter.ControlIntent {
	if run == nil || !probe.Found {
		return adapter.ControlIntent{}
	}
	agentRel := AgentsDirRel + "/" + run.AgentID + ".json"
	var c adapter.ControlIntent
	permVia := "kiro: agent.json toolsSettings FS/network scope"
	apprVia := "kiro: agent.json allowedTools + toolsSettings"
	if probe.Capabilities.Dialect == adapter.DialectKiroAgentJSONV3 {
		permVia = "kiro: agent.json permissions.rules + sandbox.json"
		apprVia = "kiro: agent.json permissions.rules"
		c.Controls = append(c.Controls, adapter.PlannedControl{
			Kind: adapter.ControlSandbox, Via: adapter.ViaProjectionFile, Rel: SandboxRel,
			Derivation: "kiro: settings/sandbox.json enabled + networkAccess",
		})
	}
	c.Controls = append(c.Controls,
		adapter.PlannedControl{Kind: adapter.ControlPermissions, Via: adapter.ViaProjectionFile, Rel: agentRel, Derivation: permVia},
		adapter.PlannedControl{Kind: adapter.ControlApprovals, Via: adapter.ViaProjectionFile, Rel: agentRel, Derivation: apprVia},
	)
	adapter.AppendEnvironmentSecrets(&c, run)
	for _, sid := range adapter.SortedMCPServerIDs(run) {
		c.Controls = append(c.Controls, adapter.PlannedControl{
			Kind: adapter.ControlMCP, ID: sid, Via: adapter.ViaProjectionFile, Rel: agentRel,
			Derivation: "kiro: agent.json mcpServers + declared MCP tools",
		})
	}
	adapter.AppendMCPSecrets(&c, run)
	if run.Hooks != nil {
		c.Controls = append(c.Controls, adapter.PlannedControl{
			Kind: adapter.ControlHook, Via: adapter.ViaProjectionFile, Rel: agentRel,
			Derivation: "kiro: agent.json hooks (approximate projection)",
		})
		adapter.AppendHookSecrets(&c, run)
	}
	adapter.MarkUnverifiedProcessEnvSecrets(&c)
	return c
}

// kiroAssessSOP records documented SOP mapping for Kiro. Probe.Found proves the
// binary exists, not turn-one SOP binding — do not set applies_from_turn_one.
func kiroAssessSOP(a compatibility.Assessment, probe adapter.ProbeResult) compatibility.Assessment {
	if !probe.Found {
		return a
	}
	if a.SOP == nil {
		a.SOP = &compatibility.SOPAssess{Support: "mapped", Scope: "agent"}
	}
	a.SOP.Support = "mapped"
	a.SOP.AppliesFromTurnOne = nil
	a.SOP.Confidence = "documented"
	return a
}

func projectKiro(run *space.ResolvedAgentRun, report compatibility.Report, files []adapter.ProjectionFile, lp adapter.LaunchPlan, caps adapter.CapabilitySnapshot, pctx adapter.ProjectionContext) ([]adapter.ProjectionFile, adapter.LaunchPlan) {
	dialect := caps.Dialect
	// Projection dictionary for a Kiro Custom Agent in the user's native home.
	// Identity-perfect SOP is still approximate; Launch is allowed for functional use.
	for i, f := range files {
		if f.RelPath != SOPRel {
			continue
		}
		files[i].Content = kiroSOPBody(run, f.Content)
		break
	}
	agentRel := AgentsDirRel + "/" + run.AgentID + ".json"
	card, extras := kiroAgentDoc(run, report, dialect)
	files = append(files, extras...)
	replaced := false
	for i, f := range files {
		if f.RelPath == agentRel {
			files[i].Content = card
			replaced = true
			break
		}
	}
	if !replaced {
		files = append(files, adapter.ProjectionFile{
			RelPath: agentRel, Class: adapter.DestNativeHome, Content: card, FromContent: run.AgentSpec,
		})
	}
	for i, f := range files {
		if f.RelPath == agentRel {
			files[i].Class = adapter.DestNativeHome
		}
	}
	if dialect == adapter.DialectKiroAgentJSONV3 {
		sandbox, _ := json.MarshalIndent(kiroSandboxDoc(run), "", "  ")
		files = append(files, adapter.ProjectionFile{
			RelPath: SandboxRel, Class: adapter.DestNativeHome, Content: append(sandbox, '\n'), FromContent: "adapter:kiro-sandbox",
		})
	}
	lp.Args = adapter.KiroLaunchArgs(run.AgentID, caps, pctx.PipedInput)
	lp.Worker = "kiro-cli-chat"
	if lp.Env == nil {
		lp.Env = map[string]string{}
	}
	lp.Env[EnvHome] = SessionHomeToken()
	return files, lp
}

func kiroSOPBody(run *space.ResolvedAgentRun, sop []byte) []byte {
	return adapter.WrapNamedAgentSOP(run, sop)
}

func kiroAgentDoc(run *space.ResolvedAgentRun, report compatibility.Report, dialect string) ([]byte, []adapter.ProjectionFile) {
	var extras []adapter.ProjectionFile
	sopURI := "file://" + adapter.WorkspaceToken + "/" + SOPRel
	// kiro-cli 2.20.1 silently drops agents that include V3-only fields
	// `permissions` or `includePowers` (even false). Use V2-loadable JSON:
	// toolsSettings for shell/network controls; omit includePowers.
	// SOP: file:// prompt (docs: system-like) + resources entry (startup load;
	// handbook already proved resources work when inline prompt did not).
	doc := map[string]any{
		"name":           run.AgentID,
		"description":    run.Description,
		"welcomeMessage": run.Description,
		"includeMcpJson": false,
		"prompt":         sopURI,
		"tools":          kiroNativeTools(run, report),
		"resources":      append([]string{sopURI}, kiroResources(run, report)...),
	}
	if dialect == adapter.DialectKiroAgentJSONV3 {
		doc["permissions"] = map[string]any{"rules": kiroPermissionRules(run, report)}
	} else {
		// kiro-cli 2.20.1 silently drops agents that include V3-only fields
		// `permissions` or `includePowers` (even false).
		doc["allowedTools"] = kiroAllowedTools(run, report)
		doc["toolsSettings"] = kiroToolsSettings(run)
	}
	servers, mcpFiles := kiroMCPServers(run, report)
	extras = append(extras, mcpFiles...)
	if len(servers) > 0 {
		doc["mcpServers"] = servers
	}
	hooks, hookFiles := kiroHooks(run, report, dialect)
	extras = append(extras, hookFiles...)
	if guards := kiroGuardHooks(run); len(guards) > 0 && dialect != adapter.DialectKiroAgentJSONV3 {
		events, _ := hooks.(map[string]any)
		if events == nil {
			events = map[string]any{}
		}
		list, _ := events["preToolUse"].([]any)
		events["preToolUse"] = append(list, guards...)
		hooks = events
	}
	if hooks != nil {
		doc["hooks"] = hooks
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return []byte("{}\n"), extras
	}
	return append(b, '\n'), extras
}

// kiroNativeTools keeps Kiro's own built-in tools. Agent scope is applied
// through toolsSettings / permissions.rules, not by shrinking this list.
// Declared MCP tools stay explicit so undeclared servers are not added.
func kiroNativeTools(run *space.ResolvedAgentRun, report compatibility.Report) []string {
	tools := []string{"@builtin"}
	for _, sid := range adapter.IncludedMCPServerIDs(run, report) {
		for _, tool := range run.MCPServers[sid].Tools {
			tools = append(tools, "@"+sid+"/"+tool.Name)
		}
	}
	return tools
}

func kiroResources(run *space.ResolvedAgentRun, report compatibility.Report) []string {
	var out []string
	for _, sk := range run.Skills {
		if !skillIncluded(report, sk.ID) {
			continue
		}
		// Kiro takes a path here. It also finds the session's Skills by itself,
		// but a project setting can turn that off.
		out = append(out, "skill://"+SessionHomeToken()+"/"+SkillsDirRel+"/"+sk.ID+"/SKILL.md")
	}
	keep := adapter.IncludedContexts(report)
	evalCtx := len(report.Capabilities.Context.Items) > 0
	for _, ctx := range run.Contexts {
		if evalCtx && !keep[ctx.Path] {
			continue
		}
		out = append(out, "file://"+adapter.WorkspaceToken+"/"+ctx.Path)
	}
	if run.Output != nil && run.Output.Schema != "" && (report.Capabilities.OutputSchema.Disposition == "" || report.Capabilities.OutputSchema.Disposition == "include") {
		out = append(out, "file://"+adapter.WorkspaceToken+"/"+run.Output.Schema)
	}
	return out
}

func skillIncluded(report compatibility.Report, id string) bool {
	for _, it := range report.Capabilities.Skills.Items {
		if it.ID == id && it.Disposition == "include" {
			return true
		}
	}
	// No skill rows → Project may still emit declared skills via adapter.ProjectSOPAndSkills.
	return len(report.Capabilities.Skills.Items) == 0
}

// kiroAllowedTools: tools that skip the approval prompt. Shell stays off this
// list when Source wants always/on_boundary (Host asks). MCP allowlisted tools
// are auto-approved so smoke is not blocked on every tool call.
func kiroAllowedTools(run *space.ResolvedAgentRun, report compatibility.Report) []string {
	// Never null: Kiro does not accept that and starts its default agent.
	out := []string{}
	shell := "on_boundary"
	if run.Approvals != nil && run.Approvals.ShellExecute != nil {
		shell = *run.Approvals.ShellExecute
	}
	if adapter.FSReadAllowed(run) {
		out = append(out, "read")
	}
	if shell == "never" {
		out = append(out, "shell")
	}
	// "write" never goes here: it would allow every path on the computer.
	// kiroToolsSettings allows the project folder instead.
	for _, sid := range adapter.IncludedMCPServerIDs(run, report) {
		for _, tool := range run.MCPServers[sid].Tools {
			out = append(out, "@"+sid+"/"+tool.Name)
		}
	}
	return out
}

// kiroToolsSettings maps network deny / shell floor onto CLI 2.x toolsSettings
// (loadable on 2.20.1). V3 `permissions.rules` is not used until that field
// stops making agents invisible to `kiro-cli agent list` / `--agent`.
func kiroToolsSettings(run *space.ResolvedAgentRun) map[string]any {
	bash := map[string]any{
		"denyByDefault": false,
	}
	if adapter.NetworkDenied(run) {
		// CLI 2.x deniedCommands are full-string regexes anchored with \A and \z
		// (https://kiro.dev/docs/cli/reference/built-in-tools/). Prefix patterns
		// such as ^curl\b do not match curl with arguments. These rules cover
		// the bare command, arguments, surrounding whitespace, and common
		// absolute paths. They are not a complete network block.
		bash["deniedCommands"] = kiroDeniedNetworkCommandPatterns()
	}
	// denyByDefault would refuse a command instead of asking about it. Shell is
	// left out of allowedTools, so Kiro asks for each command.
	out := map[string]any{"execute_bash": bash, "shell": bash}
	if !adapter.FSReadAllowed(run) {
		denyAll := map[string]any{"deniedPaths": []string{"**"}}
		out["read"] = denyAll
		out["glob"] = denyAll
		out["grep"] = denyAll
	}
	if !adapter.FSWriteAllowed(run) {
		out["write"] = map[string]any{"deniedPaths": []string{"**"}}
	} else if _, ok := adapter.KiroWriteGuard(); ok {
		// Kiro's working directory is the project folder. It asks about any
		// other path. The guard hook covers paths that only look inside.
		out["write"] = map[string]any{"allowedPaths": []string{"./**"}}
	}
	// Any other agent would bring its own tools, tool servers and approvals. A
	// copy of this one keeps the limits and hooks of the session.
	out["subagent"] = map[string]any{"availableAgents": []string{run.AgentID}}
	return out
}

// kiroDeniedNetworkCommandPatterns returns CLI 2.x shell deniedCommands for
// curl, wget, nc, and ncat. Patterns avoid look-around, which Kiro rejects.
func kiroDeniedNetworkCommandPatterns() []string {
	names := []string{"curl", "ncat", "nc", "wget"}
	dirs := []string{"/bin", "/opt/homebrew/bin", "/usr/bin", "/usr/local/bin"}
	out := make([]string, 0, len(names)*(1+len(dirs)))
	for _, name := range names {
		out = append(out, `\s*`+name+`(\s+.*)?\s*`)
		for _, dir := range dirs {
			out = append(out, `\s*`+dir+`/`+name+`(\s+.*)?\s*`)
		}
	}
	return out
}

func kiroMCPServers(run *space.ResolvedAgentRun, report compatibility.Report) (map[string]any, []adapter.ProjectionFile) {
	servers := map[string]any{}
	var extras []adapter.ProjectionFile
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
				// Official Kiro MCP env form: ${NAME} expands from process env.
				// Do not write SecretPlaceholder here — DestProjection is model-readable.
				env[b.ValueFrom.Environment] = adapter.HostEnvInterpolation(b.ValueFrom.Environment)
			}
			entry["env"] = env
		}
		servers[sid] = entry
		for _, f := range srv.Files {
			extras = append(extras, adapter.File(f, run, f, nil))
		}
	}
	return servers, extras
}

// kiroGuardHooks are Agent2Host's own checks before a tool call on CLI 2.x. A
// tool that is only missing from allowedTools is not off: Kiro then asks the
// user about it. A hook that blocks a call does so before that question.
func kiroGuardHooks(run *space.ResolvedAgentRun) []any {
	var out []any
	guard := func(tool, command string) {
		out = append(out, map[string]any{"type": "command", "command": command, "matcher": tool})
	}
	if command, ok := adapter.KiroWriteGuard(); ok && adapter.FSWriteAllowed(run) {
		guard("fs_write", command)
	}
	if !adapter.FSReadAllowed(run) {
		// deniedPaths does not stop all of these.
		for _, tool := range []string{"fs_read", "glob", "grep", "code", "knowledge"} {
			guard(tool, adapter.BlockingHook("this Agent has no read access."))
		}
	} else if !adapter.FSWriteAllowed(run) {
		guard("code", adapter.KiroCodeGuard())
	}
	if adapter.NetworkDenied(run) {
		for _, tool := range []string{"web_search", "web_fetch", "use_aws"} {
			guard(tool, adapter.BlockingHook("this Agent has no network access."))
		}
	}
	if adapter.ShellExecuteDeclared(run) == "always" {
		guard("subagent", adapter.BlockingHook("this Agent needs an approval for each shell command, and Kiro can approve those of several subagents at once."))
	}
	// A project setting can turn this tool on.
	guard("delegate", adapter.BlockingHook("the agent that it starts would run every tool without asking."))
	return out
}

func kiroHooks(run *space.ResolvedAgentRun, report compatibility.Report, dialect string) (any, []adapter.ProjectionFile) {
	// kiro-cli 2.20.1 embeds hooks in the agent JSON with camelCase triggers
	// (agentSpawn / preToolUse / postToolUse / stop). PascalCase names
	// (AgentSpawn, …) invalidate the entire agent file → "agent not found".
	hostEvents := map[string]string{
		adapter.HookSessionStart:   "agentSpawn",
		adapter.HookBeforeToolCall: "preToolUse",
		adapter.HookAfterToolCall:  "postToolUse",
		adapter.HookAgentStop:      "stop",
	}
	bindings := adapter.IncludedHookBindings(adapter.HostKiro, run, report)
	if len(bindings) == 0 {
		return nil, nil
	}
	out := map[string]any{}
	for _, b := range bindings {
		entry := map[string]any{"type": "command", "command": b.Command}
		if len(b.EnvVars) > 0 {
			env := map[string]string{}
			for _, name := range b.EnvVars {
				env[name] = adapter.HostEnvInterpolation(name)
			}
			entry["env"] = env
		}
		event := hostEvents[b.Event]
		entries, _ := out[event].([]any)
		out[event] = append(entries, entry)
	}
	files := adapter.HookFiles(run, bindings)
	if dialect == adapter.DialectKiroAgentJSONV3 {
		return kiroV3Hooks(out), files
	}
	return out, files
}

func kiroV3Hooks(legacy map[string]any) []any {
	order := []struct{ from, to string }{
		{"agentSpawn", "SessionStart"},
		{"preToolUse", "PreToolUse"},
		{"postToolUse", "PostToolUse"},
		{"stop", "Stop"},
	}
	var out []any
	for _, item := range order {
		raw, ok := legacy[item.from]
		if !ok {
			continue
		}
		entries, _ := raw.([]any)
		for i, entry := range entries {
			out = append(out, map[string]any{
				"name":    item.to + "-" + fmt.Sprintf("%d", i),
				"trigger": item.to,
				"action":  entry,
			})
		}
	}
	return out
}

func kiroPermissionRules(run *space.ResolvedAgentRun, report compatibility.Report) []map[string]any {
	var rules []map[string]any
	add := func(capability, effect string, match []string) {
		rule := map[string]any{"capability": capability, "effect": effect}
		if len(match) > 0 {
			rule["match"] = match
		}
		rules = append(rules, rule)
	}
	if adapter.FSReadAllowed(run) {
		add("fs_read", "allow", nil)
	} else {
		add("fs_read", "deny", nil)
	}
	if adapter.FSWriteAllowed(run) {
		add("fs_write", "allow", nil)
	} else {
		add("fs_write", "deny", nil)
	}
	switch adapter.ShellExecuteDeclared(run) {
	case "never":
		add("shell", "allow", nil)
	default:
		add("shell", "ask", nil)
	}
	if adapter.NetworkDenied(run) {
		add("web_fetch", "deny", nil)
		add("web_search", "deny", nil)
		add("sandbox_network", "deny", []string{"*"})
	} else {
		add("web_fetch", "allow", nil)
		add("web_search", "allow", nil)
		add("sandbox_network", "allow", []string{"*"})
	}
	for _, sid := range adapter.IncludedMCPServerIDs(run, report) {
		for _, tool := range run.MCPServers[sid].Tools {
			add("mcp", "allow", []string{sid + "/" + tool.Name})
		}
	}
	return rules
}

func kiroSandboxDoc(run *space.ResolvedAgentRun) map[string]any {
	network := "DEFAULT_ALLOWED"
	if adapter.NetworkDenied(run) {
		network = "DEFAULT_BLOCKED"
	}
	return map[string]any{
		"enabled":       true,
		"networkAccess": network,
		"fsMode":        "block",
	}
}
