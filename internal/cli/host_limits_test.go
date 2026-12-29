package cli

import (
	"runtime"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

func printHostLimitNotices(b *strings.Builder, host string, run *space.ResolvedAgentRun, r compatibility.Report) {
	r.Host.ID = host
	startupReview{limits: hostLimitNotices(host, run, r, adapter.SessionRisksFor(run, r))}.print(b)
}

func TestHostLimitNotices(t *testing.T) {
	str := func(s string) *string { return &s }
	run := func(shell, network string, write ...string) *space.ResolvedAgentRun {
		return &space.ResolvedAgentRun{
			Approvals: &decode.Approvals{ShellExecute: str(shell)},
			Permissions: &decode.Permissions{
				Filesystem: &decode.FilesystemPermissions{Write: &write},
				Network:    &decode.NetworkPermissions{Default: str(network)},
			},
		}
	}
	noRead := func(shell string, write ...string) *space.ResolvedAgentRun {
		r := run(shell, "allow", write...)
		r.Permissions.Filesystem.Read = &[]string{}
		return r
	}
	const files, open, blocked, both, neither, elsewhere = "still change files", "still connect", "still block", "still read and change files", "can neither read nor write", "also change files elsewhere"
	for _, tc := range []struct {
		host    string
		sandbox string
		run     *space.ResolvedAgentRun
		want    []string
	}{
		{adapter.HostKiro, "unsupported", run("never", "deny"), []string{files, open}},
		{adapter.HostKiro, "mapped", run("never", "deny"), nil},
		{adapter.HostKiro, "unsupported", run("on_boundary", "allow"), nil},
		{adapter.HostKiro, "unsupported", run("never", "allow", "working_directory"), []string{elsewhere}},
		{adapter.HostKiro, "unsupported", run("on_boundary", "allow", "working_directory"), nil},
		{adapter.HostAntigravityCLI, "mapped", run("never", "allow"), []string{blocked}},
		{adapter.HostAntigravityCLI, "mapped", run("never", "deny"), nil},
		{adapter.HostAntigravityCLI, "mapped", run("never", "deny", "working_directory"), nil},
		{adapter.HostClaudeCode, "mapped", run("never", "deny"), nil},
		{adapter.HostCodex, "mapped", run("never", "deny"), nil},
		{adapter.HostGrok, "mapped", run("on_boundary", "allow", "working_directory"), nil},
		{adapter.HostKiro, "unsupported", noRead("never"), []string{both}},
		{adapter.HostKiro, "unsupported", noRead("on_boundary"), nil},
		{adapter.HostAntigravityCLI, "mapped", noRead("never"), []string{blocked}},
		{adapter.HostClaudeCode, "mapped", noRead("never"), nil},
		{adapter.HostCodex, "mapped", noRead("never"), nil},
		{adapter.HostCodex, "mapped", noRead("never", "working_directory"), []string{neither}},
		{adapter.HostClaudeCode, "mapped", noRead("on_boundary", "working_directory"), []string{neither}},
		{adapter.HostAntigravityCLI, "mapped", noRead("on_boundary", "working_directory"), []string{neither, blocked}},
		{adapter.HostKiro, "unsupported", noRead("on_boundary", "working_directory"), nil},
	} {
		var b strings.Builder
		report := compatibility.Report{Decision: "allowed_with_warnings"}
		report.Security.Sandbox.Support = tc.sandbox
		printHostLimitNotices(&b, tc.host, tc.run, report)
		if got := strings.Count(b.String(), "\n"); got != len(tc.want) {
			t.Errorf("%s: %q", tc.host, b.String())
		}
		// A notice must not state a limit as a fact and then take it back.
		for _, claim := range []string{"has no network access", "Agent is read-only"} {
			if strings.Contains(b.String(), claim) {
				t.Errorf("%s: claims a limit the Host does not enforce: %q", tc.host, b.String())
			}
		}
		for _, want := range tc.want {
			if !strings.Contains(b.String(), want) {
				t.Errorf("%s: missing %q in %q", tc.host, want, b.String())
			}
		}
	}
}

func TestHostSpecificNotices(t *testing.T) {
	run := &space.ResolvedAgentRun{Hooks: &decode.Hooks{SessionStart: &[]decode.HookEntry{{Command: "x"}}}}
	report := compatibility.Report{Decision: "allowed_with_warnings"}
	report.Capabilities.Hooks.Items = []compatibility.HookItem{{Ref: "/hooks/session_start/0", Disposition: "include"}}
	var b strings.Builder
	printHostLimitNotices(&b, adapter.HostCodex, run, report)
	for _, want := range []string{"trust the Agent hooks in /hooks", "before your first message", "startup hooks will be skipped"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q in %q", want, b.String())
		}
	}
	b.Reset()
	printHostLimitNotices(&b, adapter.HostAntigravityCLI, run, report)
	if !strings.Contains(b.String(), "without this Agent's tools and hooks") {
		t.Errorf("got %q", b.String())
	}
	b.Reset()
	printHostLimitNotices(&b, adapter.HostAntigravityCLI, &space.ResolvedAgentRun{}, report)
	if strings.Contains(b.String(), "tools and hooks") {
		t.Errorf("an Agent without tools and hooks needs no such notice: %q", b.String())
	}
	b.Reset()
	printHostLimitNotices(&b, adapter.HostGrok, run, report)
	report.Host.ID = adapter.HostGrok
	if !strings.Contains(grokTrustNote(run, report), "trust to run Agent hooks") || strings.Contains(b.String(), "trust") {
		t.Errorf("missing folder trust notice: %q", b.String())
	}
	if got := strings.Contains(b.String(), "ignore proxy settings"); got != (runtime.GOOS == "darwin") {
		t.Errorf("macOS network notice on %s: %q", runtime.GOOS, b.String())
	}
	b.Reset()
	report.Capabilities.Hooks.Items[0].Disposition = "omit"
	printHostLimitNotices(&b, adapter.HostGrok, run, report)
	if grokTrustNote(run, report) != "" {
		t.Errorf("unexpected notice for omitted hook: %q", b.String())
	}
	b.Reset()
	run.MCPServers = map[string]space.ResolvedMCP{"kit": {Tools: []space.ResolvedTool{{Name: "check"}}}}
	printHostLimitNotices(&b, adapter.HostGrok, run, report)
	if note := grokTrustNote(run, report); !strings.Contains(note, "tools") || strings.Contains(note, "hooks") || strings.Contains(b.String(), "trust") {
		t.Errorf("missing notice for MCP guard: %q", b.String())
	}
}

func TestGrokRefusalExplainsUnsatisfiedRequirements(t *testing.T) {
	always := "always"
	run := &space.ResolvedAgentRun{
		Permissions: &decode.Permissions{Filesystem: &decode.FilesystemPermissions{Read: &[]string{}}},
		Approvals:   &decode.Approvals{ShellExecute: &always},
	}
	report := compatibility.Report{Decision: "refused", Host: compatibility.HostRef{ID: adapter.HostGrok}}
	report.Security.Permissions.RequirementResult = "unsatisfied"
	report.Security.Approvals.RequirementResult = "unsatisfied"
	report.Security.Permissions.ReasonCode = "permission_overgrant"
	report.Security.Approvals.ReasonCode = "approval_weaker"
	var b strings.Builder
	printReportRefusalReasons(&b, report, run)
	if strings.Count(b.String(), "\n") != 2 {
		t.Errorf("expected one line per reason: %q", b.String())
	}
	if !strings.Contains(b.String(), "forbids reading project files") || !strings.Contains(b.String(), "every shell command") {
		t.Errorf("missing Grok refusal reason: %q", b.String())
	}
	if strings.Contains(b.String(), "proxy settings") {
		t.Errorf("refused session must not ask for acceptance: %q", b.String())
	}
}
