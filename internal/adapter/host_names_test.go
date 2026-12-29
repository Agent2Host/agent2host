package adapter_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/claude"
	"github.com/agent2host/agent2host/internal/adapter/committed"
	"github.com/agent2host/agent2host/internal/adapter/kiro"
	"github.com/agent2host/agent2host/internal/space"
)

// namedRun has one Skill and a tool for each "server/tool". A ! at the end means
// that the Agent can do without it.
func namedRun(skill string, tools ...string) *space.ResolvedAgentRun {
	split := func(name string) (string, *bool) {
		required := !strings.HasSuffix(name, "!")
		return strings.TrimSuffix(name, "!"), &required
	}
	run := withNetworkAllow(sampleRun(false, false))
	id, required := split(skill)
	run.Skills[0].ID, run.Skills[0].Required = id, *required
	run.MCPServers = map[string]space.ResolvedMCP{}
	for _, name := range tools {
		name, required := split(name)
		server, tool, _ := strings.Cut(name, "/")
		entry := run.MCPServers[server]
		entry.Transport, entry.Command = "stdio", "python3"
		entry.Tools = append(entry.Tools, space.ResolvedTool{Name: tool, Required: required})
		run.MCPServers[server] = entry
	}
	return run
}

// Every case below was seen in a real session, or in the Host's own list of
// tools, with the names on the right side of the comment.
func TestNamesThatAHostDoesNotOffer(t *testing.T) {
	long := func(n int) string { return strings.Repeat("n", n) }
	const allHosts = "claude-code kiro codex antigravity-cli"
	for _, tc := range []struct {
		skill string
		tools []string
		// left names what a session has to go without, on these Hosts only.
		hosts string
		left  []string
		// antigravity is set when Antigravity CLI leaves out something else.
		antigravity []string
	}{
		{skill: "notes", tools: []string{"kit/find", "kit/find_it", "other/find-it"}},
		{skill: "loop", hosts: "claude-code", left: []string{"Skill loop"}},
		{skill: "steward", hosts: "claude-code", left: []string{"Skill steward"}},
		{skill: "notes", tools: []string{"ide/find"}, hosts: "claude-code", left: []string{"tool find of the server ide"}},
		{skill: "notes", tools: []string{"computer-use/find"}, hosts: "claude-code", left: []string{"tool find of the server computer-use"}},
		{skill: "notes", tools: []string{"claude-artifacts/find", "easel/look"}},
		{skill: "notes", tools: []string{"builtin/find"}, hosts: "kiro", left: []string{"tool find of the server builtin"}},
		{skill: "notes", tools: []string{"kit/read"}, hosts: "kiro", left: []string{"tool read of the server kit"}},
		{skill: "notes", tools: []string{"kit/goal"}, hosts: "kiro", left: []string{"tool goal of the server kit"}},
		{skill: "notes", tools: []string{"kit/report_issue"}, hosts: "kiro", left: []string{"tool report_issue of the server kit"}},
		{skill: "notes", tools: []string{"kit/Read", "kit/GREP", "kit/todo", "kit/read_file"}},

		// Kiro compares names without the special characters.
		{skill: "notes", tools: []string{"kit/re.ad"}, hosts: "kiro antigravity-cli", left: []string{"tool re.ad of the server kit"}},
		{skill: "notes", tools: []string{"kit/look-up", "kit/lookup"}, hosts: "kiro", left: []string{"tool look-up of the server kit", "tool lookup of the server kit"}},
		{skill: "notes", tools: []string{"kit/2x", "kit/a2x"}, hosts: "kiro", left: []string{"tool 2x of the server kit", "tool a2x of the server kit"}},
		{skill: "notes", tools: []string{"kit/_x", "kit/a_x"}, hosts: "kiro", left: []string{"tool _x of the server kit", "tool a_x of the server kit"}},
		{skill: "notes", tools: []string{"kit/UP", "kit/up"}},

		// Two servers with the same tool name.
		{skill: "notes", tools: []string{"one/find", "two/find"}, hosts: "kiro", left: []string{"tool find of the server one", "tool find of the server two"}},

		// Claude Code writes _ for the same characters.
		{skill: "notes", tools: []string{"kit/a+b", "kit/a_b"}, hosts: "claude-code", left: []string{"tool a+b of the server kit", "tool a_b of the server kit"}, antigravity: []string{"tool a+b of the server kit"}},
		{skill: "notes", tools: []string{"one/a_b", "two/a_b"}, hosts: "kiro", left: []string{"tool a_b of the server one", "tool a_b of the server two"}},
		{skill: "notes", tools: []string{"kit/wild*"}, hosts: "kiro antigravity-cli", left: []string{"tool wild* of the server kit"}},

		{skill: "notes", tools: []string{"kit/" + long(56)}},
		{skill: "notes", tools: []string{"kit/" + long(57)}, hosts: "antigravity-cli", left: []string{"tool " + long(57) + " of the server kit"}},
		{skill: "notes", tools: []string{"kit/" + long(64)}, hosts: "antigravity-cli", left: []string{"tool " + long(64) + " of the server kit"}},
		{skill: "notes", tools: []string{"kit/" + long(65)}, hosts: "antigravity-cli kiro", left: []string{"tool " + long(65) + " of the server kit"}},
		{skill: "notes", tools: []string{"kit/" + long(118)}, hosts: "antigravity-cli kiro", left: []string{"tool " + long(118) + " of the server kit"}},
		{skill: "notes", tools: []string{"kit/" + long(119)}, hosts: "antigravity-cli kiro claude-code", left: []string{"tool " + long(119) + " of the server kit"}},
	} {
		for _, host := range strings.Fields(allHosts) {
			var want []string
			if slices.Contains(strings.Fields(tc.hosts), host) {
				want = tc.left
			} else if host == adapter.HostAntigravityCLI {
				want = tc.antigravity
			}
			reg := committed.New(foundLook(), stubVersion)
			out, err := adapter.RunPipeline(reg, host, namedRun(tc.skill, tc.tools...), adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
			if err != nil {
				t.Fatalf("%s %s %v: %v", host, tc.skill, tc.tools, err)
			}
			// The Agent needs all of it, so nothing may be left out unnoticed.
			if refused := out.Report.Decision == "refused"; refused != (len(want) > 0) {
				t.Errorf("%s %s %v: decision %s (%s)", host, tc.skill, tc.tools, out.Report.Decision, out.RefuseReason)
			} else if refused && !(strings.Contains(out.RefuseReason, "it cannot use the "+want[0]+": ") && strings.HasSuffix(out.RefuseReason, "; rename it, or use another Host")) {
				t.Errorf("%s %s %v: reason %q, want %s", host, tc.skill, tc.tools, out.RefuseReason, want[0])
			}

			// The same names, but the Agent can do without them.
			optional := make([]string, len(tc.tools))
			for i, tool := range tc.tools {
				optional[i] = tool + "!"
			}
			ev, err := adapter.EvaluatePipeline(reg, host, namedRun(tc.skill+"!", optional...), adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
			if err != nil || ev.Report.Decision == "refused" {
				t.Fatalf("%s %s %v: %v %s", host, tc.skill, optional, err, ev.RefuseReason)
			}
			if host == adapter.HostKiro && len(want) > 1 {
				want = want[1:] // the first one keeps the name
			}
			if len(ev.Notices) != len(want) {
				t.Errorf("%s %s %v: notices %q, want one for each of %q", host, tc.skill, optional, ev.Notices, want)
				continue
			}
			for i, what := range want {
				if !strings.HasPrefix(ev.Notices[i], "This session goes without the "+what+": ") {
					t.Errorf("%s: notice %q, want one about %s", host, ev.Notices[i], what)
				}
			}
			if _, err := ev.Project(namedRun(tc.skill+"!", optional...), adapter.ProjectionContext{}); err != nil {
				t.Errorf("%s %s %v: %v", host, tc.skill, optional, err)
			}
		}
	}
}

// A tool that the Agent needs keeps the name, wherever it is in the list.
func TestKiroKeepsTheNeededToolOfTwo(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	for _, tc := range []struct {
		tools   []string
		allowed []string
		refused bool
	}{
		{tools: []string{"one/find!", "two/find!"}, allowed: []string{"@one/find"}},
		{tools: []string{"one/find!", "two/find"}, allowed: []string{"@two/find"}},
		{tools: []string{"one/find", "two/find!", "two/look"}, allowed: []string{"@one/find", "@two/look"}},
		{tools: []string{"one/find", "two/find"}, refused: true},
	} {
		run := namedRun("notes", tc.tools...)
		out, err := adapter.RunPipeline(reg, adapter.HostKiro, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
		if err != nil {
			t.Fatal(err)
		}
		if out.Report.Decision == "refused" != tc.refused {
			t.Fatalf("%v: %s %s", tc.tools, out.Report.Decision, out.RefuseReason)
		}
		if tc.refused {
			if !strings.Contains(out.RefuseReason, "Kiro offers only one tool as find, and this Agent has 2") {
				t.Errorf("reason %q", out.RefuseReason)
			}
			continue
		}
		var doc struct {
			AllowedTools []string       `json:"allowedTools"`
			MCPServers   map[string]any `json:"mcpServers"`
		}
		if err := json.Unmarshal([]byte(fileBody(out.Plans.Projection.Files, kiro.AgentsDirRel+"/example-agent.json")), &doc); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, name := range doc.AllowedTools {
			if strings.HasPrefix(name, "@") {
				got = append(got, name)
			}
		}
		if !adapter.StringSetEqual(got, tc.allowed) || len(run.MCPServers["one"].Tools) != 1 {
			t.Errorf("%v: allowed %v, want %v", tc.tools, got, tc.allowed)
		}
	}
}

// Claude Code asks about a declared tool when the rule has another name than the
// one it uses itself.
func TestClaudeAllowsToolsUnderItsOwnNames(t *testing.T) {
	plans := projectAllowed(t, adapter.HostClaudeCode, namedRun("notes", "n-dot/browser.click", "kit/plain-name", "kit/repos/list", "kit/naïve", "kit/a😀b"))
	var set claude.ProjectedSettings
	if err := json.Unmarshal([]byte(fileBody(plans.Projection.Files, claude.SettingsRel)), &set); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mcp__n-dot__browser_click", "mcp__kit__plain-name", "mcp__kit__repos_list", "mcp__kit__na_ve", "mcp__kit__a__b"} {
		if !adapter.StringSetContains(set.Permissions.Allow, name) {
			t.Errorf("%s is missing in %v", name, set.Permissions.Allow)
		}
	}
}

func TestNamesDoNotMatterWhenTheHostIsMissing(t *testing.T) {
	reg := committed.New(missingLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostKiro, namedRun("notes", "kit/read"), adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
	if err != nil || out.Report.Decision != "refused" || strings.Contains(out.RefuseReason, "read") || len(out.Notices) > 0 {
		t.Fatalf("%v %s %q %q", err, out.Report.Decision, out.RefuseReason, out.Notices)
	}
}

// All official Agents and their tools keep working.
func TestOfficialNamesFitEveryHost(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	for _, name := range []string{"dev-studio/code-reviewer", "research-lab/web-researcher", "ops-desk/deploy-guard"} {
		system, agent, _ := strings.Cut(name, "/")
		for _, host := range reg.HostIDs() {
			ev, err := adapter.EvaluatePipeline(reg, host, registerOfficialRun(t, system, agent), adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
			if err != nil {
				t.Fatal(err)
			}
			if text := fmt.Sprint(ev.RefuseReason, ev.Notices); strings.Contains(text, "another Host") || strings.Contains(text, "goes without") {
				t.Errorf("%s on %s: %s", name, host, text)
			}
		}
	}
}
