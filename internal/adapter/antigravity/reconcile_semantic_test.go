package antigravity

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

func TestReconcileAntigravityRejectsLaunchBypasses(t *testing.T) {
	run, intent, report, np, lp := antigravityReconcileFixture(t)
	if err := ReconcilePlans(run, intent, report, np, lp, adapter.ProjectionContext{}); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		args []string
	}{
		{name: "second settings", args: append(append([]string{}, lp.Args...), "--settings", adapter.PrivateToken+"/"+SettingsRel)},
		{name: "settings equals form", args: replaceEqualsSettings(lp.Args)},
		{name: "settings path suffix", args: replaceArg(lp.Args, adapter.PrivateToken+"/"+SettingsRel, adapter.PrivateToken+"/"+SettingsRel+".bak")},
		{name: "second add-dir", args: append(append([]string{}, lp.Args...), "--add-dir", adapter.WorkspaceToken)},
		{name: "private add-dir", args: append(append([]string{}, lp.Args...), "--add-dir", adapter.PrivateToken+"/host-config")},
		{name: "duplicate agent", args: append(append([]string{}, lp.Args...), "--agent", run.AgentID)},
		{name: "role name that a project could already have", args: replaceArg(lp.Args, adapter.AntigravitySessionAgent(run.AgentID), run.AgentID)},
		{name: "duplicate mode", args: append(append([]string{}, lp.Args...), "--mode", "accept-edits")},
		{name: "private leftover", args: append(append([]string{}, lp.Args...), adapter.PrivateToken+"/secret")},
		{name: "missing --no-server", args: dropFlag(lp.Args, "--no-server")},
		{name: "log-file private extra", args: append(append([]string{}, lp.Args...), "--log-file", adapter.PrivateToken+"/extra")},
		{name: "single-dash add-dir", args: append(append([]string{}, lp.Args...), "-add-dir", "/tmp")},
		{name: "single-dash settings equals", args: append(append([]string{}, lp.Args...), "-settings=elsewhere")},
		{name: "single-dash sandbox equals", args: append(append([]string{}, lp.Args...), "-sandbox=false")},
		{name: "single-dash mode", args: append(append([]string{}, lp.Args...), "-mode", "auto")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bad := lp
			bad.Args = tc.args
			err := ReconcilePlans(run, intent, report, np, bad, adapter.ProjectionContext{})
			if !errors.Is(err, adapter.ErrSemanticMismatch) {
				t.Fatalf("want semantic mismatch, got %v", err)
			}
		})
	}
}

func TestReconcileAntigravityRejectsMatchingAutoMode(t *testing.T) {
	run, intent, report, np, lp := antigravityReconcileFixture(t)
	badLP := lp
	badLP.Args = replaceArg(lp.Args, "accept-edits", "auto")
	badNP := np
	badNP.Files = append([]adapter.ProjectionFile{}, np.Files...)
	raw, _ := adapter.ProjectionContent(np, SettingsRel)
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["agentMode"] = "auto"
	mutated, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range badNP.Files {
		if f.RelPath == SettingsRel {
			badNP.Files[i].Content = mutated
		}
	}
	err = ReconcilePlans(run, intent, report, badNP, badLP, adapter.ProjectionContext{})
	if !errors.Is(err, adapter.ErrSemanticMismatch) {
		t.Fatalf("want semantic mismatch, got %v", err)
	}
}

