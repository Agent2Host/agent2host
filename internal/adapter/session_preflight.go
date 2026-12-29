package adapter

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// ErrSessionConflict is a refusal: something already on this machine would
// replace or join what this session is supposed to load.
var ErrSessionConflict = errors.New("session conflict")

// PreflightInput is what the Host would find around this session. check, run
// and the last step before launch all use it, so they give the same answer.
type PreflightInput struct {
	HostID      string
	HostVersion string
	Executable  string
	WorkRoot    string
	UserHome    string
	AgentID     string
	SkillIDs    []string
	MCPServers  []string
	// AskEveryCommand means that nobody but the user may approve a command.
	AskEveryCommand bool
	// Subagents means that the planned session lets the Agent start them.
	Subagents bool
	// ReadOnly excludes a project in a parent directory Grok must keep writable.
	ReadOnly bool
}

// CheckSession refuses what would take the place of this session's own files,
// or of the user's approval. It runs again right before launch, because files
// can change while the user reads the warnings.
func CheckSession(in PreflightInput) error {
	if err := CheckNameConflicts(in); err != nil {
		return err
	}
	if in.Subagents {
		if path := antigravityOutsideRole(in); path != "" {
			return fmt.Errorf("%w: %s can now add a role that this Agent does not declare; start the session again", ErrSessionConflict, path)
		}
	}
	return checkClaudeApprovals(in)
}

// sessionSwitches lists what this session has to turn off, besides tool servers,
// and what the user should know about this folder and machine first.
func sessionSwitches(in PreflightInput) (off, notices []string, approvalHooks string, err error) {
	switch in.HostID {
	case HostClaudeCode:
		return claudeSwitches(in)
	case HostGrok:
		off, notices, err = grokClaudeSwitches(in)
	case HostCodex:
		var notice string
		notice, approvalHooks = CodexApprovalReview(in)
		if approvalHooks != "" {
			notices = append(notices, notice)
		}
		if off = codexOtherSkills(in); len(off) > 0 {
			notices = append(notices, fmt.Sprintf("These Skills are off in this session, because the Agent has its own with the same name: %s.", strings.Join(off, ", ")))
		}
	case HostAntigravityCLI:
		if path := antigravityOutsideRole(in); path != "" {
			notices = []string{fmt.Sprintf("This Agent cannot start subagents in this session, because %s can add a role with its own tool servers.", path)}
		}
	}
	return off, notices, approvalHooks, err
}

// CheckSwitches runs right before launch. A new item that needs disabling
// or a change to any reviewed approval settings requires a fresh decision.
func CheckSwitches(in PreflightInput, planned LaunchPlan) error {
	off, _, approvalHooks, err := sessionSwitches(in)
	if err != nil {
		return err
	}
	for _, name := range off {
		if !slices.Contains(planned.TurnedOff, name) {
			return fmt.Errorf("%w: %s was added while this session was being prepared; start the session again", ErrSessionConflict, name)
		}
	}
	var rules CodexRules
	if in.HostID == HostCodex {
		rules, err = codexRules(in, "/etc/codex")
		if err != nil {
			return err
		}
	}
	if approvalHooks != planned.Risks.ApprovalHooks || rules != planned.Risks.CodexRules {
		return fmt.Errorf("%w: approval settings changed during startup. Review them and try again", ErrSessionConflict)
	}
	return nil
}

// antigravityOutsideRole returns a file that can add a role to this session, or
// "". Some of these files name other folders; what is in those is not looked up.
func antigravityOutsideRole(in PreflightInput) string {
	if in.HostID != HostAntigravityCLI {
		return ""
	}
	seen := map[string]bool{}
	dirs, plugins := antigravityDirs(in.WorkRoot, realDir(in.UserHome))
	for _, dir := range append(dirs, plugins...) {
		for _, path := range hostFiles(filepath.Join(dir, "agents"), seen) {
			if strings.EqualFold(filepath.Ext(path), ".md") {
				return path
			}
		}
		for _, name := range []string{"agents.json", "plugins.json"} {
			if path := filepath.Join(dir, name); len(hostFileHead(path)) > 0 {
				return path
			}
		}
	}
	// The top folder of a project can name a folder for personal roles.
	if roots := antigravityProjectDirs(in.WorkRoot); len(roots) > 0 {
		path := filepath.Join(roots[len(roots)-1], ".gemini", "config.json")
		if raw := hostFileHead(path); bytes.Contains(raw, []byte("personal_customization_dir")) || bytes.Contains(raw, []byte(`\u`)) {
			return path
		}
	}
	return ""
}

