package adapter_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/claude"
	"github.com/agent2host/agent2host/internal/adapter/committed"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

func claudeLimitsRun(write []string, network, shell string) *space.ResolvedAgentRun {
	run := sampleRun(false, false)
	run.Permissions = &decode.Permissions{
		Filesystem: &decode.FilesystemPermissions{Write: &write},
		Network:    &decode.NetworkPermissions{Default: &network},
	}
	run.Approvals = &decode.Approvals{ShellExecute: &shell}
	return run
}

// The rule "Write" alone lets Claude Code write any file on the machine. Newer
// versions have a setting that keeps the file tools inside the session's
// folders. Older ones get a rule for the project folder and ask about the rest.
func TestClaudeFileToolsStayInTheProject(t *testing.T) {
	own := "Edit(/" + adapter.GlobToken(adapter.WorkspaceToken) + "/**)"
	for version, fence := range map[string]bool{
		"2.1.314-test": true, "2.1.357-test": true, "2.1.313-test": false, "1.0.0-test": false,
	} {
		for _, write := range [][]string{{"working_directory"}, {}} {
			reg := committed.New(foundLook(), func(string) (string, error) { return version, nil })
			run := claudeLimitsRun(write, "deny", "never")
			out, err := adapter.RunPipeline(reg, adapter.HostClaudeCode, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
			if err != nil || out.Plans == nil {
				t.Fatalf("%s %v: %v %s", version, write, err, out.RefuseReason)
			}
			var set claude.ProjectedSettings
			if err := json.Unmarshal([]byte(fileBody(out.Plans.Projection.Files, claude.SettingsRel)), &set); err != nil {
				t.Fatal(err)
			}
			allow, deny := set.Permissions.Allow, set.Permissions.Deny
			writable := len(write) > 0
			if set.Permissions.Fence != fence {
				t.Errorf("%s: fence = %v, want %v", version, set.Permissions.Fence, fence)
			}
			for _, tool := range []string{"Write", "Edit"} {
				if adapter.StringSetContains(allow, tool) != (writable && fence) || adapter.StringSetContains(deny, tool) == writable {
					t.Errorf("%s writable=%v: %s in allow %v, deny %v", version, writable, tool, allow, deny)
				}
			}
			if adapter.StringSetContains(deny, "NotebookEdit") == writable {
				t.Errorf("%s writable=%v: NotebookEdit in %v", version, writable, deny)
			}
			if adapter.StringSetContains(allow, "Edit(./**)") != (writable && !fence) {
				t.Errorf("%s writable=%v: rule for the project folder in %v", version, writable, allow)
			}
			if adapter.StringSetContains(deny, own) != writable {
				t.Errorf("%s writable=%v: the session's own files in %v", version, writable, deny)
			}
			if !adapter.StringSetContains(set.Sandbox.Filesystem.DenyWrite, adapter.WorkspaceToken) {
				t.Errorf("%s writable=%v: shell commands can change the session's own files", version, writable)
			}
			if _, guarded := set.Hooks["WorktreeCreate"]; guarded == writable {
				t.Errorf("%s writable=%v: worktree guard = %v", version, writable, guarded)
			}
		}
	}
}

func TestClaudeNetworkAndShellCoverOtherTools(t *testing.T) {
	for _, network := range []string{"deny", "allow"} {
		for _, shell := range []string{"always", "on_boundary", "never"} {
			run := claudeLimitsRun([]string{"working_directory"}, network, shell)
			var set claude.ProjectedSettings
			if err := json.Unmarshal([]byte(fileBody(mustPlans(t, adapter.HostClaudeCode, run).Plans.Projection.Files, claude.SettingsRel)), &set); err != nil {
				t.Fatal(err)
			}
			off := network == "deny"
			for _, tool := range []string{"WebFetch", "WebSearch", "Artifact", "RemoteTrigger"} {
				if adapter.StringSetContains(set.Permissions.Deny, tool) != off {
					t.Errorf("network %s: %s in %v", network, tool, set.Permissions.Deny)
				}
			}
			if net := set.Sandbox.Network; (net != nil) != off || off && (!net.StrictAllowlist || len(net.AllowedDomains) > 0 || !adapter.StringSetEqual(net.DeniedDomains, []string{"*"})) {
				t.Errorf("network %s: sandbox %+v", network, net)
			}
			for _, tool := range []string{"Bash", "PowerShell"} {
				if adapter.StringSetContains(set.Permissions.Ask, tool) != (shell != "never") {
					t.Errorf("shell %s: %s in %v", shell, tool, set.Permissions.Ask)
				}
			}
		}
	}
}

// Claude Code brings tools of its own that reach past a session: the user's
// browser, screen and editor, web pages, and messages to other sessions. In real
// sessions it did not ask before it used the browser or sent a message.
func TestClaudeOwnToolsStayInsideTheLimits(t *testing.T) {
	project := []string{"working_directory"}
	for _, tc := range []struct {
		name                 string
		run                  *space.ResolvedAgentRun
		noMessages, noWebOut bool
	}{
		{"no limits", claudeLimitsRun(project, "allow", "never"), false, false},
		{"the user confirms what leaves the project", claudeLimitsRun(project, "allow", "on_boundary"), false, false},
		{"no network", claudeLimitsRun(project, "deny", "never"), true, true},
		{"cannot write", claudeLimitsRun([]string{}, "allow", "never"), true, false},
		{"the user confirms every command", claudeLimitsRun(project, "allow", "always"), true, false},
		{"cannot read", func() *space.ResolvedAgentRun {
			run := claudeLimitsRun(project, "allow", "never")
			run.Permissions.Filesystem.Read = &[]string{}
			return run
		}(), true, false},
	} {
		for _, server := range []string{"", "claude-artifacts"} {
			if server != "" {
				tc.run.MCPServers = map[string]space.ResolvedMCP{server: {Transport: "stdio", Command: "python3", Tools: []space.ResolvedTool{{Name: "own"}}}}
			}
			var set claude.ProjectedSettings
			if err := json.Unmarshal([]byte(fileBody(mustPlans(t, adapter.HostClaudeCode, tc.run).Plans.Projection.Files, claude.SettingsRel)), &set); err != nil {
				t.Fatal(err)
			}
			for tool, want := range map[string]bool{
				"mcp__claude-in-chrome": true, "mcp__computer-use": true, "mcp__ide__executeCode": true,
				"SendMessage": tc.noMessages, "ListAgents": tc.noMessages, "mcp__claude-artifacts": tc.noWebOut && server == "",
			} {
				if adapter.StringSetContains(set.Permissions.Deny, tool) != want {
					t.Errorf("%s, own server %q: %s in %v, want %v", tc.name, server, tool, set.Permissions.Deny, want)
				}
			}
		}
	}
}

func TestClaudeReconcileNoticesMissingLimits(t *testing.T) {
	reg := committed.New(foundLook(), func(string) (string, error) { return "2.1.357-test", nil })
	for _, write := range [][]string{{"working_directory"}, {}} {
		run := claudeLimitsRun(write, "deny", "never")
		ev, err := adapter.EvaluatePipeline(reg, adapter.HostClaudeCode, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
		if err != nil {
			t.Fatal(err)
		}
		plans, err := ev.Project(run, adapter.ProjectionContext{})
		if err != nil {
			t.Fatal(err)
		}
		check := func(np adapter.NativeProjectionPlan) error {
			return claude.ReconcilePlans(run, ev.Intent, ev.Report, np, plans.Launch, adapter.ProjectionContext{})
		}
		if err := check(plans.Projection); err != nil {
			t.Fatalf("the generated plan must pass again: %v", err)
		}
		changes := map[string]func(map[string]any){
			"open network": func(doc map[string]any) {
				delete(doc["sandbox"].(map[string]any)["network"].(map[string]any), "deniedDomains")
			},
			"no sandbox network": func(doc map[string]any) { delete(doc["sandbox"].(map[string]any), "network") },
		}
		if len(write) > 0 {
			changes["no fence"] = func(doc map[string]any) {
				delete(doc["permissions"].(map[string]any), "blockWritesOutsideWorkingDirectories")
			}
			changes["own files open"] = func(doc map[string]any) {
				doc["permissions"].(map[string]any)["deny"] = []string{"WebFetch", "WebSearch"}
			}
		} else {
			changes["no worktree guard"] = func(doc map[string]any) { delete(doc["hooks"].(map[string]any), "WorktreeCreate") }
			changes["other worktree hook"] = func(doc map[string]any) {
				doc["hooks"].(map[string]any)["WorktreeCreate"] = []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "true"}}}}
			}
		}
		for name, change := range changes {
			if err := check(editJSON(t, plans.Projection, claude.SettingsRel, change)); !errors.Is(err, adapter.ErrSemanticMismatch) {
				t.Errorf("write %v, %s: want mismatch, got %v", write, name, err)
			}
		}
	}
}

