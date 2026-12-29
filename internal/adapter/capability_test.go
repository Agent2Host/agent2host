package adapter

import (
	"strings"
	"testing"
)

func TestDiscoverCapabilitiesFromHelp(t *testing.T) {
	help := `
  --agent <agent>
  --settings <file>
  --add-dir <directories>
  --allowed-tools <tools>
  --disallowed-tools <tools>
  --mcp-config <configs>
  --strict-mcp-config
`
	got := snapshotFromHelp(HostClaudeCode, "2.1.347", help)
	if !got.Satisfied() {
		t.Fatalf("claude help should satisfy current dialect: %+v", got)
	}
	if got.Dialect != DialectClaudeSettings {
		t.Fatalf("dialect %q", got.Dialect)
	}
}

func TestDiscoverCapabilitiesMissingFlag(t *testing.T) {
	got := snapshotFromHelp(HostClaudeCode, "2.1.347", "--agent --settings --add-dir")
	if got.Satisfied() {
		t.Fatal("missing flags must not satisfy")
	}
	if !strings.Contains(strings.Join(got.Missing, ","), "flag:--strict-mcp-config") {
		t.Fatalf("missing %v", got.Missing)
	}
}

func TestDiscoverCapabilitiesCodexLegacySandbox(t *testing.T) {
	got := snapshotFromHelp(HostCodex, "0.120.0", "--sandbox --add-dir --disable")
	if !got.Satisfied() {
		t.Fatalf("legacy Codex with --sandbox should satisfy: %+v", got)
	}
	if got.Dialect != DialectCodexSandboxMode {
		t.Fatalf("dialect %q", got.Dialect)
	}
}

func TestDiscoverCapabilitiesCodexPrefersPermissionProfile(t *testing.T) {
	got := snapshotFromHelp(HostCodex, "0.149.1", "--sandbox --ask-for-approval --add-dir --disable")
	if !got.Satisfied() || got.Dialect != DialectCodexPermissionProfile {
		t.Fatalf("permission profile should win when both writings exist: %+v", got)
	}
}

func TestDiscoverCapabilitiesAntigravityFlags(t *testing.T) {
	help := `
  --agent
  --settings
  --add-dir
  --sandbox
  --mode
  --no-server
`
	got := snapshotFromHelp(HostAntigravityCLI, "1.6.1", help)
	if !got.Satisfied() || got.Dialect != DialectAntigravitySettings {
		t.Fatalf("antigravity help should satisfy current dialect: %+v", got)
	}
}

func TestDiscoverCapabilitiesKiroAgentFlag(t *testing.T) {
	got := snapshotFromHelp(HostKiro, "2.21.0", "Use --agent AGENT_NAME to start chat --v3")
	if !got.Satisfied() {
		t.Fatalf("kiro --agent should satisfy: %+v", got)
	}
	if got.Dialect != DialectKiroAgentJSONV2 {
		t.Fatalf("2.21 should keep V2 writing, got %q", got.Dialect)
	}
}

func TestDiscoverCapabilitiesKiroV3Default(t *testing.T) {
	got := snapshotFromHelp(HostKiro, "3.13.0", "Use --agent AGENT_NAME to start chat --v2")
	if !got.Satisfied() || got.Dialect != DialectKiroAgentJSONV3 {
		t.Fatalf("Kiro 3.x should select V3: %+v", got)
	}
}

func TestDiscoverCapabilitiesTestVersionAssumesDialect(t *testing.T) {
	got := DiscoverCapabilities(HostClaudeCode, "/no/such/claude", "1.0.0-test", func(string) (string, error) {
		t.Fatal("test versions must not invoke help")
		return "", nil
	})
	if !got.Satisfied() || !got.Assumed {
		t.Fatalf("%+v", got)
	}
}

func TestLiveInstalledHostsSelectKnownFormats(t *testing.T) {
	cases := []struct {
		host, bin, want string
	}{
		{HostClaudeCode, "claude", DialectClaudeSettings},
		{HostCodex, "codex", DialectCodexPermissionProfile},
		{HostKiro, "kiro-cli", DialectKiroAgentJSONV2},
		{HostAntigravityCLI, "agy", DialectAntigravitySettings},
		{HostGrok, "grok", DialectGrok},
	}
	for _, tc := range cases {
		probe, err := ProbeBinary(tc.host, tc.bin, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !probe.Found {
			t.Logf("%s not installed; skip", tc.bin)
			continue
		}
		if !probe.Capabilities.Satisfied() || probe.Capabilities.Dialect != tc.want {
			t.Fatalf("%s %s selected %+v, want %s", tc.bin, probe.HostVersion, probe.Capabilities, tc.want)
		}
	}
}

func TestHelpHasFlagDoesNotMatchPrefix(t *testing.T) {
	if helpHasFlag("--settings-file", "--settings") {
		t.Fatal("prefix must not count as the flag")
	}
	if !helpHasFlag("--settings <file>", "--settings") {
		t.Fatal("exact flag must match")
	}
}
