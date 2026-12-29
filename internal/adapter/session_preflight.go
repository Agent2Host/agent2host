package adapter

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ErrSessionConflict is a refusal: something already on this machine would
// replace or join what this session is supposed to load.
var ErrSessionConflict = errors.New("session conflict")

// PreflightInput is what the Host would find around this session. check, run
// and the last step before launch all use it, so they give the same answer.
type PreflightInput struct {
	HostID     string
	Executable string
	WorkRoot   string
	UserHome   string
	AgentID    string
	SkillIDs   []string
	MCPServers []string
}

// SessionPreflight refuses names that hide this session's own files. For Codex
// it also returns the tool servers that this session has to turn off by name.
// The other Hosts load only the servers in the session's own files.
func SessionPreflight(in PreflightInput) ([]string, error) {
	if err := CheckNameConflicts(in); err != nil || in.HostID != HostCodex {
		return nil, err
	}
	foreign, err := codexForeignMCP(in)
	if err != nil {
		return nil, err
	}
	own := map[string]bool{}
	for _, id := range in.MCPServers {
		own[id] = true
	}
	for _, name := range foreign {
		if own[name] {
			return nil, fmt.Errorf("%w: a tool server named %q is already set up on this machine or in this project, and %s could use it instead of the Agent's own; rename one of them",
				ErrSessionConflict, name, in.HostID)
		}
		if !plainServerName(name) {
			return nil, fmt.Errorf("%w: the tool server %q outside this Agent cannot be turned off for one session because of its name", ErrSessionConflict, name)
		}
	}
	return foreign, nil
}

var claudeManagedDirs = []string{
	"/Library/Application Support/ClaudeCode/.claude",
	"/etc/claude-code/.claude",
}

// Antigravity CLI reads all four spellings, in the project folder and in every
// parent up to the repository root (seen in real sessions with agy 1.6.3).
var antigravityDirNames = []string{".agents", ".agent", "_agents", "_agent"}

// CheckNameConflicts looks where each Host looks. Real sessions showed that an
// Agent or Skill in the project wins over the copy in the session folder, and
// that Claude Code also prefers the user's own Skills. It runs again right
// before launch, because files can change while the user reads the warnings.
func CheckNameConflicts(in PreflightInput) error {
	agents, skills := conflictDirs(in)
	seen := map[string]bool{}
	for _, dir := range uniqueStrings(agents) {
		if in.AgentID == "" {
			break
		}
		path, err := findNamedAgent(filepath.Join(dir, "agents"), in.AgentID, seen)
		if err != nil {
			return err
		}
		if path != "" {
			return nameConflict(in.HostID, "Agent", in.AgentID, path)
		}
	}
	for _, dir := range uniqueStrings(skills) {
		for _, id := range in.SkillIDs {
			if path := findNamedSkill(filepath.Join(dir, "skills"), id); path != "" {
				return nameConflict(in.HostID, "Skill", id, path)
			}
		}
	}
	return nil
}

// conflictDirs lists the folders whose agents/ and skills/ can hide the
// session's own.
func conflictDirs(in PreflightInput) (agents, skills []string) {
	home := realDir(in.UserHome)
	switch in.HostID {
	case HostClaudeCode:
		for _, dir := range ancestors(in.WorkRoot) {
			skills = append(skills, filepath.Join(dir, ".claude"))
			// Claude Code prefers the session's Agent over the user's own, but
			// not over a project's.
			if dir != home {
				agents = append(agents, filepath.Join(dir, ".claude"))
			}
		}
		if home != "" {
			skills = append(skills, filepath.Join(home, ".claude"))
		}
		// Files an organization installs win over everything else.
		return append(agents, claudeManagedDirs...), append(skills, claudeManagedDirs...)
	case HostKiro:
		if in.WorkRoot != "" {
			agents = append(agents, filepath.Join(in.WorkRoot, ".kiro"))
		}
		return agents, agents
	case HostCodex:
		// The Codex role is session text, not a named file. Agent2Host already
		// leaves out same-named Skills from the user's own ~/.agents, but Codex
		// reads that folder again when the home folder is part of the project.
		for _, dir := range projectDirs(in.WorkRoot) {
			skills = append(skills, filepath.Join(dir, ".agents"), filepath.Join(dir, ".codex"))
		}
		if home != "" {
			skills = append(skills, filepath.Join(home, ".codex"))
		}
		return nil, skills
	case HostAntigravityCLI:
		for _, dir := range projectDirs(in.WorkRoot) {
			for _, name := range antigravityDirNames {
				agents = append(agents, filepath.Join(dir, name))
			}
		}
		if home != "" {
			agents = append(agents, filepath.Join(home, ".gemini", "config"))
		}
		skills = append(skills, agents...)
		// A plugin's Skill does not replace the session's, but both are listed.
		for _, dir := range agents {
			entries, _ := os.ReadDir(filepath.Join(dir, "plugins"))
			for _, entry := range entries {
				skills = append(skills, filepath.Join(dir, "plugins", entry.Name()))
			}
		}
	}
	return agents, skills
}

