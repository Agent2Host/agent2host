package adapter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalLoadCheckClaudeSettings(t *testing.T) {
	plans := Plans{
		Projection: NativeProjectionPlan{
			HostID: HostClaudeCode,
			Files: []ProjectionFile{{
				RelPath: "host-config/settings.json",
				Content: []byte(`{"permissions":{"allow":["Read"]},"sandbox":{"enabled":true}}`),
			}, {
				Class:   DestProjection,
				RelPath: ".claude/agents/demo.md",
				Content: []byte("---\nname: demo\ndescription: demo\n---\n"),
			}},
		},
		Launch: LaunchPlan{Args: []string{"--agent", "demo", "--settings", "host-config/settings.json", "--strict-mcp-config", "--mcp-config", "x"}},
	}
	probe := ProbeResult{HostID: HostClaudeCode, Found: true, HostVersion: "1.0.0-test", Capabilities: assumedCapabilities(HostClaudeCode)}
	if err := LoadCheck(probe, plans); err != nil {
		t.Fatal(err)
	}
	plans.Launch.Args = plans.Launch.Args[:4]
	if err := LoadCheck(probe, plans); err == nil {
		t.Fatal("without --strict-mcp-config the project's and the user's tool servers would load")
	}
}

func TestLocalLoadCheckRejectsBrokenClaudeSettings(t *testing.T) {
	plans := Plans{
		Projection: NativeProjectionPlan{
			HostID: HostClaudeCode,
			Files: []ProjectionFile{{
				RelPath: "host-config/settings.json",
				Content: []byte(`{not json`),
			}},
		},
		Launch: LaunchPlan{Args: []string{"--agent", "demo", "--settings", "x"}},
	}
	probe := ProbeResult{HostID: HostClaudeCode, Found: true, HostVersion: "1.0.0-test", Capabilities: assumedCapabilities(HostClaudeCode)}
	if err := LoadCheck(probe, plans); err == nil {
		t.Fatal("broken settings must fail load-check")
	}
}

func TestLocalLoadCheckAntigravitySettings(t *testing.T) {
	plans := antigravityLoadCheckPlans()
	probe := ProbeResult{HostID: HostAntigravityCLI, Found: true, HostVersion: "1.0.0-test", Capabilities: assumedCapabilities(HostAntigravityCLI)}
	if err := LoadCheck(probe, plans); err != nil {
		t.Fatal(err)
	}
}

func TestLocalLoadCheckAntigravityAllowsSameNamedContextAndMCPFiles(t *testing.T) {
	plans := antigravityLoadCheckPlans()
	plans.Projection.Files = append(plans.Projection.Files,
		ProjectionFile{RelPath: "contexts/agent.md", Class: DestProjection, Content: []byte("# notes\n")},
		ProjectionFile{RelPath: "contexts/settings.json", Class: DestProjection, Content: []byte("{}\n")},
		ProjectionFile{RelPath: "mcp/agent.md", Class: DestProjection, Content: []byte("# mcp notes\n")},
		ProjectionFile{RelPath: "mcp/settings.json", Class: DestProjection, Content: []byte("{}\n")},
	)
	probe := ProbeResult{HostID: HostAntigravityCLI, Found: true, HostVersion: "1.0.0-test", Capabilities: assumedCapabilities(HostAntigravityCLI)}
	if err := LoadCheck(probe, plans); err != nil {
		t.Fatal(err)
	}
}

