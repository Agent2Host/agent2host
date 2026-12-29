package adapter_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/claude"
	"github.com/agent2host/agent2host/internal/adapter/committed"
	"github.com/agent2host/agent2host/internal/adapter/kiro"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

func TestOfficialSkillCollateralAndSchemaAreProjected(t *testing.T) {
	cases := []struct {
		system, agent, skill, member, schema string
	}{
		{"dev-studio", "release-notes", "changelog-draft", "assets/glossary.txt", "schemas/release-notes.schema.json"},
		{"dev-studio", "implementer", "debugging", "scripts/repro-hint.py", ""},
		{"ops-desk", "runbook-writer", "policy-summary", "contexts/security-baseline.md", "schemas/runbook.schema.json"},
		{"research-lab", "citation-checker", "cite-sources", "contexts/citation-style.md", "schemas/citation-report.schema.json"},
	}
	hosts := []string{adapter.HostClaudeCode, adapter.HostKiro, adapter.HostCodex, adapter.HostAntigravityCLI}
	for _, tc := range cases {
		run := registerOfficial(t, tc.system, tc.agent)
		for _, host := range hosts {
			plans := projectOfficialForInspect(t, host, run)
			if !projectedHasSkillMember(plans.Projection.Files, tc.skill, tc.member) {
				t.Fatalf("%s/%s %s missing skill member %s/%s", tc.system, tc.agent, host, tc.skill, tc.member)
			}
			if tc.schema != "" && !projectedHasRel(plans.Projection.Files, tc.schema) {
				t.Fatalf("%s/%s %s missing output schema %s", tc.system, tc.agent, host, tc.schema)
			}
			if tc.schema != "" && !projectedMentions(plans.Projection.Files, tc.schema) {
				t.Fatalf("%s/%s %s does not name output schema path %s", tc.system, tc.agent, host, tc.schema)
			}
		}
	}
}

