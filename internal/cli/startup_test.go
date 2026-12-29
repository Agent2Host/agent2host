package cli

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

func TestStartupVersionEvidence(t *testing.T) {
	for _, tc := range []struct {
		host, version string
		known         bool
	}{
		{adapter.HostGrok, adapter.GrokTestedBuild, true},
		{adapter.HostGrok, "grok 2.0.26 [unified]", false},
		{adapter.HostGrok, "2.0.25-test", false},
		{adapter.HostCodex, "codex-cli 0.180.0", true},
		{adapter.HostCodex, "0.180.0-test", false},
		{adapter.HostCodex, "unknown", false},
		{adapter.HostClaudeCode, "2.1.358 (Claude Code)", true},
		{adapter.HostKiro, "kiro-cli 2.21.0", true},
		{adapter.HostAntigravityCLI, "Antigravity CLI 1.6.4", false},
	} {
		if knownStartupVersion(tc.host, tc.version) != tc.known {
			t.Errorf("%s %s", tc.host, tc.version)
		}
	}
}

func TestSessionFindingsStayVisibleAndRequireReview(t *testing.T) {
	req := compatibility.Requirement{}
	r := compatibility.Evaluate(compatibility.Envelope{Host: compatibility.HostRef{ID: adapter.HostCodex, Version: "codex-cli 0.180.0"}}, req, compatibility.Assessment{})
	r.Decision = "allowed_with_warnings"
	r.Activation = compatibility.Activation{Mode: "primary_mapped", Confidence: "documented", RequirementResult: "degraded", ReasonCode: "mapped_activation"}
	r.Security.Permissions = compatibility.PolicyRow{RequirementResult: "satisfied", Enforcement: "host_enforced"}
	r.Security.Sandbox = r.Security.Permissions
	r.Security.Approvals = r.Security.Permissions
	run := &space.ResolvedAgentRun{}
	if !reviewStartup(run, r, nil, adapter.SessionRisksFor(run, r)).routine {
		t.Fatal("mapped role alone should not prompt")
	}
	const note = "A local hook may approve commands."
	v := reviewStartup(run, r, []string{note, note}, adapter.SessionRisksFor(run, r))
	if v.routine || len(v.limits) != 1 || v.limits[0] != note {
		t.Fatalf("session notice %#v", v)
	}
	r.Security.SecretIsolation.Items = []compatibility.SecretIsolationItem{{Consumer: "/hooks/pre", Target: "SENSITIVE_NAME", Scope: "agent", Enforcement: "unknown", RequirementResult: "satisfied"}}
	v = reviewStartup(run, r, nil, adapter.SessionRisksFor(run, r))
	var b bytes.Buffer
	v.print(&b)
	printCompatibilityDetails(&b, r, false)
	if v.routine || !strings.Contains(b.String(), "credentials") || strings.Contains(b.String(), "SENSITIVE_NAME") {
		t.Fatalf("credentials %q", b.String())
	}
	if strings.Contains(b.String(), "insufficient_evidence") {
		t.Fatal("undeclared output produced a warning")
	}
}

type failedPromptWriter struct{}

func (failedPromptWriter) Write([]byte) (int, error) { return 0, errors.New("prompt not displayed") }

func TestWarningPromptMustBeDisplayed(t *testing.T) {
	for _, out := range []io.Writer{nil, failedPromptWriter{}} {
		in := strings.NewReader("y\n")
		if _, err := ConfirmWarnings(compatibility.Report{Decision: "allowed_with_warnings"}, false, true, in, out); err == nil || in.Len() != 2 {
			t.Fatal("accepted a hidden prompt")
		}
	}
}

func TestStartupProblemKeepsOriginalDiagnosticsAvailable(t *testing.T) {
	prefix := adapter.ErrLoadCheck.Error() + ": "
	for _, tc := range []struct{ host, raw, want string }{
		{adapter.HostKiro, prefix + `Kiro could not check the agent file: "validate --path /temporary/agent.json" failed: error: You are not logged in, please log in with kiro-cli login`, "kiro-cli login"},
		{adapter.HostKiro, prefix + `Kiro could not check the agent file: "validate --path /temporary/agent.json" did not finish within 15s`, "timed out"},
		{adapter.HostGrok, prefix + "Grok could not inspect the session configuration with its sandbox: exit status 1", "sandbox"},
		{adapter.HostGrok, prefix + "Grok requires bubblewrap and kernel support for its Linux sandbox", "bubblewrap"},
		{adapter.HostCodex, adapter.ErrSessionConflict.Error() + ": conflict at /project/.codex/config.toml", "/project/.codex/config.toml"},
	} {
		msg := startupProblem(tc.host, tc.raw, false)
		if !strings.Contains(msg, tc.want) || strings.Contains(msg, "/temporary/") || strings.Contains(msg, "adapter:") {
			t.Errorf("unhelpful diagnostic %q", msg)
		}
		if got := startupProblem(tc.host, tc.raw, true); got != tc.raw {
			t.Errorf("verbose diagnostic %q", got)
		}
	}
}