func TestLocalLoadCheckAntigravityRejectsBypasses(t *testing.T) {
	probe := ProbeResult{HostID: HostAntigravityCLI, Found: true, HostVersion: "1.0.0-test", Capabilities: assumedCapabilities(HostAntigravityCLI)}
	cases := []struct {
		name string
		mut  func(*Plans)
	}{
		{name: "missing allowNonWorkspaceAccess", mut: func(p *Plans) {
			p.Projection.Files[0].Content = []byte(`{"toolPermission":"request-review","enableTerminalSandbox":true,"agentMode":"accept-edits","permissions":{"deny":[],"ask":["command(*)"],"allow":[]}}`)
		}},
		{name: "second settings", mut: func(p *Plans) {
			p.Launch.Args = append(p.Launch.Args, "--settings", PrivateToken+"/host-config/settings.json")
		}},
		{name: "settings equals form", mut: func(p *Plans) {
			p.Launch.Args = []string{"--agent", AntigravitySessionAgent("demo"), "--settings=" + PrivateToken + "/host-config/settings.json", "--add-dir", WorkspaceToken, "--sandbox", "--mode", "accept-edits", "--no-server"}
		}},
		{name: "second add-dir", mut: func(p *Plans) {
			p.Launch.Args = append(p.Launch.Args, "--add-dir", PrivateToken+"/host-config")
		}},
		{name: "mode mismatch", mut: func(p *Plans) {
			for i, a := range p.Launch.Args {
				if a == "--mode" && i+1 < len(p.Launch.Args) {
					p.Launch.Args[i+1] = "plan"
				}
			}
		}},
		{name: "allowNonWorkspaceAccess null", mut: func(p *Plans) {
			p.Projection.Files[0].Content = []byte(`{"toolPermission":"request-review","enableTerminalSandbox":true,"allowNonWorkspaceAccess":null,"agentMode":"accept-edits","permissions":{"deny":[],"ask":["command(*)"],"allow":[]}}`)
		}},
		{name: "missing --no-server", mut: func(p *Plans) {
			args := make([]string, 0, len(p.Launch.Args))
			for _, a := range p.Launch.Args {
				if a != "--no-server" {
					args = append(args, a)
				}
			}
			p.Launch.Args = args
		}},
		{name: "log-file private extra", mut: func(p *Plans) {
			p.Launch.Args = append(p.Launch.Args, "--log-file", PrivateToken+"/extra")
		}},
		{name: "single-dash add-dir", mut: func(p *Plans) {
			p.Launch.Args = append(p.Launch.Args, "-add-dir", "/tmp")
		}},
		{name: "single-dash settings equals", mut: func(p *Plans) {
			p.Launch.Args = append(p.Launch.Args, "-settings=elsewhere")
		}},
		{name: "single-dash sandbox equals", mut: func(p *Plans) {
			p.Launch.Args = append(p.Launch.Args, "-sandbox=false")
		}},
		{name: "single-dash mode", mut: func(p *Plans) {
			p.Launch.Args = append(p.Launch.Args, "-mode", "auto")
		}},
		{name: "mode and agentMode auto", mut: func(p *Plans) {
			for i, a := range p.Launch.Args {
				if a == "--mode" && i+1 < len(p.Launch.Args) {
					p.Launch.Args[i+1] = "auto"
				}
			}
			p.Projection.Files[0].Content = []byte(`{"toolPermission":"request-review","enableTerminalSandbox":true,"allowNonWorkspaceAccess":false,"agentMode":"auto","permissions":{"deny":[],"ask":["command(*)"],"allow":[]}}`)
		}},
		{name: "settings class not private", mut: func(p *Plans) {
			p.Projection.Files[0].Class = DestProjection
		}},
		{name: "duplicate settings file", mut: func(p *Plans) {
			p.Projection.Files = append(p.Projection.Files, p.Projection.Files[0])
		}},
		{name: "duplicate role card", mut: func(p *Plans) {
			p.Projection.Files = append(p.Projection.Files, p.Projection.Files[1])
		}},
		{name: "role card under a name that others use", mut: func(p *Plans) {
			p.Projection.Files[1].RelPath = ".agents/agents/demo/agent.md"
		}},
		{name: "extra role card in one file", mut: func(p *Plans) {
			p.Projection.Files = append(p.Projection.Files, ProjectionFile{
				RelPath: ".agents/agents/other.md",
				Class:   DestProjection,
				Content: []byte(antigravityLoadCheckCard("other")),
			})
		}},
		{name: "extra role card", mut: func(p *Plans) {
			p.Projection.Files = append(p.Projection.Files, ProjectionFile{
				RelPath: ".agents/agents/other/agent.md",
				Class:   DestProjection,
				Content: []byte(antigravityLoadCheckCard("other")),
			})
		}},
		{name: "role card name mismatch", mut: func(p *Plans) {
			p.Projection.Files[1].Content = []byte(antigravityLoadCheckCard("other"))
		}},
		{name: "role name that a project could already have", mut: func(p *Plans) {
			p.Launch.Args[1] = "demo"
			p.Projection.Files[1].Content = []byte(strings.Replace(antigravityLoadCheckCard("demo"), AntigravitySessionAgent("demo"), "demo", 1))
		}},
		{name: "role card inherits tool servers", mut: func(p *Plans) {
			p.Projection.Files[1].Content = []byte(strings.Replace(antigravityLoadCheckCard("demo"), "inheritMcp: false", "inheritMcp: true", 1))
		}},
		{name: "role card without the inherit line", mut: func(p *Plans) {
			p.Projection.Files[1].Content = []byte(strings.Replace(antigravityLoadCheckCard("demo"), "inheritMcp: false\n", "", 1))
		}},
		{name: "web search although the network is off", mut: func(p *Plans) {
			p.Projection.Files[0].Content = []byte(strings.Replace(string(p.Projection.Files[0].Content), `"deny":[]`, `"deny":["read_url(*)"]`, 1))
		}},
		{name: "new subagents although the network is off", mut: func(p *Plans) {
			p.Projection.Files[0].Content = []byte(strings.Replace(string(p.Projection.Files[0].Content), `"deny":[]`, `"deny":["read_url(*)"]`, 1))
			p.Projection.Files[1].Content = []byte(strings.Replace(antigravityLoadCheckCard("demo"), "  - search_web\n", "", 1))
		}},
		{name: "picture tool although reading is off", mut: func(p *Plans) {
			p.Projection.Files[0].Content = []byte(strings.Replace(string(p.Projection.Files[0].Content), `"deny":[]`, `"deny":["read_file(*)"]`, 1))
			p.Projection.Files[1].Content = []byte(strings.Replace(antigravityLoadCheckCard("demo"), "  - define_subagent\n", "", 1))
		}},
		{name: "new subagents although reading is off", mut: func(p *Plans) {
			p.Projection.Files[0].Content = []byte(strings.Replace(string(p.Projection.Files[0].Content), `"deny":[]`, `"deny":["read_file(*)"]`, 1))
			p.Projection.Files[1].Content = []byte(strings.Replace(antigravityLoadCheckCard("demo"), "  - generate_image\n", "", 1))
		}},
		{name: "role card with half of the subagent tools", mut: func(p *Plans) {
			p.Projection.Files[1].Content = []byte(strings.Replace(antigravityLoadCheckCard("demo"), "  - send_message\n", "", 1))
		}},
		{name: "role card extra tool", mut: func(p *Plans) {
			p.Projection.Files[1].Content = []byte(strings.Replace(antigravityLoadCheckCard("demo"), "tools:\n", "tools:\n  - unknown_extra_tool\n", 1))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plans := antigravityLoadCheckPlans()
			tc.mut(&plans)
			if err := LoadCheck(probe, plans); err == nil {
				t.Fatal("weakened Antigravity projection must fail load-check")
			}
		})
	}
}

