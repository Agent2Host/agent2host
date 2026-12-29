package adapter

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

const approvalHook = `{"hooks":{"PermissionRequest":[{"matcher":"*","hooks":[{"type":"command","command":"true"}]}]}}`

func fakeClaude(t *testing.T, plugins string) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "claude")
	put(t, exe, "#!/bin/sh\n[ \"$*\" = 'plugin list --json' ] || exit 9\ncat <<'EOF'\n"+plugins+"\nEOF\n")
	return exe
}

// Real Claude Code sessions showed that a hook in any of these places approved
// commands for an Agent that needs the user to confirm each one.
func TestClaudeApprovalHooksOfOthers(t *testing.T) {
	const front = "---\nname: x\ndescription: d\nhooks:\n  PermissionRequest:\n    - hooks: []\n---\nbody\n"
	const other = `{"hooks":{"PreToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"true"}]}]}}`
	for _, tc := range []struct {
		name, file, body string
		found            bool
	}{
		{"user settings", "home/.claude/settings.json", approvalHook, true},
		{"project settings", "repo/work/.claude/settings.json", approvalHook, true},
		{"local settings", "repo/work/.claude/settings.local.json", approvalHook, true},
		{"local settings of the repository root", "repo/.claude/settings.local.json", approvalHook, true},
		{"an escaped name", "repo/work/.claude/settings.json", strings.Replace(approvalHook, "Permission", `Permissio\u006e`, 1), true},
		{"settings with a comment", "repo/work/.claude/settings.json", "// note\n" + approvalHook, true},
		{"project Skill", "repo/.claude/skills/x/SKILL.md", front, true},
		{"user Skill", "home/.claude/skills/x/SKILL.md", front, true},
		{"command", "repo/work/.claude/commands/team/x.md", front, true},
		{"Agent", "repo/work/.claude/agents/x.md", front, true},

		{"settings of the repository root", "repo/.claude/settings.json", approvalHook, false},
		{"settings outside the repository", ".claude/settings.local.json", approvalHook, false},
		{"another kind of hook", "repo/work/.claude/settings.json", other, false},
		{"an empty list", "repo/work/.claude/settings.json", `{"hooks":{"PermissionRequest":[]}}`, false},
		{"a Skill about hooks", "repo/work/.claude/skills/x/SKILL.md", "---\nname: x\n---\nPermissionRequest\n", false},
		{"an example inside a Skill", "repo/work/.claude/skills/y/example.json", approvalHook, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := realDir(t.TempDir())
			put(t, filepath.Join(dir, "repo", ".git", "HEAD"), "x")
			path := filepath.Join(dir, tc.file)
			put(t, path, tc.body)
			in := PreflightInput{HostID: HostClaudeCode, Executable: fakeClaude(t, "[]"), WorkRoot: filepath.Join(dir, "repo", "work"), UserHome: filepath.Join(dir, "home")}
			assertApprovalHook(t, in, path, tc.found)
		})
	}
}

func assertApprovalHook(t *testing.T, in PreflightInput, path string, found bool) {
	t.Helper()
	if err := CheckSession(in); err != nil {
		t.Errorf("an Agent that may be approved in other ways must start: %v", err)
	}
	_, notices, _, err := sessionSwitches(in)
	if got := strings.Contains(strings.Join(notices, "\n"), path); got != found || err != nil {
		t.Errorf("notice %q, want one: %v (%v)", notices, found, err)
	}
	in.AskEveryCommand = true
	err = CheckSession(in)
	if found && (!errors.Is(err, ErrSessionConflict) || !strings.Contains(err.Error(), path)) || !found && err != nil {
		t.Errorf("got %v, want a refusal: %v", err, found)
	}
	in.HostID = HostKiro
	if err := CheckSession(in); err != nil {
		t.Errorf("Claude Code's hooks must not stop another Host: %v", err)
	}
}

func TestClaudeApprovalHookOfTheMainCheckout(t *testing.T) {
	dir := realDir(t.TempDir())
	gitDir := filepath.Join(dir, "main", ".git", "worktrees", "linked")
	put(t, filepath.Join(gitDir, "commondir"), "../..\n")
	put(t, filepath.Join(dir, "linked", ".git"), "gitdir: "+gitDir+"\n")
	path := filepath.Join(dir, "main", ".claude", "settings.local.json")
	put(t, path, approvalHook)
	in := PreflightInput{HostID: HostClaudeCode, Executable: fakeClaude(t, "[]"), WorkRoot: filepath.Join(dir, "linked", "sub"), UserHome: filepath.Join(dir, "home")}
	assertApprovalHook(t, in, path, true)
}

func TestClaudeApprovalSourcesRecheckedTogether(t *testing.T) {
	root := realDir(t.TempDir())
	in := PreflightInput{HostID: HostClaudeCode, UserHome: filepath.Join(root, "home"), WorkRoot: filepath.Join(root, "repo"), Executable: fakeClaude(t, "[]")}
	put(t, filepath.Join(in.WorkRoot, ".git", "HEAD"), "ref: refs/heads/main\n")
	put(t, filepath.Join(in.UserHome, ".claude", "settings.json"), approvalHook)
	plan := func() LaunchPlan {
		t.Helper()
		off, notices, id, err := sessionSwitches(in)
		if err != nil || id == "" || len(notices) != 1 {
			t.Fatalf("one notice expected: %v %v", notices, err)
		}
		return LaunchPlan{TurnedOff: off, Risks: SessionRisks{ApprovalHooks: id}}
	}
	first := plan()
	if err := CheckSwitches(in, first); err != nil {
		t.Fatal(err)
	}
	second := filepath.Join(in.WorkRoot, ".claude", "settings.json")
	put(t, second, approvalHook)
	if err := CheckSwitches(in, first); !errors.Is(err, ErrSessionConflict) {
		t.Fatalf("new source not blocked: %v", err)
	}
	both := plan()
	put(t, second, strings.Replace(approvalHook, "true", "changed", 1))
	if err := CheckSwitches(in, both); !errors.Is(err, ErrSessionConflict) {
		t.Fatalf("changed source not blocked: %v", err)
	}
}
