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
		{".claude/skills/team/Code_Review/SKILL.md", "", false},
		{".cursor/commands/CODE__REVIEW.md", "", false},
		{".claude/commands/fix-issue.md", "argument-hint: [pr] [priority]", false},
		{".cursor/skills/fix-issue/SKILL.md", "argument-hint: [pr] [priority]", false},
		{".claude/commands/alt.md", "name: Code Review\nbad: [", false},
		{".cursor/skills/alt/SKILL.md", "name: Code Review\nbad: [", false},
		{".agents/commands/alt.md", "name: Code Review\nbad: [", true},
		{".grok/skills/alt/SKILL.md", "name: >-\n  Code\n  Review", true},
		{".grok/commands/alt.md", `name: "C\u004fDE\u005fREVIEW"`, true},
		{".grok/commands/alt.md", "name: unused\nname: Code--Review", true},
		{".grok/skills/alt/SKILL.md", "name: Code_Review\nbad: [", true},
		{".grok/skills/alt/SKILL.md", `name: "C\u004fDE_REVIEW"` + "\nbad: [", true},
		{".grok/skills/alt/SKILL.md", `name: "code\x2dreview"` + "\nbad: [", true},
		{".grok/skills/alt/SKILL.md", "name: 'code''review'\nbad: [", true},
		{".grok/skills/alt/SKILL.md", `name: "code\u00a0review"` + "\nbad: [", true},
		{".grok/commands/alt.md", `"na\u006de": Code_Review` + "\nbad: [", true},
		{".grok/skills/alt/SKILL.md", "name: Code # review\nbad: [", true},
		{".grok/skills/alt/SKILL.md", "name: Code_Review\nnested:\n  name: Other\nbad: [", true},
		{".grok/skills/alt/SKILL.md", "name: Code # review", false},
		{".grok/commands/alt.md", "# Usage\n\nSee [docs](https://example.invalid)", false},
		{".grok/commands/code-review.md", "# Usage", true},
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

func TestGrokMalformedSkillFrontmatter(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".grok/skills/other/SKILL.md")
	put(t, path, "---\nname: different\nbad: [\n---\n")
	in := PreflightInput{HostID: HostGrok, WorkRoot: root}
	if err := CheckSession(in); err != nil {
		t.Fatalf("Agent without Skills: %v", err)
	}
	in.SkillIDs = []string{"code-review"}
	err := CheckSession(in)
	if !errors.Is(err, ErrSessionConflict) || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "frontmatter") {
		t.Fatalf("expected actionable frontmatter error, got %v", err)
	}
}

func TestGrokSkillBOMUsesFileName(t *testing.T) {
	const header = "---\nname: Code Review\n---\n"
	if got, ok := grokDeclaredSkillName([]byte("\ufeff" + header)); !ok || got != "" {
		t.Errorf("BOM overrides filename: %q", got)
	}
	if got, ok := grokDeclaredSkillName([]byte(" \n" + header)); !ok || got != "code-review" {
		t.Errorf("leading spaces hid name: %q", got)
	}
}