func TestReconcileAntigravityRejectsWeakenedSettings(t *testing.T) {
	run, intent, report, np, lp := antigravityReconcileFixture(t)
	cases := []struct {
		name string
		mut  func(map[string]any)
	}{
		{name: "tool permission", mut: func(doc map[string]any) { doc["toolPermission"] = "always-proceed" }},
		{name: "missing allowNonWorkspaceAccess", mut: func(doc map[string]any) { delete(doc, "allowNonWorkspaceAccess") }},
		{name: "allowNonWorkspaceAccess null", mut: func(doc map[string]any) { doc["allowNonWorkspaceAccess"] = nil }},
		{name: "allow non workspace", mut: func(doc map[string]any) { doc["allowNonWorkspaceAccess"] = true }},
		{name: "sandbox off", mut: func(doc map[string]any) { doc["enableTerminalSandbox"] = false }},
		{name: "mode mismatch", mut: func(doc map[string]any) { doc["agentMode"] = "plan" }},
		{name: "agentMode auto", mut: func(doc map[string]any) { doc["agentMode"] = "auto" }},
		{name: "dropped write deny", mut: func(doc map[string]any) {
			perms := doc["permissions"].(map[string]any)
			perms["deny"] = []any{"read_url(*)"}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bad := np
			bad.Files = append([]adapter.ProjectionFile{}, np.Files...)
			raw, _ := adapter.ProjectionContent(np, SettingsRel)
			var doc map[string]any
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			tc.mut(doc)
			mutated, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			for i, f := range bad.Files {
				if f.RelPath == SettingsRel {
					bad.Files[i].Content = mutated
				}
			}
			err = ReconcilePlans(run, intent, report, bad, lp, adapter.ProjectionContext{})
			if !errors.Is(err, adapter.ErrSemanticMismatch) {
				t.Fatalf("want semantic mismatch, got %v", err)
			}
		})
	}
}

func TestReconcileAntigravityRejectsProjectionFileAndCardDrift(t *testing.T) {
	run, intent, report, np, lp := antigravityReconcileFixture(t)
	cases := []struct {
		name string
		mut  func(*adapter.NativeProjectionPlan)
	}{
		{name: "settings class not private", mut: func(p *adapter.NativeProjectionPlan) {
			for i := range p.Files {
				if p.Files[i].RelPath == SettingsRel {
					p.Files[i].Class = adapter.DestProjection
				}
			}
		}},
		{name: "duplicate settings file", mut: func(p *adapter.NativeProjectionPlan) {
			raw, _ := adapter.ProjectionContent(*p, SettingsRel)
			p.Files = append(p.Files, adapter.ProjectionFile{RelPath: SettingsRel, Class: adapter.DestHostPrivate, Content: raw})
		}},
		{name: "renamed settings file", mut: func(p *adapter.NativeProjectionPlan) {
			for i := range p.Files {
				if p.Files[i].RelPath == SettingsRel {
					p.Files[i].RelPath = "host-config/other-settings.json"
				}
			}
		}},
		{name: "duplicate role card", mut: func(p *adapter.NativeProjectionPlan) {
			raw, _ := adapter.ProjectionContent(*p, AgentCardRel(run.AgentID))
			p.Files = append(p.Files, adapter.ProjectionFile{RelPath: AgentCardRel(run.AgentID), Class: adapter.DestProjection, Content: raw})
		}},
		{name: "extra role card", mut: func(p *adapter.NativeProjectionPlan) {
			p.Files = append(p.Files, adapter.ProjectionFile{
				RelPath: AgentCardRel("other-agent"),
				Class:   adapter.DestProjection,
				Content: antigravityAgentCard(&space.ResolvedAgentRun{AgentID: "other-agent", Description: "other"}, report, adapter.ProjectionContext{}),
			})
		}},
		{name: "role card name mismatch", mut: func(p *adapter.NativeProjectionPlan) {
			for i := range p.Files {
				if p.Files[i].RelPath == AgentCardRel(run.AgentID) {
					p.Files[i].Content = []byte(strings.Replace(string(p.Files[i].Content), "name: example-agent", "name: other-agent", 1))
				}
			}
		}},
		{name: "role card inherits tool servers", mut: func(p *adapter.NativeProjectionPlan) {
			for i := range p.Files {
				if p.Files[i].RelPath == AgentCardRel(run.AgentID) {
					p.Files[i].Content = []byte(strings.Replace(string(p.Files[i].Content), "inheritMcp: false", "inheritMcp: true", 1))
				}
			}
		}},
		{name: "role card extra tool", mut: func(p *adapter.NativeProjectionPlan) {
			for i := range p.Files {
				if p.Files[i].RelPath == AgentCardRel(run.AgentID) {
					p.Files[i].Content = []byte(strings.Replace(string(p.Files[i].Content), "tools:\n", "tools:\n  - unknown_extra_tool\n", 1))
				}
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bad := np
			bad.Files = append([]adapter.ProjectionFile{}, np.Files...)
			tc.mut(&bad)
			err := ReconcilePlans(run, intent, report, bad, lp, adapter.ProjectionContext{})
			if !errors.Is(err, adapter.ErrSemanticMismatch) {
				t.Fatalf("want semantic mismatch, got %v", err)
			}
		})
	}
}

func TestReconcileAntigravityAllowsSameNamedContextAndMCPFiles(t *testing.T) {
	run, intent, report, np, lp := antigravityReconcileFixture(t)
	np.Files = append(np.Files,
		adapter.ProjectionFile{RelPath: "contexts/agent.md", Class: adapter.DestProjection, Content: []byte("# notes\n")},
		adapter.ProjectionFile{RelPath: "contexts/settings.json", Class: adapter.DestProjection, Content: []byte("{}\n")},
		adapter.ProjectionFile{RelPath: "mcp/agent.md", Class: adapter.DestProjection, Content: []byte("# mcp notes\n")},
		adapter.ProjectionFile{RelPath: "mcp/settings.json", Class: adapter.DestProjection, Content: []byte("{}\n")},
	)
	if err := ReconcilePlans(run, intent, report, np, lp, adapter.ProjectionContext{}); err != nil {
		t.Fatal(err)
	}
}

func TestReadOnlyAntigravityKeepsAcceptEditsAndWriteDeny(t *testing.T) {
	run, intent, report, np, lp := antigravityReconcileFixture(t)
	if err := ReconcilePlans(run, intent, report, np, lp, adapter.ProjectionContext{}); err != nil {
		t.Fatal(err)
	}
	mode, ok := adapter.LaunchArgValue(lp.Args, "--mode")
	if !ok || mode != "accept-edits" {
		t.Fatalf("read-only launch mode %q", mode)
	}
	raw, _ := adapter.ProjectionContent(np, SettingsRel)
	if !containsJSONString(raw, "write_file(*)") {
		t.Fatalf("read-only settings must keep write deny:\n%s", raw)
	}
}

func antigravityReconcileFixture(t *testing.T) (*space.ResolvedAgentRun, adapter.ControlIntent, compatibility.Report, adapter.NativeProjectionPlan, adapter.LaunchPlan) {
	t.Helper()
	read := []string{"working_directory"}
	write := []string{}
	run := &space.ResolvedAgentRun{
		AgentID: "example-agent",
		Permissions: &decode.Permissions{
			Filesystem: &decode.FilesystemPermissions{Read: &read, Write: &write},
		},
	}
	probe := adapter.ProbeResult{Found: true}
	intent := antigravityIntent(run, probe)
	settings, hooks, _ := antigravityHostFiles(run, compatibility.Report{})
	np := adapter.NativeProjectionPlan{
		HostID: adapter.HostAntigravityCLI,
		Files: []adapter.ProjectionFile{
			{RelPath: SettingsRel, Class: adapter.DestHostPrivate, Content: settings},
			antigravityCardFile(run, compatibility.Report{}, adapter.ProjectionContext{}),
			{RelPath: HooksRel, Class: adapter.DestProjection, Content: hooks},
		},
	}
	_, lp := projectAntigravity(run, compatibility.Report{}, nil, adapter.LaunchPlan{})
	return run, intent, compatibility.Report{}, np, lp
}

func dropFlag(args []string, flag string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		if a != flag {
			out = append(out, a)
		}
	}
	return out
}