func antigravityLoadCheckPlans() Plans {
	return Plans{
		Projection: NativeProjectionPlan{
			HostID: HostAntigravityCLI,
			Files: []ProjectionFile{
				{
					RelPath: "host-config/settings.json",
					Class:   DestHostPrivate,
					Content: []byte(`{"toolPermission":"request-review","enableTerminalSandbox":true,"allowNonWorkspaceAccess":false,"agentMode":"accept-edits","permissions":{"deny":[],"ask":["command(*)"],"allow":[]}}`),
				},
				{
					RelPath: ".agents/agents/a2h-demo.md",
					Class:   DestProjection,
					Content: []byte(antigravityLoadCheckCard("demo")),
				},
			},
		},
		Launch: LaunchPlan{Args: []string{"--agent", AntigravitySessionAgent("demo"), "--settings", PrivateToken + "/host-config/settings.json", "--add-dir", WorkspaceToken, "--sandbox", "--mode", "accept-edits", "--no-server"}},
	}
}

func codexLoadCheckLaunch(args []string) LaunchPlan {
	return LaunchPlan{
		Args: args,
		Env: map[string]string{
			"HOME":       PrivateToken + "/codex-user-home",
			"CODEX_HOME": UserHomeToken + "/.codex",
		},
		WorkingDirClass: DestWorkingDir,
	}
}

