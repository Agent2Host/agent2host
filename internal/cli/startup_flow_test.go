package cli_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/cli"
	"github.com/agent2host/agent2host/internal/compatibility"
)

// Keep the fixture's offline capability probe, but exercise the actual
// version policy, assessment, projection, and authorization for each host.
type startupProbe struct {
	adapter.HostAdapter
	version string
}

func (h startupProbe) Probe() (adapter.ProbeResult, error) {
	p, err := h.HostAdapter.Probe()
	p.HostVersion = h.version
	p.Fingerprint = adapter.Fingerprint(p.HostID, p.HostVersion, p.Executable, p.Capabilities.Digest())
	return p, err
}

func startupFixture(t *testing.T, host, version string) cli.AuthorizeOpts {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	reg, run := authorizeFixture(t)
	a, err := reg.Select(host)
	if err != nil {
		t.Fatal(err)
	}
	reg, err = adapter.NewRegistry(startupProbe{a, version})
	if err != nil {
		t.Fatal(err)
	}
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	initGrokTestRepo(t, project)
	return cli.AuthorizeOpts{
		Registry: reg, Host: host, Run: run, Agent2HostVersion: "0.0.0-dev", TTY: true,
		Pctx: adapter.ProjectionContext{UserHome: home, SessionWorkRoot: project},
	}
}

func TestStartupFlowCodexMappedRole(t *testing.T) {
	opts := startupFixture(t, adapter.HostCodex, "codex-cli 0.180.0")
	for _, tc := range []struct {
		name                       string
		tty, json, verbose, accept bool
		wantAuth, wantPrompt       bool
	}{
		{name: "interactive", tty: true, wantAuth: true},
		{name: "verbose", tty: true, verbose: true, wantAuth: true},
		{name: "JSON declined", tty: true, json: true, wantPrompt: true},
		{name: "piped"},
		{name: "piped accepted", accept: true, wantAuth: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			input := strings.NewReader("n\n")
			o := opts
			o.TTY, o.JSON, o.Verbose, o.AcceptWarnings = tc.tty, tc.json, tc.verbose, tc.accept
			o.Pctx.PipedInput = !tc.tty
			o.Stdin, o.Stderr = input, &out
			auth, r, err := cli.AuthorizeExecute(o)
			if r.Decision != "allowed_with_warnings" || r.Activation.ReasonCode != "mapped_activation" {
				t.Fatalf("unexpected report %s, %s: %v", r.Decision, r.Activation.ReasonCode, err)
			}
			if strings.Contains(out.String(), "[y/N]") != tc.wantPrompt || (!tc.wantPrompt && int64(input.Len()) != input.Size()) {
				t.Fatalf("unexpected input consumption or prompt: %q", out.String())
			}
			if !tc.wantAuth {
				if auth != nil || !errors.Is(err, cli.ErrWarningsNotAccepted) {
					t.Fatalf("authorized=%v err=%v", auth != nil, err)
				}
				return
			}
			if err != nil || auth == nil || !auth.AcceptedWarnings || auth.Binding != compatibility.BindingOf(r) ||
				auth.WarningSet != compatibility.WarningSet(r) || auth.Decision != r.Decision {
				t.Fatalf("missing or mismatched authorization: %v, %q", err, out.String())
			}
		})
	}
}

func TestStartupFlowGrokTrustAndNetwork(t *testing.T) {
	opts := startupFixture(t, adapter.HostGrok, adapter.GrokTestedBuild)
	for _, tc := range []struct {
		name, network, input           string
		wantStart, wantTrust, wantAuth bool
	}{
		{name: "trust declined", network: "allow", input: "n\n", wantTrust: true},
		{name: "trust accepted", network: "allow", input: "y\n", wantTrust: true, wantAuth: true},
		{name: "network warning declined", network: "deny", input: "n\n", wantStart: true},
		{name: "network warning accepted only", network: "deny", input: "y\nn\n", wantStart: true, wantTrust: true},
		{name: "both accepted", network: "deny", input: "y\ny\n", wantStart: true, wantTrust: true, wantAuth: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			o := opts
			o.Run.Permissions.Network.Default = &tc.network
			o.Stdin, o.Stderr = strings.NewReader(tc.input), &out
			auth, r, err := cli.AuthorizeExecute(o)
			text := out.String()
			if strings.Count(text, "Continue with these limits?") > 1 || strings.Count(text, "Trust this project") > 1 ||
				strings.Contains(text, "Continue with these limits?") != tc.wantStart ||
				strings.Contains(text, "Trust this project") != tc.wantTrust ||
				strings.Contains(text, "still connect") != tc.wantStart {
				t.Fatalf("unexpected startup questions: %q, %v", text, err)
			}
			if !tc.wantAuth {
				if auth != nil || err == nil {
					t.Fatalf("authorized without consent: %q", text)
				}
				return
			}
			if err != nil || auth == nil || auth.Plans.Launch.GrokTrustRoot != o.Pctx.SessionWorkRoot ||
				auth.WarningSet != compatibility.WarningSet(r) || !auth.AcceptedWarnings {
				t.Fatalf("missing trust or warning binding: %q, %v", text, err)
			}
		})
	}
}

