package adapter_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/committed"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

var hookHosts = []string{adapter.HostClaudeCode, adapter.HostKiro, adapter.HostAntigravityCLI}

func hookEntry(command string, args []string, files ...string) decode.HookEntry {
	req := true
	return decode.HookEntry{Command: command, Args: &args, Files: &files, Required: &req}
}

func sharedHookRun() *space.ResolvedAgentRun {
	run := withNetworkAllow(sampleRun(false, false))
	run.Content["hooks/shared.py"] = []byte("#!/usr/bin/env python3\nprint('ok')\n")
	run.Content["hooks/other.py"] = []byte("print('other')\n")
	run.Hooks = &decode.Hooks{
		SessionStart: &[]decode.HookEntry{hookEntry("python3", []string{"hooks/shared.py", "start"}, "hooks/shared.py")},
		BeforeToolCall: &[]decode.HookEntry{
			hookEntry("python3", []string{"hooks/shared.py", "before"}, "hooks/shared.py"),
			hookEntry("python3", []string{"hooks/other.py"}, "hooks/other.py"),
		},
		AfterToolCall: &[]decode.HookEntry{hookEntry("python3", []string{"hooks/shared.py", "after"}, "hooks/shared.py")},
		AgentStop:     &[]decode.HookEntry{hookEntry("python3", []string{"hooks/shared.py", "stop"}, "hooks/shared.py")},
	}
	return run
}