func antigravityLoadCheckCard(agentID string) string {
	body := "---\nname: " + AntigravitySessionAgent(agentID) + "\ndescription: demo\ninheritMcp: false\ntools:\n"
	for _, tool := range append(antigravityLoadCheckTools(), "generate_image", "search_web", "invoke_subagent", "send_message", "manage_subagents", "define_subagent") {
		body += "  - " + tool + "\n"
	}
	return body + "---\n\n# demo\n"
}

func TestLocalLoadCheckCodexRejectsReadOnlyAddDir(t *testing.T) {
	raw := []byte("default_permissions = \"a2h\"\napproval_policy = \"on-request\"\n\n[permissions.a2h.filesystem]\n\":minimal\" = \"read\"\n\":workspace_roots\" = \"read\"\n")
	overrides, err := CodexConfigCLIOverrides(raw)
	if err != nil {
		t.Fatal(err)
	}
	plans := Plans{
		Projection: NativeProjectionPlan{
			HostID: HostCodex,
			Files: []ProjectionFile{
				{RelPath: "codex-home/config.toml", Class: DestHostPrivate, Content: raw},
				{RelPath: "mcp/repo-tools.py", Class: DestProjection, Content: []byte("print(1)\n")},
			},
		},
		Launch: codexLoadCheckLaunch(append([]string{"--ask-for-approval", "on-request"}, overrides...)),
	}
	probe := ProbeResult{HostID: HostCodex, Found: true, HostVersion: "1.0.0-test", Capabilities: assumedCapabilities(HostCodex)}
	if err := LoadCheck(probe, plans); err != nil {
		t.Fatal(err)
	}
	plans.Launch.Args = append([]string{"--ask-for-approval", "on-request", "--add-dir", WorkingDirToken}, overrides...)
	if err := LoadCheck(probe, plans); err == nil {
		t.Fatal("read-only Codex launch with --add-dir must fail load-check")
	}
}

func TestLocalLoadCheckCodexRejectsQuotedFilesystemKeys(t *testing.T) {
	raw := []byte("default_permissions = \"a2h\"\napproval_policy = \"on-request\"\n\n[permissions.a2h.filesystem]\n\":minimal\" = \"read\"\n\":workspace_roots\" = \"write\"\n")
	overrides, err := CodexConfigCLIOverrides(raw)
	if err != nil {
		t.Fatal(err)
	}
	plans := Plans{
		Projection: NativeProjectionPlan{
			HostID: HostCodex,
			Files:  []ProjectionFile{{RelPath: "codex-home/config.toml", Content: raw}},
		},
		Launch: codexLoadCheckLaunch(append([]string{"--ask-for-approval", "on-request", "--add-dir", WorkingDirToken}, overrides...)),
	}
	probe := ProbeResult{HostID: HostCodex, Found: true, HostVersion: "1.0.0-test", Capabilities: assumedCapabilities(HostCodex)}
	if err := LoadCheck(probe, plans); err != nil {
		t.Fatal(err)
	}
	plans.Launch.Args = []string{"--ask-for-approval", "on-request", "--add-dir", WorkingDirToken, "-c", `permissions.a2h.filesystem.":minimal"="read"`, "-c", `permissions.a2h.filesystem.":workspace_roots"="write"`}
	if err := LoadCheck(probe, plans); err == nil {
		t.Fatal("quoted dotted filesystem -c keys must fail load-check even when config.toml is valid")
	}
}