func nameConflict(hostID, kind, id, path string) error {
	return fmt.Errorf("%w: %s already has its own %s named %s at %s and could use that one instead; rename or move it, or use another project folder",
		ErrSessionConflict, hostID, kind, id, path)
}

// realDir follows symbolic links for the part of dir that exists, because a
// Host sees its folder without them.
func realDir(dir string) string {
	if dir == "" {
		return ""
	}
	dir = filepath.Clean(dir)
	for head, tail := dir, ""; ; head, tail = filepath.Dir(head), filepath.Join(filepath.Base(head), tail) {
		if real, err := filepath.EvalSymlinks(head); err == nil {
			return filepath.Join(real, tail)
		}
		if filepath.Dir(head) == head {
			return dir
		}
	}
}

func isRepoRoot(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// ancestors lists dir and its parents, nearest first.
func ancestors(dir string) []string {
	if dir == "" {
		return nil
	}
	var out []string
	for dir = realDir(dir); ; dir = filepath.Dir(dir) {
		out = append(out, dir)
		if filepath.Dir(dir) == dir {
			return out
		}
	}
}

// projectDirs lists the folders that Codex and Antigravity CLI read as part of
// the project: up to the repository root, or only dir itself when there is no
// repository.
func projectDirs(dir string) []string {
	dirs := ancestors(dir)
	for i, d := range dirs {
		if isRepoRoot(d) {
			return dirs[:i+1]
		}
	}
	return dirs[:min(len(dirs), 1)]
}

// maxHostFile limits how much of a Host file is read to find its name.
const maxHostFile = 4 << 20

// findNamedAgent looks through dir and all folders below it. Links can form a
// circle, so each real folder is read once. What this user cannot read, the
// Host cannot read either.
func findNamedAgent(dir, id string, seen map[string]bool) (string, error) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || seen[real] {
		return "", nil
	}
	seen[real] = true
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if info.IsDir() {
			if found, err := findNamedAgent(path, id, seen); found != "" || err != nil {
				return found, err
			}
			continue
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".md" && ext != ".json" {
			continue
		}
		base := strings.TrimSuffix(entry.Name(), filepath.Ext(path))
		if base == "agent" && ext == ".md" {
			base = filepath.Base(dir)
		}
		if base == id || declaredName(path) == id {
			return path, nil
		}
		// In Markdown the name is at the top, but in JSON it can be anywhere.
		if ext == ".json" && info.Size() > maxHostFile {
			return "", fmt.Errorf("%w: %s is too large to check for an Agent named %s; move it, or use another project folder", ErrSessionConflict, path, id)
		}
	}
	return "", nil
}

func findNamedSkill(dir, id string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		doc := filepath.Join(path, "SKILL.md")
		// A folder without SKILL.md is not a Skill to any Host.
		if info, err := os.Stat(doc); err != nil || !info.Mode().IsRegular() {
			continue
		}
		if entry.Name() == id || declaredName(doc) == id {
			return path
		}
	}
	return ""
}

// SkillFolderName returns the name a Skill folder declares in SKILL.md.
func SkillFolderName(dir string) string { return declaredName(filepath.Join(dir, "SKILL.md")) }

// declaredName reads the name a Host file gives itself. A file no Host could
// read has no name.
func declaredName(path string) string {
	raw := hostFileHead(path)
	if strings.EqualFold(filepath.Ext(path), ".json") {
		var doc struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(raw, &doc)
		return doc.Name
	}
	for _, line := range frontmatter(string(raw)) {
		if value, ok := strings.CutPrefix(line, "name:"); ok {
			return yamlPlain(value)
		}
	}
	return ""
}

func frontmatter(text string) []string {
	text = strings.TrimPrefix(text, "\ufeff")
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if strings.TrimSpace(lines[0]) != "---" {
		return nil
	}
	for i, line := range lines[1:] {
		if strings.TrimSpace(line) == "---" {
			return lines[1 : i+1]
		}
	}
	return nil
}

func yamlPlain(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 1 && (value[0] == '"' || value[0] == '\'') {
		if end := strings.IndexByte(value[1:], value[0]); end >= 0 {
			return value[1 : end+1]
		}
	}
	if i := strings.Index(value, " #"); i >= 0 {
		value = strings.TrimSpace(value[:i])
	}
	return value
}

func hostFileHead(path string) []byte {
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	raw, _ := io.ReadAll(io.LimitReader(f, maxHostFile))
	return raw
}

// plainServerName accepts names that are safe inside a Codex config key.
func plainServerName(name string) bool {
	for _, r := range name {
		if !(r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return name != ""
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