func mustPlans(t *testing.T, host string, run *space.ResolvedAgentRun) adapter.Outcome {
	t.Helper()
	out, err := adapter.RunPipeline(committed.New(foundLook(), stubVersion), host, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Plans == nil {
		t.Fatalf("%s refused: %s", host, out.RefuseReason)
	}
	return out
}

func TestHooksShareOneScript(t *testing.T) {
	for _, host := range hookHosts {
		t.Run(host, func(t *testing.T) {
			run := sharedHookRun()
			out := mustPlans(t, host, run)
			count := 0
			for _, f := range out.Plans.Projection.Files {
				if f.RelPath == "hooks/shared.py" {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("shared script projected %d times", count)
			}
			if got := len(adapter.IncludedHookBindings(host, run, out.Report)); got != 5 {
				t.Fatalf("%d hooks kept, want 5", got)
			}
		})
	}
}

func TestCoalesceProjectionFiles(t *testing.T) {
	file := func(rel string, class adapter.DestinationClass, body string, exec bool) adapter.ProjectionFile {
		return adapter.ProjectionFile{RelPath: rel, Class: class, Content: []byte(body), Executable: exec}
	}
	base := file("hooks/a.py", adapter.DestProjection, "one", true)
	for name, tc := range map[string]struct {
		second adapter.ProjectionFile
		want   int
		ok     bool
	}{
		"same file":             {base, 1, true},
		"other spelling":        {file("./hooks//a.py", adapter.DestProjection, "one", true), 1, true},
		"same root, new class":  {file("hooks/a.py", adapter.DestWorkspace, "one", true), 1, true},
		"different root":        {file("hooks/a.py", adapter.DestHostPrivate, "two", false), 2, true},
		"different content":     {file("hooks/a.py", adapter.DestProjection, "two", true), 0, false},
		"different execute bit": {file("hooks/a.py", adapter.DestProjection, "one", false), 0, false},
	} {
		got, err := adapter.CoalesceProjectionFiles([]adapter.ProjectionFile{base, tc.second})
		if (err == nil) != tc.ok || len(got) != tc.want {
			t.Errorf("%s: %d files, err=%v", name, len(got), err)
		}
	}
}

// Every included hook must be found on its own. The hooks here all start
// python3 and the SOP repeats their command text, so loose matching would pass.
func TestDeliveryCheckVerifiesEachHook(t *testing.T) {
	for _, host := range hookHosts {
		run := sharedHookRun()
		run.Content[run.SOP] = append(run.Content[run.SOP], []byte("\npython3 hooks/shared.py before\npython3 hooks/other.py\n")...)
		out := mustPlans(t, host, run)
		rel := out.Plans.Projection.Layout.HooksRel
		for _, b := range adapter.IncludedHookBindings(host, run, out.Report) {
			for name, edit := range map[string]func(map[string]any){
				"removed": func(m map[string]any) { delete(m, "command") },
				"changed": func(m map[string]any) { m["command"] = "python3 elsewhere.py" },
				"retyped": func(m map[string]any) { m["type"] = "disabled" },
			} {
				files := editConfig(t, out.Plans.Projection.Files, rel, func(doc any) {
					if !editHook(doc, b.Command, edit) {
						t.Fatalf("%s: %s not found in %s", host, b.Ref, rel)
					}
				})
				plans := adapter.Plans{Projection: withFiles(out.Plans.Projection, files), Launch: out.Plans.Launch}
				if err := adapter.CheckProjectedDelivery(run, out.Report, plans); err == nil {
					t.Errorf("%s: %s %s but delivery check passed", host, b.Ref, name)
				}
			}
		}
	}
}

func TestDeliveryCheckVerifiesMCPConfig(t *testing.T) {
	req := true
	for _, host := range []string{adapter.HostClaudeCode, adapter.HostKiro} {
		run := withNetworkAllow(sampleRun(false, false))
		run.Content["mcp/server.py"] = []byte("print(1)\n")
		run.Content[run.SOP] = append(run.Content[run.SOP], []byte("\nUse lab with python3 mcp/server.py\n")...)
		run.MCPServers = map[string]space.ResolvedMCP{"lab": {
			Command: "python3", Args: []string{"mcp/server.py"}, Files: []string{"mcp/server.py"},
			Tools: []space.ResolvedTool{{Name: "allowed_ping", Required: &req}},
		}}
		out := mustPlans(t, host, run)
		layout := out.Plans.Projection.Layout
		for name, tc := range map[string]struct{ rel, old, new string }{
			"server renamed": {layout.MCPRel, `"lab": {`, `"other": {`},
			"args changed":   {layout.MCPRel, `mcp/server.py"`, `mcp/else.py"`},
			"tool list":      {map[bool]string{true: layout.HooksRel, false: layout.MCPRel}[host == adapter.HostClaudeCode], "allowed_ping", "blocked_pong"},
		} {
			files := append([]adapter.ProjectionFile(nil), out.Plans.Projection.Files...)
			changed := false
			for i, f := range files {
				if f.RelPath == tc.rel {
					body := strings.ReplaceAll(string(f.Content), tc.old, tc.new)
					changed = body != string(f.Content)
					files[i].Content = []byte(body)
				}
			}
			if !changed {
				t.Fatalf("%s %s: nothing edited", host, name)
			}
			plans := adapter.Plans{Projection: withFiles(out.Plans.Projection, files), Launch: out.Plans.Launch}
			if err := adapter.CheckProjectedDelivery(run, out.Report, plans); err == nil {
				t.Errorf("%s: %s but delivery check passed", host, name)
			}
		}
	}
}

// Exit 2 from a before_tool_call hook must reach Antigravity CLI as deny JSON.
func TestAntigravityBeforeToolBridge(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "it's a hook.sh")
	body := "#!/bin/sh\ncat >/dev/null\nprintf '%s' \"$2\"\nexit \"$1\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		code, out, want string
		exit            int
	}{
		{"0", "", "", 0},
		{"0", `{"decision":"deny","reason":"mine"}`, `{"decision":"deny","reason":"mine"}`, 0},
		{"2", "ignored", "deny", 0},
		{"3", "broken", "broken", 3},
	} {
		run := withNetworkAllow(sampleRun(false, false))
		run.Hooks = &decode.Hooks{BeforeToolCall: &[]decode.HookEntry{{Command: script, Args: &[]string{tc.code, tc.out}}}}
		b := adapter.IncludedHookBindings(adapter.HostAntigravityCLI, run, compatibility.Report{})
		cmd := exec.Command("/bin/sh", "-c", b[0].Command)
		cmd.Stdin = strings.NewReader("{}")
		out, _ := cmd.Output()
		got := string(out)
		if tc.want == "deny" {
			var doc map[string]string
			if err := json.Unmarshal(out, &doc); err != nil {
				t.Fatalf("exit 2 output %q: %v", out, err)
			}
			got = doc["decision"]
		}
		if got != tc.want || cmd.ProcessState.ExitCode() != tc.exit {
			t.Errorf("hook exit %s: got %q exit %d", tc.code, out, cmd.ProcessState.ExitCode())
		}
	}
}