func replaceArg(args []string, from, to string) []string {
	out := append([]string{}, args...)
	for i, a := range out {
		if a == from {
			out[i] = to
			return out
		}
	}
	return out
}

func replaceEqualsSettings(args []string) []string {
	out := make([]string, 0, len(args))
	skip := false
	for i, a := range args {
		if skip {
			skip = false
			continue
		}
		if a == "--settings" && i+1 < len(args) {
			out = append(out, "--settings="+args[i+1])
			skip = true
			continue
		}
		out = append(out, a)
	}
	return out
}

func containsJSONString(raw []byte, want string) bool {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return false
	}
	perms, _ := doc["permissions"].(map[string]any)
	deny, _ := perms["deny"].([]any)
	for _, item := range deny {
		if s, ok := item.(string); ok && s == want {
			return true
		}
	}
	return false
}

// An allow rule for every command would also approve one that asks to leave the
// terminal sandbox.
func TestCommandsRunUnaskedOnlyInsideTheSandbox(t *testing.T) {
	for shell, preset := range map[string]string{"never": "proceed-in-sandbox", "on_boundary": "request-review", "always": "request-review", "": "request-review"} {
		run, intent, report, np, lp := antigravityReconcileFixture(t)
		run.Approvals = nil
		if shell != "" {
			run.Approvals = &decode.Approvals{ShellExecute: &shell}
		}
		settings, _, _ := antigravityHostFiles(run, report)
		var set ProjectedSettings
		if err := json.Unmarshal(settings, &set); err != nil {
			t.Fatal(err)
		}
		if set.ToolPermission != preset || !set.EnableTerminalSandbox {
			t.Errorf("%q: preset %q, sandbox %v", shell, set.ToolPermission, set.EnableTerminalSandbox)
		}
		for _, rule := range set.Permissions.Allow {
			if strings.HasPrefix(rule, "command(") {
				t.Errorf("%q: commands may leave the sandbox: %v", shell, set.Permissions.Allow)
			}
		}
		asks := shell != "never"
		if adapter.StringSetContains(set.Permissions.Ask, "command(*)") != asks {
			t.Errorf("%q: ask %v", shell, set.Permissions.Ask)
		}
		check := func(content []byte) error {
			changed := np
			changed.Files = append([]adapter.ProjectionFile{}, np.Files...)
			for i, f := range changed.Files {
				if f.RelPath == SettingsRel {
					changed.Files[i].Content = content
				}
			}
			return ReconcilePlans(run, intent, report, changed, lp, adapter.ProjectionContext{})
		}
		if err := check(settings); err != nil {
			t.Errorf("%q: generated settings refused: %v", shell, err)
		}
		other := map[string]string{"proceed-in-sandbox": "request-review", "request-review": "proceed-in-sandbox"}[preset]
		if err := check([]byte(strings.Replace(string(settings), preset, other, 1))); !errors.Is(err, adapter.ErrSemanticMismatch) {
			t.Errorf("%q: preset %s accepted: %v", shell, other, err)
		}
		if err := check([]byte(strings.Replace(string(settings), `"allow": []`, `"allow": ["command(*)"]`, 1))); !errors.Is(err, adapter.ErrSemanticMismatch) {
			t.Errorf("%q: command(*) accepted: %v", shell, err)
		}
	}
}