// SessionPreflight runs CheckSession. For Codex it also returns the tool
// servers that this session has to turn off by name. The other Hosts load only
// the servers in the session's own files.
func SessionPreflight(in PreflightInput) ([]ForeignServer, error) {
	if err := CheckSession(in); err != nil || in.HostID != HostCodex {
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
	for _, srv := range foreign {
		name := srv.Name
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

// CheckNameConflicts looks where each Host looks. Real sessions showed that on
// most Hosts an Agent or Skill in the project wins over the copy in the session
// folder, and that Claude Code also prefers the user's own Skills.
func CheckNameConflicts(in PreflightInput) error {
	if in.HostID == HostGrok {
		return checkGrokProject(in)
	}
	if in.HostID == HostCodex {
		// The Codex role is session text, not a named file, and codexOtherSkills
		// finds the Skills that the session turns off.
		return nil
	}
	agents, skills := conflictDirs(in)
	name := in.AgentID
	if in.HostID == HostClaudeCode {
		name = ClaudeSessionAgent(name)
	}
	seen := map[string]bool{}
	for _, dir := range uniqueStrings(agents) {
		if in.AgentID == "" {
			break
		}
		path, err := findNamedAgent(filepath.Join(dir, "agents"), name, seen)
		if err != nil {
			return err
		}
		if path != "" {
			return nameConflict(in.HostID, "Agent", name, path)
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

// ClaudeSessionAgent is the name of an Agent in its Claude Code session. Claude
// Code has agents of its own, such as "plan". In a folder that is not trusted it
// uses those in place of a session file with the same name (seen with 2.1.358).
func ClaudeSessionAgent(agentID string) string { return "a2h-" + agentID }

// conflictDirs lists the folders whose agents/ and skills/ can hide the
// session's own.
func conflictDirs(in PreflightInput) (agents, skills []string) {
	home := realDir(in.UserHome)
	switch in.HostID {
	case HostClaudeCode:
		// Without a repository, Claude Code reads all folders above this one.
		dirs, _ := dirsUpTo(in.WorkRoot, isRepoRoot)
		for _, dir := range dirs {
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
		for _, dir := range codexProjectDirs(in.WorkRoot, home) {
			skills = append(skills, filepath.Join(dir, ".agents"), filepath.Join(dir, ".codex"))
		}
		if home != "" {
			skills = append(skills, filepath.Join(home, ".codex"))
		}
		return nil, skills
	case HostAntigravityCLI:
		// The session's role has a name of its own, and its Skills win over
		// others with the same name. Only a plugin's Skill is listed next to
		// ours, and then nothing but the role's text tells them apart.
		_, plugins := antigravityDirs(in.WorkRoot, home)
		return nil, plugins
	}
	return agents, skills
}

// antigravityDirs lists the folders that Antigravity CLI takes roles and Skills
// from, and the plugins in them that are turned on. "agy agents" lists the roles
// from all of these (agy 1.6.3).
func antigravityDirs(workRoot, home string) (dirs, plugins []string) {
	for _, dir := range antigravityProjectDirs(workRoot) {
		for _, name := range antigravityDirNames {
			dirs = append(dirs, filepath.Join(dir, name))
		}
	}
	var user struct {
		Plugins map[string]struct {
			Enabled *bool `json:"enabled"`
		} `json:"plugins"`
	}
	if home != "" {
		gemini := filepath.Join(home, ".gemini")
		dirs = append(dirs, filepath.Join(gemini, "config"), gemini, filepath.Join(gemini, "antigravity-cli"))
		_ = json.Unmarshal(hostFileHead(filepath.Join(gemini, "config", "config.json")), &user)
	}
	for _, dir := range dirs {
		entries, _ := os.ReadDir(filepath.Join(dir, "plugins"))
		for _, entry := range entries {
			plugin := filepath.Join(dir, "plugins", entry.Name())
			if on := user.Plugins[entry.Name()].Enabled; (on == nil || *on) && exists(filepath.Join(plugin, "plugin.json")) {
				plugins = append(plugins, plugin)
			}
		}
	}
	return dirs, plugins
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

// isRepoRoot reports whether dir is the top of a Git repository. A submodule or
// a linked worktree has a .git file; a .git folder without HEAD is nothing.
func isRepoRoot(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil && (!info.IsDir() || exists(filepath.Join(dir, ".git", "HEAD")))
}

func exists(path string) bool {
	_, err := os.Stat(path)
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

// dirsUpTo lists dir and its parents up to the first one that top accepts, and
// says whether there is one. If not, it lists all of them.
func dirsUpTo(dir string, top func(string) bool) ([]string, bool) {
	dirs := ancestors(dir)
	i := slices.IndexFunc(dirs, top)
	if i < 0 {
		return dirs, false
	}
	return dirs[:i+1], true
}

// projectDirs lists dir and its parents up to the first top that is found, or
// only dir itself. The tops are tried in order.
func projectDirs(dir string, tops ...func(string) bool) []string {
	for _, top := range tops {
		if dirs, found := dirsUpTo(dir, top); found {
			return dirs
		}
	}
	dirs := ancestors(dir)
	return dirs[:min(len(dirs), 1)]
}

// codexProjectDirs lists the folders that Codex reads as part of the project.
// The user can choose what marks the top of a project.
func codexProjectDirs(dir, home string) []string {
	markers := []any{".git"}
	files := []string{"/etc/codex/config.toml"}
	if home != "" {
		files = append(files, filepath.Join(home, ".codex", "config.toml"))
	}
	for _, path := range files {
		if doc, err := ParseTOMLMap(hostFileHead(path)); err == nil {
			if list, ok := doc["project_root_markers"].([]any); ok {
				markers = list
			}
		}
	}
	return projectDirs(dir, func(d string) bool {
		return slices.ContainsFunc(markers, func(marker any) bool {
			name, ok := marker.(string)
			return ok && (name == ".git" && isRepoRoot(d) || name != ".git" && exists(filepath.Join(d, name)))
		})
	})
}

// AntigravityTopMarker marks the top folder of a checkout of many repositories,
// and goes before the top of a single one. The session folder has it too, or
// Antigravity CLI would also read the folders above it when they belong to a
// repository, such as a home folder under version control.
const AntigravityTopMarker = ".repo"

// antigravityProjectDirs lists the folders that Antigravity CLI reads as part
// of the project (seen with "agy agents", agy 1.6.3).
func antigravityProjectDirs(dir string) []string {
	return projectDirs(dir, func(d string) bool {
		return exists(filepath.Join(d, AntigravityTopMarker))
	}, func(d string) bool {
		return isRepoRoot(d) || exists(filepath.Join(d, ".jj"))
	})
}

// maxHostFile limits how much of a Host file is read to find its name.
const maxHostFile = 4 << 20

// findNamedAgent looks through dir and all folders below it.
func findNamedAgent(dir, id string, seen map[string]bool) (string, error) {
	for _, path := range hostFiles(dir, seen) {
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".md" && ext != ".json" {
			continue
		}
		base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		if base == "agent" && ext == ".md" {
			base = filepath.Base(filepath.Dir(path))
		}
		if base == id || declaredName(path) == id {
			return path, nil
		}
		// In Markdown the name is at the top, but in JSON it can be anywhere.
		if info, err := os.Stat(path); ext == ".json" && err == nil && info.Size() > maxHostFile {
			return "", fmt.Errorf("%w: %s is too large to check for an Agent named %s; move it, or use another project folder", ErrSessionConflict, path, id)
		}
	}
	return "", nil
}

// hostFiles lists the files in dir and in all folders below it. Links can form
// a circle, so each real folder is read once. What this user cannot read, the
// Host cannot read either.
func hostFiles(dir string, seen map[string]bool) []string {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || seen[real] {
		return nil
	}
	seen[real] = true
	var files []string
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if info, err := os.Stat(path); err != nil {
			continue
		} else if info.IsDir() {
			files = append(files, hostFiles(path, seen)...)
		} else {
			files = append(files, path)
		}
	}
	return files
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
