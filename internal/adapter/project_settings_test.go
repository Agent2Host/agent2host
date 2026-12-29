package adapter_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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
	"github.com/agent2host/agent2host/internal/space"
)

// Every Host merges the settings files of the project folder and of the user
// with the session's own. Real sessions showed that such a file could turn an
// Agent's hooks off, add write access, switch the engine, or bring in other
// tool servers. The tests below keep the session's side of each fix in place.

func hookedRun(hooks bool) *space.ResolvedAgentRun {
	run := sampleRun(false, false)
	if hooks {
		run.Hooks = &decode.Hooks{BeforeToolCall: &[]decode.HookEntry{{Command: "true"}}}
	}
	return run
}

func projected(t *testing.T, host string, run *space.ResolvedAgentRun) adapter.Outcome {
	t.Helper()
	return projectedIn(t, host, run, adapter.ProjectionContext{})
}

func projectedIn(t *testing.T, host string, run *space.ResolvedAgentRun, pctx adapter.ProjectionContext) adapter.Outcome {
	t.Helper()
	out, err := adapter.RunPipeline(committed.New(foundLook(), stubVersion), host, run, pctx, "test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Plans == nil {
		t.Fatalf("%s refused: %s", host, out.RefuseReason)
	}
	return out
}

func TestClaudeSessionKeepsItsHooksAndServers(t *testing.T) {
	for _, hooks := range []bool{true, false} {
		plans := projected(t, adapter.HostClaudeCode, hookedRun(hooks)).Plans
		var set map[string]any
		if err := json.Unmarshal([]byte(fileBody(plans.Projection.Files, claude.SettingsRel)), &set); err != nil {
			t.Fatal(err)
		}
		// Without hooks of its own the Agent leaves the user's choice alone.
		if off, has := set["disableAllHooks"]; has != hooks || has && off != false {
			t.Errorf("hooks=%v: disableAllHooks is %v, present %v", hooks, off, has)
		}
		// This Agent has no tool servers, and the project's must not fill in.
		if !strings.Contains(strings.Join(plans.Launch.Args, " "), "--strict-mcp-config --mcp-config "+adapter.PrivateToken+"/"+claude.MCPRel) {
			t.Errorf("launch %v does not block other tool servers", plans.Launch.Args)
		}
		var servers map[string]map[string]any
		if err := json.Unmarshal([]byte(fileBody(plans.Projection.Files, claude.MCPRel)), &servers); err != nil || servers["mcpServers"] == nil || len(servers["mcpServers"]) != 0 {
			t.Errorf("server file %v, %v", servers, err)
		}
	}
}

func TestCodexSessionCannotBeLoosenedByConfig(t *testing.T) {
	const profile = "a2h-" + adapter.RunIDToken
	for _, tc := range []struct {
		name string
		run  *space.ResolvedAgentRun
		want []string
		not  []string
	}{
		{"hooks and no network", hookedRun(true), []string{`web_search="disabled"`, "features.hooks=true"}, nil},
		{"network and no hooks", withNetworkAllow(hookedRun(false)), nil, []string{"web_search", "features.hooks"}},
	} {
		plans := projected(t, adapter.HostCodex, tc.run).Plans
		args := strings.Join(plans.Launch.Args, "\n")
		// A profile with a name that anyone can know would be merged with a
		// profile of the same name from the project's config.
		for _, want := range append(tc.want, `approvals_reviewer="user"`, `default_permissions="`+profile+`"`, "permissions."+profile+".filesystem={", "permissions."+profile+".network.enabled=") {
			if !strings.Contains(args, want) {
				t.Errorf("%s: launch is missing %s:\n%s", tc.name, want, args)
			}
		}
		for _, not := range tc.not {
			if strings.Contains(args, not) {
				t.Errorf("%s: launch must leave %s to the user:\n%s", tc.name, not, args)
			}
		}
	}
}

