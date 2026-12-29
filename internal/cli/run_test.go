package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter/committed"
	"github.com/agent2host/agent2host/internal/cli"
	"github.com/agent2host/agent2host/internal/source/fixtures"
)

func TestCLIRunJSONLaunchesStub(t *testing.T) {
	home, stub := registerLaunchRun(t)
	restore := cli.SetCheckHostsForTest(committed.New(
		func(string) (string, error) { return stub, nil },
		func(string) (string, error) { return "1.0.0-test", nil },
	))
	defer restore()

	var out, errb bytes.Buffer
	code := cli.Main([]string{"a2h", "--home", home, "--json", "--accept-warnings", "run", "launch-ok/plain-agent", "--host", "claude-code"}, &out, &errb)
	if code != 0 {
		t.Fatalf("run %d: %s\n%s", code, errb.String(), out.String())
	}
	var doc struct {
		Kind   string `json:"kind"`
		Report struct {
			Decision string `json:"decision"`
		} `json:"report"`
		Outcome struct {
			Class    string `json:"class"`
			ExitCode int    `json:"exit_code"`
			RunID    string `json:"run_id"`
		} `json:"outcome"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("%s: %v", out.String(), err)
	}
	if doc.Kind != "run" || doc.Report.Decision == "refused" || doc.Outcome.Class != "host_process" || doc.Outcome.ExitCode != 0 {
		t.Fatalf("%+v", doc)
	}
	if strings.Contains(out.String(), "token-value") || strings.Contains(errb.String(), "token-value") {
		t.Fatal("secret values must not appear")
	}
	if _, err := os.Stat(filepath.Join(home, "runs", doc.Outcome.RunID)); err == nil {
		t.Fatal("successful run must not leave a temporary run workspace")
	}
	if _, err := os.Stat(filepath.Join(home, "CLAUDE.md")); err == nil {
		t.Fatal("run must not write CLAUDE.md at home root")
	}
	rec, err := os.ReadFile(filepath.Join(home, "records", doc.Outcome.RunID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rec, []byte("token-value")) || bytes.Contains(rec, []byte("audit-value")) {
		t.Fatalf("record leaked secrets: %s", rec)
	}
}

func TestCLIRunDefaultUsesHumanSessionMessages(t *testing.T) {
	home, stub := registerLaunchRun(t)
	restore := cli.SetCheckHostsForTest(committed.New(
		func(string) (string, error) { return stub, nil },
		func(string) (string, error) { return "1.0.0-test", nil },
	))
	defer restore()

	var out, errb bytes.Buffer
	code := cli.Main([]string{"a2h", "--home", home, "--accept-warnings", "run", "launch-ok/plain-agent", "--host", "claude-code"}, &out, &errb)
	if code != cli.ExitOK {
		t.Fatalf("run %d: stdout=%q stderr=%q", code, out.String(), errb.String())
	}
	for _, want := range []string{"Starting plain-agent in Claude Code…", "host-ok", "Session ended."} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("stdout missing %q: %q", want, out.String())
		}
	}
	if !strings.Contains(errb.String(), "This session can read files outside your project folder.") {
		t.Fatalf("startup read notice missing: %q", errb.String())
	}
	for _, internal := range []string{"decision:", "run:", "class:", "exit:"} {
		if strings.Contains(out.String(), internal) || strings.Contains(errb.String(), internal) {
			t.Fatalf("default output leaked internal field %q: stdout=%q stderr=%q", internal, out.String(), errb.String())
		}
	}
}

func TestCLIRunRejectsJSONAndVerboseTogether(t *testing.T) {
	var out, errb bytes.Buffer
	code := cli.Main([]string{"a2h", "--json", "--verbose", "run", "s/a", "--host", "claude-code"}, &out, &errb)
	if code != cli.ExitUsage || !strings.Contains(errb.String(), "--json and --verbose cannot be used together") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), errb.String())
	}
}

func TestCLIRunUnexpectedHostExitUsesHumanMessage(t *testing.T) {
	home, _ := registerLaunchRun(t)
	failingHost := filepath.Join(t.TempDir(), "host-fails")
	if err := os.WriteFile(failingHost, []byte("#!/bin/sh\nexit 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	restore := cli.SetCheckHostsForTest(committed.New(
		func(string) (string, error) { return failingHost, nil },
		func(string) (string, error) { return "1.0.0-test", nil },
	))
	defer restore()

	var out, errb bytes.Buffer
	code := cli.Main([]string{"a2h", "--home", home, "--accept-warnings", "run", "launch-ok/plain-agent", "--host", "claude-code"}, &out, &errb)
	if code != cli.ExitHostProcess {
		t.Fatalf("exit code = %d, want %d; stdout=%q stderr=%q", code, cli.ExitHostProcess, out.String(), errb.String())
	}
	if !strings.Contains(errb.String(), "Session ended unexpectedly. Run again with --verbose if you need details.") {
		t.Fatalf("unexpected-exit message missing: %q", errb.String())
	}
	if strings.Contains(errb.String(), "exit:") || strings.Contains(errb.String(), "run:") {
		t.Fatalf("default error leaked internal details: %q", errb.String())
	}
}

func TestCLIRunClubFAQScopedSecrets(t *testing.T) {
	home, stub := registerLaunchRun(t)
	restore := cli.SetCheckHostsForTest(committed.New(
		func(string) (string, error) { return stub, nil },
		func(string) (string, error) { return "1.0.0-test", nil },
	))
	defer restore()
	t.Setenv("A2H_TEST_TOKEN", "token-value-must-not-be-recorded")
	t.Setenv("A2H_TEST_HOOK_TOKEN", "audit-value-must-not-be-recorded")
	var out, errb bytes.Buffer
	code := cli.Main([]string{"a2h", "--home", home, "--json", "--accept-warnings", "run", "launch-ok/plain-agent", "--host", "codex"}, &out, &errb)
	if code != 0 {
		t.Fatalf("scoped MCP/hook secrets must run, got %d:\n%s\n%s", code, errb.String(), out.String())
	}
	if strings.Contains(out.String(), "token-value-must-not") || strings.Contains(out.String(), "audit-value-must-not") {
		t.Fatal("secret values leaked")
	}
	var doc struct {
		Report struct {
			Decision string `json:"decision"`
		} `json:"report"`
		Outcome struct {
			Class string `json:"class"`
			RunID string `json:"run_id"`
		} `json:"outcome"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Report.Decision == "refused" || doc.Outcome.Class != "host_process" {
		t.Fatalf("%+v", doc)
	}
	if _, err := os.Stat(filepath.Join(home, "runs", doc.Outcome.RunID)); err == nil {
		t.Fatal("successful run must not leave a temporary run workspace")
	}
	rec, err := os.ReadFile(filepath.Join(home, "records", doc.Outcome.RunID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rec, []byte("token-value")) || bytes.Contains(rec, []byte("audit-value")) {
		t.Fatalf("record leaked secrets: %s", rec)
	}
}

func TestCLIRunNativeArgsRejected(t *testing.T) {
	var out, errb bytes.Buffer
	code := cli.Main([]string{"a2h", "--home", t.TempDir(), "run", "s/a", "--host", "claude-code", "--", "--danger"}, &out, &errb)
	if code != cli.ExitUsage || !strings.Contains(errb.String(), "native args") {
		t.Fatalf("code=%d stderr=%q", code, errb.String())
	}
}

func TestCLIRunVerboseShowsDetailsAfterUnexpectedExit(t *testing.T) {
	home, _ := registerLaunchRun(t)
	failingHost := filepath.Join(t.TempDir(), "host-fails")
	if err := os.WriteFile(failingHost, []byte("#!/bin/sh\nexit 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	restore := cli.SetCheckHostsForTest(committed.New(
		func(string) (string, error) { return failingHost, nil },
		func(string) (string, error) { return "1.0.0-test", nil },
	))
	defer restore()

	var out, errb bytes.Buffer
	code := cli.Main([]string{"a2h", "--home", home, "--verbose", "--accept-warnings", "run", "launch-ok/plain-agent", "--host", "claude-code"}, &out, &errb)
	if code != cli.ExitHostProcess {
		t.Fatalf("exit code = %d, want %d; stdout=%q stderr=%q", code, cli.ExitHostProcess, out.String(), errb.String())
	}
	for _, want := range []string{"Session ended unexpectedly.", "Details:", "exit: 2"} {
		if !strings.Contains(errb.String(), want) {
			t.Fatalf("verbose unexpected-exit missing %q: %q", want, errb.String())
		}
	}
	if strings.Contains(out.String(), "Details:") {
		t.Fatalf("details must stay on stderr: %q", out.String())
	}
}

func TestCLIRunMissingHostCapabilitiesRefuses(t *testing.T) {
	home, stub := registerOfficialRun(t, "dev-studio")
	restore := cli.SetCheckHostsForTest(committed.New(
		func(string) (string, error) { return stub, nil },
		func(string) (string, error) { return "9.9.9-unverified", nil },
	))
	defer restore()
	var out, errb bytes.Buffer
	code := cli.Main([]string{"a2h", "--home", home, "run", "dev-studio/code-reviewer", "--host", "claude-code"}, &out, &errb)
	if code != cli.ExitRefused {
		t.Fatalf("host without launch capabilities must refuse run, got %d stdout=%s stderr=%s", code, out.String(), errb.String())
	}
	if !strings.Contains(errb.String(), "Not started. This Host cannot meet this Agent's requirements.") {
		t.Fatalf("human refuse message missing: stdout=%q stderr=%q", out.String(), errb.String())
	}
	if strings.Contains(out.String(), "Starting") || strings.Contains(errb.String(), "Starting") {
		t.Fatalf("refused run must not start a Host: stdout=%q stderr=%q", out.String(), errb.String())
	}
	assertNoRunDirs(t, home)
}

func TestCLIRunUnknownVersionWithCapabilitiesWarns(t *testing.T) {
	home, stub := registerLaunchRun(t)
	capable := filepath.Join(t.TempDir(), "claude")
	script := "#!/bin/sh\nif [ \"$1\" = \"--help\" ] || [ \"$1\" = \"--help-all\" ]; then\n  echo '--agent --settings --add-dir --allowedTools --disallowedTools --mcp-config --strict-mcp-config'\n  exit 0\nfi\nexec " + stub + " \"$@\"\n"
	if err := os.WriteFile(capable, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	restore := cli.SetCheckHostsForTest(committed.New(
		func(string) (string, error) { return capable, nil },
		func(string) (string, error) { return "9.9.9", nil },
	))
	defer restore()
	t.Setenv("A2H_TEST_TOKEN", "token-value-must-not-be-recorded")
	t.Setenv("A2H_TEST_HOOK_TOKEN", "audit-value-must-not-be-recorded")
	var out, errb bytes.Buffer
	code := cli.Main([]string{"a2h", "--home", home, "--json", "--accept-warnings", "run", "launch-ok/plain-agent", "--host", "claude-code"}, &out, &errb)
	if code != 0 {
		t.Fatalf("unknown version with required capabilities must be allowed with warnings, got %d stdout=%s stderr=%s", code, out.String(), errb.String())
	}
}

func TestCLIRunAntigravityRequiredSandboxRefusesEvenWithAcceptWarnings(t *testing.T) {
	home, stub := registerOfficialRun(t, "ops-desk")
	restore := cli.SetCheckHostsForTest(committed.New(
		func(string) (string, error) { return stub, nil },
		func(string) (string, error) { return "1.0.0-test", nil },
	))
	defer restore()
	var out, errb bytes.Buffer
	code := cli.Main([]string{"a2h", "--home", home, "--json", "--accept-warnings", "run", "ops-desk/deploy-guard", "--host", "antigravity-cli"}, &out, &errb)
	if code != cli.ExitRefused {
		t.Fatalf("required Antigravity sandbox must refuse run even with --accept-warnings, got %d stdout=%s stderr=%s", code, out.String(), errb.String())
	}
	if strings.Contains(out.String(), "Starting") || strings.Contains(errb.String(), "Starting") {
		t.Fatalf("refused run must not start a Host: stdout=%q stderr=%q", out.String(), errb.String())
	}
	assertNoRunDirs(t, home)
}

func TestCLIRunRefusedNoLaunch(t *testing.T) {
	home, _ := registerOfficialRun(t, "dev-studio")
	restore := cli.SetCheckHostsForTest(committed.New(
		func(string) (string, error) { return "", os.ErrNotExist },
		func(string) (string, error) { return "", os.ErrNotExist },
	))
	defer restore()
	var out, errb bytes.Buffer
	code := cli.Main([]string{"a2h", "--home", home, "--json", "run", "dev-studio/code-reviewer", "--host", "claude-code"}, &out, &errb)
	if code != cli.ExitRefused {
		t.Fatalf("code %d %s", code, out.String())
	}
	if strings.Contains(out.String(), `"kind": "run"`) && strings.Contains(out.String(), `"decision": "refused"`) {
		return
	}
	if !strings.Contains(out.String(), "refused") && !strings.Contains(errb.String(), "refused") && !strings.Contains(errb.String(), "unsupported") {
		t.Fatalf("stdout=%s stderr=%s", out.String(), errb.String())
	}
	assertNoRunDirs(t, home)
}

func TestCLIRunWarningsNotAcceptedLeavesNoRunDir(t *testing.T) {
	home, stub := registerOfficialRun(t, "dev-studio")
	restore := cli.SetCheckHostsForTest(committed.New(
		func(string) (string, error) { return stub, nil },
		func(string) (string, error) { return "1.0.0-test", nil },
	))
	defer restore()
	var out, errb bytes.Buffer
	code := cli.Main([]string{"a2h", "--home", home, "--json", "run", "dev-studio/code-reviewer", "--host", "codex"}, &out, &errb)
	if code == 0 {
		t.Fatalf("expected a refused or unaccepted warning run, got success: %s", out.String())
	}
	assertNoRunDirs(t, home)
}

func TestCLICheckLeavesNoRunDir(t *testing.T) {
	home, stub := registerOfficialRun(t, "dev-studio")
	restore := cli.SetCheckHostsForTest(committed.New(
		func(string) (string, error) { return stub, nil },
		func(string) (string, error) { return "1.0.0-test", nil },
	))
	defer restore()
	var out, errb bytes.Buffer
	code := cli.Main([]string{"a2h", "--home", home, "--json", "check", "dev-studio/code-reviewer", "--host", "claude-code"}, &out, &errb)
	if code != 0 && code != cli.ExitRefused {
		t.Fatalf("check %d: %s %s", code, out.String(), errb.String())
	}
	assertNoRunDirs(t, home)
}

func assertNoRunDirs(t *testing.T, home string) {
	t.Helper()
	dir := filepath.Join(home, "runs")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("runs/ must be empty, found %d entries", len(entries))
	}
}

// Without a terminal, Kiro's engine v2 first opens the default agent, which
// starts the project's own tool servers.
func TestCLIRunKiroEngineFollowsTheInput(t *testing.T) {
	home, _ := registerLaunchRun(t)
	stub := filepath.Join(t.TempDir(), "kiro-cli")
	if err := os.WriteFile(stub, []byte(stubHostScript(`echo "args: $*"`)), 0o755); err != nil {
		t.Fatal(err)
	}
	restore := cli.SetCheckHostsForTest(committed.New(
		func(string) (string, error) { return stub, nil },
		func(string) (string, error) { return "1.0.0-test", nil },
	))
	defer restore()
	for terminal, engine := range map[bool]string{true: "v2", false: "v1"} {
		reset := cli.SetStdinTTYForTest(terminal)
		var out, errb bytes.Buffer
		code := cli.Main([]string{"a2h", "--home", home, "--accept-warnings", "run", "launch-ok/plain-agent", "--host", "kiro"}, &out, &errb)
		reset()
		if want := "args: chat --agent-engine " + engine + " --agent plain-agent\n"; code != cli.ExitOK || !strings.Contains(out.String(), want) {
			t.Errorf("terminal=%v: exit %d, want %q:\n%s%s", terminal, code, want, out.String(), errb.String())
		}
	}
}

func TestCLIRunGrokOpensInteractiveSession(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	home, _ := registerLaunchRun(t)
	stub := filepath.Join(t.TempDir(), "grok")
	// Verify what reaches the executable, including the session copies.
	script := `set -eu
test -f "$GROK_HOME/skills/plain-skill/SKILL.md" || { echo 'missing session Skill' >&2; exit 1; }
grep -Fq 'Launch fixture SOP.' "$GROK_HOME/rules/a2h.md"
test -d "$HOME" || { echo 'missing session HOME' >&2; exit 1; }
trusted=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    --trust) trusted=$((trusted + 1)) ;;
    --system-prompt-file|--always-approve|--yolo|-p|--single) echo "unexpected flag $1" >&2; exit 1 ;;
  esac
  shift
done
test "$trusted" = 1
echo host-ok`
	if err := os.WriteFile(stub, []byte(stubHostScript(script)), 0o755); err != nil {
		t.Fatal(err)
	}
	restore := cli.SetCheckHostsForTest(committed.New(
		func(string) (string, error) { return stub, nil },
		func(string) (string, error) { return "2.0.25-test", nil },
	))
	defer restore()
	project := t.TempDir()
	args := []string{"a2h", "--home", home, "--project", project, "--accept-warnings", "run", "launch-ok/plain-agent", "--host", "grok", "--trust-grok-project"}
	var out, errb bytes.Buffer
	reset := cli.SetStdinTTYForTest(false)
	code := cli.Main(append(args, "--json"), &out, &errb)
	reset()
	if code != cli.ExitRefused || !json.Valid(out.Bytes()) || !strings.Contains(errb.String(), "interactive terminal") {
		t.Fatalf("non-TTY: exit %d: stdout=%q stderr=%q", code, out.String(), errb.String())
	}
	assertNoRunDirs(t, home)
	out.Reset()
	errb.Reset()
	reset = cli.SetStdinTTYForTest(true)
	defer reset()
	code = cli.Main(args, &out, &errb)
	if code != cli.ExitOK || !strings.Contains(out.String(), "Starting plain-agent in Grok Build CLI…") ||
		!strings.Contains(out.String(), "host-ok") || !strings.Contains(out.String(), "cannot resume this temporary session") {
		t.Fatalf("exit %d: stdout=%q stderr=%q", code, out.String(), errb.String())
	}
	if !strings.Contains(errb.String(), project) || strings.Contains(errb.String(), "Trust this project in Grok") {
		t.Fatalf("explicit trust should show scope without asking again: %s", errb.String())
	}
	assertNoRunDirs(t, home)
}

func TestCLIRunExplainsClaudeStartQuestion(t *testing.T) {
	home, stub := registerLaunchRun(t)
	restore := cli.SetCheckHostsForTest(committed.New(
		func(string) (string, error) { return stub, nil },
		func(string) (string, error) { return "1.0.0-test", nil },
	))
	defer restore()
	for _, terminal := range []bool{true, false} {
		reset := cli.SetStdinTTYForTest(terminal)
		var out, errb bytes.Buffer
		code := cli.Main([]string{"a2h", "--home", home, "--accept-warnings", "run", "launch-ok/plain-agent", "--host", "claude-code"}, &out, &errb)
		reset()
		if got := strings.Contains(errb.String(), "Claude Code may ask about a new directory"); code != cli.ExitOK || got != terminal {
			t.Errorf("terminal=%v: exit %d, notice=%v: %s", terminal, code, got, errb.String())
		}
	}
}

func registerLaunchRun(t *testing.T) (home, stub string) {
	t.Helper()
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "sops"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(rel, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(src, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("system.json", `{
  "schema_version": "agent2host/v1alpha2",
  "kind": "AgentSystem",
  "id": "launch-ok",
  "name": "Launch ok",
  "description": "Launch fixture without required isolation or MCP.",
  "version": "0.1.0",
  "work_root": { "mode": "invocation" },
  "agents": ["./agents/plain-agent.agent.json"],
  "skills": {
    "plain-skill": {
      "name": "Plain skill",
      "description": "Launch fixture skill.",
      "document": "./skills/plain.skill.md"
    }
  }
}
`)
	write("agents/plain-agent.agent.json", `{
  "schema_version": "agent2host/v1alpha1",
  "kind": "Agent",
  "id": "plain-agent",
  "name": "Plain agent",
  "description": "Launch fixture agent.",
  "sop": "./sops/plain.sop.md",
  "skills": ["plain-skill"],
  "permissions": {
    "filesystem": { "read": ["working_directory"], "write": ["working_directory"] },
    "network": { "default": "deny" }
  },
  "approvals": { "shell_execute": "on_boundary" }
}
`)
	write("sops/plain.sop.md", "# Plain\n\nLaunch fixture SOP.\n")
	write("skills/plain.skill.md", "# Plain skill\n")
	home = t.TempDir()
	t.Setenv("HOME", t.TempDir())
	var out, errb bytes.Buffer
	if cli.Main([]string{"a2h", "--home", home, "register", src}, &out, &errb) != 0 {
		t.Fatalf("register launch-ok: %s", errb.String())
	}
	stub = filepath.Join(t.TempDir(), "host")
	if err := os.WriteFile(stub, []byte(stubHostScript("echo host-ok")), 0o755); err != nil {
		t.Fatal(err)
	}
	return home, stub
}

func registerOfficialRun(t *testing.T, system string) (home, stub string) {
	t.Helper()
	src, err := fixtures.OfficialSystem(system)
	if err != nil {
		t.Fatal(err)
	}
	home = t.TempDir()
	t.Setenv("HOME", t.TempDir())
	var out, errb bytes.Buffer
	if cli.Main([]string{"a2h", "--home", home, "register", src}, &out, &errb) != 0 {
		t.Fatalf("register %s", errb.String())
	}
	stub = filepath.Join(t.TempDir(), "host")
	if err := os.WriteFile(stub, []byte(stubHostScript("echo host-ok")), 0o755); err != nil {
		t.Fatal(err)
	}
	return home, stub
}