func TestMessagesOfAnAgentWithLimitsStayInItsSession(t *testing.T) {
	run, intent, report, np, lp := antigravityReconcileFixture(t)
	files := func(change func(map[string]any)) adapter.NativeProjectionPlan {
		out := np
		out.Files = append([]adapter.ProjectionFile{}, np.Files...)
		for i, f := range out.Files {
			if f.RelPath != HooksRel {
				continue
			}
			doc := map[string]any{}
			if err := json.Unmarshal(f.Content, &doc); err != nil {
				t.Fatal(err)
			}
			change(doc)
			out.Files[i].Content, _ = json.Marshal(doc)
		}
		return out
	}
	guard := func(doc map[string]any) map[string]any {
		entry, ok := doc[adapter.AntigravityMessageHook].(map[string]any)
		if !ok {
			t.Fatalf("no message check in %v", doc)
		}
		return entry
	}
	for name, change := range map[string]func(map[string]any){
		"as projected":   func(map[string]any) {},
		"missing":        func(doc map[string]any) { delete(doc, adapter.AntigravityMessageHook) },
		"turned off":     func(doc map[string]any) { guard(doc)["enabled"] = false },
		"other tool":     func(doc map[string]any) { guard(doc)["PreToolUse"].([]any)[0].(map[string]any)["matcher"] = "x" },
		"no start event": func(doc map[string]any) { delete(guard(doc), "SessionStart") },
	} {
		err := ReconcilePlans(run, intent, report, files(change), lp, adapter.ProjectionContext{})
		if errors.Is(err, adapter.ErrSemanticMismatch) == (name == "as projected") {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Without limits the tool stays as Antigravity CLI ships it.
	read, allow, shell := []string{"working_directory"}, "allow", "never"
	run.Permissions = &decode.Permissions{
		Filesystem: &decode.FilesystemPermissions{Read: &read, Write: &read}, Network: &decode.NetworkPermissions{Default: &allow},
	}
	run.Approvals = &decode.Approvals{ShellExecute: &shell}
	if hooks, _ := antigravityHooks(run, report); len(hooks) != 0 {
		t.Errorf("an Agent without limits needs no message check: %v", hooks)
	}
}
