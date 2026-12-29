package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/kiro"
	"github.com/agent2host/agent2host/internal/cli"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

// In a script, --home="$DIR" with an unset DIR is an empty value. It must not
// mean the user's own ~/.a2h, and an empty --project not the current folder.
func TestCLIEmptyValuesAreRefused(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("A2H_HOME", "")
	src := writeMiniSystem(t, `{"mode": "invocation"}`)
	for _, args := range [][]string{
		{"--home=", "register", src},
		{"--home", "", "register", src},
		{"register", src, "--home"},
		{"--home=", "clean"},
		{"check", "mini/writer", "--host="},
		{"run", "mini/writer", "--host", ""},
		{"clean", "--host="},
		{"check", "mini/writer", "--host", "codex", "--project="},
		{"run", "mini/writer", "--host", "codex", "--project", ""},
	} {
		var out, errb bytes.Buffer
		code := cli.Main(append([]string{"a2h"}, args...), &out, &errb)
		if code != cli.ExitUsage || out.Len() != 0 || !strings.Contains(errb.String(), "missing --") {
			t.Errorf("%q: exit %d, output %q, message %q", args, code, out.String(), errb.String())
		}
	}
	if _, err := os.Lstat(filepath.Join(user, ".a2h")); !os.IsNotExist(err) {
		t.Fatalf("a command went on in the user's own home: %v", err)
	}
}

func TestCLIRunExplainsAFailureWithoutAReport(t *testing.T) {
	home, _ := registerLaunchRun(t)
	for _, flags := range [][]string{{"--json"}, {}, {"--verbose"}} {
		var out, errb bytes.Buffer
		args := append([]string{"a2h", "--home", home, "--accept-warnings"}, flags...)
		code := cli.Main(append(args, "run", "launch-ok/plain-agent", "--host", "not-a-host"), &out, &errb)
		if code != cli.ExitPrecondition || out.Len() != 0 || !strings.Contains(errb.String(), "unsupported host: not-a-host") {
			t.Errorf("%v: exit %d, output %q, message %q", flags, code, out.String(), errb.String())
		}
	}
}

func TestCLICleanJSONHasAListWithoutLeftovers(t *testing.T) {
	for _, flags := range [][]string{{}, {"--dry-run"}, {"--quarantine"}, {"--host-state", "--host", "kiro"}} {
		var out, errb bytes.Buffer
		args := append([]string{"a2h", "--home", t.TempDir(), "--json", "clean"}, flags...)
		if code := cli.Main(args, &out, &errb); code != cli.ExitOK {
			t.Fatalf("%v: exit %d: %s", flags, code, errb.String())
		}
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		if got := string(doc["paths"]); got != "[]" {
			t.Errorf("%v: paths is %s, want an empty list", flags, got)
		}
	}
}

// inputSpy notes what the adapter is told about the input of the session.
type inputSpy struct {
	adapter.HostAdapter
	piped *[]bool
}

func (s inputSpy) Project(run *space.ResolvedAgentRun, probe adapter.ProbeResult, report compatibility.Report, pctx adapter.ProjectionContext) (adapter.NativeProjectionPlan, adapter.LaunchPlan, error) {
	*s.piped = append(*s.piped, pctx.PipedInput)
	return s.HostAdapter.Project(run, probe, report, pctx)
}

// check would otherwise report on a Kiro engine that run does not use.
func TestCLICheckAndRunSeeTheSameInput(t *testing.T) {
	home, _ := registerLaunchRun(t)
	stub := filepath.Join(t.TempDir(), "kiro-cli")
	if err := os.WriteFile(stub, []byte(stubHostScript("exit 0")), 0o755); err != nil {
		t.Fatal(err)
	}
	var piped []bool
	reg, err := adapter.NewRegistry(inputSpy{kiro.New(
		func(string) (string, error) { return stub, nil },
		func(string) (string, error) { return "1.0.0-test", nil },
	), &piped})
	if err != nil {
		t.Fatal(err)
	}
	defer cli.SetCheckHostsForTest(reg)()
	for _, terminal := range []bool{true, false} {
		reset := cli.SetStdinTTYForTest(terminal)
		for _, command := range []string{"check", "run"} {
			piped = nil
			args := []string{"a2h", "--home", home, command, "launch-ok/plain-agent", "--host", "kiro"}
			if command == "run" {
				args = append(args, "--accept-warnings")
			}
			var out, errb bytes.Buffer
			if code := cli.Main(args, &out, &errb); code != cli.ExitOK {
				t.Fatalf("%s: exit %d: %s", command, code, errb.String())
			}
			if len(piped) == 0 {
				t.Fatalf("%s did not ask the adapter", command)
			}
			for _, got := range piped {
				if got == terminal {
					t.Errorf("%s with terminal=%v: piped input %v", command, terminal, got)
				}
			}
		}
		reset()
	}
}