func TestCodexSelfCheckRejectsLooserConfig(t *testing.T) {
	run := hookedRun(true)
	out := projected(t, adapter.HostCodex, run)
	plans := out.Plans
	a := codex.New(foundLook(), stubVersion)
	probe, err := a.Probe()
	if err != nil {
		t.Fatal(err)
	}
	_, intent, err := a.Assess(run, probe)
	if err != nil {
		t.Fatal(err)
	}
	reconcile := func(from, to string) error {
		files := append([]adapter.ProjectionFile{}, plans.Projection.Files...)
		lp := plans.Launch
		for i, f := range files {
			if f.RelPath != codex.ConfigRel {
				continue
			}
			body := strings.Replace(string(f.Content), from, to, 1)
			if from != "" && body == string(f.Content) {
				t.Fatalf("config does not contain %q:\n%s", from, body)
			}
			files[i].Content = []byte(body)
			overrides, err := adapter.CodexConfigCLIOverrides([]byte(body))
			if err != nil {
				t.Fatal(err)
			}
			lp.Args = append([]string{"--ask-for-approval", "on-request", "--add-dir", adapter.WorkingDirToken}, overrides...)
		}
		np := plans.Projection
		np.Files = files
		return codex.ReconcilePlans(run, intent, out.Report, np, lp, adapter.ProjectionContext{})
	}
	if err := reconcile("", ""); err != nil {
		t.Fatal(err)
	}
	for from, to := range map[string]string{
		"approvals_reviewer = \"user\"\n":                  "approvals_reviewer = \"auto_review\"\n",
		"web_search = \"disabled\"\n":                      "web_search = \"live\"\n",
		"hooks = true\n":                                   "",
		`default_permissions = "a2h-` + adapter.RunIDToken: `default_permissions = "a2h`,
		`extends = ":read-only"`:                           `extends = ":workspace"`,
	} {
		if err := reconcile(from, to); err == nil {
			t.Errorf("the self-check accepted %q instead of %q", to, from)
		}
	}
}

// Kiro's command is a launcher that keeps a stop signal to itself. Codex ends,
// but not the command it runs. The other Hosts end everything themselves.
func TestLaunchSaysWhatAStopLeavesBehind(t *testing.T) {
	for host, want := range map[string]struct {
		worker string
		leaves bool
	}{
		adapter.HostClaudeCode:     {},
		adapter.HostKiro:           {worker: "kiro-cli-chat"},
		adapter.HostCodex:          {leaves: true},
		adapter.HostAntigravityCLI: {},
	} {
		if got := projected(t, host, hookedRun(false)).Plans.Launch; got.Worker != want.worker || got.LeavesCommands != want.leaves {
			t.Errorf("%s: %q %v, want %+v", host, got.Worker, got.LeavesCommands, want)
		}
	}
}

func TestKiroLaunchNamesTheEngine(t *testing.T) {
	flags := []string{"--agent", adapter.KiroEngineFlag}
	for _, tc := range []struct {
		dialect string
		flags   []string
		piped   bool
		want    string
	}{
		{adapter.DialectKiroAgentJSONV2, flags, false, "chat --agent-engine v2 --agent demo"},
		{adapter.DialectKiroAgentJSONV2, flags, true, "chat --agent-engine v1 --agent demo"},
		{adapter.DialectKiroAgentJSONV3, flags, false, "chat --agent-engine v3 --agent demo"},
		{adapter.DialectKiroAgentJSONV3, flags, true, "chat --agent-engine v3 --agent demo"},
		{adapter.DialectKiroAgentJSONV2, flags[:1], true, "--agent demo"},
	} {
		got := strings.Join(adapter.KiroLaunchArgs("demo", adapter.CapabilitySnapshot{Dialect: tc.dialect, Flags: tc.flags}, tc.piped), " ")
		if got != tc.want {
			t.Errorf("%s %v piped=%v: %q, want %q", tc.dialect, tc.flags, tc.piped, got, tc.want)
		}
	}
	plans := *projected(t, adapter.HostKiro, hookedRun(true)).Plans
	if got := strings.Join(plans.Launch.Args, " "); got != "chat --agent-engine v2 --agent example-agent" {
		t.Errorf("launch %q lets a project setting pick the engine", got)
	}
	piped := adapter.ProjectionContext{PipedInput: true}
	if got := strings.Join(projectedIn(t, adapter.HostKiro, hookedRun(true), piped).Plans.Launch.Args, " "); got != "chat --agent-engine v1 --agent example-agent" {
		t.Errorf("launch %q opens the default agent first when there is no terminal", got)
	}
	if err := kiro.ReconcilePlans(hookedRun(true), adapter.ControlIntent{}, compatibility.Report{}, plans.Projection, plans.Launch, piped); err == nil {
		t.Error("the self-check accepted engine v2 without a terminal")
	}
	probe := adapter.ProbeResult{HostID: adapter.HostKiro, Found: true, HostVersion: "1.0.0-test", Capabilities: adapter.CapabilitySnapshot{Dialect: adapter.DialectKiroAgentJSONV2, Flags: flags}}
	if err := adapter.LoadCheck(probe, plans); err != nil {
		t.Fatal(err)
	}
	plans.Launch.Args = strings.Fields("chat --agent-engine v1 --agent example-agent")
	if err := adapter.LoadCheck(probe, plans); err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{"--agent example-agent", "chat --agent-engine v3 --agent example-agent", "--agent-engine v2 --agent example-agent"} {
		plans.Launch.Args = strings.Fields(args)
		if err := adapter.LoadCheck(probe, plans); err == nil {
			t.Errorf("the load check accepted %q", args)
		}
	}
}

