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
)

// check and run must refuse a name clash the same way on every Host, before
// asking anything and before writing anything.
func TestNameConflictRefusesCheckAndRun(t *testing.T) {
	const agentCard = "---\nname: plain-agent\n---\nx\n"
	for host, files := range map[string]map[string]string{
		"claude-code":     {"agent": ".claude/agents/other.md", "skill": ".claude/skills/plain-skill/SKILL.md"},
		"kiro":            {"agent": ".kiro/agents/other.json", "skill": ".kiro/skills/plain-skill/SKILL.md"},
		"codex":           {"skill": ".agents/skills/plain-skill/SKILL.md"},
		"antigravity-cli": {"agent": ".agents/agents/other.md", "skill": ".agents/skills/plain-skill/SKILL.md"},
	} {
		home, stub := registerLaunchRun(t)
		restore := cli.SetCheckHostsForTest(committed.New(
			func(string) (string, error) { return stub, nil },
			func(string) (string, error) { return "1.0.0-test", nil },
		))
		call := func(project string, args ...string) (int, string, string) {
			var out, errb bytes.Buffer
			if args[len(args)-1] == "run" {
				args = append([]string{"--accept-warnings"}, args...)
			}
			code := cli.Main(append([]string{"a2h", "--home", home, "--project", project}, append(args, "launch-ok/plain-agent", "--host", host)...), &out, &errb)
			return code, out.String(), errb.String()
		}
		for kind, rel := range files {
			project := t.TempDir()
			path := filepath.Join(project, rel)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			body := agentCard
			if strings.HasSuffix(rel, ".json") {
				body = `{"name":"plain-agent"}`
			}
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			for _, verb := range []string{"check", "run"} {
				code, _, text := call(project, verb)
				if code != cli.ExitRefused || !strings.Contains(text, filepath.Join(project, filepath.Dir(rel))) {
					t.Errorf("%s %s %s: exit %d: %s", host, kind, verb, code, text)
				}
				code, raw, _ := call(project, "--json", verb)
				var doc struct {
					Decision string `json:"decision"`
					Report   struct {
						Decision string `json:"decision"`
					} `json:"report"`
				}
				if err := json.Unmarshal([]byte(raw), &doc); err != nil {
					t.Fatalf("%s %s: %v\n%s", host, verb, err, raw)
				}
				if code != cli.ExitRefused || doc.Decision+doc.Report.Decision != "refused" {
					t.Errorf("%s %s %s --json: exit %d %+v", host, kind, verb, code, doc)
				}
			}
			assertNoRunDirs(t, home)
		}
		if code, _, text := call(t.TempDir(), "run"); code != 0 {
			t.Errorf("%s without a conflict: exit %d: %s", host, code, text)
		}
		restore()
	}
}

func TestNameConflictLeavesFixedWorkRootAlone(t *testing.T) {
	home, stub := registerLaunchRun(t)
	user := os.Getenv("HOME")
	src := writeMiniSystem(t, `{"mode":"fixed","path_from_home":"group/new-root"}`)
	var out, errb bytes.Buffer
	if cli.Main([]string{"a2h", "--home", home, "register", src}, &out, &errb) != 0 {
		t.Fatal(errb.String())
	}
	// Claude Code also looks in parent folders of the work root.
	card := filepath.Join(user, "group", ".claude", "agents", "demo.md")
	if err := os.MkdirAll(filepath.Dir(card), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(card, []byte("---\nname: demo\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	restore := cli.SetCheckHostsForTest(committed.New(
		func(string) (string, error) { return stub, nil },
		func(string) (string, error) { return "1.0.0-test", nil },
	))
	defer restore()
	for _, verb := range []string{"check", "run"} {
		errb.Reset()
		code := cli.Main([]string{"a2h", "--home", home, verb, "mini-sys/demo", "--host", "claude-code"}, &out, &errb)
		if code != cli.ExitRefused || !strings.Contains(errb.String(), "demo.md") {
			t.Fatalf("%s: exit %d: %s", verb, code, errb.String())
		}
		if _, err := os.Stat(filepath.Join(user, "group", "new-root")); err == nil {
			t.Fatalf("%s created the work root", verb)
		}
	}
	assertNoRunDirs(t, home)
}

func TestHelpListsStrictReadForRun(t *testing.T) {
	for _, args := range [][]string{{"a2h", "help"}, {"a2h", "help", "run"}, {"a2h", "run"}} {
		var out, errb bytes.Buffer
		_ = cli.Main(args, &out, &errb)
		found := false
		for _, line := range strings.Split(out.String()+errb.String(), "\n") {
			found = found || strings.Contains(line, "run ") && strings.Contains(line, "--accept-warnings") && strings.Contains(line, "[--require-strict-read]")
		}
		if !found {
			t.Errorf("%v: %s%s", args, out.String(), errb.String())
		}
	}
}
