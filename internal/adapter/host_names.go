package adapter

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

// A Host keeps some names for itself, and some names do not fit its own rules.
// It then leaves the Agent's Skill or tool out, or uses its own, mostly without
// a word. These lists come from real sessions with Claude Code 2.1.358, Kiro
// 2.21.0 and Antigravity CLI 1.6.4. Codex 0.180.0 changes such tool names itself.
var (
	// A Claude Code window uses its own Skill in place of the Agent's.
	claudeOwnSkills  = []string{"claude-api", "clear", "eval-builder", "loop", "mcp", "plugin", "reload-plugins", "ship", "steward"}
	claudeOwnServers = []string{"claude-code-remote", "claude-in-chrome", "computer-use", "ide", "workspace"}
	kiroOwnServers   = []string{"builtin"}
	// Kiro's engines, with and without a window, do not keep the same names.
	kiroOwnTools = []string{
		"code", "delegate", "execute_bash", "fs_read", "fs_write", "glob", "goal", "grep", "introspect", "knowledge", "read",
		"report_issue", "session", "shell", "subagent", "thinking", "todo_list", "use_aws", "use_subagent", "web_fetch", "web_search", "write",
	}
	// Grok Build 2.0.25 uses server__tool as its catalog key.
	grokServerName      = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_-]*$`)
	grokToolName        = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	antigravityToolName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
)

const (
	claudeToolNameLimit = 128 // together with the server's name
	kiroToolNameLimit   = 64
)

// hostNameProblems says why a Host would not offer some of the Agent's Skills
// and tools. A tool is named by its server and its own name.
func hostNameProblems(hostID string, run *space.ResolvedAgentRun) (skills map[string]string, tools map[[2]string]string) {
	skills, tools = map[string]string{}, map[[2]string]string{}
	if hostID == HostClaudeCode {
		for _, sk := range run.Skills {
			if slices.Contains(claudeOwnSkills, sk.ID) {
				skills[sk.ID] = "Claude Code has its own Skill with this name"
			}
		}
	}
	req, err := compatibility.BuildRequirement(run)
	if err != nil {
		return skills, tools
	}
	same := map[string][]compatibility.MCPReq{}
	for _, tool := range req.MCP {
		seen, why := hostToolName(hostID, tool.ServerID, tool.Name)
		if why != "" {
			tools[[2]string{tool.ServerID, tool.Name}] = why
		} else if seen != "" {
			same[seen] = append(same[seen], tool)
		}
	}
	for seen, list := range same {
		if len(list) < 2 {
			continue
		}
		title, keep := "Claude Code", -1
		if hostID == HostKiro {
			title, keep = "Kiro", onlyNeeded(list)
		}
		for i, tool := range list {
			if i != keep {
				tools[[2]string{tool.ServerID, tool.Name}] = fmt.Sprintf("%s offers only one tool as %s, and this Agent has %d", title, seen, len(list))
			}
		}
	}
	return skills, tools
}

// onlyNeeded picks the tool that keeps a name on Kiro, where the session can
// leave the others out by their server. Claude Code gets all of them from one
// server and picks one itself. With two that the Agent needs, there is none.
func onlyNeeded(list []compatibility.MCPReq) int {
	keep := 0
	for i, tool := range list {
		if !tool.Required {
			continue
		}
		if list[keep].Required && keep != i {
			return -1
		}
		keep = i
	}
	return keep
}

// hostToolName returns the name under which a Host tells tools apart, or why it
// would not offer this one. An empty name means that the Host copes by itself.
func hostToolName(hostID, serverID, tool string) (seen, why string) {
	switch hostID {
	case HostClaudeCode:
		seen = ClaudeToolName(serverID, tool)
		switch {
		case slices.Contains(claudeOwnServers, serverID):
			why = "Claude Code has its own tool server with this name"
		case len(seen) > claudeToolNameLimit:
			why = "the name is too long for Claude Code"
		}
	case HostKiro:
		seen = kiroToolName(tool)
		switch {
		case slices.Contains(kiroOwnServers, serverID):
			why = "Kiro does not accept a tool server with this name"
		case slices.Contains(kiroOwnTools, tool), slices.Contains(kiroOwnTools, seen):
			why = "Kiro has its own tool with this name"
		case len(tool) > kiroToolNameLimit:
			why = "the name is too long for Kiro"
		case strings.ContainsAny(tool, "*?"):
			why = "Kiro reads * and ? in a name as a pattern for other tools"
		}
	case HostGrok:
		key := serverID + "__" + tool
		switch {
		case !grokServerName.MatchString(serverID):
			why = "Grok tool servers must start with a letter or _ and use only ASCII letters, digits, _ and -"
		case !grokToolName.MatchString(tool):
			why = "Grok tool names must contain only ASCII letters, digits, _ and -"
		case strings.Count(key, "__") != 1 || strings.Contains(key, "___"):
			why = "Grok needs exactly one unambiguous __ separator between server and tool"
		case len(key) > 256:
			why = "Grok accepts at most 256 characters in the combined server__tool name"
		}
	case HostAntigravityCLI:
		if !antigravityToolName.MatchString("mcp_" + serverID + "_" + tool) {
			why = "Antigravity CLI accepts only letters, digits, _ and - in a tool name, and 64 of them together with the server's name"
		}
	}
	return seen, why
}

// ClaudeToolName is the name under which Claude Code offers a tool. It puts _
// in place of every character that such a name cannot have.
func ClaudeToolName(serverID, tool string) string {
	name := []byte("mcp__" + serverID + "__")
	for _, unit := range utf16.Encode([]rune(tool)) {
		if unit < 0x80 && plainServerName(string(rune(unit))) {
			name = append(name, byte(unit))
		} else {
			name = append(name, '_')
		}
	}
	return string(name)
}

// kiroToolName is how Kiro's engine without a window compares names: it leaves
// out all other characters, and a name always starts with a letter.
func kiroToolName(tool string) string {
	name := strings.Map(func(r rune) rune {
		if r == '-' || !plainServerName(string(r)) {
			return -1
		}
		return r
	}, tool)
	if name != "" && (name[0] == '_' || name[0] >= '0' && name[0] <= '9') {
		name = "a" + name
	}
	return name
}

// nameNotes explains what the report leaves out because of its name, and why the
// Agent cannot start when it needs that.
func nameNotes(hostID string, run *space.ResolvedAgentRun, report compatibility.Report) (refuse string, notices []string) {
	skills, tools := hostNameProblems(hostID, run)
	add := func(required bool, what, why string) {
		switch {
		case why == "":
		case !required:
			notices = append(notices, fmt.Sprintf("This session goes without the %s: %s.", what, why))
		case refuse == "":
			refuse = fmt.Sprintf("it cannot use the %s: %s; rename it, or use another Host", what, why)
		}
	}
	for _, it := range report.Capabilities.Skills.Items {
		add(it.Required, "Skill "+it.ID, skills[it.ID])
	}
	for _, it := range report.Capabilities.MCP.Items {
		add(it.Required, fmt.Sprintf("tool %s of the server %s", it.Name, it.ServerID), tools[[2]string{it.ServerID, it.Name}])
	}
	return refuse, notices
}

// withIncludedTools returns run with only those tools that the report includes,
// because the Adapters allow every tool of a server.
func withIncludedTools(run *space.ResolvedAgentRun, report compatibility.Report) *space.ResolvedAgentRun {
	left := map[[2]string]bool{}
	for _, it := range report.Capabilities.MCP.Items {
		if it.Disposition != "include" {
			left[[2]string{it.ServerID, it.Name}] = true
		}
	}
	if len(left) == 0 {
		return run
	}
	out := *run
	out.MCPServers = make(map[string]space.ResolvedMCP, len(run.MCPServers))
	for id, srv := range run.MCPServers {
		srv.Tools = slices.DeleteFunc(slices.Clone(srv.Tools), func(tool space.ResolvedTool) bool { return left[[2]string{id, tool.Name}] })
		out.MCPServers[id] = srv
	}
	return &out
}
