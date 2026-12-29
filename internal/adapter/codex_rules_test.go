package adapter

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const savedRule = `prefix_rule(pattern=["PRIVATE_COMMAND"], decision="allow")`
const askRule = `prefix_rule(pattern=["PRIVATE_COMMAND"], decision="prompt")`

func TestCodexRuleDecisions(t *testing.T) {
	for _, tc := range []struct {
		raw      string
		mayAllow bool
	}{
		{"", false},
		{`# """example""" and '''comment'''`, false},
		{"# " + savedRule + "\n# " + savedRule, false},
		{askRule, false},
		{`prefix_rule(decision='forbidden', pattern=['tool'])`, false},
		{`prefix_rule(
			pattern = ["tool", ["read", "write"]], # decision="allow"
			decision = 'prompt',
			justification = "ask #1",
			match = [["tool", "read"]],
		)`, false},
		{askRule + "\r\n" + askRule, false},
		{savedRule, true},
		{`prefix_rule(pattern=["tool"])`, true},
		{askRule + "\n" + savedRule, true},
		{savedRule + "\n" + askRule, true},
		{`prefix_rule(pattern=["tool"], # decision="prompt"
		)`, true},
		{`prefix_rule(pattern=['tool'], justification='decision="prompt"')`, true},
		{`prefix_rule(pattern=["tool"], decision="prompt" if False else "allow")`, true},
		{`prefix_rule(pattern=["tool"], decision="\x61llow")`, true},
		{`grant = prefix_rule
grant(pattern=["tool"])`, true},
		{`prefix_rule(pattern=["""tool"""])`, true},
	} {
		if got := codexRuleMayAllow([]byte(tc.raw)); got != tc.mayAllow {
			t.Errorf("may allow = %v for %q", got, tc.raw)
		}
	}
}

func TestCodexRuleLayers(t *testing.T) {
	root := realDir(t.TempDir())
	home, repo, system := filepath.Join(root, "home"), filepath.Join(root, "repo"), filepath.Join(root, "system")
	put(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/main\n")
	in := PreflightInput{HostID: HostCodex, WorkRoot: filepath.Join(repo, "src"), UserHome: home}
	user := filepath.Join(home, ".codex", "rules", "default.rules")
	project := filepath.Join(repo, ".codex", "rules")
	put(t, user, savedRule)
	put(t, filepath.Join(project, "ask.rules"), askRule)
	for _, name := range []string{".rules", "other.RULES", "example.txt", "child/nested.rules"} {
		put(t, filepath.Join(project, name), savedRule)
	}
	if err := os.Symlink(user, filepath.Join(project, "linked.rules")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(project, "special.rules"), 0600); err != nil {
		t.Fatal(err)
	}
	review := func(in PreflightInput) CodexRules {
		t.Helper()
		r, err := codexRules(in, system)
		if err != nil || !r.User || r.Fingerprint == "" || strings.Contains(r.Fingerprint, "PRIVATE") {
			t.Fatalf("rules=%+v err=%v", r, err)
		}
		return r
	}
	check := func(prev CodexRules, project, system bool) CodexRules {
		t.Helper()
		r := review(in)
		if r.Project != project || r.System != system || r == prev || r != review(in) ||
			(SessionRisks{CodexRules: r}).RequiresConfirmation() != (project || system) {
			t.Fatalf("wrong scope or unstable rule snapshot: %+v", r)
		}
		return r
	}
	r := check(CodexRules{}, false, false)
	same := in
	same.WorkRoot = home
	if review(same).Project {
		t.Fatal("personal rules counted as project rules")
	}
	put(t, filepath.Join(project, "ask.rules"), "# no longer asks")
	r = check(r, false, false)
	put(t, filepath.Join(project, "project.rules"), savedRule)
	r = check(r, true, false)
	put(t, filepath.Join(in.WorkRoot, ".codex", "rules", "sub.rules"), savedRule)
	r = check(r, true, false)
	put(t, filepath.Join(system, "rules", "team.rules"), savedRule)
	check(r, true, true)
}

func TestCodexRuleChangeStopsLaunch(t *testing.T) {
	root := realDir(t.TempDir())
	in := PreflightInput{HostID: HostCodex, UserHome: filepath.Join(root, "home"), WorkRoot: filepath.Join(root, "repo")}
	user := filepath.Join(in.UserHome, ".codex", "rules", "default.rules")
	project := filepath.Join(in.WorkRoot, ".codex", "rules", "example.rules")
	put(t, user, savedRule)
	rules, err := codexRules(in, "/etc/codex")
	if err != nil {
		t.Fatal(err)
	}
	plan := LaunchPlan{Risks: SessionRisks{CodexRules: rules}}
	if err := CheckSwitches(in, plan); err != nil {
		t.Fatal(err)
	}
	put(t, user, strings.Replace(savedRule, "PRIVATE", "MODIFIED", 1))
	if err := CheckSwitches(in, plan); !errors.Is(err, ErrSessionConflict) {
		t.Fatal("changed user grant went unnoticed")
	}
	put(t, user, savedRule)
	put(t, project, savedRule)
	if err := CheckSwitches(in, plan); !errors.Is(err, ErrSessionConflict) {
		t.Fatal("new project grant went unnoticed")
	}
	if err := os.Truncate(project, maxHostFile+1); err != nil {
		t.Fatal(err)
	}
	if err := CheckSwitches(in, plan); !errors.Is(err, ErrSessionConflict) || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("unverifiable rules: %v", err)
	}
}
