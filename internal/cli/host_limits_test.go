package cli

import (
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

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
	const files, open, blocked, both, neither, elsewhere = "still change files", "still connect", "still block", "still read and change them", "can do neither", "also change files elsewhere"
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
	for _, want := range []string{"run /hooks and trust them", "before you send your first message; otherwise the session_start hook does not run"} {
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
}
