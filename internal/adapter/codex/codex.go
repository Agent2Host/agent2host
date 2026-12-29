package codex

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

// Codex Adapter dictionary (not Source). Launch the user's installed Codex
// with its own ~/.codex login and config. Session rules are overlaid with -c.
//
//	$A2H_PRIVATE/codex-home/config.toml   // generated session rules, loaded via -c
//	$A2H_WORKSPACE/AGENTS.md              // SOP
//	$A2H_PRIVATE/codex-user-home/.agents/skills/<id>/SKILL.md
//	                                      // session skills; Codex loads $HOME/.agents/skills
const (
	HomeDirRel         = "codex-home"
	ConfigRel          = HomeDirRel + "/config.toml"
	AgentsRel          = HomeDirRel + "/AGENTS.md"
	SessionUserHomeRel = "codex-user-home"
	SkillsDirRel       = SessionUserHomeRel + "/.agents/skills"
	EnvHome            = "CODEX_HOME"
	EnvUserHome        = "HOME"
)

func SessionUserHomeToken() string {
	return adapter.PrivateToken + "/" + SessionUserHomeRel
}

func UserCodexHomeToken() string {
	return adapter.UserHomeToken + "/.codex"
}

func Intent(run *space.ResolvedAgentRun, probe adapter.ProbeResult) adapter.ControlIntent {
	if run == nil || !probe.Found {
		return adapter.ControlIntent{}
	}
	var c adapter.ControlIntent
	c.Controls = []adapter.PlannedControl{
		{Kind: adapter.ControlSandbox, Via: adapter.ViaProjectionFile, Rel: ConfigRel, Derivation: "codex: config.toml permission profile filesystem+network"},
		{Kind: adapter.ControlPermissions, Via: adapter.ViaProjectionFile, Rel: ConfigRel, Derivation: "codex: config.toml default_permissions profile"},
		{Kind: adapter.ControlApprovals, Via: adapter.ViaLaunchArg, Rel: "--ask-for-approval", Derivation: "codex: --ask-for-approval on_boundary|always|never"},
	}
	adapter.AppendEnvironmentSecrets(&c, run)
	for _, sid := range adapter.SortedMCPServerIDs(run) {
		c.Controls = append(c.Controls, adapter.PlannedControl{
			Kind: adapter.ControlMCP, ID: sid, Via: adapter.ViaProjectionFile, Rel: ConfigRel,
			Derivation: "codex: config.toml mcp_servers env_vars names; values on process env",
		})
	}
	adapter.AppendMCPSecrets(&c, run)
	if run.Hooks != nil {
		c.Controls = append(c.Controls, adapter.PlannedControl{
			Kind: adapter.ControlHook, Via: adapter.ViaProjectionFile, Rel: ConfigRel,
			Derivation: "codex: non-managed hooks stay skipped until /hooks trust; launch cannot prove execution",
		})
		adapter.AppendHookSecrets(&c, run)
	}
	adapter.MarkUnverifiedProcessEnvSecrets(&c)
	return c
}

func projectCodex(run *space.ResolvedAgentRun, report compatibility.Report, files []adapter.ProjectionFile, lp adapter.LaunchPlan, dialect string, pctx adapter.ProjectionContext) ([]adapter.ProjectionFile, adapter.LaunchPlan, error) {
	sop := ""
	for _, f := range files {
		if f.RelPath == "AGENTS.md" || strings.HasSuffix(f.RelPath, "/AGENTS.md") {
			sop = string(f.Content)
			break
		}
	}
	if sop == "" {
		sop = string(adapter.CopyContent(run, run.SOP)) + adapter.SessionFileHints(run, report, false)
	}
	sop = string(adapter.WrapNamedAgentSOP(run, []byte(sop)))
	cfg, extras := codexConfigTOML(run, report, sop, dialect, pctx)
	files = append(files, extras...)
	files = append(files, adapter.ProjectionFile{
		RelPath: ConfigRel, Class: adapter.DestHostPrivate, Content: cfg, FromContent: "adapter:codex-config",
	})
	files = append(files, adapter.ProjectionFile{
		RelPath: AgentsRel, Class: adapter.DestHostPrivate, Content: []byte(sop), FromContent: run.SOP,
	})

	approval := ApprovalFlag(run)
	var args []string
	if dialect == adapter.DialectCodexSandboxMode {
		args = []string{"--sandbox", codexSandboxFlag(run)}
		if approval != "" {
			args = append([]string{"--ask-for-approval", approval}, args...)
		}
	} else {
		// Do not pass --sandbox: that flag selects the legacy sandbox_mode model
		// and ignores default_permissions. Session rules are applied with -c.
		args = []string{"--ask-for-approval", approval}
	}
	// Codex 0.149.1 rejects --add-dir when effective permissions are not writable.
	// cwd is the approved work root so relative writes stay in the project.
	// Session skills load from a per-run HOME; login stays in the user's ~/.codex.
	if codexLaunchAllowsAddDir(run) {
		args = append(args, "--add-dir", adapter.WorkingDirToken)
	}
	overrides, err := CodexConfigCLIOverrides(cfg)
	if err != nil {
		return files, lp, err
	}
	if err := ValidateMCPArgs(overrides); err != nil {
		return files, lp, err
	}
	args = append(args, overrides...)
	lp.Args = args
	if lp.Env == nil {
		lp.Env = map[string]string{}
	}
	lp.Env[EnvUserHome] = SessionUserHomeToken()
	lp.Env[EnvHome] = UserCodexHomeToken()
	lp.WorkingDirClass = adapter.DestWorkingDir
	// Codex 0.180.0 ends when its window is closed or it is told to stop, but
	// the command it runs goes on.
	lp.LeavesCommands = true
	return files, lp, nil
}

