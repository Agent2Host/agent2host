package adapter

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestGrokProjectSkillNames(t *testing.T) {
	for _, tc := range []struct {
		path, header string
		conflict     bool
	}{
		{".grok/skills/code_review/SKILL.md", "name: code_review", true},
		{".grok/skills/alt/SKILL.md", "name: Code  Review", true},
		{".grok/skills/CODE-REVIEW/SKILL.md", "", true},
		{".grok/commands/CODE-REVIEW.md", "", true},
		{".agents/skills/parent/alt/SKILL.md", "name: '_Code--_ Review-_'", true},
		{".agents/commands/alternate.md", "name: Code.Review # note", true},
		{".claude/skills/team/Code_Review/SKILL.md", "", true},
		{".cursor/commands/CODE__REVIEW.md", "", true},
		{".grok/skills/alt/SKILL.md", "name: >-\n  Code\n  Review", true},
		{".grok/commands/alt.md", `name: "C\u004fDE\u005fREVIEW"`, true},
		{".grok/commands/alt.md", "name: unused\nname: Code--Review", true},
		{".grok/skills/alt/SKILL.md", "name: Code_Review\nbad: [", true},
		{".grok/skills/alt/SKILL.md", "tag: &id code_review\nname: *id", true},
		{".grok/skills/Code_Review/SKILL.md", "name: '  '", true},
		{".agents/commands/code-review.md", "name: ___", true},
		{".grok/skills/Code__Review/SKILL.md", "name: " + strings.Repeat("x", 65), true},
		{".grok/skills/Code__Review/SKILL.md", "name: " + strings.Repeat("x", 64), false},
		{".grok/skills/code-review/SKILL.md", "name: different", false},
		{".grok/commands/code_review.md", "name: Different Command", false},
		{".agents/commands/nested/Code_Review.md", "", false},
		{".grok/skills/code_review/notes.md", "", false},
		{".grok/skills/CodeReview/SKILL.md", "", false},
		{".grok/commands/review.md", "description: code-review", false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			root := t.TempDir()
			content := "ordinary body\n"
			if tc.header != "" {
				content = "---\n" + tc.header + "\n---\n" + content
			}
			put(t, filepath.Join(root, tc.path), content)
			for _, id := range []string{"code-review", "CoDE__Review"} {
				err := CheckSession(PreflightInput{HostID: HostGrok, WorkRoot: root, SkillIDs: []string{id}})
				if !tc.conflict {
					if err != nil {
						t.Fatal(err)
					}
					continue
				}
				if !errors.Is(err, ErrSessionConflict) || !strings.Contains(err.Error(), id) || !strings.Contains(err.Error(), tc.path) {
					t.Fatalf("%s, %q: %v", id, tc.header, err)
				}
			}
		})
	}
}

func TestGrokSkillBOMUsesFileName(t *testing.T) {
	const header = "---\nname: Code Review\n---\n"
	if got := grokDeclaredSkillName([]byte("\ufeff" + header)); got != "" {
		t.Errorf("BOM overrides filename: %q", got)
	}
	if got := grokDeclaredSkillName([]byte(" \n" + header)); got != "code-review" {
		t.Errorf("leading spaces hid name: %q", got)
	}
}
