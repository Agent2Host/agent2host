package adapter_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/antigravity"
	"github.com/agent2host/agent2host/internal/adapter/claude"
	"github.com/agent2host/agent2host/internal/adapter/codex"
	"github.com/agent2host/agent2host/internal/adapter/committed"
	"github.com/agent2host/agent2host/internal/adapter/kiro"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/source/fixtures"
	"github.com/agent2host/agent2host/internal/space"
)

func digestN(n byte) string {
	return "sha256:" + strings.Repeat("0", 63) + string('0'+n)
}

func foundLook() adapter.LookPathFunc {
	return func(file string) (string, error) { return "/opt/" + file, nil }
}

func missingLook() adapter.LookPathFunc {
	return func(string) (string, error) { return "", errors.New("not found") }
}

func stubVersion(string) (string, error) { return "1.0.0-test", nil }

func withNetworkAllow(run *space.ResolvedAgentRun) *space.ResolvedAgentRun {
	allow := "allow"
	if run.Permissions == nil {
		run.Permissions = &decode.Permissions{}
	}
	run.Permissions.Network = &decode.NetworkPermissions{Default: &allow}
	return run
}

func isolationNone() *string {
	v := "none"
	return &v
}

func sampleRun(sandboxRequired bool, extraSkill bool) *space.ResolvedAgentRun {
	sr := sandboxRequired
	run := &space.ResolvedAgentRun{
		SystemID:         "example-system",
		AgentID:          "example-agent",
		Name:             "Example Agent",
		Description:      "Example agent used by unit tests.",
		ArtifactRevision: digestN(1),
		SOP:              "sops/a.sop.md",
		Skills: []space.ResolvedSkill{
			{ID: "search-policy", Required: true, Name: "Search", Description: "d", Document: "skills/s.skill.md"},
		},
		Content: map[string][]byte{
			"sops/a.sop.md":     []byte("# sop\n"),
			"skills/s.skill.md": []byte("# skill\n"),
		},
		Sandbox: &decode.Sandbox{Required: &sr},
	}
	if extraSkill {
		run.Skills = append(run.Skills, space.ResolvedSkill{
			ID: "pretty", Required: false, Name: "Pretty", Description: "p", Document: "skills/p.skill.md",
		})
		run.Content["skills/p.skill.md"] = []byte("# pretty\n")
	}
	return run
}

func TestSelectUnknownHost(t *testing.T) {
	_, err := committed.Default().Select("not-a-host")
	if !errors.Is(err, adapter.ErrUnsupportedHost) {
		t.Fatalf("got %v", err)
	}
}