func codexSandboxFlag(run *space.ResolvedAgentRun) string {
	if !adapter.FSWriteAllowed(run) {
		return "read-only"
	}
	return "workspace-write"
}

func ApprovalFlag(run *space.ResolvedAgentRun) string {
	shell := "on_boundary"
	if run != nil && run.Approvals != nil && run.Approvals.ShellExecute != nil {
		shell = *run.Approvals.ShellExecute
	}
	if shell == "never" {
		return "never"
	}
	// "always" never gets here: Codex cannot ask every time, so it is refused.
	return "on-request"
}

func codexConfigTOML(run *space.ResolvedAgentRun, report compatibility.Report, sop, dialect string, pctx adapter.ProjectionContext) ([]byte, []adapter.ProjectionFile) {
	var extras []adapter.ProjectionFile
	type mcpBlock struct {
		id, cmd string
		args    []string
		tools   []string
		env     []string
	}
	var servers []mcpBlock
	for _, sid := range adapter.IncludedMCPServerIDs(run, report) {
		srv := run.MCPServers[sid]
		packed := adapter.PackedFilesFromMCP(srv.Files)
		cmd, args := adapter.BindWorkspaceArgv(srv.Command, srv.Args, packed)
		block := mcpBlock{id: sid, cmd: cmd, args: args, env: mcpEnvVarNames(srv.Environment)}
		for _, t := range srv.Tools {
			block.tools = append(block.tools, t.Name)
		}
		servers = append(servers, block)
		for _, f := range srv.Files {
			extras = append(extras, adapter.File(f, run, f, nil))
		}
	}

	var b strings.Builder
	b.WriteString("# Generated by Agent2Host Codex Adapter — not Source of Truth.\n")
	b.WriteString("developer_instructions = ")
	b.WriteString(adapter.QuoteTOMLString(sop))
	b.WriteByte('\n')
	b.WriteString("approval_policy = ")
	b.WriteString(adapter.QuoteTOMLString(ApprovalFlag(run)))
	b.WriteByte('\n')
	// A trusted project can hand the questions to an automatic reviewer.
	b.WriteString("approvals_reviewer = \"user\"\n")
	if adapter.NetworkDenied(run) {
		// Codex searches the web on its own servers, outside the sandbox.
		b.WriteString("web_search = \"disabled\"\n")
	}
	if dialect == adapter.DialectCodexSandboxMode {
		b.WriteString(codexLegacySandboxTOML(run))
	} else {
		b.WriteString("default_permissions = ")
		b.WriteString(adapter.QuoteTOMLString(codexPermissionProfileName))
		b.WriteByte('\n')
		b.WriteString(codexPermissionProfileTOML(run, pctx))
	}
	b.WriteString("\n[features]\n")
	for _, feature := range adapter.CodexSessionFeatures {
		b.WriteString(feature + " = false\n")
	}
	hooks, hookFiles := codexHooksTOML(run, report)
	if hooks != "" {
		// A trusted project can turn hooks off.
		b.WriteString("hooks = true\n")
	}
	b.WriteString(hooks)
	extras = append(extras, hookFiles...)
	b.WriteString("\n[features.code_mode]\nexcluded_tool_namespaces = [" + adapter.QuoteTOMLString(adapter.CodexWindowTools) + "]\n")
	// Codex adds these to the entries in the user's own config.
	for _, path := range pctx.TurnedOff {
		b.WriteString("\n[[skills.config]]\npath = " + adapter.QuoteTOMLString(path) + "\nenabled = false\n")
	}
	for _, srv := range pctx.ForeignMCPServers {
		b.WriteString(adapter.CodexOffConfig(srv))
	}

	for _, srv := range servers {
		b.WriteString("\n[mcp_servers.")
		b.WriteString(srv.id)
		b.WriteString("]\n")
		b.WriteString("command = ")
		b.WriteString(adapter.QuoteTOMLString(srv.cmd))
		b.WriteByte('\n')
		if len(srv.args) > 0 {
			b.WriteString("args = [")
			for i, a := range srv.args {
				if i > 0 {
					b.WriteString(", ")
				}
				b.WriteString(adapter.QuoteTOMLString(a))
			}
			b.WriteString("]\n")
		}
		b.WriteString("startup_timeout_sec = 60\n")
		if len(srv.tools) > 0 {
			b.WriteString("enabled_tools = [")
			for i, t := range srv.tools {
				if i > 0 {
					b.WriteString(", ")
				}
				b.WriteString(adapter.QuoteTOMLString(t))
			}
			b.WriteString("]\n")
			// Declared tools run without asking, as on the other Hosts. Only
			// write this next to enabled_tools: without that list it would
			// also cover tools the Agent did not declare.
			b.WriteString("default_tools_approval_mode = \"approve\"\n")
		}
		if len(srv.env) > 0 {
			// Official Codex MCP env_vars forwards names only. Secret values
			// stay on the authorized Host process environment, never in -c argv.
			b.WriteString("env_vars = [")
			for i, name := range srv.env {
				if i > 0 {
					b.WriteString(", ")
				}
				b.WriteString(adapter.QuoteTOMLString(name))
			}
			b.WriteString("]\n")
		}
	}
	return []byte(b.String()), extras
}

