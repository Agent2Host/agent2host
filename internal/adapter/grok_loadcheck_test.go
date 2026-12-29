package adapter

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGrokCatalogNames(t *testing.T) {
	for _, tc := range []struct {
		server, tool string
		ok           bool
	}{
		{"kit", "2fa_enable", true}, {"_repo", "test-one", true},
		{"kit", strings.Repeat("a", 251), true}, {"kit", strings.Repeat("a", 252), false},
		{"kit", "a__b", false}, {"kit_", "one", false}, {"kit", "_one", false},
		{"k__t", "one", false}, {"kit", "read.file", false}, {"kit", "文", false},
		{"1kit", "one", false}, {"-kit", "one", false}, {"kit", "", false},
	} {
		if _, why := hostToolName(HostGrok, tc.server, tc.tool); (why == "") != tc.ok {
			t.Errorf("%s__%s: %s", tc.server, tc.tool, why)
		}
	}
}

const grokTestVersion = "grok 2.0.25 (build, public 1.0.116) [unified]"
const grokTestHelp = "Grok Build TUI\nUsage: grok [OPTIONS] [PROMPT]... [COMMAND]\n--sandbox --permission-mode --no-memory --no-subagents --disallowed-tools --disable-web-search --trust --no-leader"
const grokTestInspect = `{
	"grokVersion":"2.0.25",
	"externalCompat":{"cells":[{"surface":"sessions","enabled":false},
		{"vendor":"claude","surface":"skills","enabled":false},
		{"vendor":"cursor","surface":"skills","enabled":false}]},
	"projectInstructions":[{"path":"/inspection/.a2h-grok/rules/a2h.md","scope":"global","fileType":"rules","sizeBytes":4}],
	"permissions":{"loaded":3,"sources":["/inspection/.a2h-grok/requirements.toml (requirements)"],
	"mcpManagedServersOnly":"enforced","enforced":[
		{"setting":"alwaysApprove","enabled":false},
		{"setting":"projectMcpServers","enabled":false}
	]},
	"skills":[{"name":"notes","source":{"type":"user"}}],
	"hooks":[{"event":"pre_tool_use","target":"log","matcher":"*","hookType":"command"}]
}`
const grokTestServers = `[{"name":"kit","command":"example","args":["arg"],"enabled":true,"scope":"user"}]`

func grokLoadCheckPlans() Plans {
	const sandbox = `allow_managed_mcp_servers_only = true
enable_all_project_mcp_servers = false
[[allowed_mcp_servers]]
server_command = ["example", "arg"]
[mcp_servers.kit]
command = "example"
args = ["arg"]
[sandbox.profiles.a2h]
extends = "read-only"
[ui]
disable_bypass_permissions_mode = true
[features]
cursor_project_policy = false
[permission]
allow = ["MCPTool(kit__echo)"]
ask = ["Bash"]
deny = ["Agent"]
`
	const hooks = `{"hooks":{"PreToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"log"}]}]}}`
	return Plans{
		Projection: NativeProjectionPlan{
			HostID: HostGrok, Layout: &DeliveryLayout{SkillsDir: GrokHomeRel + "/skills", SkillDescriptions: map[string]string{"notes": "Notes"}},
			Files: []ProjectionFile{
				{Class: DestProjection, RelPath: grokPrompt, Content: []byte("role")},
				{Class: DestProjection, RelPath: grokRequirements, Content: []byte(sandbox)},
				{Class: DestProjection, RelPath: grokConfig, Content: []byte("[session]\nload_envrc = false\n")},
				{Class: DestProjection, RelPath: grokHooks, Content: []byte(hooks)},
				{Class: DestProjection, RelPath: GrokHomeRel + "/skills/notes/SKILL.md", Content: withYAMLFrontmatter("notes", "Notes", []byte("body"))},
				{Class: DestProjection, RelPath: "mcp/server.py", Content: []byte("never copied")},
			},
		},
		Launch: LaunchPlan{
			WorkingDirClass: DestWorkingDir,
			Args:            []string{"--sandbox", "a2h", "--no-leader", "--permission-mode", "default", "--no-memory", "--no-subagents", "--disallowed-tools", "Execute"},
			Env:             map[string]string{"HOME": PrivateToken + "/" + GrokUserHomeRel, "GROK_HOME": WorkspaceToken + "/" + GrokHomeRel, "GROK_AUTH_PATH": UserHomeToken + "/.grok/auth.json"},
		},
	}
}

