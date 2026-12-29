package runtime

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/codex"
)

func TestCodexSessionHomeLeavesCredentialsOut(t *testing.T) {
	user, private := t.TempDir(), t.TempDir()
	for _, rel := range []string{
		".ssh/id_fake", ".gitconfig", ".gitignore_global", ".config/git/config", ".config/git/credentials", ".git-credentials",
		".agents/skills/mine/SKILL.md", ".agents/skills/notes/SKILL.md",
	} {
		writeTestFile(t, filepath.Join(user, rel), "x\n")
	}
	writeTestFile(t, filepath.Join(user, ".agents", "skills", "renamed", "SKILL.md"), "---\nname: notes\n---\n")
	p := Prepared{HostID: adapter.HostCodex, Private: private, UserHome: user, SkillIDs: []string{"notes"}}
	if err := prepareCodexSessionHome(p); err != nil {
		t.Fatal(err)
	}
	session := filepath.Join(private, codex.SessionUserHomeRel)
	for rel, want := range map[string]bool{
		".gitconfig": true, ".gitignore_global": true, ".config/git/config": true, ".agents/skills/mine/SKILL.md": true,
		".ssh": false, ".config/git/credentials": false, ".git-credentials": false,
		".agents/skills/notes": false, ".agents/skills/renamed": false,
	} {
		if _, err := os.Stat(filepath.Join(session, rel)); (err == nil) != want {
			t.Errorf("%s: present = %v, want %v", rel, err == nil, want)
		}
	}
}