func editConfig(t *testing.T, files []adapter.ProjectionFile, rel string, edit func(any)) []adapter.ProjectionFile {
	t.Helper()
	out := append([]adapter.ProjectionFile(nil), files...)
	for i, f := range out {
		if f.RelPath != rel {
			continue
		}
		var doc any
		if err := json.Unmarshal(f.Content, &doc); err != nil {
			t.Fatal(err)
		}
		edit(doc)
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		out[i].Content = raw
		return out
	}
	t.Fatalf("missing %s", rel)
	return nil
}

func editHook(node any, command string, edit func(map[string]any)) bool {
	switch v := node.(type) {
	case map[string]any:
		if v["command"] == command {
			edit(v)
			return true
		}
		for _, child := range v {
			if editHook(child, command, edit) {
				return true
			}
		}
	case []any:
		for _, child := range v {
			if editHook(child, command, edit) {
				return true
			}
		}
	}
	return false
}

func TestSkillDocumentNamesAttachmentsByAbsolutePath(t *testing.T) {
	run := registerOfficial(t, "ops-desk", "runbook-writer")
	for _, host := range append([]string{adapter.HostCodex}, hookHosts...) {
		out := mustPlans(t, host, run)
		dir := out.Plans.Projection.Layout.SkillsDir + "/policy-summary"
		root := map[string]string{
			adapter.HostCodex: adapter.PrivateToken, adapter.HostKiro: adapter.PrivateToken + "/kiro-home",
		}[host]
		if root == "" {
			root = adapter.WorkspaceToken
		}
		body := fileBody(out.Plans.Projection.Files, dir+"/SKILL.md")
		if want := "- " + root + "/" + dir + "/contexts/security-baseline.md\n"; !strings.Contains(body, want) {
			t.Errorf("%s: want %q in:\n%s", host, want, body)
		}
	}
}

// Kiro refuses the whole session when the setup text tells it to deny its own
// identity, so that wording must not come back.
func TestSessionTextDoesNotOverrideHostIdentity(t *testing.T) {
	got := string(adapter.WrapNamedAgentSOP(sampleRun(false, false), []byte("SOP body\n")))
	if strings.Contains(got, "Do not identify") || !strings.Contains(got, "SOP body") {
		t.Fatalf("%s", got)
	}
}

// Files the model must open need a path in the text the Host loads.
func TestDeliveryCheckNeedsPathHints(t *testing.T) {
	run := registerOfficial(t, "dev-studio", "release-notes")
	for _, host := range append([]string{adapter.HostCodex}, hookHosts...) {
		out := mustPlans(t, host, run)
		rel := out.Plans.Projection.Layout.HintsRel
		for _, path := range []string{"contexts/eng-handbook.md", "schemas/release-notes.schema.json"} {
			files := append([]adapter.ProjectionFile(nil), out.Plans.Projection.Files...)
			for i, f := range files {
				if f.RelPath == rel {
					files[i].Content = []byte(strings.ReplaceAll(string(f.Content), adapter.WorkspaceToken+"/"+path, "elsewhere"))
				}
			}
			plans := adapter.Plans{Projection: withFiles(out.Plans.Projection, files), Launch: out.Plans.Launch}
			if err := adapter.CheckProjectedDelivery(run, out.Report, plans); err == nil {
				t.Errorf("%s: missing hint for %s passed", host, path)
			}
		}
	}
}

func TestClaudeSettingsDenyShellWritesForReadOnlyAgent(t *testing.T) {
	for _, writable := range []bool{false, true} {
		run := withNetworkAllow(sampleRun(false, false))
		dirs := []string{}
		if writable {
			dirs = append(dirs, "working_directory")
		}
		run.Permissions = &decode.Permissions{Filesystem: &decode.FilesystemPermissions{Write: &dirs}}
		out := mustPlans(t, adapter.HostClaudeCode, run)
		var doc struct {
			Sandbox struct {
				Filesystem struct {
					DenyWrite []string `json:"denyWrite"`
				} `json:"filesystem"`
			} `json:"sandbox"`
		}
		raw := fileBody(out.Plans.Projection.Files, out.Plans.Projection.Layout.HooksRel)
		if err := json.Unmarshal([]byte(raw), &doc); err != nil {
			t.Fatal(err)
		}
		deny := doc.Sandbox.Filesystem.DenyWrite
		if !adapter.StringSetContains(deny, adapter.WorkspaceToken) || adapter.StringSetContains(deny, adapter.WorkingDirToken) == writable {
			t.Errorf("writable=%v denyWrite=%v", writable, deny)
		}
	}
}

