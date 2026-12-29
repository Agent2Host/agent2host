package adapter

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/agent2host/agent2host/internal/source/skilldoc"
)

var grokSkillSeparators = regexp.MustCompile(`[^A-Za-z0-9]+`)

// Grok Build 2.0.25 replaces every run of non-ASCII-alphanumeric
// characters with one dash, including punctuation and underscores.
// The 64-character limit applies after normalization.
func grokSkillName(raw string) string {
	name := strings.Trim(grokSkillSeparators.ReplaceAllString(raw, "-"), "-")
	if len(name) > 64 {
		return ""
	}
	return strings.ToLower(name)
}

// A pair of Markdown rules can surround ordinary text. Only treat an
// unparseable header as YAML when it has a mapping key.
var grokFrontmatterKey = regexp.MustCompile(`^\s*(?:[\w.-]*|["'!?*&].*)\s*:`)

// An empty name means to use the file or directory name. A false result
// means that Grok may use a different name that we cannot predict.
func grokDeclaredSkillName(raw []byte) (name string, ok bool) {
	// On this host leading whitespace is permitted. A UTF-8 BOM instead
	// makes the host fall back to the directory or command filename.
	raw = bytes.TrimSpace(raw)
	if !bytes.HasPrefix(raw, []byte("---")) {
		return "", true
	}
	fields, _ := skilldoc.Split(raw)
	if fields == nil {
		// Grok recovers names from malformed YAML, including escaped
		// scalars. Even parsing just the name as YAML is unsafe here:
		// 'name: Code # review' can become code-review instead of code.
		for _, line := range frontmatter(string(raw)) {
			if grokFrontmatterKey.MatchString(line) {
				return "", false
			}
		}
		return "", true
	}
	n := fields["name"]
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		n = *n.Alias
	}
	if n.Kind == yaml.ScalarNode && n.ShortTag() != "!!null" {
		return grokSkillName(n.Value), true
	}
	return "", true
}

// Grok discovers nested SKILL.md files and direct commands/*.md files.
// A usable declared name takes precedence over the directory or file name.
func checkGrokSkills(root string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	byName := make(map[string]string, len(ids))
	for _, id := range ids {
		if name := grokSkillName(id); name != "" {
			byName[name] = id
		}
	}
	check := func(file, fallback string) error {
		name, ok := grokDeclaredSkillName(hostFileHead(file))
		if !ok {
			return fmt.Errorf("%w: fix the YAML frontmatter in %s to check for conflicts with Grok Skills %s", ErrSessionConflict, file, strings.Join(ids, ", "))
		}
		if name == "" {
			name = grokSkillName(fallback)
		}
		if id, ok := byName[name]; ok {
			return nameConflict(HostGrok, "Skill", id, file)
		}
		return nil
	}
	skills := filepath.Join(root, "skills")
	for _, file := range hostFiles(skills, map[string]bool{}) {
		if strings.EqualFold(filepath.Base(file), "SKILL.md") && filepath.Dir(file) != skills {
			if err := check(file, filepath.Base(filepath.Dir(file))); err != nil {
				return err
			}
		}
	}
	dir := filepath.Join(root, "commands")
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if name, ok := strings.CutSuffix(entry.Name(), ".md"); ok && !entry.IsDir() {
			if err := check(filepath.Join(dir, entry.Name()), name); err != nil {
				return err
			}
		}
	}
	return nil
}