func TestLocalLoadCheckCodexRejectsOverrideBypasses(t *testing.T) {
	raw := []byte("default_permissions = \"a2h\"\napproval_policy = \"on-request\"\n\n[permissions.a2h.filesystem]\n\":minimal\" = \"read\"\n\":workspace_roots\" = \"write\"\n\n[permissions.a2h.network]\nenabled = false\n")
	overrides, err := CodexConfigCLIOverrides(raw)
	if err != nil {
		t.Fatal(err)
	}
	base := append([]string{"--ask-for-approval", "on-request", "--add-dir", WorkingDirToken}, overrides...)
	probe := ProbeResult{HostID: HostCodex, Found: true, HostVersion: "1.0.0-test", Capabilities: assumedCapabilities(HostCodex)}
	cases := [][]string{
		append(append([]string{}, base...), "-c", "permissions.a2h.network.enabled=true"),
		append(append([]string{}, base...), "-c", `permissions.a2h.filesystem.":minimal"="write"`),
		append(append([]string{}, base...), "-c"),
		append(append([]string{}, base...), "--config", "permissions.a2h.network.enabled=true"),
		append(append([]string{}, base...), "--config=permissions.a2h.network.enabled=true"),
		append(append([]string{}, base...), "-cpermissions.a2h.network.enabled=true"),
		append(append([]string{}, base...), "-c=permissions.a2h.network.enabled=true"),
	}
	for _, args := range cases {
		plans := Plans{
			Projection: NativeProjectionPlan{
				HostID: HostCodex,
				Files:  []ProjectionFile{{RelPath: "codex-home/config.toml", Content: raw}},
			},
			Launch: codexLoadCheckLaunch(args),
		}
		if err := LoadCheck(probe, plans); err == nil {
			t.Fatalf("load-check must reject bypass args %v", args)
		}
	}
}

func TestNativeCodexLoadCheckPassesLaunchOverrides(t *testing.T) {
	dir := t.TempDir()
	argsDump := filepath.Join(dir, "args.txt")
	envDump := filepath.Join(dir, "env.txt")
	script := filepath.Join(dir, "codex")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"" + argsDump + "\"\nenv > \"" + envDump + "\"\nfor arg in \"$@\"; do\n  case \"$arg\" in\n    *filesystem.\\\"*) echo 'quoted dotted filesystem key' >&2; exit 1 ;;\n  esac\ndone\nexit 0\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	raw := []byte("default_permissions = \"a2h\"\napproval_policy = \"on-request\"\n\n[permissions.a2h.filesystem]\n\":minimal\" = \"read\"\n\":workspace_roots\" = \"write\"\n\n[mcp_servers.example]\ncommand = \"python3\"\nenv_vars = [\"A2H_TEST_TOKEN\"]\n")
	overrides, err := CodexConfigCLIOverrides(raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("A2H_TEST_TOKEN", "should-not-appear")
	t.Setenv("OPENAI_API_KEY", "host-secret")
	plans := Plans{
		Projection: NativeProjectionPlan{
			HostID: HostCodex,
			Files:  []ProjectionFile{{RelPath: "codex-home/config.toml", Content: raw}},
		},
		Launch: codexLoadCheckLaunch(append([]string{"--ask-for-approval", "on-request", "--add-dir", WorkingDirToken}, overrides...)),
	}
	probe := ProbeResult{HostID: HostCodex, Found: true, HostVersion: "0.149.1", Executable: script, Capabilities: CapabilitySnapshot{Dialect: DialectCodexPermissionProfile}}
	if err := nativeLoadCheck(probe, plans); err != nil {
		t.Fatal(err)
	}
	gotArgs, err := os.ReadFile(argsDump)
	if err != nil {
		t.Fatal(err)
	}
	text := string(gotArgs)
	if !strings.Contains(text, "features\nlist\n") || !strings.Contains(text, "permissions.a2h.filesystem={") {
		t.Fatalf("features list must receive launch -c overrides:\n%s", text)
	}
	if strings.Contains(text, `.filesystem."`) {
		t.Fatalf("quoted dotted filesystem keys leaked into features list:\n%s", text)
	}
	if !strings.Contains(text, "env_vars") || !strings.Contains(text, "A2H_TEST_TOKEN") {
		t.Fatalf("MCP env_vars names must stay on -c argv:\n%s", text)
	}
	gotEnv, err := os.ReadFile(envDump)
	if err != nil {
		t.Fatal(err)
	}
	envText := string(gotEnv)
	if strings.Contains(envText, "A2H_TEST_TOKEN") || strings.Contains(envText, "OPENAI_API_KEY") || strings.Contains(envText, "should-not-appear") || strings.Contains(envText, "host-secret") {
		t.Fatalf("features list inherited secrets:\n%s", envText)
	}
	if !strings.Contains(envText, "CODEX_HOME=") {
		t.Fatalf("isolated CODEX_HOME missing:\n%s", envText)
	}
}

