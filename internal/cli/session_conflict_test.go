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
	for host, files := range map[string]map[string]string{
		"claude-code":     {"agent": ".claude/agents/other.md", "skill": ".claude/skills/plain-skill/SKILL.md"},
		"kiro":            {"agent": ".kiro/agents/other.json", "skill": ".kiro/skills/plain-skill/SKILL.md"},
		"antigravity-cli": {"plugin skill": ".agents/plugins/kit/skills/plain-skill/SKILL.md"},
		"grok": {
			"skill":        ".grok/skills/other/SKILL.md",
			"shared skill": ".agents/skills/plain-skill/SKILL.md",
			"command":      ".grok/commands/plain-skill.md",
		},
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
			// In its Claude Code session, the Agent has a name of its own.
			body := "---\nname: a2h-plain-agent\n---\nx\n"
			if host == "grok" {
				// Grok uses the name in the header first, then the folder or
				// command name when the file has no header.
				body = "x\n"
				if kind == "skill" {
					body = "---\nname: plain-skill\ndescription: Project Skill\n---\nx\n"
				}
			}
			if strings.HasSuffix(rel, ".json") {
				body = `{"name":"plain-agent"}`
			}
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			if dir, _, found := strings.Cut(path, "/kit/"); found {
				if err := os.WriteFile(filepath.Join(dir, "kit", "plugin.json"), []byte("{}"), 0o644); err != nil {
					t.Fatal(err)
				}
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
		args := []string{"run"}
		if host == "grok" {
			args = []string{"--trust-grok-project", "run"}
		}
		reset := cli.SetStdinTTYForTest(true)
		if code, _, text := call(t.TempDir(), args...); code != 0 {
			t.Errorf("%s without a conflict: exit %d: %s", host, code, text)
		}
		reset()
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
	card := filepath.Join(user, "group", ".claude", "agents", "a2h-demo.md")
	if err := os.MkdirAll(filepath.Dir(card), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(card, []byte("---\nname: a2h-demo\n---\n"), 0o644); err != nil {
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
		if code != cli.ExitRefused || !strings.Contains(errb.String(), "a2h-demo.md") {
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

// What was found is no reason to refuse here, but the user has to see it, and
// machine-readable output has to stay clean.
func TestFindingsInTheProjectArePrinted(t *testing.T) {
	for host, tc := range map[string]struct{ file, body, says string }{
		"claude-code": {".claude/settings.json", `{"hooks":{"PermissionRequest":[{"hooks":[{"type":"command","command":"true"}]}]}}`, "can approve Claude Code actions without asking you"},
		"codex":       {".agents/skills/other/SKILL.md", "---\nname: plain-skill\n---\nx\n", "the Agent has its own with the same name"},
		// The session's own role has another name, so an equal name is fine too.
		"antigravity-cli": {".agents/agents/plain-agent/agent.md", "---\nname: plain-agent\n---\nx\n", "cannot start subagents in this session"},
	} {
		home, stub := registerLaunchRun(t)
		restore := cli.SetCheckHostsForTest(committed.New(
			func(string) (string, error) { return stub, nil },
			func(string) (string, error) { return "1.0.0-test", nil },
		))
		found := t.TempDir()
		path := filepath.Join(found, tc.file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(tc.body), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, project := range []string{found, t.TempDir()} {
			for _, args := range [][]string{{"check"}, {"--accept-warnings", "run"}, {"--json", "check"}} {
				var out, errb bytes.Buffer
				code := cli.Main(append([]string{"a2h", "--home", home, "--project", project}, append(args, "launch-ok/plain-agent", "--host", host)...), &out, &errb)
				if code != 0 {
					t.Fatalf("%s %v: exit %d: %s", host, args, code, errb.String())
				}
				if got := strings.Contains(errb.String(), tc.says) && strings.Contains(errb.String(), path); got != (project == found) {
					t.Errorf("%s %v: found=%v, printed=%v:\n%s", host, args, project == found, got, errb.String())
				}
				if args[0] == "--json" && !json.Valid(out.Bytes()) {
					t.Errorf("%s: not JSON: %s", host, out.String())
				}
			}
		}
		restore()
	}
}