func TestClaudeTurnsOffExactlyTheNamedPlugins(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := claudeLimitsRun([]string{"working_directory"}, "deny", "never")
	for _, off := range [][]string{nil, {"x@shop"}, {"x@shop", "y@skills-dir"}} {
		ev, err := adapter.EvaluatePipeline(reg, adapter.HostClaudeCode, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
		if err != nil {
			t.Fatal(err)
		}
		ev.TurnedOff = off
		pctx := adapter.ProjectionContext{TurnedOff: off}
		plans, err := ev.Project(run, adapter.ProjectionContext{})
		if err != nil {
			t.Fatal(err)
		}
		if !adapter.StringSetEqual(plans.Launch.TurnedOff, off) {
			t.Errorf("the last check before launch would not know %v: %v", off, plans.Launch.TurnedOff)
		}
		var set claude.ProjectedSettings
		if err := json.Unmarshal([]byte(fileBody(plans.Projection.Files, claude.SettingsRel)), &set); err != nil {
			t.Fatal(err)
		}
		if len(set.EnabledPlugins) != len(off) {
			t.Errorf("%v: %v", off, set.EnabledPlugins)
		}
		check := func(np adapter.NativeProjectionPlan) error {
			return claude.ReconcilePlans(run, ev.Intent, ev.Report, np, plans.Launch, pctx)
		}
		if err := check(plans.Projection); err != nil {
			t.Fatal(err)
		}
		for name, plugins := range map[string]map[string]any{
			"one missing": {"x@shop": false}, "one too many": {"x@shop": false, "y@skills-dir": false, "z@shop": false},
			"turned on": {"x@shop": false, "y@skills-dir": true}, "none": {},
		} {
			if len(plugins) == len(off) && name != "turned on" {
				continue
			}
			changed := editJSON(t, plans.Projection, claude.SettingsRel, func(doc map[string]any) { doc["enabledPlugins"] = plugins })
			if err := check(changed); !errors.Is(err, adapter.ErrSemanticMismatch) {
				t.Errorf("%v, %s: want mismatch, got %v", off, name, err)
			}
		}
	}
}