// Kiro reports a file that it cannot use as text only, and ends with 0.
func TestNativeKiroLoadCheck(t *testing.T) {
	script := filepath.Join(t.TempDir(), "kiro-cli")
	body := "#!/bin/sh\n[ \"$1 $2 $3\" = \"agent validate --path\" ] || exit 9\ncase \"$KIRO_HOME\" in */a2h-kiro-load-*) ;; *) exit 8 ;; esac\n" +
		"grep -q crash \"$4\" && exit 3\ngrep -q null \"$4\" && echo \"Error: Json supplied at $4 is invalid: invalid type: null\" >&2\nexit 0\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	for card, want := range map[string]string{
		`{"allowedTools":[]}`:      "",
		`{"allowedTools":null}`:    "does not accept the agent file: invalid type: null",
		`{"allowedTools":"crash"}`: "could not check the agent file",
	} {
		plans := Plans{Projection: NativeProjectionPlan{HostID: HostKiro, Files: []ProjectionFile{{RelPath: "agents/demo.json", Content: []byte(card)}}}}
		probe := ProbeResult{HostID: HostKiro, Found: true, HostVersion: "2.21.0", Executable: script, Capabilities: CapabilitySnapshot{Dialect: DialectKiroAgentJSONV2}}
		err := nativeLoadCheck(probe, plans)
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", card, err, want)
		}
	}
}

func TestCheckPathTokensFollowsLaunchRules(t *testing.T) {
	got := checkPathTokens([]string{"--add-dir", WorkingDirToken, "-c", `a="` + WorkspaceToken + `"`}, `/tmp/q"x`)
	want := []string{"--add-dir", `/tmp/q"x/A2H_WORKDIR`, "-c", `a="/tmp/q\"x/A2H_WORKSPACE"`}
	if !equalStrings(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCodexCheckPathsKeepInstructionLiterals(t *testing.T) {
	// An author can even type the same text that the generated hint uses.
	hint := "\n- " + WorkspaceToken + "/contexts/guide.md\n"
	literal := "Examples: \"\\" + PrivateToken + hint
	args := []string{"-c", "developer_instructions=" + QuoteTOMLString(literal+hint)}
	lp := LaunchPlan{CodexHintBytes: len(TOMLStringInterior(hint))}
	got := lp.checkPathTokens(args, "/tmp/quoted\"dir")
	want := "developer_instructions=" + QuoteTOMLString(literal+strings.ReplaceAll(hint, WorkspaceToken, "/tmp/quoted\"dir/A2H_WORKSPACE"))
	if got[1] != want {
		t.Fatalf("preflight altered the SOP or missed the generated path: got %q, want %q", got[1], want)
	}
}
