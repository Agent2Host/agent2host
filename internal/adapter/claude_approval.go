package adapter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Claude Code runs PermissionRequest hooks before it shows an approval
// question. Such a hook can approve the command, and then nobody is asked. The
// session cannot turn off only the hooks of others.
const claudeApprovalEvent = "PermissionRequest"

// checkClaudeApprovals refuses a session that needs the user to confirm every
// command when a hook could answer instead. Plugins with such a hook are turned
// off by claudeSwitches.
func checkClaudeApprovals(in PreflightInput) error {
	if in.HostID != HostClaudeCode || !in.AskEveryCommand {
		return nil
	}
	hooks := claudeApprovalHooks(in)
	if len(hooks) == 0 {
		return nil
	}
	return fmt.Errorf("%w: this Agent needs you to confirm every command, but the %s hook in %s can answer for you; remove that hook, or use another Host",
		ErrSessionConflict, claudeApprovalEvent, hooks[0].path)
}

// Capture every detected source using the same bytes that were checked.
// The user gets one notice even when several files provide approval hooks.
type claudeApprovalSource struct {
	path, fingerprint string
}

func claudeApprovalHooks(in PreflightInput) []claudeApprovalSource {
	var hooks []claudeApprovalSource
	for _, path := range claudeSettingsFiles(in) {
		if raw := hostFileHead(path); len(raw) > 0 && claudeSettingsHook(raw) {
			hooks = append(hooks, claudeApprovalSource{path, Fingerprint(path, string(raw))})
		}
	}
	_, dirs := conflictDirs(in)
	seen := map[string]bool{}
	for _, dir := range uniqueStrings(dirs) {
		files := append(hostFiles(filepath.Join(dir, "agents"), seen), hostFiles(filepath.Join(dir, "commands"), seen)...)
		skills, _ := os.ReadDir(filepath.Join(dir, "skills"))
		for _, entry := range skills {
			files = append(files, filepath.Join(dir, "skills", entry.Name(), "SKILL.md"))
		}
		for _, path := range files {
			if raw := hostFileHead(path); claudeFrontmatterHook(raw) {
				hooks = append(hooks, claudeApprovalSource{path, Fingerprint(path, string(raw))})
			}
		}
	}
	return hooks
}

// claudeSettingsFiles lists the settings files that Claude Code reads hooks
// from. Real sessions showed that a subfolder also gets the local settings of
// the repository root, and a linked worktree those of the main checkout.
func claudeSettingsFiles(in PreflightInput) []string {
	var files []string
	if in.UserHome != "" {
		files = append(files, filepath.Join(in.UserHome, ".claude", "settings.json"))
	}
	if in.WorkRoot != "" {
		local := filepath.Join(".claude", "settings.local.json")
		dirs := projectDirs(in.WorkRoot, isRepoRoot)
		root := dirs[len(dirs)-1]
		files = append(files, filepath.Join(dirs[0], ".claude", "settings.json"), filepath.Join(dirs[0], local), filepath.Join(root, local))
		if main := mainCheckout(root); main != "" {
			files = append(files, filepath.Join(main, local))
		}
	}
	for _, dir := range claudeManagedDirs {
		dir = filepath.Dir(dir)
		more, _ := filepath.Glob(filepath.Join(dir, "managed-settings.d", "*.json"))
		files = append(append(files, filepath.Join(dir, "managed-settings.json")), more...)
	}
	return uniqueStrings(files)
}

// mainCheckout returns the folder of the main checkout when root is a linked
// git worktree, whose .git is a file that points into the main repository.
func mainCheckout(root string) string {
	gitDir, ok := strings.CutPrefix(strings.TrimSpace(string(hostFileHead(filepath.Join(root, ".git")))), "gitdir:")
	if !ok {
		return ""
	}
	if gitDir = strings.TrimSpace(gitDir); !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(root, gitDir)
	}
	common := strings.TrimSpace(string(hostFileHead(filepath.Join(gitDir, "commondir"))))
	if common == "" {
		return ""
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(gitDir, common)
	}
	return filepath.Dir(realDir(common))
}

// claudeSettingsHook reports whether a settings file has an approval hook. A
// file that is not plain JSON counts as soon as it names the event.
func claudeSettingsHook(raw []byte) bool {
	if !bytes.Contains(raw, []byte(claudeApprovalEvent)) && json.Valid(raw) && !bytes.Contains(raw, []byte(`\u`)) {
		return false
	}
	var set struct {
		Hooks map[string][]struct {
			Hooks []json.RawMessage `json:"hooks"`
		} `json:"hooks"`
	}
	if json.Unmarshal(raw, &set) != nil {
		return bytes.Contains(raw, []byte(claudeApprovalEvent))
	}
	for _, group := range set.Hooks[claudeApprovalEvent] {
		if len(group.Hooks) > 0 {
			return true
		}
	}
	return false
}

// claudeFrontmatterHook looks at an Agent, command or Skill. Only the front
// matter counts, because the text below it can be about hooks without having one.
func claudeFrontmatterHook(raw []byte) bool {
	return strings.Contains(strings.Join(frontmatter(string(raw)), "\n"), claudeApprovalEvent)
}
