package adapter

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// "codex debug prompt-input" (0.149.1 and 0.180.0) listed a Skill from each of
// these folders next to the session's own, and none of the others.
func TestCodexTurnsOffOtherSkillsWithTheName(t *testing.T) {
	const skill = "---\nname: notes\n---\nx\n"
	dir := realDir(t.TempDir())
	put(t, filepath.Join(dir, "repo", ".git", "HEAD"), "x")
	found := []string{
		"repo/work/.agents/skills/notes/SKILL.md",
		"repo/work/.agents/skills/other-folder/SKILL.md",
		"repo/work/.agents/skills/team/deep/SKILL.md",
		"repo/work/.agents/skills/d1/d2/d3/d4/d5/s/SKILL.md",
		"repo/work/.codex/skills/team/x/SKILL.md",
		"repo/.agents/skills/x/SKILL.md",
		"home/.codex/skills/x/SKILL.md",
		"home/.codex/skills/.system/x/SKILL.md",
		"home/.agents/skills/team/x/SKILL.md",
		"elsewhere/linked/SKILL.md",
	}
	for _, file := range found {
		put(t, filepath.Join(dir, file), skill)
	}
	if err := os.Symlink(filepath.Join(dir, "elsewhere"), filepath.Join(dir, "repo", "work", ".agents", "skills", "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("..", filepath.Join(dir, "repo", "work", ".agents", "skills", "team", "loop")); err != nil {
		t.Fatal(err)
	}
	for file, body := range map[string]string{
		"repo/work/.agents/skills/d1/d2/d3/d4/d5/d6/s/SKILL.md": skill,
		"repo/work/.agents/skills/.hidden/x/SKILL.md":           skill,
		"repo/work/.agents/skills/team/notes.md":                skill,
		"repo/work/.agents/skills/reading/SKILL.md":             "---\nname: reading\n---\nx\n",
		".agents/skills/above/SKILL.md":                         skill,
	} {
		put(t, filepath.Join(dir, file), body)
	}
	in := PreflightInput{HostID: HostCodex, WorkRoot: filepath.Join(dir, "repo", "work"), UserHome: filepath.Join(dir, "home"), SkillIDs: []string{"notes", "plan"}, Executable: fakeCodex(t, "[]")}
	if _, err := SessionPreflight(in); err != nil {
		t.Fatalf("a Skill with the name must not stop the session: %v", err)
	}
	off, notices, _, err := sessionSwitches(in)
	var want []string
	for _, file := range found {
		want = append(want, filepath.Join(dir, file))
	}
	slices.Sort(want)
	if err != nil || !slices.Equal(off, want) || len(notices) != 1 || !strings.Contains(notices[0], want[0]) {
		t.Fatalf("got %s\nwant %s\nnotices %q, %v", strings.Join(off, "\n"), strings.Join(want, "\n"), notices, err)
	}
	if err := CheckSwitches(in, LaunchPlan{TurnedOff: want}); err != nil {
		t.Fatal(err)
	}
	if err := CheckSwitches(in, LaunchPlan{TurnedOff: want[1:]}); !errors.Is(err, ErrSessionConflict) || !strings.Contains(err.Error(), want[0]) {
		t.Fatalf("a Skill that came later must stop the start, got %v", err)
	}
	in.SkillIDs = []string{"plan"}
	if off, notices, _, err = sessionSwitches(in); len(off)+len(notices) > 0 || err != nil {
		t.Fatalf("other names are fine: %v %q %v", off, notices, err)
	}
}
