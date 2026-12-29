package adapter

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// codexSkillDepth is how many folders below a Skill folder Codex looks for more
// Skills ("codex debug prompt-input", 0.149.1 and 0.180.0).
const codexSkillDepth = 6

// codexOtherSkills lists the files of all other Skills that have the name of one
// of this session's own. Codex offers both to the model. The session turns the
// others off by their path, which works in every project, trusted or not.
func codexOtherSkills(in PreflightInput) []string {
	if len(in.SkillIDs) == 0 {
		return nil
	}
	_, dirs := conflictDirs(in)
	roots := []string{"/etc/codex/skills"}
	for _, dir := range dirs {
		roots = append(roots, filepath.Join(dir, "skills"))
	}
	if home := realDir(in.UserHome); home != "" {
		// Codex keeps the Skills it brings itself in a hidden folder.
		roots = append(roots, filepath.Join(home, ".codex", "skills", ".system"), filepath.Join(home, ".agents", "skills"))
	}
	var found []string
	var seen map[string]bool
	var look func(dir string, depth int)
	look = func(dir string, depth int) {
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || seen[real] || depth > codexSkillDepth {
			return
		}
		seen[real] = true
		doc := filepath.Join(real, "SKILL.md")
		if info, err := os.Stat(doc); err == nil && info.Mode().IsRegular() &&
			(slices.Contains(in.SkillIDs, filepath.Base(dir)) || slices.Contains(in.SkillIDs, declaredName(doc))) {
			found = append(found, realDir(doc))
		}
		entries, _ := os.ReadDir(real)
		for _, entry := range entries {
			if path := filepath.Join(real, entry.Name()); !strings.HasPrefix(entry.Name(), ".") {
				look(path, depth+1)
			}
		}
	}
	for _, root := range roots {
		seen = map[string]bool{}
		look(root, 0)
	}
	slices.Sort(found)
	return slices.Compact(found)
}
