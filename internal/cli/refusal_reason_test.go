package cli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter/committed"
	"github.com/agent2host/agent2host/internal/cli"
)

func TestCLICheckRefusalExplainsRequiredSandbox(t *testing.T) {
	src := officialSystem(t, "ops-desk")
	home := t.TempDir()
	var out, errb bytes.Buffer
	if cli.Main([]string{"a2h", "--home", home, "register", src}, &out, &errb) != 0 {
		t.Fatalf("register %s", errb.String())
	}
	restore := cli.SetCheckHostsForTest(committed.New(
		stubHostPath,
		func(string) (string, error) { return "1.0.0-test", nil },
	))
	defer restore()
	out.Reset()
	errb.Reset()
	code := cli.Main([]string{"a2h", "--home", home, "check", "ops-desk/deploy-guard", "--host", "kiro"}, &out, &errb)
	if code != cli.ExitRefused {
		t.Fatalf("code %d stdout=%s stderr=%s", code, out.String(), errb.String())
	}
	if !strings.Contains(out.String(), "Cannot run ops-desk/deploy-guard in Kiro.") {
		t.Fatalf("missing decision: %s", out.String())
	}
	if !strings.Contains(errb.String(), "Kiro cannot provide the required sandbox") {
		t.Fatalf("check refusal must explain the sandbox reason: %s", errb.String())
	}
}

func TestCLIRunRefusalExplainsReason(t *testing.T) {
	src := officialSystem(t, "ops-desk")
	home := t.TempDir()
	var out, errb bytes.Buffer
	if cli.Main([]string{"a2h", "--home", home, "register", src}, &out, &errb) != 0 {
		t.Fatalf("register %s", errb.String())
	}
	restore := cli.SetCheckHostsForTest(committed.New(
		stubHostPath,
		func(string) (string, error) { return "1.0.0-test", nil },
	))
	defer restore()
	out.Reset()
	errb.Reset()
	code := cli.Main([]string{"a2h", "--home", home, "run", "ops-desk/deploy-guard", "--host", "kiro"}, &out, &errb)
	if code != cli.ExitRefused {
		t.Fatalf("code %d stdout=%s stderr=%s", code, out.String(), errb.String())
	}
	if !strings.Contains(errb.String(), "Kiro") {
		t.Fatalf("missing refuse header: %s", errb.String())
	}
	if strings.Count(errb.String(), "Not started. Kiro cannot provide the required sandbox") != 1 {
		t.Fatalf("run refusal must explain the requirement: %s", errb.String())
	}
}

func TestCLICodexHookNeedsTrustAndConfirmation(t *testing.T) {
	src := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		path := filepath.Join(src, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("system.json", `{
  "schema_version": "agent2host/v1alpha2",
  "kind": "AgentSystem",
  "id": "hook-lab",
  "version": "0.1.0",
  "work_root": { "mode": "invocation" },
  "agents": ["./agents/hooker.agent.json"]
}
`)
	write("agents/hooker.agent.json", `{
  "schema_version": "agent2host/v1alpha1",
  "kind": "Agent",
  "id": "hooker",
  "sop": "./sops/hooker.sop.md",
  "hooks": {
    "before_tool_call": [{
      "command": "python3",
      "args": ["./hooks/before-tool.py"],
      "files": ["./hooks/before-tool.py"]
    }]
  }
}
`)
	write("sops/hooker.sop.md", "# Hooker\n")
	write("hooks/before-tool.py", "print('deny')\n")
	home := t.TempDir()
	var out, errb bytes.Buffer
	if cli.Main([]string{"a2h", "--home", home, "register", src}, &out, &errb) != 0 {
		t.Fatalf("register %s", errb.String())
	}
	restore := cli.SetCheckHostsForTest(committed.New(
		stubHostPath,
		func(string) (string, error) { return "1.0.0-test", nil },
	))
	defer restore()
	t.Setenv("HOME", t.TempDir())
	project := t.TempDir()
	for _, verb := range []string{"check", "run"} {
		out.Reset()
		errb.Reset()
		code := cli.Main([]string{"a2h", "--home", home, "--project", project, verb, "hook-lab/hooker", "--host", "codex"}, &out, &errb)
		if !strings.Contains(errb.String(), "open /hooks and trust the Agent hooks to enable them") {
			t.Fatalf("%s must say that Codex hooks need trust: %s", verb, errb.String())
		}
		// A script that did not accept warnings must not start the session.
		if want := map[string]int{"check": 0, "run": cli.ExitRefused}[verb]; code != want {
			t.Fatalf("%s exit %d, want %d: %s", verb, code, want, errb.String())
		}
	}
	assertNoRunDirs(t, home)
}

func TestRefusedHostSkipsSecondaryVersionWarning(t *testing.T) {
	home, restore := registerOfficialCLI(t, "ops-desk")
	defer restore()
	opts := startupFixture(t, "antigravity-cli", "Antigravity CLI 1.6.4")
	t.Cleanup(cli.SetCheckHostsForTest(opts.Registry))
	for _, cmd := range []string{"check", "run"} {
		var out, errb bytes.Buffer
		code := cli.Main([]string{"a2h", "--home", home, cmd, "ops-desk/deploy-guard", "--host", opts.Host, "--project", opts.Pctx.SessionWorkRoot}, &out, &errb)
		got := out.String() + errb.String()
		if code != cli.ExitRefused || strings.Contains(got, "unverified") || strings.Contains(got, "[y/N]") ||
			strings.Count(got, "cannot verify the required sandbox") != 1 || (cmd == "run") != strings.Contains(got, "Not started.") {
			t.Errorf("%s exit %d: %s", cmd, code, got)
		}
	}
}
