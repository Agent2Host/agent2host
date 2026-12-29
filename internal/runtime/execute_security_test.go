package runtime

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
)

func TestCodexRuleAddedDuringLastToolCheck(t *testing.T) {
	p := Prepared{HostID: adapter.HostCodex, UserHome: t.TempDir(), WorkingDir: t.TempDir()}
	if err := os.MkdirAll(filepath.Join(p.WorkingDir, ".codex", "rules"), 0700); err != nil {
		t.Fatal(err)
	}
	stub := filepath.Join(t.TempDir(), "codex")
	const list = `#!/bin/sh
set -eu
printf '%s\n' 'prefix_rule(pattern=["TEST_ONLY"])' > .codex/rules/new.rules
printf '[]\n'
`
	if err := os.WriteFile(stub, []byte(list), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(stub, "-c", "features.apps=false")
	cmd.Dir, cmd.Env = p.WorkingDir, []string{"HOME=" + p.UserHome}
	err := recheckSession(p, adapter.Plans{}, cmd, "codex-cli 0.180.0")
	if !errors.Is(err, adapter.ErrSessionConflict) || !strings.Contains(err.Error(), "approval settings changed") {
		t.Fatalf("missed a rule added during tool inspection: %v", err)
	}
}

func TestExecuteClaudeDoesNotPassCodexAuth(t *testing.T) {
	home, userHome := t.TempDir(), t.TempDir()
	p, err := Prepare(home, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dump := filepath.Join(t.TempDir(), "env.txt")
	stub := filepath.Join(t.TempDir(), "host")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nenv > \""+dump+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := sampleReport()
	auth := mustAuth(r, adapter.Plans{
		Projection: adapter.NativeProjectionPlan{HostID: adapter.HostClaudeCode},
		Launch:     adapter.LaunchPlan{Executable: stub},
	})
	if _, err := Execute(p, auth, r, ExecOpts{Getenv: func(k string) string {
		switch k {
		case "PATH":
			return "/bin:/usr/bin"
		case "HOME":
			return userHome
		case "ANTHROPIC_API_KEY":
			return "claude-auth"
		case "OPENAI_API_KEY":
			return "codex-auth"
		case "A2H_AGENT_SECRET":
			return "agent-secret"
		default:
			return ""
		}
	}}); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(dump)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(body, []byte("ANTHROPIC_API_KEY=claude-auth")) {
		t.Fatalf("Claude auth missing:\n%s", body)
	}
	if bytes.Contains(body, []byte("OPENAI_API_KEY")) || bytes.Contains(body, []byte("codex-auth")) {
		t.Fatalf("Claude must not receive Codex auth:\n%s", body)
	}
	if bytes.Contains(body, []byte("A2H_AGENT_SECRET")) {
		t.Fatalf("undeclared agent secret leaked:\n%s", body)
	}
}

func TestExecuteCodexMCPSecretStaysOutOfArgv(t *testing.T) {
	home := t.TempDir()
	userHome := t.TempDir()
	p, err := Prepare(home, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dump := filepath.Join(t.TempDir(), "argv-env.txt")
	stub := filepath.Join(t.TempDir(), "host")
	script := "#!/bin/sh\n{ printf 'ARGS:%s\\n' \"$*\"; env; } > \"" + dump + "\"\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	secret := "mcp-secret-value"
	r := sampleReport()
	r.Host.ID = adapter.HostCodex
	auth := mustAuth(r, adapter.Plans{
		Projection: adapter.NativeProjectionPlan{
			HostID: adapter.HostCodex,
			Files: []adapter.ProjectionFile{{
				RelPath: "codex-home/config.toml", Class: adapter.DestHostPrivate,
				Content: []byte("approval_policy = \"on-request\"\n"),
			}},
		},
		Launch: adapter.LaunchPlan{
			Executable: stub,
			Args:       []string{"-c", `mcp_servers.db.env_vars=["A2H_TEST_TOKEN"]`},
			Secrets: []adapter.SecretRef{{
				Name: "A2H_TEST_TOKEN", Consumer: "/mcp_servers/db", Required: true, DeliverProcessEnv: true,
			}},
		},
	})
	if _, err := Execute(p, auth, r, ExecOpts{Getenv: func(k string) string {
		switch k {
		case "PATH":
			return "/bin:/usr/bin"
		case "HOME":
			return userHome
		case "A2H_TEST_TOKEN":
			return secret
		case "OPENAI_API_KEY":
			return "codex-auth"
		case "ANTHROPIC_API_KEY":
			return "claude-auth"
		default:
			return ""
		}
	}}); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(dump)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	if strings.Contains(text, secret) && strings.Contains(strings.SplitN(text, "\n", 2)[0], secret) {
		t.Fatalf("secret value leaked into argv:\n%s", text)
	}
	if !strings.Contains(text, "A2H_TEST_TOKEN="+secret) {
		t.Fatalf("authorized MCP secret missing from process env:\n%s", text)
	}
	if !strings.Contains(text, "OPENAI_API_KEY=codex-auth") {
		t.Fatalf("Codex auth missing:\n%s", text)
	}
	if strings.Contains(text, "ANTHROPIC_API_KEY") {
		t.Fatalf("Codex must not receive Claude auth:\n%s", text)
	}
}
