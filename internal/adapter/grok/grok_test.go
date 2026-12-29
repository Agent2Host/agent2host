package grok

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

func registry(t *testing.T) *adapter.Registry {
	t.Helper()
	h := New(func(name string) (string, error) { return "/opt/" + name, nil },
		func(string) (string, error) { return "2.0.25-test", nil })
	reg, err := adapter.NewRegistry(h)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func fixture() *space.ResolvedAgentRun {
	return &space.ResolvedAgentRun{
		SystemID: "example", AgentID: "reader", Name: "Grok Reader", SOP: "reader.md",
		Skills: []space.ResolvedSkill{{
			ID: "notes", Required: true, Description: "Read $A2H_HOME notes", Document: "notes.md",
			Assets: []string{"assets/note.txt"},
		}},
		Contexts: []space.ResolvedContext{{Path: "context/guide.md"}},
		Content: map[string][]byte{
			"reader.md":        []byte("# Read\r\n$A2H_WORKSPACE $A2H_HOME $A2H_PRIVATE\r\n"),
			"notes.md":         []byte("---\nname: stale\n---\nHello $A2H_WORKDIR\n"),
			"assets/note.txt":  []byte("attachment"),
			"context/guide.md": []byte("guide"),
		},
	}
}

func project(t *testing.T, run *space.ResolvedAgentRun) (adapter.Evaluation, adapter.Plans) {
	t.Helper()
	ev, err := adapter.EvaluatePipeline(registry(t), adapter.HostGrok, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
	if err != nil || ev.Report.Decision == "refused" {
		t.Fatalf("cannot evaluate: %v %+v", err, ev.Report)
	}
	plans, err := ev.Project(run, adapter.ProjectionContext{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ev.CheckPlans(plans, adapter.ProjectionContext{}); err != nil {
		t.Fatal(err)
	}
	return ev, plans
}

func file(t *testing.T, plans adapter.Plans, rel string) []byte {
	t.Helper()
	data, ok := adapter.ProjectionContent(plans.Projection, rel)
	if !ok {
		t.Fatalf("missing %s", rel)
	}
	return data
}

func table(t *testing.T, doc map[string]any, keys ...string) map[string]any {
	t.Helper()
	for _, key := range keys {
		var ok bool
		if doc, ok = adapter.TOMLTable(doc, key); !ok {
			t.Fatalf("missing table %s", key)
		}
	}
	return doc
}

func policy(t *testing.T, plans adapter.Plans) map[string]any {
	t.Helper()
	doc, err := adapter.ParseTOMLMap(file(t, plans, RequirementsRel))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestSession(t *testing.T) {
	run := fixture()
	ev, plans := project(t, run)
	desc := ev.Adapter.HostState().DescribeAuth()
	if err := adapter.ValidateAuthDescription(desc); err != nil || desc.Topology != adapter.AuthTopologyExternal || len(desc.Materials) != 0 {
		t.Fatalf("external login expected: %+v %v", desc, err)
	}
	lp := plans.Launch
	if ev.Report.Activation.Mode != "primary_mapped" || lp.AgentSelect != "grok:rules" || lp.Executable != "/opt/grok" ||
		lp.Env["HOME"] != adapter.PrivateToken+"/"+adapter.GrokUserHomeRel ||
		lp.Env["GROK_HOME"] != adapter.WorkspaceToken+"/"+adapter.GrokHomeRel ||
		lp.Env["GROK_AUTH_PATH"] != adapter.UserHomeToken+"/.grok/auth.json" {
		t.Fatalf("wrong session: %+v", lp)
	}
	for _, forbidden := range []string{"--agent", "--system-prompt-file", "--trust", "--always-approve", "-p"} {
		if adapter.LaunchArgPresent(lp.Args, forbidden) {
			t.Fatalf("unexpected argument %s", forbidden)
		}
	}
	instructions := file(t, plans, InstructionsRel)
	if !bytes.Contains(instructions, run.Content[run.SOP]) ||
		!bytes.Contains(instructions, []byte(adapter.WorkspaceToken+"/context/guide.md")) ||
		!bytes.Contains(instructions, []byte(adapter.WorkspaceToken+"/"+SkillsDirRel+"/notes/SKILL.md")) {
		t.Fatalf("instructions missing session files: %s", instructions)
	}
	skill := file(t, plans, SkillsDirRel+"/notes/SKILL.md")
	if !bytes.HasPrefix(skill, []byte("---\nname: notes\n")) || bytes.Contains(skill, []byte("stale")) ||
		!bytes.Contains(skill, []byte("Hello $A2H_WORKDIR")) || !bytes.Contains(skill, []byte("/notes/assets/note.txt")) {
		t.Fatalf("bad Skill projection: %s", skill)
	}
	doc := policy(t, plans)
	if doc["allow_managed_mcp_servers_only"] != true || doc["enable_all_project_mcp_servers"] != false ||
		doc["allowed_mcp_servers"] == nil || len(doc["allowed_mcp_servers"].([]any)) != 0 ||
		table(t, doc, "ui")["disable_bypass_permissions_mode"] != true ||
		table(t, doc, "features")["cursor_project_policy"] != false ||
		table(t, doc, "workflows")["enabled"] != false || table(t, doc, "session")["load_envrc"] != false {
		t.Fatalf("missing isolation controls: %v", doc)
	}
}

func TestProjectPermissionMatrix(t *testing.T) {
	for _, mode := range []string{"read_only", "workspace_write"} {
		for _, writable := range []bool{false, true} {
			for _, net := range []string{"deny", "allow"} {
				t.Run(fmt.Sprintf("%s/write-%t/network-%s", mode, writable, net), func(t *testing.T) {
					run := fixture()
					write := []string{}
					if writable {
						write = append(write, "working_directory")
					}
					required := true
					run.Sandbox = &decode.Sandbox{Required: &required, Mode: &mode}
					run.Permissions = &decode.Permissions{
						Filesystem: &decode.FilesystemPermissions{Write: &write},
						Network:    &decode.NetworkPermissions{Default: &net},
					}
					ev, plans := project(t, run)
					doc := policy(t, plans)
					profile := table(t, doc, "sandbox", "profiles", "a2h")
					allowed := mode == "workspace_write" && writable
					role := string(file(t, plans, InstructionsRel))
					if strings.Contains(role, "Create and change files there.") != allowed ||
						strings.Contains(role, adapter.WorkingDirToken+" is read-only.") == allowed {
						t.Fatalf("role conflicts with write policy: %s", role)
					}
					if profile["workspace_write"] != allowed || (profile["extends"] == "workspace") != allowed || profile["restrict_network"] != (net == "deny") {
						t.Fatalf("wrong profile: %v", profile)
					}
					if ev.Report.Security.Sandbox.Enforcement != "host_enforced" {
						t.Fatal("required sandbox should be present")
					}
					removed, _ := adapter.LaunchArgValue(plans.Launch.Args, "--disallowed-tools")
					off := strings.Split(removed, ",")
					if slices.Contains(off, "write") == allowed || slices.Contains(off, "StrReplace") == allowed ||
						slices.Contains(off, "XSearch") != (net == "deny") || !slices.Contains(off, "Execute") {
						t.Fatalf("unexpected tool restrictions: %s", removed)
					}
					if net == "allow" && SessionNetwork(run) != adapter.EffectSilent {
						t.Fatal("allowed web search can run without prompting")
					}
					if net == "deny" && (ev.Report.Decision != "allowed_with_warnings" || PermissionsCeiling(run) != adapter.CeilingUnverified) {
						t.Fatal("proxy restrictions cannot prove strict network isolation")
					}
				})
			}
		}
	}
}

func TestShellApproval(t *testing.T) {
	always := "always"
	run := fixture()
	run.Approvals = &decode.Approvals{ShellExecute: &always}
	ev, plans := project(t, run)
	cfg := policy(t, plans)
	mode, _ := adapter.LaunchArgValue(plans.Launch.Args, "--permission-mode")
	if !plans.Launch.AskEveryCommand || plans.Launch.Env["GROK_REMEMBER_TOOL_APPROVALS"] != "0" ||
		mode != "default" || table(t, cfg, "sandbox")["auto_allow_bash"] != false ||
		table(t, cfg, "features")["ask_local_reads"] != false || table(t, cfg, "ui")["remember_tool_approvals"] != false ||
		table(t, cfg, "ui")["disable_bypass_permissions_mode"] != true ||
		!slices.Equal(table(t, cfg, "permission")["ask"].([]any), []any{"Bash"}) {
		t.Fatalf("incomplete per-command approval controls: %+v", cfg)
	}
	for _, tc := range []struct{ version, want string }{
		{"grok 2.0.25 (d45bc0d81417, public 1.0.116) [unified]", "equal"},
		{"grok 2.0.25 (d45bc0d81417, public 1.0.116)", "weaker"},
		{"grok 2.0.26 (d45bc0d81417, public 1.0.116) [unified]", "weaker"},
		{"unknown", "weaker"},
	} {
		p := ev.Probe
		p.HostVersion = tc.version
		a, _, err := ev.Adapter.Assess(run, p)
		if err != nil || a.Security.Approvals.GateVsDeclared != tc.want {
			t.Fatalf("version %q should report %q: %+v, %v", tc.version, tc.want, a.Security.Approvals, err)
		}
	}
}

func TestMandatoryLimits(t *testing.T) {
	required := "required"
	for _, tc := range []struct {
		name   string
		change func(*space.ResolvedAgentRun)
		strict bool
	}{
		{"no-read", func(r *space.ResolvedAgentRun) {
			r.Permissions = &decode.Permissions{Filesystem: &decode.FilesystemPermissions{Read: &[]string{}}}
		}, false},
		{"schema", func(r *space.ResolvedAgentRun) {
			r.Output = &decode.Output{Schema: "schema.json", Enforcement: &required}
		}, false},
		{"strict-read", func(*space.ResolvedAgentRun) {}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := fixture()
			tc.change(run)
			ev, err := adapter.EvaluatePipeline(registry(t), adapter.HostGrok, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{RequireStrictRead: tc.strict})
			if err != nil || ev.Report.Decision != "refused" {
				t.Fatalf("expected refusal, got %s, %v", ev.Report.Decision, err)
			}
		})
	}
}

func withTools() *space.ResolvedAgentRun {
	run := fixture()
	secret := func(name string) []decode.EnvironmentBinding {
		return []decode.EnvironmentBinding{{ValueFrom: decode.ValueFrom{Environment: name}}}
	}
	run.MCPServers = map[string]space.ResolvedMCP{
		"notes": {Command: "python3", Args: []string{"-u", "./mcp/data.py", "a'b\"c"}, Files: []string{"mcp/data.py"},
			Environment: secret("DATA_TOKEN"), Tools: []space.ResolvedTool{{Name: "read_note"}, {Name: "find"}}},
		"jobs": {Command: "./job", Files: []string{"job"}, Tools: []space.ResolvedTool{{Name: "status"}}},
	}
	entries := []decode.HookEntry{{Command: "python3", Args: &[]string{"./hooks/log.py"}, Files: &[]string{"hooks/log.py"}}}
	bindings := secret("HOOK_TOKEN")
	entries[0].Environment = &bindings
	run.Hooks = &decode.Hooks{SessionStart: &entries, BeforeToolCall: &entries, AfterToolCall: &entries, AgentStop: &entries}
	for _, name := range []string{"job", "mcp/data.py", "hooks/log.py"} {
		run.Content[name] = []byte("# executable\n")
	}
	return run
}

func TestToolsAndHooks(t *testing.T) {
	run := withTools()
	t.Setenv("DATA_TOKEN", "test-marker-not-for-the-plan")
	ev, plans := project(t, run)
	doc := policy(t, plans)
	if len(doc["allowed_mcp_servers"].([]any)) != 2 || len(table(t, doc, "mcp_servers")) != 2 {
		t.Fatalf("expected only the two declared servers: %+v", doc)
	}
	server := table(t, doc, "mcp_servers", "notes")
	if table(t, server, "env")["DATA_TOKEN"] != adapter.HostEnvInterpolation("DATA_TOKEN") {
		t.Fatal("MCP environment must use Grok interpolation")
	}
	if len(plans.Launch.Secrets) != 5 {
		t.Fatalf("consumer-scoped bindings missing: %+v", plans.Launch.Secrets)
	}
	for _, ref := range plans.Launch.Secrets {
		if !ref.DeliverProcessEnv {
			t.Fatalf("missing process binding: %+v", ref)
		}
	}
	for _, fact := range ev.Report.Security.SecretIsolation.Items {
		if fact.Enforcement != "unknown" {
			t.Fatalf("cannot prove per-consumer isolation: %+v", fact)
		}
	}
	raw, _ := json.Marshal(plans)
	if bytes.Contains(raw, []byte("test-marker-not-for-the-plan")) {
		t.Fatal("resolved secret in plan")
	}
	hooks := file(t, plans, HooksRel)
	for _, want := range []string{"SessionStart", "PreToolUse", "PostToolUse", "Stop", "^mcp__(?!(?:jobs__status|notes__read_note|notes__find)$).*", `"failClosed":true`} {
		if !bytes.Contains(hooks, []byte(want)) {
			t.Fatalf("missing %s: %s", want, hooks)
		}
	}
}

func TestRejectsUnsafeProjection(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*space.ResolvedAgentRun)
	}{
		{"native-file", func(r *space.ResolvedAgentRun) { r.Content[".A2H-GROK/permissions.toml"] = []byte("unsafe") }},
		{"reserved-env", func(r *space.ResolvedAgentRun) {
			r.Environment = []decode.EnvironmentBinding{{ValueFrom: decode.ValueFrom{Environment: "GROK_CONFIG"}}}
		}},
		{"argument-interpolation", func(r *space.ResolvedAgentRun) {
			r.MCPServers["notes"].Args[2] = adapter.HostEnvInterpolation("OTHER_TOKEN")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := withTools()
			tc.change(run)
			ev, err := adapter.EvaluatePipeline(registry(t), adapter.HostGrok, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ev.Project(run, adapter.ProjectionContext{}); !errors.Is(err, adapter.ErrDeliveryIncomplete) {
				t.Fatalf("expected projection error, got %v", err)
			}
		})
	}
}

func TestReconcileRejectsControlDrift(t *testing.T) {
	for _, what := range []string{HooksRel, ConfigRel, RequirementsRel, InstructionsRel, "literal", "args", "selector", "home", "env-binding"} {
		t.Run(what, func(t *testing.T) {
			run := withTools()
			ev, plans := project(t, run)
			switch what {
			case "args":
				plans.Launch.Args = append(plans.Launch.Args, "--always-approve")
			case "literal":
				for i := range plans.Projection.Files {
					if f := &plans.Projection.Files[i]; f.RelPath == InstructionsRel {
						f.Verbatim = nil
					}
				}
			case "selector":
				plans.Launch.AgentSelect = "grok:--agent"
			case "home":
				plans.Launch.Env["GROK_HOME"] = "/home/user/.grok"
			case "env-binding":
				plans.Launch.Secrets[0].DeliverProcessEnv = false
			default:
				for i := range plans.Projection.Files {
					f := &plans.Projection.Files[i]
					if f.RelPath == what {
						f.Content = []byte("modified")
					}
				}
			}
			err := ReconcilePlans(run, ev.Intent, ev.Report, plans.Projection, plans.Launch, adapter.ProjectionContext{})
			if !errors.Is(err, adapter.ErrSemanticMismatch) {
				t.Fatalf("changed plan accepted: %v", err)
			}
		})
	}
}
