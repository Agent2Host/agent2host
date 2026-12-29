package cli_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/grok"
	"github.com/agent2host/agent2host/internal/cli"
	"github.com/agent2host/agent2host/internal/runtime"
	"github.com/agent2host/agent2host/internal/space"
)

const (
	startupKiro   = "kiro-cli 2.21.0"
	startupClaude = "2.1.285 (Claude Code)" // No external plugin-list command in this fixture.
)

func TestStartupLimitsCleanSessionNeedsNoConfirmation(t *testing.T) {
	for _, host := range []struct{ id, version string }{
		{adapter.HostKiro, startupKiro}, {adapter.HostClaudeCode, startupClaude},
	} {
		t.Run(host.id, func(t *testing.T) {
			o := startupFixture(t, host.id, host.version)
			allow := "allow"
			o.Run.Permissions.Network.Default = &allow
			var out bytes.Buffer
			in := strings.NewReader("n\n")
			o.Stdin, o.Stderr = in, &out
			auth, r, err := cli.AuthorizeExecute(o)
			if err != nil || r.Decision != "allowed" || auth == nil || strings.Contains(out.String(), "[y/N]") || int64(in.Len()) != in.Size() {
				t.Fatalf("decision=%s err=%v output=%q", r.Decision, err, out.String())
			}
		})
	}
}

// These risks are specific to the session. The compatibility report by itself
// says "allowed", so both check and run must also consider the session limits.
func TestStartupLimitsOnAllowedReport(t *testing.T) {
	const (
		never   = `"approvals":{"shell_execute":"never"}`
		project = `["working_directory"]`
		shared  = `"hooks":{"before_tool_call":[{"command":"true","environment":[{"value_from":{"environment":"A2H_PRIVATE_TEST_NAME"},"required":true}]}]}`
	)
	for _, tc := range []struct{ name, host, version, write, policy, notice string }{
		{"Kiro read only", adapter.HostKiro, startupKiro, `[]`, never, "still change files"},
		{"Kiro project only", adapter.HostKiro, startupKiro, project, never, "elsewhere"},
		{"Kiro shared credential", adapter.HostKiro, startupKiro, project, shared, "credentials"},
		{"Claude shared credential", adapter.HostClaudeCode, startupClaude, project, shared, "credentials"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := startupFixture(t, tc.host, tc.version)
			t.Setenv("A2H_PRIVATE_TEST_NAME", "synthetic-test-value")
			src := writeMiniSystem(t, `{"mode":"invocation"}`)
			agent := `{"schema_version":"agent2host/v1alpha1","kind":"Agent","id":"demo","name":"Demo","description":"Session limits.","sop":"./sops/demo.sop.md",
				"permissions":{"network":{"default":"allow"},"filesystem":{"read":["working_directory"],"write":` + tc.write + `}},` + tc.policy + `}`
			if err := os.WriteFile(filepath.Join(src, "agents", "demo.agent.json"), []byte(agent), 0o644); err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			sp, err := space.Open(home)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := sp.Register(src); err != nil {
				t.Fatal(err)
			}
			opts.Run, err = sp.Resolve("mini-sys", "demo", "")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(cli.SetCheckHostsForTest(opts.Registry))
			var out, stderr bytes.Buffer
			args := []string{"a2h", "--home", home, "check", "mini-sys/demo", "--host", tc.host, "--project", opts.Pctx.SessionWorkRoot}
			code := cli.Main(args, &out, &stderr)
			if code != cli.ExitOK || !strings.Contains(out.String(), "Review limits before running") || !strings.Contains(stderr.String(), tc.notice) || strings.Contains(stderr.String(), "[y/N]") {
				t.Errorf("check exit %d, stdout %q, stderr %q", code, out.String(), stderr.String())
			}
			out.Reset()
			stderr.Reset()
			if code := cli.Main(append(args, "--json"), &out, &stderr); code != cli.ExitOK || decodeCheckReport(t, out.Bytes()).Decision != "allowed" {
				t.Fatalf("check changed the report: %d, %s", code, stderr.String())
			}
			assertNoRunDirs(t, home)
			for _, mode := range []struct {
				name, input                 string
				tty, json, accept, wantAuth bool
			}{
				{name: "default no", tty: true, input: "\n"},
				{name: "decline JSON", tty: true, json: true, input: "n\n"},
				{name: "accept", tty: true, input: "y\n", wantAuth: true},
				{name: "pipe", input: "y\n"},
				{name: "pipe JSON", input: "y\n", json: true},
				{name: "pipe explicit acceptance", accept: true, wantAuth: true},
			} {
				t.Run(mode.name, func(t *testing.T) {
					var text bytes.Buffer
					in := strings.NewReader(mode.input)
					o := opts
					o.TTY, o.JSON, o.AcceptWarnings = mode.tty, mode.json, mode.accept
					o.Pctx.PipedInput = !mode.tty
					o.Stdin, o.Stderr = in, &text
					auth, r, err := cli.AuthorizeExecute(o)
					msg := text.String()
					if r.Decision != "allowed" || strings.Count(msg, tc.notice) != 1 || strings.Contains(msg, "A2H_PRIVATE_TEST_NAME") || strings.Contains(msg, "synthetic-test-value") {
						t.Fatalf("decision=%s, err=%v, notices=%q", r.Decision, err, msg)
					}
					if mode.tty {
						if strings.Count(msg, "[y/N]") != 1 || strings.Index(msg, "Continue with these limits?") < strings.Index(msg, tc.notice) {
							t.Fatalf("expected a single prompt after the notice: %q", msg)
						}
					} else if int64(in.Len()) != in.Size() || strings.Contains(msg, "[y/N]") || !mode.accept && !strings.Contains(msg, "--accept-warnings") {
						t.Fatalf("unexpected script interaction: %q", msg)
					}
					if !mode.wantAuth {
						if auth != nil || !errors.Is(err, cli.ErrWarningsNotAccepted) {
							t.Fatalf("authorized=%v err=%v", auth != nil, err)
						}
						return
					}
					if err != nil || auth == nil || !auth.AcceptedWarnings || auth.ValidFor(r, auth.Plans) != nil {
						t.Fatalf("missing or invalid authorization: %v, %q", err, msg)
					}
					bare, err := cli.ConfirmWarnings(r, true, false, nil, nil)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := cli.MintAuthorization(r, auth.Plans, bare, o.Host); !errors.Is(err, cli.ErrAcceptanceMismatch) {
						t.Fatal("report-only acceptance authorized additional session risks")
					}
					changed := auth.Plans
					changed.Launch.Risks = adapter.SessionRisks{}
					if !errors.Is(auth.ValidFor(r, changed), runtime.ErrBindingMismatch) {
						t.Fatal("authorization survived the removal of a session risk")
					}
					auth.AcceptedWarnings = false
					if !errors.Is(auth.ValidFor(r, auth.Plans), runtime.ErrAcceptanceRequired) {
						t.Fatal("runtime did not require acceptance for the session risk")
					}
				})
			}
		})
	}
}