func grokStub(t *testing.T, version, help, inspection string) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "grok")
	script := `#!/bin/sh
set -eu
test -z "${XAI_API_KEY-}${GROK_AUTH_PATH-}${GROK_AUTH-}${GROK_CONFIG-}${A2H_TEST_TOKEN-}"
test -d "$HOME"
test -d "$GROK_HOME"
test -f "$PWD/.git/HEAD"
test ! -e "$HOME/no-inspection"
test ! -e "$GROK_HOME/no-inspection"
case "$*" in
  --version) echo '` + version + `' ;;
  --help) echo '` + strings.TrimSuffix(help, " --trust --no-leader") + `' ;;
  "completions bash") echo 'opts="` + strings.Split(help, "\n")[2] + `"' ;;
  *)
    if grep -q 'imported = true' "$GROK_HOME/config.toml"; then
      grep -q 'a2h-probe' "$HOME/.claude/settings.json"
    else
      test ! -e "$HOME/.claude/settings.json"
    fi
    test -s "$GROK_HOME/rules/a2h.md"
    test ! -e "$GROK_HOME/../mcp/server.py"
    test -s "$GROK_HOME/skills/notes/SKILL.md"
    case "$*" in
      *" inspect --json") echo '` + inspection + `' | sed "s|/inspection/.a2h-grok|$GROK_HOME|" ;;
      *" mcp list --json") echo '` + grokTestServers + `' ;;
      *) exit 1 ;;
    esac ;;
esac
`
	if err := os.WriteFile(exe, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestGrokProbeAndInspectionAreIsolated(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "no-inspection"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("GROK_HOME", home)
	t.Setenv("XDG_CACHE_HOME", home)
	for _, k := range []string{"XAI_API_KEY", "GROK_AUTH", "GROK_CONFIG", "GROK_AUTH_PATH", "A2H_TEST_TOKEN"} {
		t.Setenv(k, "private")
	}
	exe := grokStub(t, grokTestVersion, grokTestHelp, grokTestInspect)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	look := func(file string) (string, error) {
		if file != "grok" {
			t.Fatalf("unexpected executable %s", file)
		}
		return exe, nil
	}
	p, err := ProbeBinary(HostGrok, "grok", look, nil)
	if err != nil || !p.Capabilities.Satisfied() || p.Capabilities.Assumed || p.Capabilities.Dialect != DialectGrok {
		t.Fatalf("probe %+v: %v", p, err)
	}
	if err := LoadCheck(p, grokLoadCheckPlans()); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(tmp); err != nil || len(entries) != 0 {
		t.Fatalf("inspection leftovers: %v, %v", entries, err)
	}
}

// A simulated user home can be inside a temp directory. Only the
// inspection CWD may move. No Agent material should move with it.
func TestGrokReadOnlyCheckWithTemporaryHome(t *testing.T) {
	if st, err := os.Lstat(grokFallbackDir()); err != nil || !st.IsDir() || st.Mode()&os.ModeSticky == 0 {
		t.Skip("no sticky temporary folder outside the Grok sandbox's write grants")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", home)
	exe := grokStub(t, grokTestVersion, grokTestHelp, grokTestInspect)
	script, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "inspection-cwd")
	prefix := `#!/bin/sh
if [ "${PWD##*/}" = project ]; then
  echo "workspace_write = false but the launch folder is still writable through another grant" >&2
  exit 1
fi
test "${PWD%/*}" != "${GROK_HOME%/*}" || exit 2
printf '%s' "$PWD" > ` + ShellQuote(marker) + "\n"
	if err := os.WriteFile(exe, append([]byte(prefix), script...), 0700); err != nil {
		t.Fatal(err)
	}
	p := ProbeResult{HostID: HostGrok, Found: true, HostVersion: grokTestVersion, Executable: exe, Capabilities: CapabilitySnapshot{Dialect: DialectGrok}}
	if err := LoadCheck(p, grokLoadCheckPlans()); err != nil {
		t.Fatal(err)
	}
	cwd, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(string(cwd)); !os.IsNotExist(err) {
		t.Errorf("inspection left an empty project behind: %s", cwd)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("inspection leftovers: %v, %v", entries, err)
	}
}

func TestGrokProbeRequiresProductAndFlags(t *testing.T) {
	for _, tc := range []struct{ version, help string }{
		{"other 2.0.25", grokTestHelp}, {"grok 2.0.25-test", grokTestHelp},
		{grokTestVersion, strings.Replace(grokTestHelp, "Grok Build", "Another", 1)},
		{grokTestVersion, strings.Replace(grokTestHelp, "--trust", "--trust-nothing", 1)},
		{grokTestVersion, strings.Replace(grokTestHelp, "--no-leader", "--no-leader-x", 1)},
		{grokTestVersion, strings.Replace(grokTestHelp, "--sandbox", "--sandbox-off", 1)},
	} {
		exe := grokStub(t, tc.version, tc.help, grokTestInspect)
		p, err := ProbeBinary(HostGrok, "grok", func(string) (string, error) { return exe, nil }, nil)
		if err != nil || !p.Found || p.Capabilities.Satisfied() {
			t.Fatalf("accepted %q %q: %+v, %v", tc.version, tc.help, p, err)
		}
	}
}

func TestGrokLoadCheckRefusesModifiedPlans(t *testing.T) {
	p := ProbeResult{HostID: HostGrok, Found: true, Capabilities: assumedCapabilities(HostGrok)}
	for _, change := range []func(*Plans){
		func(p *Plans) { p.Launch.Args = append(p.Launch.Args, "--trust") },
		func(p *Plans) { p.Launch.Args = append(p.Launch.Args, "-p", "prompt") },
		func(p *Plans) { p.Launch.Args = append(p.Launch.Args, "--sandbox", "off") },
		func(p *Plans) { p.Launch.Args[1] = "/tmp/other" },
		func(p *Plans) { p.Launch.Args[4] = "bypassPermissions" },
		func(p *Plans) { delete(p.Launch.Env, "HOME") },
		func(p *Plans) { p.Projection.Files[0].Content = nil },
		func(p *Plans) { p.Projection.Files[1].Content = []byte("allow_managed_mcp_servers_only = false") },
		func(p *Plans) { p.Projection.Files[2].RelPath = GrokHomeRel + "/../config.toml" },
		func(p *Plans) { p.Projection.Files[3].Content = []byte("invalid") },
		func(p *Plans) { p.Projection.Files = append(p.Projection.Files, p.Projection.Files[2]) },
	} {
		plans := grokLoadCheckPlans()
		change(&plans)
		if err := LoadCheck(p, plans); !errors.Is(err, ErrLoadCheck) {
			t.Fatalf("accepted altered plan: %v", err)
		}
	}
}

func TestGrokNativeCheckRequiresEffectivePolicy(t *testing.T) {
	p := ProbeResult{HostVersion: grokTestVersion}
	np := grokLoadCheckPlans().Projection
	for _, from := range []string{"2.0.25", "externalCompat", "/inspection", "global", `"rules"`, "sizeBytes", "enforced", "alwaysApprove", "projectMcpServers", "notes", "user", "pre_tool_use", "log", "*", "command"} {
		bad := strings.Replace(grokTestInspect, from, "other", 1)
		if err := checkGrokInspection(bad, p, np, "/inspection"); !errors.Is(err, ErrLoadCheck) {
			t.Errorf("inspection accepted changed %q", from)
		}
	}
	enabled := strings.Replace(grokTestInspect, `"enabled":false`, `"enabled":true`, 1)
	if err := checkGrokInspection(enabled, p, np, "/inspection"); !errors.Is(err, ErrLoadCheck) {
		t.Error("accepted imported Host sessions")
	}
	for _, extra := range []string{
		`"configWarnings":[{}]`, `"mcpConfigProblems":[{}]`,
	} {
		raw := strings.Replace(grokTestInspect, "{", "{"+extra+",", 1)
		if err := checkGrokInspection(raw, p, np, "/inspection"); !errors.Is(err, ErrLoadCheck) {
			t.Errorf("inspection accepted %s", extra)
		}
	}
	for _, raw := range []string{
		"[]", "null",
		strings.Replace(grokTestServers, "{", `{"env":{"FOO":"bar"},`, 1),
		strings.Replace(grokTestServers, "{", `{"blocked_reason":"blocked by policy",`, 1),
		strings.Replace(grokTestServers, "user", "project", 1),
		strings.Replace(grokTestServers, `"arg"`, `"other"`, 1),
		strings.Replace(grokTestServers, "true", "false", 1),
		strings.Replace(grokTestServers, "kit", "other", 1),
	} {
		if err := checkGrokServers(raw, np); !errors.Is(err, ErrLoadCheck) {
			t.Errorf("accepted server list %s", raw)
		}
	}
}

func TestGrokInspectionChecksPermissionCountAndOrigin(t *testing.T) {
	p := ProbeResult{HostVersion: grokTestVersion}
	np := grokLoadCheckPlans().Projection
	const source = `"/inspection/.a2h-grok/requirements.toml (requirements)"`
	for name, change := range map[string][2]string{
		"missing count":  {`"loaded":3,`, ""},
		"ignored rule":   {`"loaded":3`, `"loaded":2`},
		"extra rule":     {`"loaded":3`, `"loaded":4`},
		"missing source": {source, ""},
		"another home":   {source, `"/other/.a2h-grok/requirements.toml (requirements)"`},
		"extra source":   {source, source + `,"/project/.cursor/cli.json"`},
		"skipped rule":   {`"loaded":3`, `"loaded":3,"skipped":[{}]`},
	} {
		t.Run(name, func(t *testing.T) {
			raw := strings.Replace(grokTestInspect, change[0], change[1], 1)
			if err := checkGrokInspection(raw, p, np, "/inspection"); !errors.Is(err, ErrLoadCheck) {
				t.Fatalf("accepted invalid permissions: %v", err)
			}
		})
	}

	// A different Agent can have no MCP grants and more file restrictions.
	for i, f := range np.Files {
		if f.RelPath == grokRequirements {
			cfg := strings.Replace(string(f.Content), `["MCPTool(kit__echo)"]`, "[]", 1)
			np.Files[i].Content = []byte(strings.Replace(cfg, `["Agent"]`, `["Agent","Edit","Write"]`, 1))
		}
	}
	if err := checkGrokInspection(grokTestInspect, p, np, "/inspection"); !errors.Is(err, ErrLoadCheck) {
		t.Fatal("accepted the previous Agent's loaded count")
	}
	updated := strings.Replace(grokTestInspect, `"loaded":3`, `"loaded":4`, 1)
	if err := checkGrokInspection(updated, p, np, "/inspection"); err != nil {
		t.Fatalf("rejected updated permission count: %v", err)
	}
}

func TestGrokClaudeMarkerRequiresIndependentPermissionCheck(t *testing.T) {
	plans := grokLoadCheckPlans()
	p := ProbeResult{HostVersion: GrokTestedBuild, Capabilities: assumedCapabilities(HostGrok)}
	const diagnostic = `{"target":"configKey","path":"claude_compat","kind":"unknown-field","reason":"unrecognized config key"}`
	raw := strings.Replace(grokTestInspect, "{", `{"configWarnings":[`+diagnostic+`],`, 1)
	check := func(r string) error { return checkGrokInspection(r, p, plans.Projection, "/inspection") }
	if err := check(raw); !errors.Is(err, ErrLoadCheck) {
		t.Fatal("accepted unrelated warning")
	}
	plans.Projection.Files[2].Content = append(plans.Projection.Files[2].Content, "\n[claude_compat]\nimported = true\n"...)
	if err := checkGrokProjection(p, plans); !errors.Is(err, ErrLoadCheck) {
		t.Fatal("accepted unplanned marker")
	}
	plans.Launch.TurnedOff = []string{GrokClaudeGrants}
	if err := checkGrokProjection(p, plans); err != nil {
		t.Fatal(err)
	}
	if err := check(raw); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(raw, "claude_compat", "other", 1),
		strings.Replace(raw, "unknown-field", "invalid-value", 1),
		strings.Replace(raw, diagnostic, diagnostic+",{}", 1),
		strings.Replace(raw, `"loaded":3`, `"loaded":4`, 1),
		strings.Replace(raw, "requirements.toml (requirements)", "settings.json (settings)", 1),
	} {
		if err := check(bad); !errors.Is(err, ErrLoadCheck) {
			t.Errorf("ignored unexpected diagnostic or permissions: %v", err)
		}
	}
	// The stub verifies that the native check places synthetic grants in
	// the inspection HOME. A version change alone cannot invalidate the
	// known diagnostic, or excuse failed isolation on the newer build.
	p.HostVersion = "grok 2.0.26 (new-build, public 1.0.117) [unified]"
	newer := strings.Replace(raw, "2.0.25", "2.0.26", 1)
	p.Executable = grokStub(t, p.HostVersion, grokTestHelp, newer)
	if err := nativeGrokLoadCheck(p, plans); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(newer, "unrecognized config key", "invalid value", 1),
		strings.Replace(newer, diagnostic, diagnostic+","+diagnostic, 1),
		strings.Replace(newer, "requirements.toml (requirements)", "settings.json (settings)", 1),
		strings.Replace(newer, `"loaded":3`, `"loaded":7`, 1),
	} {
		if err := check(bad); !errors.Is(err, ErrLoadCheck) || !strings.Contains(err.Error(), "2.0.26") {
			t.Errorf("expected a version-specific inspection failure, got %v", err)
		}
	}
}

func TestGrokChecksDisabledSkillImports(t *testing.T) {
	p := ProbeResult{HostVersion: grokTestVersion}
	np := grokLoadCheckPlans().Projection
	for _, vendor := range []string{"claude", "cursor"} {
		cell := `"vendor":"` + vendor + `","surface":"skills","enabled":false`
		for _, changed := range []string{
			strings.Replace(cell, vendor, "other", 1),
			strings.Replace(cell, "skills", "rules", 1),
			strings.Replace(cell, "false", "true", 1),
			strings.TrimSuffix(cell, `,"enabled":false`),
		} {
			raw := strings.Replace(grokTestInspect, cell, changed, 1)
			if err := checkGrokInspection(raw, p, np, "/inspection"); !errors.Is(err, ErrLoadCheck) {
				t.Errorf("accepted uncertain Skill import status %s: %v", changed, err)
			}
		}
	}
}