func TestToolIsolationWarningAlongsideOtherLimits(t *testing.T) {
	r := compatibility.Report{Decision: "allowed_with_warnings", Host: compatibility.HostRef{ID: adapter.HostCodex, Version: "codex-cli 0.180.0"}}
	r.Security.MCPToolIsolation.Items = []compatibility.MCPIsolationItem{
		{ServerID: "one", RequirementResult: "degraded"},
		{ServerID: "two", RequirementResult: "degraded"},
	}
	v := reviewStartup(&space.ResolvedAgentRun{}, r, []string{"Other limit."}, adapter.SessionRisks{})
	text := strings.Join(v.limits, "\n")
	if v.routine || !v.needsReview || !strings.Contains(text, "Other limit.") || strings.Count(text, "tools this Agent did not request") != 1 {
		t.Fatalf("lost or repeated tool isolation notice: %s", text)
	}
	r.Decision = "refused"
	r.Security.MCPToolIsolation.Items[0].RequirementResult = "unknown"
	var b bytes.Buffer
	printReportRefusalReasons(&b, r, nil)
	if !strings.Contains(b.String(), "MCP isolation one") {
		t.Fatal(b.String())
	}
}

func TestSessionAcceptanceBindsRisks(t *testing.T) {
	r := compatibility.Report{Decision: "allowed", Probe: compatibility.Probe{Fingerprint: "fixture"}}
	risks := adapter.SessionRisks{ApprovalHooks: "approved-source"}
	acc, err := confirmSession(r, risks, false, true, strings.NewReader("yes\n"), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	p := adapter.Plans{Launch: adapter.LaunchPlan{Risks: risks, Executable: "fixture"}}
	auth, err := MintAuthorization(r, p, acc, adapter.HostCodex)
	if err != nil || !auth.AcceptedWarnings || auth.ValidFor(r, p) != nil {
		t.Fatalf("confirmed launch failed: %v", err)
	}
	for _, different := range []adapter.SessionRisks{{}, {ApprovalHooks: "changed-source"}, {SharedCredentials: true}} {
		p.Launch.Risks = different
		if _, err := MintAuthorization(r, p, acc, adapter.HostCodex); !errors.Is(err, ErrAcceptanceMismatch) || auth.ValidFor(r, p) == nil {
			t.Fatal("accepted a different risk set")
		}
	}
}

func TestOmittedHooksDoNotShareCredentials(t *testing.T) {
	r := compatibility.Report{Decision: "allowed"}
	const ref = "/hooks/agent_stop/0"
	r.Security.SecretIsolation.Items = []compatibility.SecretIsolationItem{{Consumer: ref, Scope: "agent", Enforcement: "unknown"}}
	r.Capabilities.Hooks.Items = []compatibility.HookItem{{Ref: ref, Disposition: "omit"}}
	if adapter.SessionRisksFor(nil, r).RequiresConfirmation() {
		t.Fatal("unused hook credential produced a warning")
	}
	r.Capabilities.Hooks.Items[0].Disposition = "include"
	if !adapter.SessionRisksFor(nil, r).SharedCredentials {
		t.Fatal("shared hook credential not disclosed")
	}
}

func TestCodexRuleConsentOnAllowedReport(t *testing.T) {
	r := compatibility.Report{Decision: "allowed", Host: compatibility.HostRef{ID: adapter.HostCodex}, Probe: compatibility.Probe{Fingerprint: "fixture"}}
	for _, rules := range []adapter.CodexRules{
		{User: true, Fingerprint: "personal"}, {Project: true, Fingerprint: "project"},
		{System: true, Fingerprint: "system"}, {User: true, Project: true, Fingerprint: "both"},
	} {
		risks := adapter.SessionRisks{CodexRules: rules}
		want := rules.Project || rules.System
		view := reviewStartup(&space.ResolvedAgentRun{}, r, nil, risks)
		if view.needsReview != want || len(view.limits) != 1 {
			t.Fatalf("review=%+v for %+v", view, rules)
		}
		acc, err := confirmSession(r, risks, false, false, nil, io.Discard)
		if want {
			if !errors.Is(err, ErrWarningsNotAccepted) {
				t.Fatalf("script started without consent: %+v", rules)
			}
			acc, err = confirmSession(r, risks, true, false, nil, io.Discard)
		}
		if err != nil {
			t.Fatal(err)
		}
		p := adapter.Plans{Launch: adapter.LaunchPlan{Risks: risks, Executable: "fixture"}}
		auth, err := MintAuthorization(r, p, acc, adapter.HostCodex)
		if err != nil || auth.AcceptedWarnings != want || auth.ValidFor(r, p) != nil {
			t.Fatalf("wrong consent: %+v %v", rules, err)
		}
		auth.AcceptedWarnings = false
		if (auth.ValidFor(r, p) != nil) != want {
			t.Fatalf("missing runtime consent check: %+v", rules)
		}
		p.Launch.Risks.CodexRules.Fingerprint = "changed"
		if _, err := MintAuthorization(r, p, acc, adapter.HostCodex); !errors.Is(err, ErrAcceptanceMismatch) {
			t.Fatal("accepted changed rules")
		}
	}
}
