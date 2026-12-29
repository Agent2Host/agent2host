package adapter

import (
	"testing"

	"github.com/agent2host/agent2host/internal/compatibility"
)

func TestHostVersionVerified(t *testing.T) {
	cases := []struct {
		host, ver string
		want      bool
	}{
		{HostClaudeCode, "2.1.252 (Claude Code)", true},
		{HostClaudeCode, "2.0.9", false},
		{HostKiro, "2.20.1", true},
		{HostKiro, "kiro-cli 2.20.2", true},
		{HostKiro, "kiro-cli 2.21.0", true},
		{HostKiro, "2.19.0", false},
		{HostCodex, "0.149.1", true},
		{HostCodex, "codex-cli 0.149.1", true},
		{HostCodex, "codex-cli 0.180.0", true},
		{HostCodex, "0.148.0", false},
		{HostAntigravityCLI, "1.6.1", false},
		{HostAntigravityCLI, "1.5.9", false},
		{HostClaudeCode, "1.0.0-test", true},
		{HostClaudeCode, "unknown", false},
		{HostClaudeCode, "", false},
	}
	for _, tc := range cases {
		if got := HostVersionVerified(tc.host, tc.ver); got != tc.want {
			t.Fatalf("%s %q: got %v want %v", tc.host, tc.ver, got, tc.want)
		}
	}
}

func capableProbe(host, version string) ProbeResult {
	return ProbeResult{
		HostID:       host,
		Found:        true,
		HostVersion:  version,
		Capabilities: assumedCapabilities(host),
	}
}

func TestApplyRunPolicyStrictReadRefuses(t *testing.T) {
	report := ApplyRunPolicy(
		compatibilityReportAllowed(),
		capableProbe(HostClaudeCode, "2.1.0"),
		HostClaudeCode,
		ProjectionContext{},
		RunPolicy{RequireStrictRead: true},
	)
	if report.Decision != "refused" {
		t.Fatalf("decision %q", report.Decision)
	}
}

func TestApplyRunPolicyUnverifiedVersionCheckWarns(t *testing.T) {
	report := ApplyRunPolicy(
		compatibilityReportAllowed(),
		capableProbe(HostClaudeCode, "9.9.9"),
		HostClaudeCode,
		ProjectionContext{},
		RunPolicy{},
	)
	if report.Decision != "allowed_with_warnings" {
		t.Fatalf("decision %q", report.Decision)
	}
}

func TestApplyRunPolicyUnverifiedVersionRunWarns(t *testing.T) {
	report := ApplyRunPolicy(
		compatibilityReportAllowed(),
		capableProbe(HostClaudeCode, "9.9.9"),
		HostClaudeCode,
		ProjectionContext{},
		RunPolicy{ForExecute: true},
	)
	if report.Decision != "allowed_with_warnings" {
		t.Fatalf("decision %q", report.Decision)
	}
}

func TestApplyRunPolicyMissingCapabilityRefuses(t *testing.T) {
	report := ApplyRunPolicy(
		compatibilityReportAllowed(),
		ProbeResult{
			HostID:      HostClaudeCode,
			Found:       true,
			HostVersion: "2.1.0",
			Capabilities: CapabilitySnapshot{
				Discovered: true,
				Dialect:    DialectClaudeSettings,
				Missing:    []string{"flag:--settings"},
			},
		},
		HostClaudeCode,
		ProjectionContext{},
		RunPolicy{ForExecute: true},
	)
	if report.Decision != "refused" {
		t.Fatalf("decision %q", report.Decision)
	}
}

func compatibilityReportAllowed() compatibility.Report {
	return compatibility.Report{Decision: "allowed"}
}

func TestHostVersionAtLeast(t *testing.T) {
	for version, want := range map[string]bool{
		"2.1.314": true, "2.1.357 (Claude Code)": true, "claude 2.1.400": true, "2.2.0": true, "3.0": true, "2.1.314-beta.1": true,
		"2.1.313": false, "2.1.99": false, "2.0.999": false, "1.9.400": false, "2.1": false, "2": false, "2.1.x": false, "unknown": false, "": false,
	} {
		if got := HostVersionAtLeast(version, 2, 1, 314); got != want {
			t.Errorf("%q: got %v, want %v", version, got, want)
		}
	}
}