// Real sessions showed that a subagent defined during the session has web search
// even when the Agent has no network access, and that a role in the project
// starts its own tool servers.
func TestAntigravitySearchAndSubagents(t *testing.T) {
	const role = ".agents/agents/helper/agent.md"
	for _, tc := range []struct {
		name          string
		network, role bool
		want          []string
	}{
		{"network", true, false, []string{"search_web", "invoke_subagent", "send_message", "manage_subagents", "define_subagent"}},
		{"no network", false, false, []string{"invoke_subagent", "send_message", "manage_subagents"}},
		{"network and a project role", true, true, []string{"search_web"}},
		{"no network and a project role", false, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run, project := hookedRun(false), t.TempDir()
			if tc.network {
				run = withNetworkAllow(run)
			}
			if tc.role {
				path := filepath.Join(project, role)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("---\nname: helper\n---\nx\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			out := projectedIn(t, adapter.HostAntigravityCLI, run, adapter.ProjectionContext{SessionWorkRoot: project, UserHome: t.TempDir()})
			card := fileBody(out.Plans.Projection.Files, antigravity.AgentCardRel(run.AgentID))
			var got []string
			for _, tool := range []string{"search_web", "invoke_subagent", "send_message", "manage_subagents", "define_subagent"} {
				if strings.Contains(card, "\n  - "+tool+"\n") {
					got = append(got, tool)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("the card has %v, want %v", got, tc.want)
			}
			if adapter.AntigravityOffersSubagents(out.Plans.Projection) == tc.role {
				t.Error("the last check before launch would look for outside roles at the wrong time")
			}
			// The user has to learn why the Agent works alone.
			if notes := strings.Join(out.Notices, "\n"); strings.Contains(notes, role) != tc.role {
				t.Errorf("notices: %q", notes)
			}
		})
	}
}

func TestSkillsStayOnWhateverTheProjectSets(t *testing.T) {
	run := hookedRun(false)
	claudeFiles := projected(t, adapter.HostClaudeCode, run).Plans.Projection.Files
	var set struct {
		SkillOverrides map[string]string `json:"skillOverrides"`
	}
	if err := json.Unmarshal([]byte(fileBody(claudeFiles, claude.SettingsRel)), &set); err != nil {
		t.Fatal(err)
	}
	if len(set.SkillOverrides) != 1 || set.SkillOverrides["search-policy"] != "on" {
		t.Errorf("a project can turn the Agent's Skill off: %v", set.SkillOverrides)
	}

	// Kiro finds Skills in its own folders too, but a setting can stop that.
	// The Agent file must name the real file.
	kiroFiles := projected(t, adapter.HostKiro, run).Plans.Projection.Files
	const rel = kiro.SkillsDirRel + "/search-policy/SKILL.md"
	if fileBody(kiroFiles, rel) == "" {
		t.Fatalf("no %s", rel)
	}
	var doc struct {
		Resources []string `json:"resources"`
	}
	if err := json.Unmarshal([]byte(fileBody(kiroFiles, kiro.AgentsDirRel+"/example-agent.json")), &doc); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(doc.Resources, "skill://"+kiro.SessionHomeToken()+"/"+rel) {
		t.Errorf("the Agent file does not name its Skill: %v", doc.Resources)
	}
}
