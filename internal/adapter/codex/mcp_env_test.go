package codex

import (
	"errors"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

func TestCodexMCPUsesEnvVarsNotSecretValues(t *testing.T) {
	req := true
	run := testRun()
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
	cfg, _ := codexConfigTOML(run, compatibility.Report{}, "# sop\n", "", adapter.ProjectionContext{})
	body := string(cfg)
	if strings.Contains(body, "[mcp_servers.example-mcp.env]") {
		t.Fatalf("must not write MCP secret values into config env tables:\n%s", body)
	}
	if strings.Contains(body, adapter.SecretPlaceholder("A2H_TEST_TOKEN")) {
		t.Fatalf("must not write secret placeholders into Codex config:\n%s", body)
	}
	if !strings.Contains(body, `env_vars = ["A2H_TEST_TOKEN"]`) {
		t.Fatalf("must pass env var names only:\n%s", body)
	}
	overrides, err := CodexConfigCLIOverrides(cfg)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(overrides, " ")
	if strings.Contains(joined, adapter.SecretPlaceholderPrefix) {
		t.Fatalf("-c argv must not contain secret placeholders: %v", overrides)
	}
	if !strings.Contains(joined, "env_vars") || !strings.Contains(joined, "A2H_TEST_TOKEN") {
		t.Fatalf("-c argv must carry env_vars names: %v", overrides)
	}
}

// Declared tools run without asking. That must never reach a server whose tool
// list is missing, because it would then cover undeclared tools too.
func TestCodexApprovesOnlyDeclaredTools(t *testing.T) {
	const approve = "default_tools_approval_mode = \"approve\"\n"
	const list = "enabled_tools = [\"ping\"]\n"
	run := testRun()
	run.MCPServers = map[string]space.ResolvedMCP{"lab": {Command: "python3", Tools: []space.ResolvedTool{{Name: "ping"}}}}
	cfg, _ := codexConfigTOML(run, compatibility.Report{}, "# sop\n", "", adapter.ProjectionContext{})
	body := string(cfg)
	if !strings.Contains(body, list+approve) {
		t.Fatalf("declared tools must be listed and allowed:\n%s", body)
	}
	check := func(body string) error {
		return checkCodexSessionScope(run, compatibility.Report{}, []byte(body), adapter.ProjectionContext{})
	}
	if err := check(body); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]string{
		"tool list removed": strings.Replace(body, list, "", 1),
		"approval removed":  strings.Replace(body, approve, "", 1),
		"approval changed":  strings.Replace(body, `"approve"`, `"prompt"`, 1),
	} {
		if err := check(bad); !errors.Is(err, adapter.ErrSemanticMismatch) {
			t.Errorf("%s: got %v", name, err)
		}
	}

	run.MCPServers = map[string]space.ResolvedMCP{"lab": {Command: "python3"}}
	cfg, _ = codexConfigTOML(run, compatibility.Report{}, "# sop\n", "", adapter.ProjectionContext{})
	if strings.Contains(string(cfg), "default_tools_approval_mode") {
		t.Fatalf("a server without a tool list must not be allowed:\n%s", cfg)
	}
}

func TestCodexConfigCLIOverridesFailClosed(t *testing.T) {
	if _, err := CodexConfigCLIOverrides([]byte("[[[")); err == nil {
		t.Fatal("invalid config must not produce empty launch overrides")
	}
}

func TestDropOmittedMCPEnvVars(t *testing.T) {
	args := []string{"--ask-for-approval", "on-request", "-c", `mcp_servers.db.env_vars=["KEEP","DROP"]`}
	got, err := DropOmittedMCPEnvVars(args, []string{"DROP"})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(got, " ")
	if strings.Contains(joined, "DROP") {
		t.Fatalf("omitted optional name must leave env_vars: %v", got)
	}
	if !strings.Contains(joined, "KEEP") {
		t.Fatalf("kept name missing: %v", got)
	}
}

func TestCodexRejectsValueBearingOverrides(t *testing.T) {
	if err := ValidateMCPArgs([]string{"-c", `mcp_servers.env.env_vars=["TOKEN"]`}); err != nil {
		t.Fatal(err)
	}
	for _, arg := range []string{"mcp_servers.db.env.TOKEN=1", "mcp_servers.db.env={TOKEN=1}", adapter.SecretPlaceholder("TOKEN")} {
		if err := ValidateMCPArgs([]string{"-c", arg}); err == nil {
			t.Fatalf("accepted unsafe override %s", arg)
		}
	}
}

func TestCodexOmitsCredentialsForSkippedServers(t *testing.T) {
	run := testRun()
	run.MCPServers = map[string]space.ResolvedMCP{}
	var report compatibility.Report
	for _, id := range []string{"included", "skipped"} {
		run.MCPServers[id] = space.ResolvedMCP{Environment: []decode.EnvironmentBinding{{ValueFrom: decode.ValueFrom{Environment: strings.ToUpper(id)}}}}
		item := compatibility.MCPItem{ServerID: id, Disposition: "omit"}
		if id == "included" {
			item.Disposition = "include"
		}
		report.Capabilities.MCP.Items = append(report.Capabilities.MCP.Items, item)
	}
	refs := codexSecretRefs(run, report)
	if len(refs) != 1 || refs[0].Name != "INCLUDED" || !refs[0].DeliverProcessEnv {
		t.Fatalf("unexpected secret routing: %+v", refs)
	}
}
