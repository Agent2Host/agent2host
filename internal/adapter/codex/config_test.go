package codex

import (
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

func testRun() *space.ResolvedAgentRun {
	sr := false
	return &space.ResolvedAgentRun{
		SystemID: "example-system",
		AgentID:  "example-agent",
		SOP:      "sops/a.sop.md",
		Content:  map[string][]byte{"sops/a.sop.md": []byte("# sop\n")},
		Sandbox:  &decode.Sandbox{Required: &sr},
	}
}

func TestCheckCodexProjectedConfigRejectsLegacySandbox(t *testing.T) {
	body := []byte(`
default_permissions = "a2h"
approval_policy = "on-request"
sandbox_mode = "workspace-write"

[permissions.a2h]
extends = ":read-only"

[permissions.a2h.filesystem]
":root" = "deny"
":workspace_roots" = "write"

[permissions.a2h.network]
enabled = false
`)
	err := checkCodexProjectedConfig(testRun(), body, adapter.ProjectionContext{})
	if err == nil || !strings.Contains(err.Error(), "sandbox_mode") {
		t.Fatalf("want sandbox_mode reject, got %v", err)
	}
}

func TestCheckCodexProjectedConfigAcceptsProfile(t *testing.T) {
	run := testRun()
	body, _ := codexConfigTOML(run, compatibility.Report{}, "# sop\n", "", adapter.ProjectionContext{})
	if err := checkCodexProjectedConfig(run, body, adapter.ProjectionContext{}); err != nil {
		t.Fatal(err)
	}
}

func TestGeneratedCodexOverridesKeepFilesystemPermissions(t *testing.T) {
	run := testRun()
	body, _ := codexConfigTOML(run, compatibility.Report{}, "# sop\n", "", adapter.ProjectionContext{})
	overrides, err := CodexConfigCLIOverrides(body)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(overrides, "\n")
	if strings.Contains(joined, `.filesystem."`) {
		t.Fatalf("generated -c args still use quoted dotted filesystem keys:\n%s", joined)
	}
	if !strings.Contains(joined, "permissions."+codexPermissionProfileName+".filesystem={") || !strings.Contains(joined, `":workspace_roots"="write"`) || !strings.Contains(joined, `/.ssh/**"="deny"`) {
		t.Fatalf("generated filesystem permissions missing from -c inline table:\n%s", joined)
	}
}

// ":minimal" next to a "deny" entry makes the system temporary folders writable
// on macOS, so a read-only Agent could write a project kept there.
func TestCodexProfileNeverCombinesMinimalWithDeny(t *testing.T) {
	read, write := []string{"working_directory"}, []string{}
	for _, readOnly := range []bool{false, true} {
		run := testRun()
		if readOnly {
			run.Permissions = &decode.Permissions{Filesystem: &decode.FilesystemPermissions{Read: &read, Write: &write}}
		}
		body, _ := codexConfigTOML(run, compatibility.Report{}, "# sop\n", "", adapter.ProjectionContext{})
		if !strings.Contains(string(body), `= "deny"`) || strings.Contains(string(body), ":minimal") {
			t.Fatalf("readOnly=%v: want a deny entry and no :minimal:\n%s", readOnly, body)
		}
	}
}

func TestCodexReadOnlyOmitsAddDir(t *testing.T) {
	read := []string{"working_directory"}
	write := []string{}
	cases := []struct {
		name string
		mut  func(*space.ResolvedAgentRun)
	}{
		{name: "write empty", mut: func(run *space.ResolvedAgentRun) {
			run.Permissions = &decode.Permissions{Filesystem: &decode.FilesystemPermissions{Read: &read, Write: &write}}
		}},
		{name: "sandbox read_only", mut: func(run *space.ResolvedAgentRun) {
			mode := "read_only"
			run.Sandbox = &decode.Sandbox{Mode: &mode}
		}},
		{name: "filesystem deny", mut: func(run *space.ResolvedAgentRun) {
			none := []string{}
			run.Permissions = &decode.Permissions{Filesystem: &decode.FilesystemPermissions{Read: &none, Write: &none}}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run := testRun()
			tc.mut(run)
			_, lp, err := projectCodex(run, compatibility.Report{}, nil, adapter.LaunchPlan{}, "", adapter.ProjectionContext{})
			if err != nil {
				t.Fatal(err)
			}
			if adapter.LaunchArgPresent(lp.Args, "--add-dir") {
				t.Fatalf("read-only launch must omit --add-dir: %v", lp.Args)
			}
			if err := checkCodexAddDir(run, lp.Args); err != nil {
				t.Fatal(err)
			}
			if err := checkCodexAddDir(run, append(append([]string{}, lp.Args...), "--add-dir", adapter.WorkingDirToken)); err == nil {
				t.Fatal("read-only launch with --add-dir must fail reconcile")
			}
		})
	}
}

func TestCodexWritableKeepsAddDir(t *testing.T) {
	run := testRun()
	_, lp, err := projectCodex(run, compatibility.Report{}, nil, adapter.LaunchPlan{}, "", adapter.ProjectionContext{})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := adapter.LaunchArgValue(lp.Args, "--add-dir")
	if !ok || got != adapter.WorkingDirToken {
		t.Fatalf("writable launch must keep --add-dir %s, got %v", adapter.WorkingDirToken, lp.Args)
	}
}

func TestCodexReadOnlyPackedFilesKeepOriginalPermissions(t *testing.T) {
	read := []string{"working_directory"}
	write := []string{}
	run := testRun()
	run.Permissions = &decode.Permissions{Filesystem: &decode.FilesystemPermissions{Read: &read, Write: &write}}
	run.MCPServers = map[string]space.ResolvedMCP{
		"repo-tools": {Command: "python3", Args: []string{"mcp/repo-tools.py"}, Files: []string{"mcp/repo-tools.py"}},
	}
	run.Content["mcp/repo-tools.py"] = []byte("print(1)\n")
	cfg, _ := codexConfigTOML(run, compatibility.Report{}, "# sop\n", "", adapter.ProjectionContext{})
	body := string(cfg)
	if strings.Contains(body, `"$A2H_WORKSPACE" =`) {
		t.Fatalf("read-only profile must not add a workspace filesystem grant:\n%s", body)
	}
	if !strings.Contains(body, `extends = ":read-only"`) || !strings.Contains(body, `":workspace_roots" = "read"`) {
		t.Fatalf("read-only profile must keep the original filesystem table:\n%s", body)
	}
	if strings.Contains(body, adapter.PrivateToken) || strings.Contains(body, `"write"`) {
		t.Fatalf("read-only profile must not open private paths or write:\n%s", body)
	}
	if err := checkCodexProjectedConfig(run, cfg, adapter.ProjectionContext{}); err != nil {
		t.Fatal(err)
	}
}

func TestCodexTurnsOffExactlyTheOtherSkills(t *testing.T) {
	run := testRun()
	for _, off := range [][]string{nil, {"/a/one/SKILL.md"}, {"/a/one/SKILL.md", `/b/with "quotes"/SKILL.md`}} {
		pctx := adapter.ProjectionContext{TurnedOff: off}
		body, _ := codexConfigTOML(run, compatibility.Report{}, "# sop\n", "", pctx)
		if err := checkCodexSessionScope(run, compatibility.Report{}, body, pctx); err != nil {
			t.Fatal(err)
		}
		overrides, err := CodexConfigCLIOverrides(body)
		if err != nil {
			t.Fatal(err)
		}
		var got string
		for _, arg := range overrides {
			if strings.HasPrefix(arg, "skills.") {
				got = arg
			}
		}
		want := ""
		if len(off) > 0 {
			want = `skills.config=[{enabled=false,path="/a/one/SKILL.md"}`
			if len(off) > 1 {
				want += `,{enabled=false,path="/b/with \"quotes\"/SKILL.md"}`
			}
			want += "]"
		}
		if got != want {
			t.Errorf("%v: launch argument %s, want %s", off, got, want)
		}
		for name, extra := range map[string]string{
			"one more":      "\n[[skills.config]]\npath = \"/c/SKILL.md\"\nenabled = false\n",
			"turned on":     "\n[[skills.config]]\npath = \"/a/one/SKILL.md\"\nenabled = true\n",
			"by its name":   "\n[[skills.config]]\nname = \"one\"\nenabled = false\n",
			"without a yes": "\n[[skills.config]]\npath = \"/a/one/SKILL.md\"\n",
		} {
			if err := checkCodexSessionScope(run, compatibility.Report{}, append(append([]byte{}, body...), extra...), pctx); err == nil {
				t.Errorf("%v, %s: want an error", off, name)
			}
		}
		if err := checkCodexSessionScope(run, compatibility.Report{}, body, adapter.ProjectionContext{TurnedOff: append([]string{"/new/SKILL.md"}, off...)}); err == nil {
			t.Errorf("%v: a missing entry must be an error", off)
		}
	}
}
