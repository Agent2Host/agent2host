package cli_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/committed"
	"github.com/agent2host/agent2host/internal/cli"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

func TestConfirmWarningsTable(t *testing.T) {
	r := compatibility.Report{
		Decision:          "allowed_with_warnings",
		Agent2HostVersion: "0.0.0-dev",
		Subject:           compatibility.Subject{SystemID: "s", AgentID: "a", Revision: "sha256:1"},
		Adapter:           compatibility.AdapterRef{Version: "0.1.0"},
		Probe:             compatibility.Probe{Fingerprint: "sha256:" + strings.Repeat("a", 64)},
		Activation:        compatibility.Activation{ReasonCode: "mapped_activation"},
	}
	allowed := r
	allowed.Decision = "allowed"
	allowed.Activation.ReasonCode = ""
	refused := r
	refused.Decision = "refused"

	t.Run("allowed no prompt", func(t *testing.T) {
		var errb bytes.Buffer
		acc, err := cli.ConfirmWarnings(allowed, false, false, strings.NewReader(""), &errb)
		if err != nil || !acc.Matches(allowed) || errb.Len() != 0 {
			t.Fatalf("allowed: acc=%+v err=%v stderr=%q", acc, err, errb.String())
		}
	})
	t.Run("refused ignores flag", func(t *testing.T) {
		_, err := cli.ConfirmWarnings(refused, true, true, strings.NewReader("y\n"), ioDiscard{})
		if !errors.Is(err, cli.ErrExecuteRefused) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("warnings non-TTY no flag", func(t *testing.T) {
		var errb bytes.Buffer
		_, err := cli.ConfirmWarnings(r, false, false, strings.NewReader(""), &errb)
		if !errors.Is(err, cli.ErrWarningsNotAccepted) || !strings.Contains(errb.String(), "--accept-warnings") {
			t.Fatalf("err=%v stderr=%q", err, errb.String())
		}
	})
	t.Run("warnings flag", func(t *testing.T) {
		acc, err := cli.ConfirmWarnings(r, true, false, strings.NewReader(""), ioDiscard{})
		if err != nil || !acc.Matches(r) {
			t.Fatalf("acc=%+v err=%v", acc, err)
		}
	})
	t.Run("warnings TTY yes", func(t *testing.T) {
		var errb bytes.Buffer
		acc, err := cli.ConfirmWarnings(r, false, true, strings.NewReader("yes\n"), &errb)
		if err != nil || !acc.Matches(r) || !strings.Contains(errb.String(), "standard interface") || !strings.Contains(errb.String(), "Start this session?") {
			t.Fatalf("acc=%+v err=%v stderr=%q", acc, err, errb.String())
		}
	})
	t.Run("warnings TTY no", func(t *testing.T) {
		_, err := cli.ConfirmWarnings(r, false, true, strings.NewReader("n\n"), ioDiscard{})
		if !errors.Is(err, cli.ErrWarningsNotAccepted) {
			t.Fatalf("got %v", err)
		}
	})
}

type ioDiscard struct{}

func (ioDiscard) Write(p []byte) (int, error) { return len(p), nil }

func TestAcceptanceMismatchInvalidates(t *testing.T) {
	r := compatibility.Report{
		Decision:          "allowed_with_warnings",
		Agent2HostVersion: "0.0.0-dev",
		Subject:           compatibility.Subject{SystemID: "s", AgentID: "a", Revision: "sha256:1"},
		Adapter:           compatibility.AdapterRef{Version: "0.1.0"},
		Probe:             compatibility.Probe{Fingerprint: "sha256:" + strings.Repeat("a", 64)},
		Activation:        compatibility.Activation{ReasonCode: "mapped_activation"},
	}
	acc, err := cli.ConfirmWarnings(r, true, false, nil, ioDiscard{})
	if err != nil {
		t.Fatal(err)
	}
	changed := r
	changed.Probe.Fingerprint = "sha256:" + strings.Repeat("b", 64)
	if acc.Matches(changed) {
		t.Fatal("changed fingerprint must invalidate acceptance")
	}
	sameObject := r
	if !acc.Matches(sameObject) {
		t.Fatal("new object with same binding must still match")
	}
	_, err = cli.MintAuthorization(changed, adapter.Plans{}, acc, "codex")
	if !errors.Is(err, cli.ErrAcceptanceMismatch) {
		t.Fatalf("got %v", err)
	}
}

func TestAuthorizeExecuteCodexAllowedBaseline(t *testing.T) {
	reg, run := authorizeFixture(t)
	auth, report, err := cli.AuthorizeExecute(cli.AuthorizeOpts{
		Registry:          reg,
		Host:              adapter.HostCodex,
		Run:               run,
		Agent2HostVersion: "0.0.0-dev",
		AcceptWarnings:    true,
		Stderr:            ioDiscard{},
	})
	if err != nil || auth == nil || report.Decision == "refused" {
		t.Fatalf("codex baseline should authorize, auth=%+v err=%v decision=%s", auth, err, report.Decision)
	}
}

func initGrokTestRepo(t *testing.T, root string) {
	t.Helper()
	for _, name := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(root, ".git", name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestGrokProjectTrustNeedsSeparateConfirmation(t *testing.T) {
	reg, run := authorizeFixture(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(root, "package")
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	initGrokTestRepo(t, root)
	for _, tt := range []struct {
		name           string
		acceptWarnings bool
		input          string
		allow          bool
	}{
		{"warning flag only", true, "", false},
		{"default no", true, "\n", false},
		{"declined", true, "n\n", false},
		{"warning answer only", false, "yes\n", false},
		{"trust accepted", true, "Y\n", true},
		{"both accepted", false, "y\nyes\n", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var prompts bytes.Buffer
			auth, _, err := cli.AuthorizeExecute(cli.AuthorizeOpts{
				Registry: reg, Host: adapter.HostGrok, Run: run,
				Pctx:              adapter.ProjectionContext{SessionWorkRoot: project},
				Agent2HostVersion: "0.0.0-dev", AcceptWarnings: tt.acceptWarnings,
				TTY: true, Stdin: strings.NewReader(tt.input), Stderr: &prompts,
			})
			for _, want := range []string{fmt.Sprintf("%q", project), fmt.Sprintf("%q", root), "main checkout", "configured Git hooks", "Trust this project in Grok for this session? [y/N]"} {
				if !strings.Contains(prompts.String(), want) {
					t.Fatalf("missing %q: %s, err=%v", want, prompts.String(), err)
				}
			}
			if !tt.allow {
				if auth != nil || err == nil {
					t.Fatalf("without trust: authorized=%v err=%v", auth != nil, err)
				}
				return
			}
			if err != nil || auth == nil || auth.Plans.Launch.GrokTrustRoot != root {
				t.Fatalf("with trust: authorized=%v err=%v", auth != nil, err)
			}
			if digest, err := adapter.DigestPlans(auth.Plans); err != nil || digest != auth.PlansDigest {
				t.Fatalf("approval was not bound to the trusted plans: %v", err)
			}
		})
	}
}

type grokTrustAnswer func()

func (beforeAnswer grokTrustAnswer) Read(p []byte) (int, error) {
	beforeAnswer()
	return copy(p, "y\n"), nil
}

func TestGrokTrustScopeChangedDuringPrompt(t *testing.T) {
	reg, run := authorizeFixture(t)
	root := t.TempDir()
	project := filepath.Join(root, "package")
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	auth, report, err := cli.AuthorizeExecute(cli.AuthorizeOpts{
		Registry: reg, Host: adapter.HostGrok, Run: run,
		Pctx:              adapter.ProjectionContext{SessionWorkRoot: project},
		Agent2HostVersion: "0.0.0-dev", AcceptWarnings: true, TTY: true, Stderr: ioDiscard{},
		Stdin: grokTrustAnswer(func() {
			initGrokTestRepo(t, root)
		}),
	})
	if auth != nil || report.Decision != "refused" || !errors.Is(err, cli.ErrExecuteRefused) || !strings.Contains(err.Error(), "scope changed") {
		t.Fatalf("authorized=%v err=%v decision=%s", auth != nil, err, report.Decision)
	}
}

func TestCLITrustGrokProjectFlagScope(t *testing.T) {
	for _, args := range [][]string{
		{"run", "s/a", "--host", "codex"},
		{"check", "s/a", "--host", "grok"},
		{"clean", "--host-state", "--host", "grok"},
		{"list"},
	} {
		var out, errb bytes.Buffer
		code := cli.Main(append([]string{"a2h", "--trust-grok-project"}, args...), &out, &errb)
		if code != cli.ExitUsage || out.Len() != 0 || !strings.Contains(errb.String(), "--trust-grok-project is only valid with run --host grok") {
			t.Errorf("%v: code=%d stdout=%q stderr=%q", args, code, out.String(), errb.String())
		}
	}
}

func TestAuthorizeExecuteCodexNonTTYRequiresAcceptWarnings(t *testing.T) {
	reg, run := authorizeFixture(t)
	auth, report, err := cli.AuthorizeExecute(cli.AuthorizeOpts{
		Registry:          reg,
		Host:              adapter.HostCodex,
		Run:               run,
		Agent2HostVersion: "0.0.0-dev",
		Stderr:            ioDiscard{},
	})
	if report.Decision == "allowed_with_warnings" {
		if auth != nil || err == nil {
			t.Fatalf("non-TTY must not authorize warnings without --accept-warnings, auth=%v err=%v", auth, err)
		}
		return
	}
	if err != nil || auth == nil || report.Decision == "refused" {
		t.Fatalf("codex baseline should allow or warn, auth=%v err=%v decision=%s", auth, err, report.Decision)
	}
}

func TestAuthorizeExecuteRefusedNoAuth(t *testing.T) {
	reg, run := authorizeFixture(t)
	req := true
	run.Sandbox = &decode.Sandbox{Required: &req}
	auth, report, err := cli.AuthorizeExecute(cli.AuthorizeOpts{
		Registry:          reg,
		Host:              adapter.HostKiro,
		Run:               run,
		Agent2HostVersion: "0.0.0-dev",
		AcceptWarnings:    true,
		TTY:               true,
		Stdin:             strings.NewReader("y\n"),
		Stderr:            ioDiscard{},
	})
	if !errors.Is(err, cli.ErrExecuteRefused) || auth != nil || report.Decision != "refused" {
		t.Fatalf("auth=%v err=%v decision=%s", auth, err, report.Decision)
	}
}

func TestAuthorizeExecuteAllowedNoFakeConfirm(t *testing.T) {
	reg, run := authorizeFixture(t)
	auth, report, err := cli.AuthorizeExecute(cli.AuthorizeOpts{
		Registry:          reg,
		Host:              adapter.HostClaudeCode,
		Run:               run,
		Agent2HostVersion: "0.0.0-dev",
		AcceptWarnings:    true,
	})
	if err != nil || auth == nil || report.Decision == "refused" {
		t.Fatalf("auth=%+v err=%v decision=%s", auth, err, report.Decision)
	}
}

func TestCLIForceAndYesRejected(t *testing.T) {
	var out, errb bytes.Buffer
	for _, flag := range []string{"--force", "--yes"} {
		code := cli.Main([]string{"a2h", flag, "check", "s/a", "--host", "codex"}, &out, &errb)
		if code != cli.ExitUsage || !strings.Contains(errb.String(), "--accept-warnings") {
			t.Fatalf("%s: code=%d stderr=%q", flag, code, errb.String())
		}
	}
}

func TestCLICheckRejectsAcceptWarnings(t *testing.T) {
	var out, errb bytes.Buffer
	code := cli.Main([]string{"a2h", "--home", t.TempDir(), "--json", "--accept-warnings", "check", "fm/demo", "--host", "claude-code"}, &out, &errb)
	if code != cli.ExitUsage || out.Len() != 0 || !strings.Contains(errb.String(), "--accept-warnings is not valid with check") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), errb.String())
	}
}

func authorizeFixture(t *testing.T) (*adapter.Registry, *space.ResolvedAgentRun) {
	t.Helper()
	src := t.TempDir()
	for _, dir := range []string{"agents", "sops", "skills"} {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(src, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("system.json", `{"schema_version":"agent2host/v1alpha2","kind":"AgentSystem","id":"launch-ok","name":"Launch ok","description":"Authorize fixture.","version":"0.1.0","work_root":{"mode":"invocation"},"agents":["./agents/plain-agent.agent.json"],"skills":{"plain-skill":{"name":"Plain skill","description":"Launch fixture skill.","document":"./skills/plain.skill.md"}}}`)
	write("agents/plain-agent.agent.json", `{"schema_version":"agent2host/v1alpha1","kind":"Agent","id":"plain-agent","name":"Plain agent","description":"Launch fixture agent.","sop":"./sops/plain.sop.md","skills":["plain-skill"],"permissions":{"filesystem":{"read":["working_directory"],"write":["working_directory"]},"network":{"default":"deny"}},"approvals":{"shell_execute":"on_boundary"}}`)
	write("sops/plain.sop.md", "# Plain\n")
	write("skills/plain.skill.md", "# Plain skill\n")
	home := t.TempDir()
	sp, err := space.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Register(src); err != nil {
		t.Fatal(err)
	}
	run, err := sp.Resolve("launch-ok", "plain-agent", "")
	if err != nil {
		t.Fatal(err)
	}
	reg := committed.New(
		stubHostPath,
		func(string) (string, error) { return "1.0.0-test", nil },
	)
	return reg, run
}