func mcpEnvVarNames(env []decode.EnvironmentBinding) []string {
	var names []string
	seen := map[string]bool{}
	for _, e := range env {
		name := e.ValueFrom.Environment
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	return names
}

// codexPermissionProfileName exists only for one run. Codex merges a profile
// with the same name from the user's or a trusted project's config into this
// one, so a fixed name would let such a file add write access.
const codexPermissionProfileName = "a2h-" + adapter.RunIDToken

// codexPermissionProfileTOML is the permission-profile model (Codex 0.138.0+).
// It is mutually exclusive with sandbox_mode / [sandbox_workspace_write].
// Do not set :root deny: Codex TUI bootstraps by sandbox-exec of its own
// binary, and that helper cannot start under a root deny (operator-confirmed
// 2026-09-01, system Terminal + empty cwd). Workspace write/read follow
// Codex defaults plus :workspace_roots. StrictReadEnforced stays false.
//
// Do not add ":minimal": the :read-only parent already reads everything it
// covers, and on macOS (Codex 0.149.1) ":minimal" together with any "deny"
// entry makes the system temporary folders writable, even for a read-only Agent.
func codexPermissionProfileTOML(run *space.ResolvedAgentRun, pctx adapter.ProjectionContext) string {
	var b strings.Builder
	header := "\n[permissions." + adapter.QuoteTOMLString(codexPermissionProfileName)
	b.WriteString(header + "]\n")
	b.WriteString("description = \"Agent2Host per-run Codex permission profile\"\n")
	b.WriteString("extends = \":read-only\"\n")
	b.WriteString(header + ".filesystem]\n")
	b.WriteString("\":workspace_roots\" = ")
	b.WriteString(adapter.QuoteTOMLString(codexWorkspaceFSAccess(run)))
	b.WriteByte('\n')
	for _, path := range codexDeniedPaths(pctx) {
		b.WriteString(adapter.QuoteTOMLString(path) + " = \"deny\"\n")
	}
	b.WriteString(header + ".network]\n")
	if adapter.NetworkDenied(run) {
		b.WriteString("enabled = false\n")
	} else {
		b.WriteString("enabled = true\n")
		b.WriteString("mode = \"full\"\n")
	}
	return b.String()
}

// codexDeniedPaths keeps shell commands away from the user's SSH keys. This is
// one folder, not read isolation: other files in the home stay readable.
func codexDeniedPaths(pctx adapter.ProjectionContext) []string {
	paths := []string{adapter.UserHomeToken + "/.ssh/**"}
	if pctx.UserHome == "" {
		return paths
	}
	// The sandbox checks the real path, so follow a linked .ssh folder.
	link := filepath.Join(pctx.UserHome, ".ssh")
	if real, err := filepath.EvalSymlinks(link); err == nil && real != link {
		paths = append(paths, real+"/**")
	}
	return paths
}

// codexHooksTOML writes the hooks the way Codex documents them. Codex skips
// them until the user trusts them with /hooks; nothing here records trust.
func codexHooksTOML(run *space.ResolvedAgentRun, report compatibility.Report) (string, []adapter.ProjectionFile) {
	events := map[string]string{
		adapter.HookSessionStart:   "SessionStart",
		adapter.HookBeforeToolCall: "PreToolUse",
		adapter.HookAfterToolCall:  "PostToolUse",
		adapter.HookAgentStop:      "Stop",
	}
	bindings := adapter.IncludedHookBindings(adapter.HostCodex, run, report)
	var b strings.Builder
	for _, h := range bindings {
		event := events[h.Event]
		b.WriteString("\n[[hooks." + event + "]]\n[[hooks." + event + ".hooks]]\ntype = \"command\"\ncommand = ")
		b.WriteString(adapter.QuoteTOMLString(h.Command) + "\n")
	}
	return b.String(), adapter.HookFiles(run, bindings)
}

func codexLegacySandboxTOML(run *space.ResolvedAgentRun) string {
	var b strings.Builder
	b.WriteString("sandbox_mode = ")
	b.WriteString(adapter.QuoteTOMLString(codexSandboxFlag(run)))
	b.WriteByte('\n')
	b.WriteString("sandbox_workspace_write.writable_roots = []\n")
	if adapter.NetworkDenied(run) {
		b.WriteString("sandbox_workspace_write.network_access = false\n")
	} else {
		b.WriteString("sandbox_workspace_write.network_access = true\n")
	}
	return b.String()
}

func codexWorkspaceFSAccess(run *space.ResolvedAgentRun) string {
	if !adapter.FSReadAllowed(run) {
		return "deny"
	}
	if !adapter.FSWriteAllowed(run) {
		return "read"
	}
	return "write"
}

func codexLaunchAllowsAddDir(run *space.ResolvedAgentRun) bool {
	return codexWorkspaceFSAccess(run) == "write"
}

// CodexConfigCLIOverrides turns a generated session config into Codex -c flags
// so the user's ~/.codex stays in place. Parse failure is returned; callers
// must not start Codex without the session overrides.
func CodexConfigCLIOverrides(raw []byte) ([]string, error) {
	return adapter.CodexConfigCLIOverrides(raw)
}

// DropOmittedMCPEnvVars removes optional MCP env var names that were not
// resolved. It edits planned -c args in memory and does not re-read config.
func DropOmittedMCPEnvVars(args []string, omitted []string) ([]string, error) {
	if len(omitted) == 0 {
		return args, nil
	}
	drop := map[string]bool{}
	for _, name := range omitted {
		if name != "" {
			drop[name] = true
		}
	}
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		if args[i] != "-c" || i+1 >= len(args) {
			out = append(out, args[i])
			continue
		}
		pair := args[i+1]
		i++
		key, val, ok := strings.Cut(pair, "=")
		if !ok || !strings.HasSuffix(key, ".env_vars") {
			out = append(out, "-c", pair)
			continue
		}
		doc, err := adapter.ParseTOMLMap([]byte("names=" + val))
		if err != nil {
			return nil, fmt.Errorf("codex: invalid MCP env_vars array: %w", err)
		}
		names, ok := doc["names"].([]any)
		if !ok || len(doc) != 1 {
			return nil, fmt.Errorf("codex: expected MCP env_vars array")
		}
		kept := make([]any, 0, len(names))
		for _, raw := range names {
			name, ok := raw.(string)
			if !ok {
				return nil, fmt.Errorf("codex: expected MCP environment variable name")
			}
			if !drop[name] {
				kept = append(kept, name)
			}
		}
		out = append(out, "-c", key+"="+adapter.TOMLOverrideLiteral(kept))
	}
	return out, nil
}

// ValidateMCPArgs rejects value-bearing configuration by structure. Searching
// argv for arbitrary resolved values would reject normal values such as "1".
func ValidateMCPArgs(args []string) error {
	for i, arg := range args {
		if strings.Contains(arg, adapter.SecretPlaceholderPrefix) {
			return fmt.Errorf("codex: secret placeholder in launch arguments")
		}
		if arg != "-c" {
			continue
		}
		if i+1 == len(args) {
			return fmt.Errorf("codex: missing -c argument")
		}
		key, _, ok := strings.Cut(args[i+1], "=")
		if !ok {
			return fmt.Errorf("codex: malformed -c argument")
		}
		if serverKey, ok := strings.CutPrefix(key, "mcp_servers."); ok {
			_, field, _ := strings.Cut(serverKey, ".")
			if field == "env" || strings.HasPrefix(field, "env.") {
				return fmt.Errorf("codex: MCP credentials must use env_vars")
			}
		}
	}
	return nil
}