func TestDefaultRegistryIDs(t *testing.T) {
	got := committed.Default().HostIDs()
	want := []string{adapter.HostAntigravityCLI, adapter.HostClaudeCode, adapter.HostCodex, adapter.HostGrok, adapter.HostKiro}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestClaudeCodeAllowedProjects(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := withNetworkAllow(sampleRun(true, false))
	out, err := adapter.RunPipeline(reg, adapter.HostClaudeCode, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision == "refused" {
		t.Fatalf("claude-code refused: %+v", out.Report.Activation)
	}
	if out.Report.Activation.Mode != "primary_native" {
		t.Fatalf("activation %s", out.Report.Activation.Mode)
	}
	if out.Plans == nil {
		t.Fatal("expected plans")
	}
	if out.Plans.Launch.Executable != "/opt/claude" {
		t.Fatalf("exe %s", out.Plans.Launch.Executable)
	}
	rels := map[string]bool{}
	for _, f := range out.Plans.Projection.Files {
		rels[f.RelPath] = true
		switch {
		case strings.HasPrefix(f.RelPath, claude.HomeDirRel+"/"):
			if f.Class != adapter.DestHostPrivate {
				t.Fatalf("%s class %s want host_private", f.RelPath, f.Class)
			}
		case strings.HasPrefix(f.RelPath, claude.SkillsDirRel+"/") || strings.HasPrefix(f.RelPath, claude.AgentsDirRel+"/"):
			if f.Class != adapter.DestProjection {
				t.Fatalf("%s class %s want projection", f.RelPath, f.Class)
			}
		default:
			if f.Class != adapter.DestProjection {
				t.Fatalf("class %s %s", f.RelPath, f.Class)
			}
		}
	}
	agentCardRel := claude.AgentsDirRel + "/a2h-example-agent.md"
	if !rels["CLAUDE.md"] || !rels[claude.SkillsDirRel+"/search-policy/SKILL.md"] || !rels[agentCardRel] {
		t.Fatalf("files %v", rels)
	}
	if !rels[".claude/agents/a2h-example-agent.md"] {
		t.Fatal("session agent card must live in the run workspace .claude/agents")
	}
	if !rels[".claude/skills/search-policy/SKILL.md"] {
		t.Fatal("session skills must live in the run workspace .claude/skills")
	}
	overlayDir := adapter.PrivateToken + "/" + claude.HomeDirRel
	args := strings.Join(out.Plans.Launch.Args, " ")
	if !strings.Contains(args, "--agent a2h-example-agent") ||
		!strings.Contains(args, "--settings "+overlayDir+"/settings.json") ||
		!strings.Contains(args, "--add-dir "+adapter.WorkspaceToken) ||
		strings.Contains(args, "--setting-sources") ||
		strings.Contains(args, "--allowedTools") ||
		strings.Contains(args, "--disallowedTools") {
		t.Fatalf("launch args %v", out.Plans.Launch.Args)
	}
	if out.Plans.Launch.WorkingDirClass != adapter.DestWorkingDir {
		t.Fatalf("cwd class %s", out.Plans.Launch.WorkingDirClass)
	}
	if _, ok := out.Plans.Launch.Env[claude.EnvConfig]; ok {
		t.Fatalf("must not redirect CLAUDE_CONFIG_DIR, got %v", out.Plans.Launch.Env)
	}
	body := fileBody(out.Plans.Projection.Files, claude.SettingsRel)
	if !strings.Contains(body, `"enabled": true`) || !strings.Contains(body, `"failIfUnavailable": true`) {
		t.Fatalf("settings:\n%s", body)
	}
	if !strings.Contains(body, `"autoAllowBashIfSandboxed": false`) {
		t.Fatalf("sandboxed Bash must not auto-skip ask:\n%s", body)
	}
	if !strings.Contains(body, `"Bash"`) {
		t.Fatalf("permission rules missing Bash:\n%s", body)
	}
	if !strings.Contains(body, `"WebFetch"`) || !strings.Contains(body, `"WebSearch"`) {
		t.Fatalf("network allow must permit WebFetch/WebSearch in settings:\n%s", body)
	}
	if strings.Contains(body, `"strictAllowlist": true`) {
		t.Fatalf("network allow must not close the sandbox allowlist:\n%s", body)
	}
	if !strings.Contains(body, `"Read"`) || !strings.Contains(body, `"Edit(./**)"`) {
		t.Fatalf("baseline FS allow missing:\n%s", body)
	}
	if strings.Contains(body, `Read(./host-config/**)`) || strings.Contains(body, `Read(host-config/**)`) {
		t.Fatalf("workspace host-config deny is obsolete:\n%s", body)
	}
	card := fileBody(out.Plans.Projection.Files, agentCardRel)
	if strings.Contains(card, "tools:") {
		t.Fatalf("agent card must not restrict native Claude tools:\n%s", card)
	}
	if out.Report.Security.Sandbox.Enforcement != "host_enforced" ||
		out.Report.Security.Permissions.Enforcement != "host_enforced" {
		t.Fatalf("security %+v / %+v", out.Report.Security.Sandbox, out.Report.Security.Permissions)
	}
	assertCard(t, out.Plans.Projection.Files, agentCardRel, "a2h-example-agent", run.Description)
	assertSkillFrontmatter(t, out.Plans.Projection.Files, claude.SkillsDirRel+"/search-policy/SKILL.md", "search-policy", "d")
}

func TestAntigravityAllowsSameNamedContextAndMCPFiles(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := withNetworkAllow(sampleRun(false, false))
	run.Contexts = []space.ResolvedContext{
		{Path: "contexts/agent.md", Isolation: isolationNone()},
		{Path: "contexts/settings.json", Isolation: isolationNone()},
	}
	run.Content["contexts/agent.md"] = []byte("# handbook notes\n")
	run.Content["contexts/settings.json"] = []byte("{\"note\":true}\n")
	run.MCPServers = map[string]space.ResolvedMCP{
		"example-mcp": {
			Command: "python3",
			Args:    []string{"mcp/agent.md"},
			Files:   []string{"mcp/agent.md", "mcp/settings.json"},
			Tools:   []space.ResolvedTool{{Name: "search_policy"}},
		},
	}
	run.Content["mcp/agent.md"] = []byte("# mcp notes\n")
	run.Content["mcp/settings.json"] = []byte("{}\n")
	out, err := adapter.RunPipeline(reg, adapter.HostAntigravityCLI, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision == "refused" {
		t.Fatalf("Antigravity loads only the role card's servers, so this must start: %+v", out.Report.Security.MCPToolIsolation)
	}
	plans := projectAllowed(t, adapter.HostAntigravityCLI, run)
	rels := map[string]bool{}
	for _, f := range plans.Projection.Files {
		rels[f.RelPath] = true
	}
	for _, want := range []string{"contexts/agent.md", "contexts/settings.json", "mcp/agent.md", "mcp/settings.json", antigravity.SettingsRel, antigravity.AgentCardRel("example-agent"), adapter.AntigravityTopMarker} {
		if !rels[want] {
			t.Fatalf("missing %s in %v", want, rels)
		}
	}
}

func TestAntigravityCLIAllowedProjects(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := withNetworkAllow(sampleRun(false, false))
	out, err := adapter.RunPipeline(reg, adapter.HostAntigravityCLI, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision == "refused" {
		t.Fatalf("antigravity-cli refused: %+v", out.Report.Activation)
	}
	if out.Plans == nil {
		t.Fatal("expected plans")
	}
	if out.Plans.Launch.Executable != "/opt/agy" {
		t.Fatalf("exe %s", out.Plans.Launch.Executable)
	}
	rels := map[string]bool{}
	for _, f := range out.Plans.Projection.Files {
		rels[f.RelPath] = true
		switch {
		case strings.HasPrefix(f.RelPath, antigravity.HomeDirRel+"/"):
			if f.Class != adapter.DestHostPrivate {
				t.Fatalf("%s class %s want host_private", f.RelPath, f.Class)
			}
		default:
			if f.Class != adapter.DestProjection {
				t.Fatalf("class %s %s", f.RelPath, f.Class)
			}
		}
	}
	agentCardRel := antigravity.AgentCardRel("example-agent")
	if !rels[antigravity.SOPRel] || !rels[antigravity.SkillsDirRel+"/search-policy/SKILL.md"] || !rels[agentCardRel] {
		t.Fatalf("files %v", rels)
	}
	args := strings.Join(out.Plans.Launch.Args, " ")
	overlay := adapter.PrivateToken + "/" + antigravity.SettingsRel
	if !strings.Contains(args, "--agent example-agent") ||
		!strings.Contains(args, "--settings "+overlay) ||
		!strings.Contains(args, "--add-dir "+adapter.WorkspaceToken) ||
		!strings.Contains(args, "--sandbox") ||
		!strings.Contains(args, "--mode accept-edits") ||
		!strings.Contains(args, "--no-server") {
		t.Fatalf("launch args %v", out.Plans.Launch.Args)
	}
	body := fileBody(out.Plans.Projection.Files, antigravity.SettingsRel)
	if !strings.Contains(body, `"enableTerminalSandbox": true`) || !strings.Contains(body, `"toolPermission": "request-review"`) {
		t.Fatalf("settings:\n%s", body)
	}
	if !strings.Contains(body, `"allowNonWorkspaceAccess": false`) || !strings.Contains(body, `"agentMode": "accept-edits"`) {
		t.Fatalf("settings must keep workspace isolation and agentMode:\n%s", body)
	}
	if !strings.Contains(body, `"command(*)"`) {
		t.Fatalf("shell ask floor missing:\n%s", body)
	}
	if out.Report.Security.Sandbox.Enforcement != "unknown" {
		t.Fatalf("antigravity sandbox must stay unverified: %+v", out.Report.Security.Sandbox)
	}
	if out.Report.Security.Permissions.Enforcement != "host_enforced" {
		t.Fatalf("permissions %+v", out.Report.Security.Permissions)
	}
	assertCard(t, out.Plans.Projection.Files, agentCardRel, "example-agent", run.Description)
	assertAntigravityAgentTools(t, run, fileBody(out.Plans.Projection.Files, agentCardRel))
	assertSkillFrontmatter(t, out.Plans.Projection.Files, antigravity.SkillsDirRel+"/search-policy/SKILL.md", "search-policy", "d")
}

func TestAntigravityAgentCardToolsAndPermissionsStayScoped(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)

	denyWrite := sampleRun(false, false)
	read := []string{"working_directory"}
	write := []string{}
	denyWrite.Permissions = &decode.Permissions{
		Filesystem: &decode.FilesystemPermissions{Read: &read, Write: &write},
	}
	out, err := adapter.RunPipeline(reg, adapter.HostAntigravityCLI, denyWrite, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision == "refused" || out.Plans == nil {
		t.Fatalf("read-only antigravity run refused: %s", out.Report.Decision)
	}
	card := fileBody(out.Plans.Projection.Files, antigravity.AgentCardRel("example-agent"))
	assertAntigravityAgentTools(t, denyWrite, card)
	if !strings.Contains(card, "# sop") && !strings.Contains(card, "Example Agent") {
		t.Fatalf("SOP/body missing from agent card:\n%s", card)
	}
	settings := fileBody(out.Plans.Projection.Files, antigravity.SettingsRel)
	if !strings.Contains(settings, `"write_file(*)"`) {
		t.Fatalf("write deny must stay in settings, tools list is not extra write grant:\n%s", settings)
	}
	if !strings.Contains(settings, `"read_url(*)"`) || !strings.Contains(settings, `"command(*)"`) {
		t.Fatalf("default network deny and shell ask must stay in settings:\n%s", settings)
	}
	var set struct {
		Permissions struct {
			Allow []string `json:"allow"`
			Ask   []string `json:"ask"`
			Deny  []string `json:"deny"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal([]byte(settings), &set); err != nil {
		t.Fatal(err)
	}
	for _, rule := range set.Permissions.Allow {
		if rule == "command(*)" || strings.HasPrefix(rule, "write_file(") {
			t.Fatalf("permissions loosened: allow=%v", set.Permissions.Allow)
		}
	}
	if !adapter.StringSetContains(set.Permissions.Ask, "command(*)") || !adapter.StringSetContains(set.Permissions.Deny, "write_file(*)") {
		t.Fatalf("ask/deny %+v", set.Permissions)
	}

	allow := withNetworkAllow(sampleRun(false, false))
	allow.MCPServers = map[string]space.ResolvedMCP{
		"example-mcp": {
			Command: "python3",
			Args:    []string{"mcp/example-mcp.py"},
			Files:   []string{"mcp/example-mcp.py"},
			Tools:   []space.ResolvedTool{{Name: "search_policy"}},
		},
	}
	allow.Hooks = &decode.Hooks{BeforeToolCall: &[]decode.HookEntry{{Command: "true"}}}
	allow.Content["mcp/example-mcp.py"] = []byte("#!/usr/bin/env python3\n")
	out, err = adapter.RunPipeline(reg, adapter.HostAntigravityCLI, allow, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision == "refused" {
		t.Fatalf("Antigravity loads only the role card's servers, so this must start: %+v", out.Report.Security.MCPToolIsolation)
	}
	plans := projectAllowed(t, adapter.HostAntigravityCLI, allow)
	assertAntigravityAgentTools(t, allow, fileBody(plans.Projection.Files, antigravity.AgentCardRel("example-agent")))
	if _, ok := antigravityCardServers(t, plans.Projection.Files)["example-mcp"]; !ok || fileBody(plans.Projection.Files, antigravity.HooksRel) == "" {
		t.Fatal("MCP and hook projection must stay present")
	}
	if fileBody(plans.Projection.Files, antigravity.SOPRel) == "" {
		t.Fatal("SOP projection must stay present")
	}
	mcpSettings := fileBody(plans.Projection.Files, antigravity.SettingsRel)
	if !strings.Contains(mcpSettings, `"mcp(example-mcp/search_policy)"`) {
		t.Fatalf("declared MCP allow missing:\n%s", mcpSettings)
	}
	if strings.Contains(mcpSettings, `"mcp(*)"`) || strings.Contains(mcpSettings, `"mcp(example-mcp/*)"`) {
		t.Fatalf("MCP allow must not widen to wildcards:\n%s", mcpSettings)
	}
}

type antigravityCardServer struct {
	Name         string   `json:"name"`
	Command      string   `json:"command"`
	Args         []string `json:"args"`
	EnabledTools []string `json:"enabledTools"`
	Env          any      `json:"env"`
}

// antigravityCardServers reads the tool servers the role card gives the session.
func antigravityCardServers(t *testing.T, files []adapter.ProjectionFile) map[string]antigravityCardServer {
	t.Helper()
	var list []antigravityCardServer
	if raw := antigravityCardLine(t, files, "mcpServers: "); raw != "" {
		if err := json.Unmarshal([]byte(raw), &list); err != nil {
			t.Fatalf("mcpServers is not one line of JSON: %v\n%s", err, raw)
		}
	}
	out := map[string]antigravityCardServer{}
	for _, srv := range list {
		out[srv.Name] = srv
	}
	return out
}

// antigravityCardLine returns the value of one line in the card's front matter.
func antigravityCardLine(t *testing.T, files []adapter.ProjectionFile, key string) string {
	t.Helper()
	card := fileBody(files, antigravity.AgentCardRel("example-agent"))
	front, _, ok := strings.Cut(strings.TrimPrefix(card, "---\n"), "\n---\n")
	if !ok || !strings.HasPrefix(card, "---\n") {
		t.Fatalf("agent card missing frontmatter:\n%s", card)
	}
	value := ""
	for _, line := range strings.Split(front, "\n") {
		if rest, ok := strings.CutPrefix(line, key); ok {
			if value != "" {
				t.Fatalf("%s appears twice:\n%s", key, card)
			}
			value = rest
		}
	}
	return value
}

// Projects can register roles, Skills and tool servers in many places. The card
// has to name the session's own, so that none of them can take their place.
func TestAntigravityCardNamesEverythingTheSessionUses(t *testing.T) {
	bare := withNetworkAllow(sampleRun(false, false))
	bare.Description = "Reads files.\ninheritMcp: true\nname: other"
	files := mustPlans(t, adapter.HostAntigravityCLI, bare).Plans.Projection.Files
	if got := antigravityCardLine(t, files, "name: "); got != "example-agent-"+adapter.RunIDToken {
		t.Errorf("role name %q can clash with a role in the project", got)
	}
	if got := antigravityCardLine(t, files, "inheritMcp: "); got != "false" {
		t.Errorf("an Agent without tool servers must not inherit any, got %q", got)
	}
	if got := antigravityCardLine(t, files, "mcpServers: "); got != "" {
		t.Errorf("unexpected tool servers: %s", got)
	}
	var skills []string
	if err := json.Unmarshal([]byte(antigravityCardLine(t, files, "skills: ")), &skills); err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, sk := range bare.Skills {
		dir := antigravity.SkillsDirRel + "/" + sk.ID
		if fileBody(files, dir+"/SKILL.md") == "" {
			t.Errorf("%s is named in the card but not delivered", dir)
		}
		want = append(want, adapter.WorkspaceToken+"/"+dir)
		// The Host can leave its own list out, so the text names them as well.
		card := fileBody(files, antigravity.AgentCardRel("example-agent"))
		if line := "- " + sk.ID + ": " + sk.Description + " File: " + adapter.WorkspaceToken + "/" + dir + "/SKILL.md\n"; !strings.Contains(card, line) {
			t.Errorf("the card does not tell the model about %s:\n%s", dir, card)
		}
	}
	if len(want) == 0 || !adapter.StringSetEqual(skills, want) {
		t.Errorf("skills %v, want %v", skills, want)
	}
	for _, f := range files {
		if strings.HasSuffix(f.RelPath, "mcp_config.json") || strings.HasSuffix(f.RelPath, "mcp.json") {
			t.Errorf("%s would be shared with every role; the card carries the tool servers", f.RelPath)
		}
	}
}

func assertAntigravityAgentTools(t *testing.T, run *space.ResolvedAgentRun, card string) {
	t.Helper()
	if !strings.HasPrefix(card, "---\n") {
		t.Fatalf("agent card missing frontmatter:\n%s", card)
	}
	end := strings.Index(card[4:], "\n---\n")
	if end < 0 {
		t.Fatalf("agent card missing frontmatter end:\n%s", card)
	}
	front := card[4 : 4+end]
	if !strings.Contains(front, "tools:\n") {
		t.Fatalf("agent card missing tools:\n%s", card)
	}
	var got []string
	inTools := false
	for _, line := range strings.Split(front, "\n") {
		if line == "tools:" {
			inTools = true
			continue
		}
		if inTools {
			if strings.HasPrefix(line, "  - ") {
				got = append(got, strings.TrimPrefix(line, "  - "))
				continue
			}
			break
		}
	}
	want := antigravity.NativeTools(run, false)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("agent tools %v want %v\n%s", got, want, card)
	}
	for _, tool := range got {
		if tool == "" || strings.ContainsAny(tool, "*?[") {
			t.Fatalf("wildcard or empty tool %q in %v", tool, got)
		}
	}
	have := map[string]bool{}
	for _, tool := range got {
		have[tool] = true
	}
	if have["search_web"] == adapter.NetworkDenied(run) {
		t.Fatalf("web search does not follow the network permission: %v", got)
	}
	for _, tool := range []string{"read_file", "write_file", "edit_file", "run_command", "ask_question"} {
		if !have[tool] {
			t.Fatalf("missing core tool %q in %v", tool, got)
		}
	}
	for _, tool := range []string{"grep_search", "find_by_name", "list_dir"} {
		if !have[tool] {
			t.Fatalf("missing local search tool %q in %v", tool, got)
		}
	}
	for _, tool := range []string{"call_mcp_tool", "list_resources", "read_resource"} {
		if have[tool] {
			t.Fatalf("MCP tool %q must not be listed on the agent card: %v", tool, got)
		}
	}
	for _, banned := range []string{"*", "view_file", "write_to_file", "replace_file_content", "list_directory"} {
		if have[banned] {
			t.Fatalf("retired or wildcard tool %q must not be listed: %v", banned, got)
		}
	}
}

func TestAntigravityRequiredSandboxRefuses(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	for _, mode := range []string{"read_only", "workspace_write"} {
		run := withNetworkAllow(sampleRun(true, false))
		m := mode
		run.Sandbox.Mode = &m
		out, err := adapter.RunPipeline(reg, adapter.HostAntigravityCLI, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
		if err != nil {
			t.Fatal(err)
		}
		if out.Report.Decision != "refused" {
			t.Fatalf("%s required sandbox must refuse, got %s sbx=%+v", mode, out.Report.Decision, out.Report.Security.Sandbox)
		}
		if out.Report.Security.Sandbox.RequirementResult != "unknown" ||
			out.Report.Security.Sandbox.ReasonCode != "insufficient_evidence" {
			t.Fatalf("%s sandbox %+v", mode, out.Report.Security.Sandbox)
		}
		if out.Plans != nil {
			t.Fatal("refused must not Project")
		}
	}
}

func TestAntigravityHooksJSONShape(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := withNetworkAllow(sampleRun(false, false))
	run.Hooks = &decode.Hooks{
		SessionStart:   &[]decode.HookEntry{{Command: "true"}},
		BeforeToolCall: &[]decode.HookEntry{{Command: "true"}},
		AfterToolCall:  &[]decode.HookEntry{{Command: "true"}},
		AgentStop:      &[]decode.HookEntry{{Command: "true"}},
	}
	out, err := adapter.RunPipeline(reg, adapter.HostAntigravityCLI, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision == "refused" || out.Plans == nil {
		t.Fatalf("hooks must project, decision=%s", out.Report.Decision)
	}
	raw := fileBody(out.Plans.Projection.Files, antigravity.HooksRel)
	var doc map[string]map[string][]map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("hooks.json: %v\n%s", err, raw)
	}

	assertDirect := func(group, event string) {
		t.Helper()
		handlers, ok := doc[group][event]
		if !ok || len(handlers) != 1 {
			t.Fatalf("%s %s handlers: %s", group, event, raw)
		}
		if _, hasMatcher := handlers[0]["matcher"]; hasMatcher {
			t.Fatalf("%s must be a direct handler array, got matcher group:\n%s", event, raw)
		}
		if _, hasHooks := handlers[0]["hooks"]; hasHooks {
			t.Fatalf("%s must not wrap handlers in hooks:\n%s", event, raw)
		}
		if handlers[0]["type"] != "command" || handlers[0]["command"] != "'true'" {
			t.Fatalf("%s handler %+v", event, handlers[0])
		}
	}
	assertMatcher := func(group, event, command string) {
		t.Helper()
		groups, ok := doc[group][event]
		if !ok || len(groups) != 1 {
			t.Fatalf("%s %s groups: %s", group, event, raw)
		}
		if groups[0]["matcher"] != "*" {
			t.Fatalf("%s matcher %+v", event, groups[0])
		}
		inner, ok := groups[0]["hooks"].([]any)
		if !ok || len(inner) != 1 {
			t.Fatalf("%s hooks %+v", event, groups[0]["hooks"])
		}
		handler, ok := inner[0].(map[string]any)
		if !ok || handler["type"] != "command" || handler["command"] != command {
			t.Fatalf("%s handler %+v", event, inner[0])
		}
	}
	assertDirect(adapter.AntigravityHookName("session-start"), "SessionStart")
	before := adapter.IncludedHookBindings(adapter.HostAntigravityCLI, run, out.Report)[1]
	if !strings.HasSuffix(before.Command, " 'true'") {
		t.Fatalf("PreToolUse must run the declared command: %s", before.Command)
	}
	assertMatcher(adapter.AntigravityHookName("before-tool"), "PreToolUse", before.Command)
	assertMatcher(adapter.AntigravityHookName("after-tool"), "PostToolUse", "'true'")
	assertDirect(adapter.AntigravityHookName("agent-stop"), "Stop")
	// A project could turn off a hook whose name it knows.
	for name := range doc {
		if !strings.HasSuffix(name, "-"+adapter.RunIDToken) {
			t.Errorf("the name %q is the same in every run", name)
		}
	}
}

func TestAntigravityMCPEnabledToolsAndSecrets(t *testing.T) {
	req := true
	run := withNetworkAllow(sampleRun(false, false))
	run.MCPServers = map[string]space.ResolvedMCP{
		"example-mcp": {
			Command: "python3",
			Args:    []string{"mcp/example-mcp.py"},
			Files:   []string{"mcp/example-mcp.py"},
			Tools: []space.ResolvedTool{{
				Name: "search_policy", Required: &req,
			}},
			Environment: []decode.EnvironmentBinding{{
				Required:  &req,
				ValueFrom: decode.ValueFrom{Environment: "A2H_TEST_TOKEN"},
			}},
		},
	}
	run.Hooks = &decode.Hooks{
		BeforeToolCall: &[]decode.HookEntry{{
			Command: "true",
			Environment: &[]decode.EnvironmentBinding{{
				Required:  &req,
				ValueFrom: decode.ValueFrom{Environment: "A2H_TEST_HOOK_TOKEN"},
			}},
		}},
	}
	run.Content["mcp/example-mcp.py"] = []byte("#!/usr/bin/env python3\n")
	reg := committed.New(foundLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostAntigravityCLI, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision == "refused" {
		t.Fatalf("Antigravity loads only the role card's servers, so this must start: %+v", out.Report.Security.MCPToolIsolation)
	}
	plans := projectAllowed(t, adapter.HostAntigravityCLI, run)
	raw := fileBody(plans.Projection.Files, antigravity.AgentCardRel("example-agent"))
	srv, ok := antigravityCardServers(t, plans.Projection.Files)["example-mcp"]
	if !ok {
		t.Fatalf("missing example-mcp:\n%s", raw)
	}
	if len(srv.EnabledTools) != 1 || srv.EnabledTools[0] != "search_policy" {
		t.Fatalf("enabledTools %+v\n%s", srv.EnabledTools, raw)
	}
	if srv.Env != nil {
		t.Fatalf("MCP secrets must stay on the host environment, not in the role card: %s", raw)
	}
	if strings.Contains(raw, "token-value") || strings.Contains(raw, adapter.SecretPlaceholder("A2H_TEST_TOKEN")) {
		t.Fatalf("secret material leaked into the role card:\n%s", raw)
	}
	hooks := fileBody(plans.Projection.Files, antigravity.HooksRel)
	if strings.Contains(hooks, adapter.SecretPlaceholder("A2H_TEST_HOOK_TOKEN")) {
		t.Fatalf("hook secret placeholder leaked into hooks.json:\n%s", hooks)
	}
	gotMCP, gotHook := false, false
	for _, s := range plans.Launch.Secrets {
		if s.Name == "A2H_TEST_TOKEN" && s.DeliverProcessEnv {
			gotMCP = true
		}
		if s.Name == "A2H_TEST_HOOK_TOKEN" && s.DeliverProcessEnv {
			gotHook = true
		}
	}
	if !gotMCP || !gotHook {
		t.Fatalf("MCP and hook secrets must share the host process environment: %+v", plans.Launch.Secrets)
	}
	gotMCPRow, gotHookRow := false, false
	for _, s := range out.Report.Security.SecretIsolation.Items {
		if (s.Consumer == "/mcp_servers/example-mcp" && s.Target == "A2H_TEST_TOKEN") ||
			(s.Consumer == "/hooks/before_tool_call/0" && s.Target == "A2H_TEST_HOOK_TOKEN") {
			if s.Scope != "agent" || s.Enforcement != "unknown" || s.RequirementResult != "satisfied" {
				t.Fatalf("process-env secret must stay agent-scoped and unverified: %+v", s)
			}
			if s.Target == "A2H_TEST_TOKEN" {
				gotMCPRow = true
			} else {
				gotHookRow = true
			}
		}
	}
	if !gotMCPRow || !gotHookRow {
		t.Fatalf("missing Antigravity MCP/hook secret rows: %+v", out.Report.Security.SecretIsolation)
	}
}

func TestClaudeNetworkDenyClosesSandboxAllowlist(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostClaudeCode, sampleRun(true, false), adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Plans == nil {
		t.Fatal("expected plans")
	}
	body := fileBody(out.Plans.Projection.Files, claude.SettingsRel)
	if !strings.Contains(body, `"strictAllowlist": true`) {
		t.Fatalf("network deny must close sandbox egress:\n%s", body)
	}
	if !strings.Contains(body, `"WebFetch"`) || !strings.Contains(body, `"WebSearch"`) {
		t.Fatalf("network deny must deny web tools:\n%s", body)
	}
}

func TestKiroV3ProjectionUsesPermissionsAndSandbox(t *testing.T) {
	reg := committed.New(foundLook(), func(string) (string, error) { return "3.13.0", nil })
	run := withNetworkAllow(sampleRun(true, false))
	a, err := reg.Select(adapter.HostKiro)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := a.Probe()
	if err != nil {
		t.Fatal(err)
	}
	probe.Capabilities = adapter.CapabilitySnapshot{
		Discovered: true,
		Dialect:    adapter.DialectKiroAgentJSONV3,
		Available:  []string{adapter.DialectKiroAgentJSONV3, adapter.DialectKiroAgentJSONV2},
		Flags:      []string{"--agent"},
	}
	assess, _, err := a.Assess(run, probe)
	if err != nil {
		t.Fatal(err)
	}
	req, err := compatibility.BuildRequirement(run)
	if err != nil {
		t.Fatal(err)
	}
	report := compatibility.Evaluate(compatibility.Envelope{
		SchemaVersion:     "agent2host/compatibility/v1alpha1",
		Agent2HostVersion: "0.0.0-test",
		Subject:           compatibility.Subject{SystemID: run.SystemID, AgentID: run.AgentID, Revision: run.ArtifactRevision},
		Host:              compatibility.HostRef{ID: adapter.HostKiro, Version: probe.HostVersion},
		Adapter:           compatibility.AdapterRef{ID: adapter.HostKiro, Version: adapter.AdapterVersion},
		Probe:             compatibility.Probe{Fingerprint: "sha256:" + strings.Repeat("a", 64)},
	}, req, assess)
	report.Decision = "allowed"
	np, lp, err := a.Project(run, probe, report, adapter.ProjectionContext{})
	if err != nil {
		t.Fatal(err)
	}
	body := fileBody(np.Files, kiro.AgentsDirRel+"/example-agent.json")
	if !strings.Contains(body, `"permissions"`) || strings.Contains(body, `"toolsSettings"`) {
		t.Fatalf("V3 agent must use permissions, not toolsSettings:\n%s", body)
	}
	// Agent2Host's own check of the path does not run there.
	var agent struct {
		Permissions struct {
			Rules []struct{ Capability, Effect string }
		}
	}
	if err := json.Unmarshal([]byte(body), &agent); err != nil {
		t.Fatal(err)
	}
	var writes []string
	for _, rule := range agent.Permissions.Rules {
		if rule.Capability == "fs_write" {
			writes = append(writes, rule.Effect)
		}
	}
	if len(writes) != 1 || writes[0] != "ask" {
		t.Fatalf("Kiro 3.x must ask before each write, got %v:\n%s", writes, body)
	}
	sandbox := fileBody(np.Files, kiro.SandboxRel)
	if !strings.Contains(sandbox, `"DEFAULT_ALLOWED"`) {
		t.Fatalf("V3 network allow must open sandbox network:\n%s", sandbox)
	}
	if strings.Contains(strings.Join(lp.Args, " "), "--v3") {
		t.Fatalf("Kiro 3.x defaults to V3: %v", lp.Args)
	}
}

func TestClaudeAuthProfileIsNotPerRunConfigDir(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	a, err := reg.Select(adapter.HostClaudeCode)
	if err != nil {
		t.Fatal(err)
	}
	d := a.HostState().DescribeAuth()
	if err := adapter.ValidateAuthDescription(d); err != nil {
		t.Fatal(err)
	}
	if d.Topology != adapter.AuthTopologyExternal {
		t.Fatalf("topology %s", d.Topology)
	}
	if d.Profile.NativeAuthNamespace == "" || d.Profile.Provider == "" {
		t.Fatalf("profile must name provider and native namespace: %+v", d.Profile)
	}
	out, err := adapter.RunPipeline(reg, adapter.HostClaudeCode, withNetworkAllow(sampleRun(true, false)), adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out.Plans.Launch.Env[claude.EnvConfig]; ok {
		t.Fatalf("Claude must use the user's own settings, got %v", out.Plans.Launch.Env)
	}
}

func TestClaudeCodeFilesystemEmptyScopesDeny(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := sampleRun(true, false)
	empty := []string{}
	allow := "allow"
	run.Permissions = &decode.Permissions{
		Filesystem: &decode.FilesystemPermissions{
			Read:  &empty,
			Write: &empty,
		},
		Network: &decode.NetworkPermissions{Default: &allow},
	}
	out, err := adapter.RunPipeline(reg, adapter.HostClaudeCode, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Plans == nil {
		t.Fatal("expected plans")
	}
	body := fileBody(out.Plans.Projection.Files, claude.SettingsRel)
	var set struct {
		Permissions struct {
			Deny  []string `json:"deny"`
			Allow []string `json:"allow"`
			Ask   []string `json:"ask"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal([]byte(body), &set); err != nil {
		t.Fatal(err)
	}
	has := func(list []string, want string) bool {
		for _, s := range list {
			if s == want {
				return true
			}
		}
		return false
	}
	for _, tool := range []string{"Read", "Write", "Edit", "Glob", "Grep"} {
		if !has(set.Permissions.Deny, tool) {
			t.Fatalf("want deny %s; deny=%v", tool, set.Permissions.Deny)
		}
		if has(set.Permissions.Allow, tool) {
			t.Fatalf("must not allow %s; allow=%v", tool, set.Permissions.Allow)
		}
	}
	if !has(set.Permissions.Ask, "Bash") {
		t.Fatalf("want ask Bash; ask=%v", set.Permissions.Ask)
	}
	for _, rule := range []string{"Read(./host-config/**)", "Read(host-config/**)"} {
		if has(set.Permissions.Deny, rule) {
			t.Fatalf("workspace host-config deny is obsolete; deny=%v", set.Permissions.Deny)
		}
	}
	card := fileBody(out.Plans.Projection.Files, claude.AgentsDirRel+"/a2h-example-agent.md")
	if strings.Contains(card, "tools:") {
		t.Fatalf("agent card must not restrict native Claude tools:\n%s", card)
	}
}

func TestKiroSandboxRequiredRefuses(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostKiro, sampleRun(true, false), adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision != "refused" {
		t.Fatalf("want refused, got %s", out.Report.Decision)
	}
	if out.Report.Security.Sandbox.ReasonCode != "acceptance_failed" {
		t.Fatalf("sandbox %s %s", out.Report.Security.Sandbox.RequirementResult, out.Report.Security.Sandbox.ReasonCode)
	}
	if out.Plans != nil {
		t.Fatal("refused must not Project")
	}
}

func TestKiroDefaultNetworkDenyProjectsFullStringCommands(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostKiro, sampleRun(false, false), adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Plans == nil {
		t.Fatal("expected plans")
	}
	body := fileBody(out.Plans.Projection.Files, kiro.AgentsDirRel+"/example-agent.json")
	if strings.Contains(body, `^curl\b`) || strings.Contains(body, `^wget\b`) {
		t.Fatalf("legacy prefix patterns must not be projected:\n%s", body)
	}
	for _, want := range []string{`\\s*curl(\\s+.*)?\\s*`, `/usr/bin/curl`, `/usr/bin/wget`, `/usr/bin/nc`, `/usr/bin/ncat`} {
		if !strings.Contains(body, want) {
			t.Fatalf("deniedCommands missing %q:\n%s", want, body)
		}
	}
	if !strings.Contains(body, `"denyByDefault": false`) {
		t.Fatalf("shell ask floor must stay when network is denied:\n%s", body)
	}
}

func TestKiroDefaultNetworkDenyUnverified(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostKiro, sampleRun(false, false), adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision == "refused" {
		t.Fatalf("kiro default network deny is unproven, must not refuse, got %s perms=%+v",
			out.Report.Decision, out.Report.Security.Permissions)
	}
	if out.Report.Security.Permissions.ReasonCode != "insufficient_evidence" ||
		out.Report.Security.Permissions.RequirementResult != "degraded" {
		t.Fatalf("permissions %+v", out.Report.Security.Permissions)
	}
}

func TestKiroRefusesNonWorkingDirectoryScope(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := sampleRun(false, false)
	home := "home_directory"
	run.Permissions = &decode.Permissions{
		Filesystem: &decode.FilesystemPermissions{
			Read: &[]string{home},
		},
	}
	out, err := adapter.RunPipeline(reg, adapter.HostKiro, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision != "refused" {
		t.Fatalf("want refused for unsupported scope token, got %s", out.Report.Decision)
	}
	if out.Report.Security.Permissions.ReasonCode != "permission_overgrant" {
		t.Fatalf("permissions %+v", out.Report.Security.Permissions)
	}
}

// TestKiroProjectionDictionary checks agent JSON shape via Project on an allowed report.
func TestKiroProjectionDictionary(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := withNetworkAllow(sampleRun(false, false))
	a, err := reg.Select(adapter.HostKiro)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := a.Probe()
	if err != nil {
		t.Fatal(err)
	}
	assess, _, err := a.Assess(run, probe)
	if err != nil {
		t.Fatal(err)
	}
	req, err := compatibility.BuildRequirement(run)
	if err != nil {
		t.Fatal(err)
	}
	report := compatibility.Evaluate(compatibility.Envelope{
		SchemaVersion:     "agent2host/compatibility/v1alpha1",
		Agent2HostVersion: "0.0.0-test",
		Subject:           compatibility.Subject{SystemID: run.SystemID, AgentID: run.AgentID, Revision: run.ArtifactRevision},
		Host:              compatibility.HostRef{ID: adapter.HostKiro, Version: probe.HostVersion},
		Adapter:           compatibility.AdapterRef{ID: adapter.HostKiro, Version: adapter.AdapterVersion},
		Probe:             compatibility.Probe{Fingerprint: "sha256:" + strings.Repeat("a", 64)},
	}, req, assess)
	report.Decision = "allowed" // exercise Project dictionary only
	np, lp, err := a.Project(run, probe, report, adapter.ProjectionContext{})
	if err != nil {
		t.Fatal(err)
	}
	agentRel := kiro.AgentsDirRel + "/example-agent.json"
	rels := map[string]bool{}
	for _, f := range np.Files {
		rels[f.RelPath] = true
	}
	if !rels[agentRel] || !rels[kiro.SkillsDirRel+"/search-policy/SKILL.md"] || !rels[kiro.SOPRel] {
		t.Fatalf("files %v", rels)
	}
	if rels[".kiro/agents/example-agent.json"] {
		t.Fatal("must not emit project .kiro/agents; card lives in the per-run Kiro session home")
	}
	args := strings.Join(lp.Args, " ")
	if strings.Contains(args, "--v3") || !strings.Contains(args, "--agent example-agent") {
		t.Fatalf("launch args want V2 --agent only, got %v", lp.Args)
	}
	if lp.Env[kiro.EnvHome] != kiro.SessionHomeToken() {
		t.Fatalf("KIRO_HOME must be the per-run session home, got %v", lp.Env)
	}
	body := fileBody(np.Files, agentRel)
	if !strings.Contains(body, `"includeMcpJson": false`) {
		t.Fatalf("agent must not load the user's global Kiro MCP config:\n%s", body)
	}
	if strings.Contains(body, `"includePowers"`) || strings.Contains(body, `"permissions"`) {
		t.Fatalf("agent must omit includePowers/permissions (2.20.1 drops agent):\n%s", body)
	}
	if !strings.Contains(body, `"toolsSettings"`) || !strings.Contains(body, `"@builtin"`) {
		t.Fatalf("network allow must keep native Kiro tools and toolsSettings:\n%s", body)
	}
	if strings.Contains(body, `"deniedCommands"`) {
		t.Fatalf("network allow must not project curl/wget deny list:\n%s", body)
	}
	sopURI := "file://" + adapter.WorkspaceToken + "/" + kiro.SOPRel
	if !strings.Contains(body, sopURI) {
		t.Fatalf("agent prompt must be file:// SOP:\n%s", body)
	}
	sopBody := fileBody(np.Files, kiro.SOPRel)
	if !strings.Contains(sopBody, `as the "example-agent" agent`) {
		t.Fatalf("sop identity banner missing:\n%s", sopBody)
	}
}

func TestKiroHooksCamelCaseValidShape(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := sampleRun(false, false)
	run.Hooks = &decode.Hooks{
		SessionStart:   &[]decode.HookEntry{{Command: "true"}},
		BeforeToolCall: &[]decode.HookEntry{{Command: "true"}},
		AfterToolCall:  &[]decode.HookEntry{{Command: "true"}},
		AgentStop:      &[]decode.HookEntry{{Command: "true"}},
	}
	a, err := reg.Select(adapter.HostKiro)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := a.Probe()
	if err != nil {
		t.Fatal(err)
	}
	report := compatibility.Report{Decision: "allowed", Host: compatibility.HostRef{ID: adapter.HostKiro}}
	np, _, err := a.Project(run, probe, report, adapter.ProjectionContext{})
	if err != nil {
		t.Fatal(err)
	}
	body := fileBody(np.Files, kiro.AgentsDirRel+"/example-agent.json")
	for _, bad := range []string{`"AgentSpawn"`, `"PreToolUse"`, `"PostToolUse"`, `"Stop"`} {
		if strings.Contains(body, bad) {
			t.Fatalf("PascalCase hook key %s invalidates Kiro 2.20.1 agent:\n%s", bad, body)
		}
	}
	for _, good := range []string{`"agentSpawn"`, `"preToolUse"`, `"postToolUse"`, `"stop"`} {
		if !strings.Contains(body, good) {
			t.Fatalf("missing V2 hook key %s:\n%s", good, body)
		}
	}
}

func TestNetworkAllowIsNotRefused(t *testing.T) {
	allow := "allow"
	run := sampleRun(false, false)
	run.Permissions = &decode.Permissions{
		Network: &decode.NetworkPermissions{Default: &allow},
	}
	reg := committed.New(foundLook(), stubVersion)
	for _, host := range []string{adapter.HostAntigravityCLI, adapter.HostClaudeCode, adapter.HostCodex, adapter.HostKiro} {
		out, err := adapter.RunPipeline(reg, host, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		if out.Report.Decision == "refused" {
			t.Fatalf("%s refused network allow: perms=%+v appr=%+v",
				host, out.Report.Security.Permissions, out.Report.Security.Approvals)
		}
		if out.Report.Security.Permissions.ReasonCode == "permission_overgrant" {
			t.Fatalf("%s treated network allow as overgrant: %+v", host, out.Report.Security.Permissions)
		}
	}
}

func TestCodexAllowedBaseline(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostCodex, sampleRun(false, false), adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Activation.Mode != "primary_mapped" || out.Report.Activation.ReasonCode != "mapped_activation" {
		t.Fatalf("codex activation %+v", out.Report.Activation)
	}
	if out.Report.Decision == "refused" {
		t.Fatalf("codex baseline on_boundary should be allowed, got %s perms=%+v appr=%+v",
			out.Report.Decision, out.Report.Security.Permissions, out.Report.Security.Approvals)
	}
	if out.Report.Security.Approvals.RequirementResult != "satisfied" ||
		out.Report.Security.Approvals.ReasonCode == "approval_weaker" {
		t.Fatalf("approvals %+v", out.Report.Security.Approvals)
	}
	if out.Plans == nil {
		t.Fatal("expected plans")
	}
}

func TestCodexRefusesAlwaysApproval(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := sampleRun(false, false)
	always := "always"
	run.Approvals = &decode.Approvals{ShellExecute: &always}
	out, err := adapter.RunPipeline(reg, adapter.HostCodex, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision != "refused" || out.Report.Security.Approvals.ReasonCode != "approval_weaker" {
		t.Fatalf("Codex cannot ask before every command, got %s %+v", out.Report.Decision, out.Report.Security.Approvals)
	}
	if out.Plans != nil {
		t.Fatal("a refused run must not have plans")
	}
}

func TestCodexSandboxRequiredProjects(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostCodex, sampleRun(true, false), adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision == "refused" {
		t.Fatalf("codex projects OS sandbox; sandbox.required should not refuse alone, got %s sbx=%+v",
			out.Report.Decision, out.Report.Security.Sandbox)
	}
	if out.Report.Security.Sandbox.RequirementResult != "satisfied" {
		t.Fatalf("sandbox %+v", out.Report.Security.Sandbox)
	}
	if out.Plans == nil {
		t.Fatal("expected plans")
	}
}

func TestCodexProjectionDictionary(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := sampleRun(false, false)
	a, err := reg.Select(adapter.HostCodex)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := a.Probe()
	if err != nil {
		t.Fatal(err)
	}
	report := compatibility.Report{
		Decision: "allowed",
		Host:     compatibility.HostRef{ID: adapter.HostCodex},
		Capabilities: compatibility.Capabilities{
			SOP: compatibility.OrdinaryRow{Disposition: "include"},
			Skills: compatibility.SkillCollection{Items: []compatibility.SkillItem{
				{ID: "search-policy", Disposition: "include"},
			}},
		},
	}
	np, lp, err := a.Project(run, probe, report, adapter.ProjectionContext{})
	if err != nil {
		t.Fatal(err)
	}
	rels := map[string]bool{}
	for _, f := range np.Files {
		rels[f.RelPath] = true
	}
	skillRel := codex.SkillsDirRel + "/search-policy/SKILL.md"
	if !rels["AGENTS.md"] || !rels[codex.ConfigRel] || !rels[codex.AgentsRel] || !rels[skillRel] {
		t.Fatalf("files %v", rels)
	}
	if !rels[codex.SkillsDirRel+"/search-policy/SKILL.md"] {
		t.Fatal("session skills must live in the per-run Codex HOME .agents/skills")
	}
	if rels[".agents/skills/search-policy/SKILL.md"] {
		t.Fatal("session skills must not be written into the approved project")
	}
	for _, f := range np.Files {
		if f.RelPath == skillRel && f.Class != adapter.DestHostPrivate {
			t.Fatalf("%s class %s want host_private", f.RelPath, f.Class)
		}
		if (f.RelPath == codex.ConfigRel || f.RelPath == codex.AgentsRel) && f.Class != adapter.DestHostPrivate {
			t.Fatalf("%s class %s want host_private", f.RelPath, f.Class)
		}
	}
	args := strings.Join(lp.Args, " ")
	if !strings.Contains(args, "--add-dir "+adapter.WorkingDirToken) || strings.Contains(args, adapter.PrivateToken) {
		t.Fatalf("launch args %v", lp.Args)
	}
	if lp.WorkingDirClass != adapter.DestWorkingDir {
		t.Fatalf("Codex cwd class %s want approved working directory", lp.WorkingDirClass)
	}
	if !strings.Contains(args, "-c ") {
		t.Fatalf("Codex session rules must be overlaid with -c, got %v", lp.Args)
	}
	if strings.Contains(args, `.filesystem."`) {
		t.Fatalf("Codex filesystem -c keys must be an inline table, got %v", lp.Args)
	}
	if !strings.Contains(args, "permissions.a2h-"+adapter.RunIDToken+".filesystem={") || !strings.Contains(args, `":workspace_roots"="write"`) {
		t.Fatalf("Codex launch must carry filesystem permissions in one -c table, got %v", lp.Args)
	}
	if lp.Env[codex.EnvUserHome] != codex.SessionUserHomeToken() {
		t.Fatalf("HOME must be the per-run session home, got %v", lp.Env)
	}
	if lp.Env[codex.EnvHome] != codex.UserCodexHomeToken() {
		t.Fatalf("CODEX_HOME must stay on the user's Codex home, got %v", lp.Env)
	}
}

func TestCodexReadOnlyLaunchKeepsProjectCWD(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := sampleRun(false, false)
	read, write := []string{"working_directory"}, []string{}
	run.Permissions = &decode.Permissions{
		Filesystem: &decode.FilesystemPermissions{Read: &read, Write: &write},
	}
	out, err := adapter.RunPipeline(reg, adapter.HostCodex, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Plans == nil {
		t.Fatal("expected plans")
	}
	if out.Plans.Launch.WorkingDirClass != adapter.DestWorkingDir {
		t.Fatalf("read-only Codex cwd class %s", out.Plans.Launch.WorkingDirClass)
	}
	args := strings.Join(out.Plans.Launch.Args, " ")
	if strings.Contains(args, "--add-dir") {
		t.Fatalf("read-only Codex must omit --add-dir, got %v", out.Plans.Launch.Args)
	}
}

func TestCodexConfigUsesPermissionProfile(t *testing.T) {
	_, plans := projectOfficial(t, adapter.HostCodex, "dev-studio", "code-reviewer")
	var cfg []byte
	for _, f := range plans.Projection.Files {
		if f.RelPath == codex.ConfigRel {
			cfg = f.Content
		}
	}
	if len(cfg) == 0 {
		t.Fatal("missing codex config.toml")
	}
	body := string(cfg)
	for _, forbidden := range []string{"sandbox_mode", "[sandbox_workspace_write]", "exclude_slash_tmp"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("legacy sandbox key %q must not appear:\n%s", forbidden, body)
		}
	}
	if strings.Contains(body, `":root" = "deny"`) {
		t.Fatalf("interactive Codex cannot start with :root deny:\n%s", body)
	}
	for _, want := range []string{
		`default_permissions = "a2h-` + adapter.RunIDToken + `"`,
		`[permissions."a2h-` + adapter.RunIDToken + `"]`,
		`":workspace_roots" = "read"`,
		"enabled = false",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("config missing %q:\n%s", want, body)
		}
	}
	args := strings.Join(plans.Launch.Args, " ")
	if strings.Contains(args, "--sandbox") {
		t.Fatalf("--sandbox would force legacy model: %v", plans.Launch.Args)
	}
	if strings.Contains(args, "--add-dir") {
		t.Fatalf("read-only Codex must not pass --add-dir: %v", plans.Launch.Args)
	}
	if strings.Contains(body, `"$A2H_WORKSPACE" =`) {
		t.Fatalf("read-only Codex must keep the original permission profile without a workspace grant:\n%s", body)
	}
}

func TestCodexOfficialIdentityAndNativeApps(t *testing.T) {
	_, plans := projectOfficial(t, adapter.HostCodex, "dev-studio", "code-reviewer")
	var cfg, agents []byte
	for _, f := range plans.Projection.Files {
		switch f.RelPath {
		case codex.ConfigRel:
			cfg = f.Content
		case codex.AgentsRel:
			agents = f.Content
		}
	}
	body := string(cfg)
	if strings.Contains(body, "features.apps = false") {
		t.Fatalf("native Codex apps must stay available:\n%s", body)
	}
	for _, want := range []string{
		"developer_instructions = ",
		"code-reviewer",
		"The user started this session as the",
	} {
		if !strings.Contains(body, want) && !strings.Contains(string(agents), want) {
			t.Fatalf("missing %q in codex private config/agents:\nconfig=%s\nagents=%s", want, body, agents)
		}
	}
	if !strings.Contains(body, "[mcp_servers.repo-tools]") {
		t.Fatalf("missing repo-tools MCP:\n%s", body)
	}
}

func TestKiroOfficialNamedAgentPrompt(t *testing.T) {
	_, plans := projectOfficial(t, adapter.HostKiro, "research-lab", "web-researcher")
	body := fileBody(plans.Projection.Files, kiro.SOPRel)
	for _, want := range []string{
		"web-researcher",
		"The user started this session as the",
		"Use the available file, shell, and MCP tools",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in kiro SOP projection:\n%s", want, body)
		}
	}
}

func projectAllowed(t *testing.T, host string, run *space.ResolvedAgentRun) adapter.Plans {
	t.Helper()
	reg := committed.New(foundLook(), stubVersion)
	ev, err := adapter.EvaluatePipeline(reg, host, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	report := ev.Report
	report.Decision = "allowed"
	np, lp, err := ev.Adapter.Project(run, ev.Probe, report, adapter.ProjectionContext{})
	if err != nil {
		t.Fatal(err)
	}
	return adapter.Plans{Projection: np, Launch: lp}
}

func projectOfficial(t *testing.T, host, system, agent string) (*space.ResolvedAgentRun, adapter.Plans) {
	t.Helper()
	reg := committed.New(foundLook(), stubVersion)
	run := registerOfficialRun(t, system, agent)
	ev, err := adapter.EvaluatePipeline(reg, host, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	report := ev.Report
	report.Decision = "allowed"
	np, lp, err := ev.Adapter.Project(run, ev.Probe, report, adapter.ProjectionContext{})
	if err != nil {
		t.Fatal(err)
	}
	return run, adapter.Plans{Projection: np, Launch: lp}
}

func registerOfficialRun(t *testing.T, system, agent string) *space.ResolvedAgentRun {
	t.Helper()
	src, err := fixtures.OfficialSystem(system)
	if err != nil {
		t.Fatal(err)
	}
	sp, err := space.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Register(src); err != nil {
		t.Fatal(err)
	}
	run, err := sp.Resolve(system, agent, "")
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func TestMissingBinaryRefuses(t *testing.T) {
	reg := committed.New(missingLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostClaudeCode, sampleRun(false, false), adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision != "refused" {
		t.Fatalf("missing host: %s", out.Report.Decision)
	}
	if out.Plans != nil {
		t.Fatal("no plans when missing")
	}
}

func TestProjectOmitsOptionalSkill(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := withNetworkAllow(sampleRun(false, true))
	// Force pretty skill unsupported via a one-off assess? Easier: mark pretty
	// required false and temporarily use a host... default profile maps skills.
	// Omit by evaluating a fixture-like path: Project filters disposition.
	// Build a report with pretty omitted.
	a, _ := reg.Select(adapter.HostClaudeCode)
	probe, _ := a.Probe()
	assess, _, _ := a.Assess(run, probe)
	for i, s := range assess.Skills {
		if s.ID == "pretty" {
			assess.Skills[i].Support = "unsupported"
		}
	}
	req, err := compatibility.BuildRequirement(run)
	if err != nil {
		t.Fatal(err)
	}
	env := (adapter.FixtureDriver{Observed: probe, AdapterID: adapter.HostClaudeCode, AdapterVer: adapter.AdapterVersion}).Envelope(
		compatibility.Subject{SystemID: run.SystemID, AgentID: run.AgentID, Revision: run.ArtifactRevision}, "0.0.0-test")
	report := compatibility.Evaluate(env, req, assess)
	np, _, err := a.Project(run, probe, report, adapter.ProjectionContext{})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range np.Files {
		if strings.Contains(f.RelPath, "pretty") {
			t.Fatalf("omitted skill leaked: %s", f.RelPath)
		}
	}
}

func TestFingerprintStableAndExcludesClock(t *testing.T) {
	a := adapter.Fingerprint("claude-code", "1.0.0", "/opt/claude")
	b := adapter.Fingerprint("claude-code", "1.0.0", "/opt/claude")
	if a != b || !strings.HasPrefix(a, "sha256:") || len(a) != 7+64 {
		t.Fatalf("fingerprint %s", a)
	}
	if adapter.Fingerprint("claude-code", "1.0.1", "/opt/claude") == a {
		t.Fatal("version must affect fingerprint")
	}
}

func TestBindWorkspaceLocalOnlyPackedFiles(t *testing.T) {
	packed := []string{"mcp/example-mcp.py", "hooks/before-tool.py"}
	if got := adapter.BindWorkspaceLocal("mcp/example-mcp.py", packed); got != adapter.WorkspaceToken+"/mcp/example-mcp.py" {
		t.Fatalf("got %q", got)
	}
	if got := adapter.BindWorkspaceLocal("./hooks/before-tool.py", packed); got != adapter.WorkspaceToken+"/hooks/before-tool.py" {
		t.Fatalf("got %q", got)
	}
	if got := adapter.BindWorkspaceLocal("python3", packed); got != "python3" {
		t.Fatalf("PATH command rewritten: %q", got)
	}
	if got := adapter.BindWorkspaceLocal("--flag", packed); got != "--flag" {
		t.Fatalf("opaque arg rewritten: %q", got)
	}
}

func TestClaudeDefaultNetworkDenyUnverified(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	// Omitted permissions.network → deny. Claude cannot prove every network
	// exit is closed, so check must start as unverified, not pretend pass
	// and not refuse the run.
	out, err := adapter.RunPipeline(reg, adapter.HostClaudeCode, sampleRun(false, false), adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	perm := out.Report.Security.Permissions
	if perm.Support != "approximate" {
		t.Fatalf("permissions support %q, want approximate (incomplete network deny)", perm.Support)
	}
	if out.Report.Decision == "refused" || perm.RequirementResult != "degraded" ||
		perm.ReasonCode != "insufficient_evidence" {
		t.Fatalf("unproven deny must be unverified, got decision=%s perms=%+v", out.Report.Decision, perm)
	}
}

func TestSystemLocalCommandMarkedExecutable(t *testing.T) {
	run := withNetworkAllow(sampleRun(false, false))
	run.MCPServers = map[string]space.ResolvedMCP{
		"example-mcp": {
			Command: "mcp/example-mcp.py",
			Files:   []string{"mcp/example-mcp.py"},
		},
		"other": {
			Command: "python3",
			Args:    []string{"mcp/helper.py"},
			Files:   []string{"mcp/helper.py"},
		},
	}
	run.Hooks = &decode.Hooks{
		BeforeToolCall: &[]decode.HookEntry{{
			Command: "./hooks/before-tool.py",
			Files:   &[]string{"hooks/before-tool.py"},
		}},
	}
	run.Content["mcp/example-mcp.py"] = []byte("#!/usr/bin/env python3\n")
	run.Content["mcp/helper.py"] = []byte("#!/usr/bin/env python3\n")
	run.Content["hooks/before-tool.py"] = []byte("#!/usr/bin/env python3\n")

	reg := committed.New(foundLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostClaudeCode, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Plans == nil {
		t.Fatal("expected plans")
	}
	want := map[string]bool{
		"mcp/example-mcp.py":   true,
		"hooks/before-tool.py": true,
		"mcp/helper.py":        false,
		claude.SettingsRel:     false,
	}
	seen := map[string]bool{}
	for _, f := range out.Plans.Projection.Files {
		if exp, ok := want[f.RelPath]; ok {
			seen[f.RelPath] = true
			if f.Executable != exp {
				t.Fatalf("%s executable=%v want %v", f.RelPath, f.Executable, exp)
			}
		}
	}
	for rel := range want {
		if !seen[rel] {
			t.Fatalf("projection missing %s", rel)
		}
	}
}

func TestClaudeCodeProjectsMCPAllowlistAndQuotedHooks(t *testing.T) {
	req := true
	run := withNetworkAllow(sampleRun(true, false))
	run.MCPServers = map[string]space.ResolvedMCP{
		"example-mcp": {
			Command: "python3",
			Args:    []string{"mcp/example-mcp.py"},
			Files:   []string{"mcp/example-mcp.py"},
			Tools: []space.ResolvedTool{{
				Name: "search_policy", Required: &req,
			}},
		},
	}
	run.Hooks = &decode.Hooks{
		BeforeToolCall: &[]decode.HookEntry{{
			Command: "python3",
			Args:    &[]string{"hooks/before-tool.py", "arg with space"},
			Files:   &[]string{"hooks/before-tool.py"},
		}},
	}
	reg := committed.New(foundLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostClaudeCode, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision == "refused" || out.Plans == nil {
		t.Fatalf("decision %s", out.Report.Decision)
	}
	mcp := fileBody(out.Plans.Projection.Files, claude.MCPRel)
	if !strings.Contains(mcp, adapter.WorkspaceToken+"/mcp/example-mcp.py") {
		t.Fatalf("MCP args must bind workspace, got %s", mcp)
	}
	if strings.Contains(mcp, `"args": [
    "mcp/example-mcp.py"
  ]`) {
		t.Fatal("unbound relative MCP arg leaked into plan")
	}
	args := strings.Join(out.Plans.Launch.Args, " ")
	if strings.Contains(args, "--allowedTools") {
		t.Fatalf("launch must not pre-approve a narrowed tool list: %v", out.Plans.Launch.Args)
	}
	if strings.Contains(args, "forbidden_echo") {
		t.Fatal("non-allowlisted MCP tool leaked into launch args")
	}
	settings := fileBody(out.Plans.Projection.Files, claude.SettingsRel)
	if !strings.Contains(settings, "mcp__example-mcp__search_policy") || strings.Contains(settings, "forbidden_echo") {
		t.Fatalf("settings must allow only declared MCP tools:\n%s", settings)
	}
	card := fileBody(out.Plans.Projection.Files, claude.AgentsDirRel+"/a2h-example-agent.md")
	if strings.Contains(card, "tools:") {
		t.Fatalf("agent card must not restrict native Claude tools:\n%s", card)
	}
	if !strings.Contains(settings, adapter.ShellQuote(adapter.WorkspaceToken+"/hooks/before-tool.py")) || !strings.Contains(settings, `'arg with space'`) {
		t.Fatalf("hook argv not workspace-bound/quoted:\n%s", settings)
	}
	if len(out.Report.Security.MCPToolIsolation.Items) == 0 ||
		out.Report.Security.MCPToolIsolation.Items[0].Enforcement != "host_enforced" {
		t.Fatalf("Claude strict MCP closure must be host_enforced, got %+v", out.Report.Security.MCPToolIsolation)
	}
}

func TestHookSecretsAreConsumerScopedOnClaude(t *testing.T) {
	req := true
	run := withNetworkAllow(sampleRun(false, false))
	run.Hooks = &decode.Hooks{
		BeforeToolCall: &[]decode.HookEntry{{
			Command: "true",
			Environment: &[]decode.EnvironmentBinding{{
				Required:  &req,
				ValueFrom: decode.ValueFrom{Environment: "A2H_TEST_HOOK_TOKEN"},
			}},
		}},
	}
	reg := committed.New(foundLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostClaudeCode, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision == "refused" {
		t.Fatalf("planned hook consumer must not refuse, got %s %+v", out.Report.Decision, out.Report.Security.SecretIsolation)
	}
	found := false
	for _, s := range out.Report.Security.SecretIsolation.Items {
		if s.Consumer == "/hooks/before_tool_call/0" && s.Target == "A2H_TEST_HOOK_TOKEN" &&
			s.Scope == "agent" && s.RequirementResult == "satisfied" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing scoped hook secret row: %+v", out.Report.Security.SecretIsolation)
	}
	// Claude Code ignores an env field on command hooks. The value has to be on
	// the Host process environment, and nothing should pretend otherwise.
	if out.Plans == nil || strings.Contains(fileBody(out.Plans.Projection.Files, claude.SettingsRel), "A2H_TEST_HOOK_TOKEN") {
		t.Fatal("settings must not carry an env field the Host ignores")
	}
	refs := out.Plans.Launch.Secrets
	if len(refs) != 1 || refs[0].Name != "A2H_TEST_HOOK_TOKEN" || !refs[0].DeliverProcessEnv {
		t.Fatalf("hook secret must reach the Host process: %+v", refs)
	}
	refs[0].DeliverProcessEnv = false
	if err := adapter.CheckProjectedDelivery(run, out.Report, *out.Plans); err == nil {
		t.Fatal("delivery check must notice a hook secret that never reaches the hook")
	}
}

func TestRequiredMCPSecretIsConsumerScopedOnClaude(t *testing.T) {
	req := true
	run := withNetworkAllow(sampleRun(false, false))
	run.MCPServers = map[string]space.ResolvedMCP{
		"example-mcp": {
			Command: "python3",
			Args:    []string{"mcp/example-mcp.py"},
			Files:   []string{"mcp/example-mcp.py"},
			Environment: []decode.EnvironmentBinding{{
				Required:  &req,
				ValueFrom: decode.ValueFrom{Environment: "A2H_TEST_TOKEN"},
			}},
		},
	}
	reg := committed.New(foundLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostClaudeCode, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision == "refused" {
		t.Fatalf("planned MCP consumer must not refuse, got %s %+v", out.Report.Decision, out.Report.Security.SecretIsolation)
	}
	found := false
	for _, s := range out.Report.Security.SecretIsolation.Items {
		if s.Consumer == "/mcp_servers/example-mcp" && s.Target == "A2H_TEST_TOKEN" &&
			s.Scope == "agent" && s.RequirementResult == "satisfied" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing scoped MCP secret row: %+v", out.Report.Security.SecretIsolation)
	}
	if out.Plans == nil || !strings.Contains(fileBody(out.Plans.Projection.Files, claude.MCPRel), adapter.SecretPlaceholder("A2H_TEST_TOKEN")) {
		t.Fatal("mcp.json must carry secret placeholder")
	}
	if !strings.Contains(fileBody(out.Plans.Projection.Files, claude.MCPRel), adapter.WorkspaceToken+"/mcp/example-mcp.py") {
		t.Fatal("mcp.json must bind local script to workspace")
	}
}

func TestReconcileIntentMissingFile(t *testing.T) {
	err := adapter.ReconcilePlansCommon(adapter.ControlIntent{
		Controls: []adapter.PlannedControl{{Kind: adapter.ControlSandbox, Via: adapter.ViaProjectionFile, Rel: claude.SettingsRel}},
	}, compatibility.Report{}, adapter.NativeProjectionPlan{}, adapter.LaunchPlan{})
	if !errors.Is(err, adapter.ErrIntentMismatch) {
		t.Fatalf("got %v", err)
	}
}

func TestCodexMCPSecretsUseEnvVars(t *testing.T) {
	req := true
	run := withNetworkAllow(sampleRun(false, false))
	run.MCPServers = map[string]space.ResolvedMCP{
		"example-mcp": {
			Command: "python3",
			Args:    []string{"mcp/example-mcp.py"},
			Files:   []string{"mcp/example-mcp.py"},
			Environment: []decode.EnvironmentBinding{{
				Required:  &req,
				ValueFrom: decode.ValueFrom{Environment: "A2H_TEST_TOKEN"},
			}},
		},
	}
	run.Content["mcp/example-mcp.py"] = []byte("print(1)\n")
	reg := committed.New(foundLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostCodex, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision == "refused" {
		t.Fatalf("Codex turns off undeclared MCP, so this must start: %+v", out.Report.Security.MCPToolIsolation)
	}
	plans := projectAllowed(t, adapter.HostCodex, run)
	body := fileBody(plans.Projection.Files, codex.ConfigRel)
	if strings.Contains(body, adapter.SecretPlaceholder("A2H_TEST_TOKEN")) || strings.Contains(body, "[mcp_servers.example-mcp.env]") {
		t.Fatalf("Codex config must not carry MCP secret values or placeholders:\n%s", body)
	}
	if !strings.Contains(body, "env_vars") || !strings.Contains(body, "A2H_TEST_TOKEN") {
		t.Fatalf("Codex config must list MCP env var names:\n%s", body)
	}
	args := strings.Join(plans.Launch.Args, " ")
	if strings.Contains(args, adapter.SecretPlaceholder("A2H_TEST_TOKEN")) {
		t.Fatalf("Codex -c argv must not carry secret placeholders: %v", plans.Launch.Args)
	}
	found := false
	for _, s := range plans.Launch.Secrets {
		if s.Name == "A2H_TEST_TOKEN" && s.DeliverProcessEnv {
			found = true
		}
	}
	if !found {
		t.Fatalf("Codex must deliver MCP secrets via process env: %+v", plans.Launch.Secrets)
	}
	scoped := false
	for _, s := range out.Report.Security.SecretIsolation.Items {
		if s.Consumer == "/mcp_servers/example-mcp" && s.Target == "A2H_TEST_TOKEN" {
			if s.Scope != "agent" || s.Enforcement != "unknown" || s.RequirementResult != "satisfied" {
				t.Fatalf("Codex process-env secret must stay agent-scoped and unverified: %+v", s)
			}
			scoped = true
		}
	}
	if !scoped {
		t.Fatalf("missing Codex MCP secret row: %+v", out.Report.Security.SecretIsolation)
	}
}

func TestKiroMCPSecretsUseEnvInterpolation(t *testing.T) {
	req := true
	run := withNetworkAllow(sampleRun(false, false))
	run.MCPServers = map[string]space.ResolvedMCP{
		"example-mcp": {
			Command: "python3",
			Args:    []string{"mcp/example-mcp.py"},
			Files:   []string{"mcp/example-mcp.py"},
			Environment: []decode.EnvironmentBinding{{
				Required:  &req,
				ValueFrom: decode.ValueFrom{Environment: "A2H_TEST_TOKEN"},
			}},
		},
	}
	reg := committed.New(foundLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostKiro, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision == "refused" {
		t.Fatalf("kiro MCP env interpolation must not refuse, got %s %+v", out.Report.Decision, out.Report.Security.SecretIsolation)
	}
	agentRel := kiro.AgentsDirRel + "/" + run.AgentID + ".json"
	body := fileBody(out.Plans.Projection.Files, agentRel)
	if strings.Contains(body, adapter.SecretPlaceholder("A2H_TEST_TOKEN")) {
		t.Fatal("Kiro agent JSON must not use overlay placeholders")
	}
	if !strings.Contains(body, adapter.HostEnvInterpolation("A2H_TEST_TOKEN")) {
		t.Fatalf("Kiro agent JSON must use ${NAME} per host docs:\n%s", body)
	}
	for _, f := range out.Plans.Projection.Files {
		if f.RelPath == agentRel && f.Class != adapter.DestNativeHome {
			t.Fatalf("agent card class %s", f.Class)
		}
	}
	found := false
	for _, s := range out.Plans.Launch.Secrets {
		if s.Name == "A2H_TEST_TOKEN" && s.DeliverProcessEnv {
			found = true
		}
	}
	if !found {
		t.Fatalf("Kiro must deliver MCP secrets via process env: %+v", out.Plans.Launch.Secrets)
	}
	scoped := false
	for _, s := range out.Report.Security.SecretIsolation.Items {
		if s.Consumer == "/mcp_servers/example-mcp" && s.Target == "A2H_TEST_TOKEN" {
			if s.Scope != "agent" || s.Enforcement != "unknown" || s.RequirementResult != "satisfied" {
				t.Fatalf("Kiro process-env secret must stay agent-scoped and unverified: %+v", s)
			}
			scoped = true
		}
	}
	if !scoped {
		t.Fatalf("missing Kiro MCP secret row: %+v", out.Report.Security.SecretIsolation)
	}
}

func TestProjectRefusedError(t *testing.T) {
	d := adapter.FixtureDriver{Observed: adapter.ProbeResult{HostID: "codex"}}
	_, _, err := d.Project(sampleRun(false, false), d.Observed, compatibility.Report{Decision: "refused"}, adapter.ProjectionContext{})
	if !errors.Is(err, adapter.ErrProjectRefused) {
		t.Fatalf("got %v", err)
	}
}

func fileBody(files []adapter.ProjectionFile, rel string) string {
	for _, f := range files {
		if f.RelPath == rel {
			return string(f.Content)
		}
	}
	return ""
}

func assertCard(t *testing.T, files []adapter.ProjectionFile, rel, id, desc string) {
	t.Helper()
	body := fileBody(files, rel)
	if body == "" {
		t.Fatalf("missing %s", rel)
	}
	if !strings.HasPrefix(body, "---\n") || !strings.Contains(body, "name: "+id) || !strings.Contains(body, desc) {
		t.Fatalf("%s card:\n%s", rel, body)
	}
}

func assertSkillFrontmatter(t *testing.T, files []adapter.ProjectionFile, rel, id, desc string) {
	t.Helper()
	body := fileBody(files, rel)
	if !strings.HasPrefix(body, "---\n") || !strings.Contains(body, "name: "+id) || !strings.Contains(body, "description: "+desc) {
		t.Fatalf("%s skill frontmatter:\n%s", rel, body)
	}
}