func TestKiroKeepsAgentFilesUnderSkillsFolderInWorkspace(t *testing.T) {
	run := withNetworkAllow(sampleRun(false, false))
	run.Content["skills/guard.py"] = []byte("print()\n")
	run.Hooks = &decode.Hooks{BeforeToolCall: &[]decode.HookEntry{{
		Command: "python3", Args: &[]string{"skills/guard.py"}, Files: &[]string{"skills/guard.py"},
	}}}
	for _, f := range mustPlans(t, adapter.HostKiro, run).Plans.Projection.Files {
		if f.RelPath == "skills/guard.py" && f.Class == adapter.DestNativeHome {
			t.Fatal("hook script moved away from the path the hook command uses")
		}
	}
}

func TestDeliveryCheckReadsWhatTheHostLoads(t *testing.T) {
	for _, host := range []string{adapter.HostClaudeCode, adapter.HostCodex, adapter.HostKiro, adapter.HostAntigravityCLI} {
		run := withNetworkAllow(sampleRun(false, false))
		run.Content["sops/a.sop.md"] = []byte("SOP-BODY-7f3a\n")
		run.Content["skills/s.skill.md"] = []byte("SKILL-BODY-91bc\n")
		out := mustPlans(t, host, run)
		for _, body := range []string{"SOP-BODY-7f3a", "SKILL-BODY-91bc"} {
			plans := *out.Plans
			plans.Projection.Files = append([]adapter.ProjectionFile(nil), plans.Projection.Files...)
			for i, f := range plans.Projection.Files {
				unread := f.RelPath == "CLAUDE.md" || strings.HasSuffix(f.RelPath, "AGENTS.md")
				if !unread {
					plans.Projection.Files[i].Content = []byte(strings.ReplaceAll(string(f.Content), body, "gone"))
				}
			}
			if err := adapter.CheckProjectedDelivery(run, out.Report, plans); err == nil {
				t.Errorf("%s: %s is missing from the loaded file but was accepted", host, body)
			}
		}
	}
}

func TestRequiredReservedEnvironmentIsRefusedBeforeLaunch(t *testing.T) {
	for _, required := range []bool{true, false} {
		run := withNetworkAllow(sampleRun(false, false))
		run.Environment = []decode.EnvironmentBinding{{Required: &required, ValueFrom: decode.ValueFrom{Environment: "JAVA_TOOL_OPTIONS"}}}
		out, err := adapter.RunPipeline(committed.New(foundLook(), stubVersion), adapter.HostClaudeCode, run, adapter.ProjectionContext{}, "0.0.0-test", adapter.RunPolicy{})
		if err != nil {
			t.Fatal(err)
		}
		if refused := out.Report.Decision == "refused"; refused != required || refused != strings.Contains(out.RefuseReason, "JAVA_TOOL_OPTIONS") {
			t.Errorf("required=%v: %s %q", required, out.Report.Decision, out.RefuseReason)
		}
	}
}

// A session that sees the run folder next to the project once wrote its result
// there, and the result was deleted with the session.
func TestSessionsKnowWhichFolderIsTheProject(t *testing.T) {
	for host, card := range map[string]string{
		adapter.HostClaudeCode:     ".claude/agents/a2h-example-agent.md",
		adapter.HostAntigravityCLI: ".agents/agents/a2h-example-agent.md",
	} {
		run := withNetworkAllow(sampleRun(false, false))
		files := mustPlans(t, host, run).Plans.Projection.Files
		if body := fileBody(files, card); !strings.Contains(body, "The project folder is "+adapter.WorkingDirToken) {
			t.Errorf("%s: %s does not name the project folder: %q", host, card, body)
		}
		if host == adapter.HostAntigravityCLI {
			var settings string
			for _, f := range files {
				if f.Class == adapter.DestHostPrivate {
					settings += string(f.Content)
				}
			}
			if !strings.Contains(settings, "write_file("+adapter.WorkspaceToken+")") {
				t.Errorf("run folder stays writable for file tools: %s", settings)
			}
		}
	}
}
