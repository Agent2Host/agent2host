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
	for _, scenario := range []string{"normal", "no approval", "new hooks", "changed policy", "read-only temporary project"} {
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
			stub := filepath.Join(t.TempDir(), "grok")
			write(stub, `#!/bin/sh
set -eu
test -d "$HOME"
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