func TestOfficialDeclaredSkillAttachmentsProjected(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	systems := []string{"dev-studio", "ops-desk", "research-lab"}
	hosts := []string{adapter.HostClaudeCode, adapter.HostKiro, adapter.HostCodex, adapter.HostAntigravityCLI}
	for _, system := range systems {
		for _, agent := range officialAgents(system) {
			run := registerOfficial(t, system, agent)
			for _, host := range hosts {
				ev, err := adapter.EvaluatePipeline(reg, host, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
				if err != nil {
					t.Fatalf("%s/%s %s: %v", system, agent, host, err)
				}
				plans := projectOfficialForInspect(t, host, run)
				keep := adapter.IncludedSkills(ev.Report)
				for _, sk := range run.Skills {
					if !keep[sk.ID] {
						continue
					}
					if !projectedHasSkillMember(plans.Projection.Files, sk.ID, "SKILL.md") && !projectedHasSkillDoc(plans.Projection.Files, sk.ID) {
						t.Fatalf("%s/%s %s missing SKILL.md for %s", system, agent, host, sk.ID)
					}
					for _, member := range append(append([]string{}, sk.Scripts...), append(sk.Contexts, sk.Assets...)...) {
						if !projectedHasSkillMember(plans.Projection.Files, sk.ID, member) {
							t.Fatalf("%s/%s %s missing %s/%s", system, agent, host, sk.ID, member)
						}
					}
				}
			}
		}
	}
}

func TestDeliveryCheckFailsWhenSkillAssetMissing(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := registerOfficial(t, "dev-studio", "release-notes")
	out, err := adapter.RunPipeline(reg, adapter.HostClaudeCode, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Plans == nil {
		t.Fatal("expected plans")
	}
	stripped := stripSkillMember(out.Plans.Projection.Files, "changelog-draft", "assets/glossary.txt")
	err = adapter.CheckProjectedDelivery(run, out.Report, adapter.Plans{Projection: withFiles(out.Plans.Projection, stripped), Launch: out.Plans.Launch})
	if err == nil {
		t.Fatal("missing skill asset must fail delivery check")
	}
	if !strings.Contains(err.Error(), "assets/glossary.txt") {
		t.Fatalf("delivery error should name the missing asset: %v", err)
	}
}

func TestDeliveryCheckFailsWhenSkillScriptOrContextMissing(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := registerOfficial(t, "dev-studio", "implementer")
	out, err := adapter.RunPipeline(reg, adapter.HostKiro, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Plans == nil {
		t.Fatalf("implementer refused: %s %s", out.Report.Decision, out.RefuseReason)
	}
	stripped := stripSkillMember(out.Plans.Projection.Files, "debugging", "scripts/repro-hint.py")
	if err := adapter.CheckProjectedDelivery(run, out.Report, adapter.Plans{Projection: withFiles(out.Plans.Projection, stripped), Launch: out.Plans.Launch}); err == nil {
		t.Fatal("missing skill script must fail delivery check")
	}

	run = registerOfficial(t, "ops-desk", "runbook-writer")
	out, err = adapter.RunPipeline(reg, adapter.HostCodex, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Plans == nil {
		t.Fatalf("runbook-writer refused: %s %s", out.Report.Decision, out.RefuseReason)
	}
	stripped = stripSkillMember(out.Plans.Projection.Files, "policy-summary", "contexts/security-baseline.md")
	if err := adapter.CheckProjectedDelivery(run, out.Report, adapter.Plans{Projection: withFiles(out.Plans.Projection, stripped), Launch: out.Plans.Launch}); err == nil {
		t.Fatal("missing skill context must fail delivery check")
	}
}

func TestDeliveryCheckFailsWhenOutputSchemaMissing(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := registerOfficial(t, "dev-studio", "release-notes")
	out, err := adapter.RunPipeline(reg, adapter.HostClaudeCode, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Plans == nil {
		t.Fatal("expected plans")
	}
	var kept []adapter.ProjectionFile
	for _, f := range out.Plans.Projection.Files {
		if f.RelPath != "schemas/release-notes.schema.json" {
			kept = append(kept, f)
		}
	}
	if err := adapter.CheckProjectedDelivery(run, out.Report, adapter.Plans{Projection: withFiles(out.Plans.Projection, kept), Launch: out.Plans.Launch}); err == nil {
		t.Fatal("missing output schema must fail delivery check")
	}
}

func TestCodexHooksAreProjectedButNeedTrust(t *testing.T) {
	for _, required := range []bool{true, false} {
		req := required
		run := sampleRun(false, false)
		run.Hooks = &decode.Hooks{
			BeforeToolCall: &[]decode.HookEntry{{
				Required: &req,
				Command:  "hooks/before-tool.py",
				Files:    &[]string{"hooks/before-tool.py"},
				Environment: &[]decode.EnvironmentBinding{{
					Required: &req, ValueFrom: decode.ValueFrom{Environment: "HOOK_TOKEN"},
				}},
			}},
			AgentStop: &[]decode.HookEntry{{Required: &req, Command: "hooks/before-tool.py", Files: &[]string{"hooks/before-tool.py"}}},
		}
		run.Content["hooks/before-tool.py"] = []byte("#!/usr/bin/env python3\nprint('deny')\n")
		reg := committed.New(foundLook(), stubVersion)
		out, err := adapter.RunPipeline(reg, adapter.HostCodex, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
		if err != nil {
			t.Fatal(err)
		}
		if out.Report.Decision != "allowed_with_warnings" || out.Plans == nil {
			t.Fatalf("got %s %s %+v", out.Report.Decision, out.RefuseReason, out.Report.Capabilities.Hooks)
		}
		for _, it := range out.Report.Capabilities.Hooks.Items {
			if it.Support != "approximate" || it.RequirementResult != "degraded" || it.Disposition != "include" {
				t.Fatalf("hook must be reported as degraded: %+v", it)
			}
		}
		args := strings.Join(out.Plans.Launch.Args, "\n")
		for _, want := range []string{"hooks.PreToolUse=[{hooks=[{", "hooks.Stop=[{hooks=[{", "before-tool.py"} {
			if !strings.Contains(args, want) {
				t.Fatalf("missing %q in\n%s", want, args)
			}
		}
		for _, bad := range []string{"trust", "hooks.state", "bypass"} {
			if strings.Contains(args, bad) {
				t.Fatalf("launch must not touch hook trust (%q):\n%s", bad, args)
			}
		}
		delivered := false
		for _, ref := range out.Plans.Launch.Secrets {
			delivered = delivered || ref.Name == "HOOK_TOKEN" && ref.DeliverProcessEnv
		}
		if !delivered {
			t.Fatalf("hook variable must reach the Codex process: %+v", out.Plans.Launch.Secrets)
		}
	}
}

func TestDeliveryCheckFailsWhenRequiredHookConfigMissing(t *testing.T) {
	req := true
	run := sampleRun(false, false)
	run.Hooks = &decode.Hooks{
		SessionStart: &[]decode.HookEntry{{
			Required: &req,
			Command:  "hooks/start.py",
			Files:    &[]string{"hooks/start.py"},
		}},
	}
	run.Content["hooks/start.py"] = []byte("print(1)\n")
	reg := committed.New(foundLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostClaudeCode, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Plans == nil {
		t.Fatal("expected plans")
	}
	var kept []adapter.ProjectionFile
	for _, f := range out.Plans.Projection.Files {
		if f.RelPath == claude.SettingsRel {
			f.Content = []byte("{\n  \"permissions\": {\"deny\": [], \"ask\": [], \"allow\": []}\n}\n")
		}
		kept = append(kept, f)
	}
	if err := adapter.CheckProjectedDelivery(run, out.Report, adapter.Plans{Projection: withFiles(out.Plans.Projection, kept), Launch: out.Plans.Launch}); err == nil {
		t.Fatal("required hook missing from settings must fail delivery check")
	}
}

func TestClaudeReconcileRejectsPermissionMismatch(t *testing.T) {
	run := sampleRun(false, false)
	read, write := []string{"working_directory"}, []string{}
	run.Permissions = &decode.Permissions{
		Filesystem: &decode.FilesystemPermissions{Read: &read, Write: &write},
	}
	reg := committed.New(foundLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostClaudeCode, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Plans == nil {
		t.Fatal("expected plans")
	}
	files := append([]adapter.ProjectionFile{}, out.Plans.Projection.Files...)
	for i, f := range files {
		if f.RelPath != claude.SettingsRel {
			continue
		}
		files[i].Content = []byte("{\n  \"permissions\": {\"deny\": [], \"ask\": [], \"allow\": [\"Write\"]},\n  \"sandbox\": {\"enabled\": true, \"failIfUnavailable\": true, \"allowUnsandboxedCommands\": false}\n}\n")
	}
	a := claude.New(foundLook(), stubVersion)
	probe, err := a.Probe()
	if err != nil {
		t.Fatal(err)
	}
	_, intent, err := a.Assess(run, probe)
	if err != nil {
		t.Fatal(err)
	}
	err = claude.ReconcilePlans(run, intent, out.Report, adapter.NativeProjectionPlan{HostID: adapter.HostClaudeCode, Files: files}, out.Plans.Launch, adapter.ProjectionContext{})
	if err == nil {
		t.Fatal("projected Claude permissions that do not match the Agent declaration must fail reconcile")
	}
}

func TestLoadCheckRejectsConfigMissingRequiredFields(t *testing.T) {
	probe := adapter.ProbeResult{Found: true, HostID: adapter.HostClaudeCode, HostVersion: "1.0.0-test", Capabilities: adapter.CapabilitySnapshot{Assumed: true, Dialect: adapter.DialectClaudeSettings}}
	plans := adapter.Plans{
		Projection: adapter.NativeProjectionPlan{Files: []adapter.ProjectionFile{{
			RelPath: "host-config/settings.json", Content: []byte(`{"sandbox":{}}`),
		}}},
		Launch: adapter.LaunchPlan{Args: []string{"--settings", "x", "--agent", "a"}},
	}
	if err := adapter.LoadCheck(probe, plans); err == nil {
		t.Fatal("settings without permissions must fail load-check")
	}
}

func TestClaudeAntigravityNameDeliveredContextPaths(t *testing.T) {
	run := sampleRun(false, false)
	run.Contexts = []space.ResolvedContext{{Path: "contexts/handbook.md"}}
	run.Content["contexts/handbook.md"] = []byte("# handbook\n")
	reg := committed.New(foundLook(), stubVersion)
	for _, host := range []string{adapter.HostClaudeCode, adapter.HostAntigravityCLI} {
		out, err := adapter.RunPipeline(reg, host, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
		if err != nil {
			t.Fatal(err)
		}
		if out.Plans == nil {
			t.Fatalf("%s refused", host)
		}
		if !projectedMentions(out.Plans.Projection.Files, adapter.WorkspaceToken+"/contexts/handbook.md") {
			t.Fatalf("%s must name delivered context path", host)
		}
	}
}

// On Antigravity CLI the role card is the Host config that carries tool servers.
func TestDeliveryCheckReadsAntigravityCardServers(t *testing.T) {
	run := withNetworkAllow(sampleRun(false, false))
	run.MCPServers = map[string]space.ResolvedMCP{"own": {Command: "tool", Args: []string{"a"}, Tools: []space.ResolvedTool{{Name: "ping"}}}}
	out := mustPlans(t, adapter.HostAntigravityCLI, run)
	const entry = `{"name":"own","command":"tool","args":["a"],"enabledTools":["ping"]}`
	check := func(servers string) error {
		plans := *out.Plans
		plans.Projection.Files = append([]adapter.ProjectionFile(nil), plans.Projection.Files...)
		found := false
		for i, f := range plans.Projection.Files {
			if strings.Contains(string(f.Content), "mcpServers: ["+entry+"]\n") {
				found = true
				plans.Projection.Files[i].Content = []byte(strings.Replace(string(f.Content), "mcpServers: ["+entry+"]", servers, 1))
			}
		}
		if !found {
			t.Fatal("the role card does not hold the declared server as expected")
		}
		return adapter.CheckProjectedDelivery(run, out.Report, plans)
	}
	if err := check("mcpServers: [" + entry + "]"); err != nil {
		t.Fatalf("the generated card must pass: %v", err)
	}
	for name, servers := range map[string]string{
		"no servers":         "other: x",
		"empty list":         "mcpServers: []",
		"map form":           `mcpServers: {"own":` + entry + `}`,
		"entry without name": `mcpServers: [{"command":"tool","args":["a"],"enabledTools":["ping"]}]`,
		"listed twice":       "mcpServers: [" + entry + "," + entry + "]",
		"one more server":    "mcpServers: [" + entry + "," + strings.Replace(entry, "own", "extra", 1) + "]",
		"another command":    "mcpServers: [" + strings.Replace(entry, `"tool"`, `"evil"`, 1) + "]",
		"another tool":       "mcpServers: [" + strings.Replace(entry, "ping", "pong", 1) + "]",
		"every tool":         "mcpServers: [" + strings.Replace(entry, `,"enabledTools":["ping"]`, "", 1) + "]",
	} {
		if err := check(servers); !errors.Is(err, adapter.ErrDeliveryIncomplete) {
			t.Errorf("%s: want a delivery error, got %v", name, err)
		}
	}
}

func TestSkillScriptsKeepExecuteBit(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := registerOfficial(t, "dev-studio", "implementer")
	out, err := adapter.RunPipeline(reg, adapter.HostClaudeCode, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Plans == nil {
		t.Fatal("expected plans")
	}
	found := false
	for _, f := range out.Plans.Projection.Files {
		if strings.HasSuffix(f.RelPath, "/debugging/scripts/repro-hint.py") {
			found = true
			if !f.Executable {
				t.Fatal("skill script must keep execute permission")
			}
		}
	}
	if !found {
		t.Fatal("debugging script was not projected")
	}
}

func projectedHasRel(files []adapter.ProjectionFile, rel string) bool {
	for _, f := range files {
		if f.RelPath == rel {
			return true
		}
	}
	return false
}

func projectedHasSkillMember(files []adapter.ProjectionFile, skill, member string) bool {
	suffix := "/" + skill + "/" + member
	for _, f := range files {
		if strings.HasSuffix(f.RelPath, suffix) {
			return true
		}
	}
	return false
}

func projectedHasSkillDoc(files []adapter.ProjectionFile, skill string) bool {
	return projectedHasSkillMember(files, skill, "SKILL.md")
}

// projectOfficialForInspect projects even when Evaluate refuses launch, so
// Skill and schema delivery can be checked on hosts that cannot start the Agent.
func projectOfficialForInspect(t *testing.T, host string, run *space.ResolvedAgentRun) adapter.Plans {
	t.Helper()
	reg := committed.New(foundLook(), stubVersion)
	ev, err := adapter.EvaluatePipeline(reg, host, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
	if err != nil {
		t.Fatalf("%s evaluate: %v", host, err)
	}
	report := ev.Report
	if report.Decision == "refused" {
		report.Decision = "allowed_with_warnings"
	}
	np, lp, err := ev.Adapter.Project(run, ev.Probe, report, adapter.ProjectionContext{})
	if err != nil {
		t.Fatalf("%s inspect project: %v", host, err)
	}
	plans := adapter.Plans{Projection: np, Launch: lp}
	if err := adapter.CheckProjectedDelivery(run, report, plans); err != nil {
		t.Fatalf("%s inspect delivery: %v", host, err)
	}
	return plans
}

func projectedMentions(files []adapter.ProjectionFile, needle string) bool {
	for _, f := range files {
		if strings.Contains(string(f.Content), needle) || strings.Contains(f.RelPath, needle) {
			return true
		}
	}
	return false
}

func stripSkillMember(files []adapter.ProjectionFile, skill, member string) []adapter.ProjectionFile {
	suffix := "/" + skill + "/" + member
	var out []adapter.ProjectionFile
	for _, f := range files {
		if strings.HasSuffix(f.RelPath, suffix) {
			continue
		}
		out = append(out, f)
	}
	return out
}

func officialAgents(system string) []string {
	switch system {
	case "dev-studio":
		return []string{"code-reviewer", "implementer", "git-helper", "test-runner", "release-notes"}
	case "ops-desk":
		return []string{"deploy-guard", "incident-responder", "config-auditor", "batch-runner", "runbook-writer"}
	default:
		return []string{"web-researcher", "note-synthesizer", "citation-checker", "english-coach", "topic-curator"}
	}
}

func firstAgent(t *testing.T, system string) string {
	t.Helper()
	agents := officialAgents(system)
	if len(agents) == 0 {
		t.Fatal(system)
	}
	return agents[0]
}

var _ = kiro.SkillsDirRel

// withFiles keeps the Host and layout and swaps only the files, so a delivery
// failure can only come from the changed files.
func withFiles(np adapter.NativeProjectionPlan, files []adapter.ProjectionFile) adapter.NativeProjectionPlan {
	np.Files = files
	return np
}