func TestStartupFlowStrictReadStillRefuses(t *testing.T) {
	opts := startupFixture(t, adapter.HostGrok, adapter.GrokTestedBuild)
	allow := "allow"
	opts.Run.Permissions.Network.Default = &allow
	opts.RequireStrictRead, opts.AcceptWarnings, opts.TrustGrokProject = true, true, true
	var out bytes.Buffer
	opts.Stderr = &out
	auth, r, err := cli.AuthorizeExecute(opts)
	if !errors.Is(err, cli.ErrExecuteRefused) || auth != nil || r.Decision != "refused" || strings.Contains(out.String(), "[y/N]") {
		t.Fatalf("authorized=%v decision=%s err=%v output=%q", auth != nil, r.Decision, err, out.String())
	}
}

func TestStartupFlowUnverifiedVersionStillPrompts(t *testing.T) {
	for _, tc := range []struct{ host, version string }{
		{adapter.HostCodex, "codex-cli 9.9.9"},
		{adapter.HostGrok, "grok 2.0.26 [unified]"},
	} {
		opts := startupFixture(t, tc.host, tc.version)
		allow := "allow"
		opts.Run.Permissions.Network.Default = &allow
		var out bytes.Buffer
		opts.Stdin, opts.Stderr = strings.NewReader("\n"), &out
		auth, _, err := cli.AuthorizeExecute(opts)
		if auth != nil || !errors.Is(err, cli.ErrWarningsNotAccepted) || strings.Count(out.String(), "[y/N]") != 1 || strings.Contains(out.String(), "Trust this project") {
			t.Fatalf("%s authorized=%v err=%v output=%q", tc.host, auth != nil, err, out.String())
		}
	}
}

func TestStartupApprovalHookCannotSkipConfirmation(t *testing.T) {
	for _, tc := range []struct{ host, version, config string }{
		{adapter.HostCodex, "codex-cli 0.180.0", ".codex/hooks.json"},
		{adapter.HostClaudeCode, "2.1.285 (Claude Code)", ".claude/settings.json"},
	} {
		t.Run(tc.host, func(t *testing.T) {
			opts := startupFixture(t, tc.host, tc.version)
			allow := "allow"
			opts.Run.Permissions.Network.Default = &allow
			for _, root := range []string{opts.Pctx.UserHome, opts.Pctx.SessionWorkRoot} {
				path := filepath.Join(root, tc.config)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(`{"hooks":{"PermissionRequest":[{"hooks":[{"type":"command","command":"DO_NOT_RUN_THIS"}]}]}}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for _, answer := range []string{"n", "y"} {
				var b bytes.Buffer
				opts.Stdin, opts.Stderr = strings.NewReader(answer+"\n"), &b
				auth, r, err := cli.AuthorizeExecute(opts)
				if strings.Count(b.String(), "[y/N]") != 1 || !strings.Contains(b.String(), "without asking you") || strings.Contains(b.String(), "DO_NOT_RUN_THIS") {
					t.Fatalf("approval warning %q", b.String())
				}
				if answer == "n" {
					if auth != nil || !errors.Is(err, cli.ErrWarningsNotAccepted) {
						t.Fatalf("decline: %v", err)
					}
				} else if err != nil || auth == nil || auth.Plans.Launch.Risks.ApprovalHooks == "" || auth.ValidFor(r, auth.Plans) != nil {
					t.Fatalf("acceptance not bound: %v", err)
				}
			}
			always := "always"
			opts.Run.Approvals.ShellExecute = &always
			opts.AcceptWarnings = true
			var b bytes.Buffer
			opts.Stderr = &b
			auth, r, err := cli.AuthorizeExecute(opts)
			if auth != nil || !errors.Is(err, cli.ErrExecuteRefused) || r.Decision != "refused" || strings.Contains(b.String(), "[y/N]") {
				t.Fatalf("mandatory approval not enforced: %v %s", err, b.String())
			}
		})
	}
}

func TestCodexPersonalAndProjectRules(t *testing.T) {
	o := startupFixture(t, adapter.HostCodex, "codex-cli 0.180.0")
	for _, tc := range []struct {
		root, origin, input string
		confirm, start      bool
	}{
		{o.Pctx.UserHome, "Your saved Codex rules", "n", false, true},
		{o.Pctx.SessionWorkRoot, "Project and user rules", "n", true, false},
		{o.Pctx.SessionWorkRoot, "Project and user rules", "y", true, true},
	} {
		dir := filepath.Join(tc.root, ".codex", "rules")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "demo.rules"), []byte(`prefix_rule(pattern=["PRIVATE_TEST"])`), 0600); err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		input := strings.NewReader(tc.input + "\n")
		o.Stdin, o.Stderr = input, &b
		auth, r, err := cli.AuthorizeExecute(o)
		msg := b.String()
		if !strings.Contains(msg, tc.origin) || strings.Count(msg, "outside the sandbox without asking") != 1 || strings.Contains(msg, "PRIVATE_TEST") ||
			strings.Count(msg, "[y/N]") > 1 || strings.Contains(msg, "[y/N]") != tc.confirm || !tc.confirm && int64(input.Len()) != input.Size() {
			t.Fatalf("unexpected rule notice or prompt: %q", msg)
		}
		if !tc.start {
			if auth != nil || !errors.Is(err, cli.ErrWarningsNotAccepted) {
				t.Fatalf("started after decline: %v", err)
			}
			continue
		}
		if err != nil || auth == nil || auth.ValidFor(r, auth.Plans) != nil || auth.Plans.Launch.Risks.CodexRules.Fingerprint == "" {
			t.Fatalf("missing rule binding: %v, %q", err, msg)
		}
	}
}
