package adapter

import "testing"

func TestLocalLoadCheckClaudeSettings(t *testing.T) {
	plans := Plans{
		Projection: NativeProjectionPlan{
			HostID: HostClaudeCode,
			Files: []ProjectionFile{{
				RelPath: "host-config/settings.json",
				Content: []byte(`{"permissions":{"allow":["Read"]},"sandbox":{"enabled":true}}`),
			}},
		},
		Launch: LaunchPlan{Args: []string{"--agent", "demo", "--settings", "host-config/settings.json"}},
	}
	probe := ProbeResult{HostID: HostClaudeCode, Found: true, HostVersion: "1.0.0-test", Capabilities: assumedCapabilities(HostClaudeCode)}
	if err := LoadCheck(probe, plans); err != nil {
		t.Fatal(err)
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
