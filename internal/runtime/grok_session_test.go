package runtime

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/grok"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

func TestGrokSessionLifecycle(t *testing.T) {
	for _, scenario := range []string{"normal", "no approval", "new hooks", "redirect during Git setup", "changed policy", "read-only temporary project"} {
		t.Run(scenario, func(t *testing.T) {
			user := t.TempDir()
			login := filepath.Join(user, ".grok", "auth.json")
			write := func(path, data string, mode os.FileMode) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), mode); err != nil {
					t.Fatal(err)
				}
			}
			write(login, "original", 0600)
			write(filepath.Join(user, ".gitconfig"), "[user]\n name = Synthetic\n", 0600)
			stub := filepath.Join(t.TempDir(), "grok")
			write(stub, `#!/bin/sh
set -eu
test -d "$HOME"
test -f "$HOME/.gitconfig"
test ! -L "$HOME/.gitconfig"
test -f "$GROK_AUTH_PATH"
test ! -e "$HOME/.grok/auth.json"
test ! -e "$GROK_HOME/auth.json"
test -f "$GROK_HOME/requirements.toml"
grep -q 'role text' "$GROK_HOME/rules/a2h.md"
test -z "${XAI_API_KEY-}${GROK_CONFIG-}${SECRET-}"
test "$1" = --sandbox
for arg do last="$arg"; done
test "$last" = --trust
printf '%s\n' "$HOME" "$GROK_HOME" "$GROK_AUTH_PATH"
echo 'new session' > "$GROK_HOME/trusted_folders.toml"
`, 0700)
			reg, err := adapter.NewRegistry(grok.New(func(string) (string, error) { return stub, nil }, func(string) (string, error) { return "2.0.25-test", nil }))
			if err != nil {
				t.Fatal(err)
			}
			run := &space.ResolvedAgentRun{SystemID: "example", AgentID: "reader", Name: "Reader", SOP: "read.md", Content: map[string][]byte{"read.md": []byte("role text\n")}}
			if scenario == "read-only temporary project" {
				mode := "read_only"
				run.Sandbox = &decode.Sandbox{Mode: &mode}
			}
			out, err := adapter.RunPipeline(reg, adapter.HostGrok, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
			if err != nil || out.Plans == nil {
				t.Fatalf("plan: %v %s", err, out.RefuseReason)
			}
			p, err := Prepare(t.TempDir(), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if scenario != "no approval" {
				if err := adapter.TrustGrokProject(out.Plans, p.WorkingDir); err != nil {
					t.Fatal(err)
				}
			}
			auth := mustAuth(out.Report, *out.Plans)
			auth.AcceptedWarnings = true
			if scenario == "new hooks" {
				write(filepath.Join(p.WorkingDir, ".grok/hooks/extra.json"), "{}", 0600)
			}
			var stdout, stderr bytes.Buffer
			opts := ExecOpts{Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string {
				switch k {
				case "HOME":
					return user
				case "XDG_CONFIG_HOME":
					if scenario == "no approval" {
						t.Fatal("Git setup ran without project approval")
					}
					if scenario == "redirect during Git setup" {
						other := t.TempDir()
						if err := os.Remove(p.WorkingDir); err != nil {
							t.Fatal(err)
						}
						if err := os.Symlink(other, p.WorkingDir); err != nil {
							t.Fatal(err)
						}
					}
				case "PATH":
					// PATH is read after materialization, before the last delivery check.
					if scenario == "changed policy" {
						write(filepath.Join(p.Workspace, grok.RequirementsRel), "changed", 0600)
					}
					return "/usr/bin:/bin"
				case "XAI_API_KEY", "GROK_CONFIG", "SECRET":
					return "unrelated"
				}
				return ""
			}}
			result, err := Execute(p, auth, out.Report, opts)
			if _, e := os.Stat(p.Root); !os.IsNotExist(e) {
				t.Errorf("run not cleaned: %v", e)
			}
			if body, e := os.ReadFile(login); e != nil || string(body) != "original" {
				t.Errorf("unexpected change to login: %v", e)
			}
			switch scenario {
			case "normal":
				want := filepath.Join(p.Private, adapter.GrokUserHomeRel) + "\n" + filepath.Join(p.Workspace, adapter.GrokHomeRel) + "\n" + login + "\n"
				if err != nil || result.ExitCode != 0 || stdout.String() != want {
					t.Fatalf("session: %v %v stdout %q stderr %q", result, err, stdout.String(), stderr.String())
				}
			case "changed policy":
				if !errors.Is(err, adapter.ErrDeliveryIncomplete) || stdout.Len() != 0 {
					t.Fatalf("policy change: %v %v", result, err)
				}
			default:
				if !errors.Is(err, adapter.ErrSessionConflict) || stdout.Len() != 0 {
					t.Fatalf("expected refusal: %v %v", result, err)
				}
			}
		})
	}
}