func TestStartupLimitsGrokMCPTrust(t *testing.T) {
	opts := startupFixture(t, adapter.HostGrok, adapter.GrokTestedBuild)
	opts.Run.MCPServers = map[string]space.ResolvedMCP{
		"notes": {Transport: "stdio", Command: "test-notes", Tools: []space.ResolvedTool{{Name: "read_note"}}},
	}
	for _, tc := range []struct {
		name, network, input                             string
		accept, trusted, wantLimits, wantTrust, wantAuth bool
	}{
		{name: "only trust", network: "allow", input: "y\n", wantTrust: true, wantAuth: true},
		{name: "trust declined", network: "allow", input: "n\n", wantTrust: true},
		{name: "network declined", network: "deny", input: "n\n", wantLimits: true},
		{name: "network accepted only", network: "deny", input: "y\nn\n", wantLimits: true, wantTrust: true},
		{name: "both accepted", network: "deny", input: "y\ny\n", wantLimits: true, wantTrust: true, wantAuth: true},
		{name: "warning flag alone", network: "deny", input: "\n", accept: true, wantTrust: true},
		{name: "trust flag alone", network: "deny", input: "\n", trusted: true, wantLimits: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			o := opts
			o.Run.Permissions.Network.Default = &tc.network
			o.Stdin, o.Stderr = strings.NewReader(tc.input), &out
			o.AcceptWarnings, o.TrustGrokProject = tc.accept, tc.trusted
			auth, r, err := cli.AuthorizeExecute(o)
			msg := out.String()
			limits, trust := strings.Index(msg, "Continue with these limits?"), strings.Index(msg, "Trust this project")
			wantPrompts := 1
			if tc.wantLimits && tc.wantTrust {
				wantPrompts = 2
			}
			if r.Decision != "allowed_with_warnings" || (limits >= 0) != tc.wantLimits || (trust >= 0) != tc.wantTrust ||
				strings.Count(msg, "[y/N]") != wantPrompts || tc.wantTrust && limits > trust {
				t.Fatalf("decision=%s err=%v prompts=%q", r.Decision, err, msg)
			}
			if tc.wantTrust && (strings.Count(msg, "limit access") != 1 || strings.Index(msg, "limit access") > trust || strings.Contains(msg, "Agent hooks")) {
				t.Fatalf("expected a single tool notice before trust: %q", msg)
			}
			if !tc.wantAuth {
				if auth != nil || err == nil {
					t.Fatalf("authorized without consent: %q", msg)
				}
				return
			}
			if err != nil || auth == nil || !auth.AcceptedWarnings || auth.ValidFor(r, auth.Plans) != nil || auth.Plans.Launch.GrokTrustRoot != o.Pctx.SessionWorkRoot {
				t.Fatalf("missing trust or warning binding: %v, %q", err, msg)
			}
			guard, ok := adapter.ProjectionContent(auth.Plans.Projection, grok.HooksRel)
			if !ok || !bytes.Contains(guard, []byte("PreToolUse")) || !bytes.Contains(guard, []byte("notes__read_note")) {
				t.Fatal("missing Grok MCP tool guard")
			}
		})
	}
}
