package adapter_test

import (
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/codex"
	"github.com/agent2host/agent2host/internal/adapter/committed"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

func TestSecretRefsSkipOmittedAndUnprojectedHooks(t *testing.T) {
	req := true
	opt := false
	run := sampleRun(false, false)
	run.Hooks = &decode.Hooks{
		BeforeToolCall: &[]decode.HookEntry{
			{
				Required: &req,
				Command:  "./hooks/before-tool.py",
				Environment: &[]decode.EnvironmentBinding{{
					Required:  &req,
					ValueFrom: decode.ValueFrom{Environment: "KEEP_HOOK_TOKEN"},
				}},
			},
			{
				Required: &opt,
				Command:  "./hooks/optional-tool.py",
				Environment: &[]decode.EnvironmentBinding{{
					Required:  &opt,
					ValueFrom: decode.ValueFrom{Environment: "OMIT_HOOK_TOKEN"},
				}},
			},
		},
	}
	report := compatibility.Report{}
	report.Capabilities.Hooks.Items = []compatibility.HookItem{
		{Ref: "/hooks/before_tool_call/0", Disposition: "include", Required: true},
		{Ref: "/hooks/before_tool_call/1", Disposition: "omit", Required: false},
	}
	refs := adapter.SecretRefs(run, report)
	names := map[string]bool{}
	for _, ref := range refs {
		names[ref.Name] = true
	}
	if !names["KEEP_HOOK_TOKEN"] {
		t.Fatalf("included hook secret missing: %+v", refs)
	}
	if names["OMIT_HOOK_TOKEN"] {
		t.Fatalf("omitted hook secret must not be required: %+v", refs)
	}

	codexRefs := adapter.SecretRefs(run, report)
	_ = codexRefs
	reg := committed.New(foundLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostCodex, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Report.Decision != "allowed_with_warnings" || out.Plans == nil {
		t.Fatalf("Codex hooks need manual trust, so they must start with a warning, got %s", out.Report.Decision)
	}
	for _, it := range out.Report.Capabilities.Hooks.Items {
		if it.Support != "approximate" || it.RequirementResult != "degraded" {
			t.Fatalf("Codex must report hooks as degraded: %+v", it)
		}
	}
}

func TestCodexReconcileRejectsSandboxFlagWithDefaultPermissions(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	run := sampleRun(false, false)
	out, err := adapter.RunPipeline(reg, adapter.HostCodex, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Plans == nil {
		t.Fatal("expected plans")
	}
	lp := out.Plans.Launch
	lp.Args = append([]string{"--sandbox", "workspace-write"}, lp.Args...)
	a := codex.New(foundLook(), stubVersion)
	probe, err := a.Probe()
	if err != nil {
		t.Fatal(err)
	}
	_, intent, err := a.Assess(run, probe)
	if err != nil {
		t.Fatal(err)
	}
	err = codex.ReconcilePlans(run, intent, out.Report, out.Plans.Projection, lp, adapter.ProjectionContext{})
	if err == nil {
		t.Fatal("mixing --sandbox with default_permissions must be rejected")
	}
}

func TestOptionalMCPToolsReportIsolation(t *testing.T) {
	opt := false
	run := sampleRun(false, false)
	run.MCPServers = map[string]space.ResolvedMCP{
		"example-mcp": {
			Command: "python3",
			Args:    []string{"mcp/example-mcp.py"},
			Files:   []string{"mcp/example-mcp.py"},
			Tools: []space.ResolvedTool{{
				Name: "search_policy", Required: &opt,
			}},
		},
	}
	run.Content["mcp/example-mcp.py"] = []byte("print(1)\n")
	reg := committed.New(foundLook(), stubVersion)
	for _, host := range []string{adapter.HostCodex, adapter.HostAntigravityCLI} {
		out, err := adapter.RunPipeline(reg, host, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
		if err != nil {
			t.Fatal(err)
		}
		if out.Report.Decision == "refused" {
			t.Fatalf("%s must start with optional MCP tools, got %s %+v", host, out.Report.Decision, out.Report.Security.MCPToolIsolation)
		}
		if len(out.Report.Security.MCPToolIsolation.Items) == 0 {
			t.Fatalf("%s missing mcp isolation row", host)
		}
	}
}

func TestCodexDeveloperInstructionsNameWorkspaceContexts(t *testing.T) {
	run := sampleRun(false, false)
	run.Contexts = []space.ResolvedContext{{Path: "contexts/handbook.md"}}
	run.Content["contexts/handbook.md"] = []byte("# handbook\n")
	reg := committed.New(foundLook(), stubVersion)
	out, err := adapter.RunPipeline(reg, adapter.HostCodex, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Plans == nil {
		t.Fatal("expected plans")
	}
	cfg := ""
	for _, f := range out.Plans.Projection.Files {
		if f.RelPath == codex.ConfigRel {
			cfg = string(f.Content)
		}
	}
	if !strings.Contains(cfg, adapter.WorkspaceToken+"/contexts/handbook.md") {
		t.Fatalf("Codex instructions must name workspace context paths:\n%s", cfg)
	}
}

func TestRunPipelineProbeOnce(t *testing.T) {
	var probes int
	reg := committed.New(foundLook(), func(string) (string, error) {
		probes++
		return "1.0.0-test", nil
	})
	run := sampleRun(false, false)
	if _, err := adapter.RunPipeline(reg, adapter.HostClaudeCode, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{}); err != nil {
		t.Fatal(err)
	}
	if probes != 1 {
		t.Fatalf("RunPipeline probed %d times, want 1", probes)
	}
}