func TestGrokMCPOptionalEnv(t *testing.T) {
	stub := filepath.Join(t.TempDir(), "grok")
	if err := os.WriteFile(stub, []byte(`#!/bin/sh
set -eu
test -z "${MCP_OPT+x}"
test "$MCP_SET" = "test-value"
cat "$GROK_HOME/requirements.toml"
`), 0700); err != nil {
		t.Fatal(err)
	}
	reg, err := adapter.NewRegistry(grok.New(func(string) (string, error) { return stub, nil }, func(string) (string, error) { return "2.0.25-test", nil }))
	if err != nil {
		t.Fatal(err)
	}
	optional := false
	run := &space.ResolvedAgentRun{
		SystemID: "example", AgentID: "reader", Name: "Reader", SOP: "read.md",
		Content: map[string][]byte{"read.md": []byte("role text\n")},
		MCPServers: map[string]space.ResolvedMCP{"tools": {
			Command: "python3", Tools: []space.ResolvedTool{{Name: "list"}},
			Environment: []decode.EnvironmentBinding{
				{ValueFrom: decode.ValueFrom{Environment: "MCP_OPT"}, Required: &optional},
				{ValueFrom: decode.ValueFrom{Environment: "MCP_SET"}},
			},
		}},
	}
	out, err := adapter.RunPipeline(reg, adapter.HostGrok, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
	if err != nil || out.Plans == nil {
		t.Fatalf("plan: %v %s", err, out.RefuseReason)
	}
	work, user := t.TempDir(), t.TempDir()
	if err := adapter.TrustGrokProject(out.Plans, work); err != nil {
		t.Fatal(err)
	}
	auth := mustAuth(out.Report, *out.Plans)
	auth.AcceptedWarnings = true
	before, _ := adapter.ProjectionContent(out.Plans.Projection, grok.RequirementsRel)
	if !bytes.Contains(before, []byte("${MCP_OPT}")) || bytes.Contains(before, []byte("$A2H_")) {
		t.Fatal("need a config with no path tokens")
	}
	for _, scenario := range []string{"omitted", "reintroduced", "required missing"} {
		t.Run(scenario, func(t *testing.T) {
			p, err := Prepare(t.TempDir(), work)
			if err != nil {
				t.Fatal(err)
			}
			var stdout bytes.Buffer
			result, err := Execute(p, auth, out.Report, ExecOpts{Stdout: &stdout, Getenv: func(name string) string {
				switch name {
				case "HOME":
					return user
				case "MCP_SET":
					if scenario != "required missing" {
						return "test-value"
					}
				case "PATH":
					if scenario == "reintroduced" {
						if err := os.WriteFile(filepath.Join(p.Workspace, grok.RequirementsRel), before, 0600); err != nil {
							t.Fatal(err)
						}
					}
					return "/usr/bin:/bin"
				}
				return ""
			}})
			if err := auth.ValidFor(out.Report, *out.Plans); err != nil {
				t.Fatalf("approved plan changed: %v", err)
			}
			switch scenario {
			case "omitted":
				if err != nil || result.ExitCode != 0 || len(result.Omitted) != 1 || result.Omitted[0] != "MCP_OPT" {
					t.Fatalf("omitted: %+v, %v", result, err)
				}
				want := bytes.ReplaceAll(before, []byte("env.\"MCP_OPT\" = \"${MCP_OPT}\"\n"), nil)
				if !bytes.Equal(stdout.Bytes(), want) {
					t.Fatalf("unexpected rendered policy: %s", stdout.Bytes())
				}
			case "reintroduced":
				if !errors.Is(err, adapter.ErrDeliveryIncomplete) || stdout.Len() != 0 {
					t.Fatalf("reintroduced missing variable: %+v %v", result, err)
				}
			case "required missing":
				if !errors.Is(err, ErrMissingSecret) || stdout.Len() != 0 {
					t.Fatalf("missing required variable: %+v %v", result, err)
				}
			}
		})
	}
}
