package grok

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

// Avoid importing tools or instructions from unrelated Host integrations.
// Project files that can still conflict are checked before launch.
const configTOML = `[compat.claude]
agents = false
hooks = false
mcps = false
rules = false
skills = false
sessions = false

[compat.cursor]
agents = false
hooks = false
mcps = false
rules = false
skills = false
sessions = false

[compat.codex]
hooks = false
skills = false
sessions = false
`

const requirementsTOML = `[session]
load_envrc = false

[ui]
disable_bypass_permissions_mode = true
remember_tool_approvals = false

[managed_mcps]
enabled = false
gateway_tools_enabled = false

[workflows]
enabled = false

[subagents]
enabled = false

[sandbox]
profile = "a2h"
auto_allow_bash = false

[sandbox.profiles.a2h]
`

// Paths are expanded by runtime as TOML basic-string interiors. A literal
// TOML string would break on a directory whose name contains an apostrophe.
func array(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = adapter.QuoteTOMLString(value)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

func requirements(run *space.ResolvedAgentRun, report compatibility.Report) ([]byte, []string, error) {
	var b strings.Builder
	b.WriteString("allow_managed_mcp_servers_only = true\nenable_all_project_mcp_servers = false\n")
	ids := adapter.IncludedMCPServerIDs(run, report)
	if len(ids) == 0 {
		b.WriteString("allowed_mcp_servers = []\n")
	}
	var tools, allow []string
	for _, id := range ids {
		srv := run.MCPServers[id]
		command, args := adapter.BindWorkspaceArgv(srv.Command, srv.Args, adapter.PackedFilesFromMCP(srv.Files))
		argv := append([]string{command}, args...)
		for _, arg := range argv {
			// Grok expands these independently of Agent2Host. Do not let an
			// opaque command argument turn into an undeclared environment read.
			if strings.Contains(arg, "${") {
				return nil, nil, fmt.Errorf("%w: Grok expands environment references in arguments of MCP server %s", adapter.ErrDeliveryIncomplete, id)
			}
		}
		b.WriteString("\n[[allowed_mcp_servers]]\nserver_command = " + array(argv) + "\n")
		b.WriteString("\n[mcp_servers." + adapter.QuoteTOMLString(id) + "]\n")
		b.WriteString("command = " + adapter.QuoteTOMLString(command) + "\nargs = " + array(args) + "\n")
		seen := map[string]bool{}
		for _, v := range srv.Environment {
			name := v.ValueFrom.Environment
			if !seen[name] {
				b.WriteString(envAssignment(name))
				seen[name] = true
			}
		}
		for _, tool := range srv.Tools {
			qualified := id + "__" + tool.Name
			tools = append(tools, qualified)
			allow = append(allow, "MCPTool("+qualified+")")
		}
	}
	write, offline := adapter.FSWriteAllowed(run), adapter.NetworkDenied(run)
	base := "workspace"
	deny := []string{"Agent"}
	if !write {
		base = "read-only"
		deny = append(deny, "Edit", "Write")
	}
	if offline {
		deny = append(deny, "WebSearch", "WebFetch", "Bash(curl *)", "Bash(wget *)", "Bash(nc *)", "Bash(ncat *)")
	}
	b.WriteString("\n" + requirementsTOML)
	fmt.Fprintf(&b, "extends = %q\nworkspace_write = %t\nrestrict_network = %t\n", base, write, offline)
	// Cursor project policy is independent of the compat.cursor imports.
	b.WriteString("\n[features]\ncursor_project_policy = false\nactive_agent_messages = false\nshared_daemon = false\ncloud_agents = false\nask_local_reads = false\nproc_protection = true\n")
	if offline {
		b.WriteString("web_fetch = false\n")
	}
	if offline || !write || !adapter.FSReadAllowed(run) {
		b.WriteString("image_gen = false\nimage_edit = false\nvideo_gen = false\n")
	}
	b.WriteString("\n[permission]\nallow = " + array(allow) + "\n")
	b.WriteString("ask = [\"Bash\"]\ndeny = " + array(deny) + "\n")
	return []byte(b.String()), tools, nil
}

func hookConfig(run *space.ResolvedAgentRun, report compatibility.Report, tools []string) ([]byte, error) {
	events := map[string]string{
		adapter.HookSessionStart: "SessionStart", adapter.HookBeforeToolCall: "PreToolUse",
		adapter.HookAfterToolCall: "PostToolUse", adapter.HookAgentStop: "Stop",
	}
	groups := map[string][]any{}
	// MCPTool rules grant permission to the declared tools. They do not
	// remove extra tools published by the same server. Grok evaluates a
	// lookaround containing mcp__ against just the qualified MCP name.
	if len(tools) > 0 {
		names := make([]string, len(tools))
		for i, name := range tools {
			names[i] = regexp.QuoteMeta(name)
		}
		groups["PreToolUse"] = []any{map[string]any{
			"matcher": "^mcp__(?!(?:" + strings.Join(names, "|") + ")$).*",
			"hooks":   []any{map[string]any{"type": "command", "command": "exit 2", "failClosed": true}},
		}}
	}
	for _, b := range adapter.IncludedHookBindings(adapter.HostGrok, run, report) {
		event := events[b.Event]
		groups[event] = append(groups[event], map[string]any{
			"hooks": []any{map[string]any{"type": "command", "command": b.Command}},
		})
	}
	if len(groups) == 0 {
		return nil, nil
	}
	return json.Marshal(map[string]any{"hooks": groups})
}

func controlFiles(run *space.ResolvedAgentRun, report compatibility.Report, off []string) ([]adapter.ProjectionFile, error) {
	policy, tools, err := requirements(run, report)
	if err != nil {
		return nil, err
	}
	hooks, err := hookConfig(run, report, tools)
	if err != nil {
		return nil, err
	}
	config := configTOML
	if slices.Contains(off, adapter.GrokClaudeGrants) {
		// The switch is local to this disposable home. Never run an
		// import, copy Claude grants or edit the user's project settings.
		config += "\n[claude_compat]\nimported = true\n"
	}
	files := []adapter.ProjectionFile{
		{Class: adapter.DestProjection, RelPath: ConfigRel, Content: []byte(config), FromContent: "adapter:grok-config"},
		{Class: adapter.DestProjection, RelPath: RequirementsRel, Content: policy, FromContent: "adapter:grok-policy"},
	}
	if len(hooks) > 0 {
		files = append(files, adapter.ProjectionFile{
			Class: adapter.DestProjection, RelPath: HooksRel, Content: hooks, FromContent: "adapter:grok-hooks",
		})
	}
	return files, nil
}
