package adapter

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// GrokHomeRel keeps native configuration separate from files supplied by
// the Agent System. Both live inside the disposable session workspace.
const GrokHomeRel = ".a2h-grok"
const GrokUserHomeRel = "grok-user"

// CheckGrokSecretNames prevents an Agent binding from becoming a config
// overlay, another login, or an alternate backend for the unified CLI.
func CheckGrokSecretNames(refs []SecretRef) error {
	for _, ref := range refs {
		name := strings.ToUpper(ref.Name)
		for _, prefix := range []string{"GROK_", "XAI_", "CURSOR_", "XDG_", "NODE_", "BUN_", "DYLD_", "LD_", "GIT_CONFIG_"} {
			if strings.HasPrefix(name, prefix) {
				return fmt.Errorf("%w: %s is reserved for Grok or its runtime", ErrDeliveryIncomplete, ref.Name)
			}
		}
	}
	return nil
}

// Folder trust enables project hooks, plug-ins and language servers together
// with the session's own hooks. A private HOME does not disable those files.
// Check before asking to start, and again after materializing the session.
func checkGrokProject(in PreflightInput) error {
	root := realDir(in.WorkRoot)
	if root == "" {
		return nil
	}
	dirs, trust := grokProjectScope(root)
	if trust == "" || filepath.Dir(trust) == trust {
		return fmt.Errorf("%w: cannot determine a safe Grok trust scope for %s; check the Git repository or select another project", ErrSessionConflict, root)
	}
	if in.ReadOnly {
		// workspace_write=false cannot remove the inherited write grant
		// on a temporary parent directory. Grok rejects these at startup.
		for _, temp := range []string{"/tmp", "/var/tmp", os.TempDir()} {
			if temp != "" && grokPathsOverlap(root, realDir(temp)) {
				return fmt.Errorf("%w: Grok cannot make %s read-only where it overlaps a writable temporary directory; choose a project separate from %s", ErrSessionConflict, root, temp)
			}
		}
	}
	if in.UserHome != "" {
		native := realDir(filepath.Join(in.UserHome, ".grok"))
		login := realDir(filepath.Join(native, "auth.json"))
		if grokPathsOverlap(root, native) || grokPathsOverlap(trust, native) || grokPathsOverlap(root, login) {
			return fmt.Errorf("%w: choose a project separate from the Grok installation and saved login", ErrSessionConflict)
		}
	}
	for _, dir := range dirs {
		for _, rel := range []string{".grok/lsp.json", ".grok/hooks", ".grok/plugins", ".claude/plugins"} {
			path := filepath.Join(dir, rel)
			st, err := os.Stat(path)
			if os.IsNotExist(err) {
				continue
			}
			if err == nil && st.IsDir() {
				if files, err := os.ReadDir(path); err == nil && len(files) == 0 {
					continue
				}
			}
			return grokProjectConflict(path)
		}
		for _, rel := range []string{".grok/config.toml", ".mcp.json", ".claude/settings.json", ".claude/settings.local.json"} {
			path := filepath.Join(dir, rel)
			st, err := os.Stat(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil || !st.Mode().IsRegular() || st.Size() > maxHostFile {
				return grokProjectConflict(path)
			}
			raw := hostFileHead(path)
			if int64(len(raw)) != st.Size() {
				return grokProjectConflict(path)
			}
			var doc map[string]any
			if strings.HasSuffix(rel, ".toml") {
				doc, err = ParseTOMLMap(raw)
			} else {
				err = json.Unmarshal(raw, &doc)
			}
			if err != nil {
				return grokProjectConflict(path)
			}
			// Grok still merges Claude permission settings with compatibility
			// imports off. The MCP allowlist matches command lines, so another
			// entry can reuse a permitted command with a different environment.
			for _, key := range []string{"mcp_servers", "mcpServers", "permission", "permissions", "env", "plugins", "enabledPlugins", "extraKnownMarketplaces"} {
				if _, present := doc[key]; present {
					return grokProjectConflict(path)
				}
			}
		}
		for _, vendor := range []string{".grok", ".agents"} {
			if err := checkGrokSkills(filepath.Join(dir, vendor), in.SkillIDs); err != nil {
				return err
			}
		}
	}
	return nil
}

// Existing ancestors also need an identity check on case-insensitive volumes.
// Use the lexical path too, since a fixed project may not exist until run.
func grokPathsOverlap(a, b string) bool {
	contains := func(parent, child string) bool {
		if PathUnderHome(child, parent) {
			return true
		}
		base, err := os.Stat(parent)
		if err != nil {
			return !os.IsNotExist(err)
		}
		for dir := child; ; dir = filepath.Dir(dir) {
			info, err := os.Stat(dir)
			if (err != nil && !os.IsNotExist(err)) || (err == nil && os.SameFile(base, info)) {
				return true
			}
			if filepath.Dir(dir) == dir {
				return false
			}
		}
	}
	return contains(a, b) || contains(b, a)
}

func grokProjectConflict(path string) error {
	return fmt.Errorf("%w: Grok could load extra programs or change this Agent's permissions from %s; use a project folder without that configuration", ErrSessionConflict, path)
}

// Grok discovers nested SKILL.md files and also treats commands/*.md as
// Skills. A declared name wins over the file or directory name.
func checkGrokSkills(root string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	check := func(file, fallback string) error {
		name := declaredName(file)
		if name == "" {
			name = fallback
		}
		if slices.Contains(ids, name) {
			return nameConflict(HostGrok, "Skill", name, file)
		}
		return nil
	}
	for _, file := range hostFiles(filepath.Join(root, "skills"), map[string]bool{}) {
		if strings.EqualFold(filepath.Base(file), "SKILL.md") {
			if err := check(file, filepath.Base(filepath.Dir(file))); err != nil {
				return err
			}
		}
	}
	dir := filepath.Join(root, "commands")
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if ext := filepath.Ext(entry.Name()); !entry.IsDir() && strings.EqualFold(ext, ".md") {
			if err := check(filepath.Join(dir, entry.Name()), strings.TrimSuffix(entry.Name(), ext)); err != nil {
				return err
			}
		}
	}
	return nil
}

// GrokTrustRoot identifies the scope of Grok's folder-trust prompt. Linked
// worktrees share trust with their main checkout. Never run Git or a project
// helper to discover the folder.
func GrokTrustRoot(workRoot string) string {
	_, trust := grokProjectScope(workRoot)
	return trust
}

var grokGitHead = regexp.MustCompile(`^(ref: refs/[^[:space:]]+|[[:xdigit:]]{40}|[[:xdigit:]]{64})$`)

// An incomplete .git directory does not stop native repository discovery.
// Refuse ambiguous boundaries instead of approving a larger enclosing repo.
func grokProjectScope(workRoot string) ([]string, string) {
	dirs := ancestors(workRoot)
	for i, dir := range dirs {
		git := filepath.Join(dir, ".git")
		info, err := os.Lstat(git)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return nil, ""
		}
		if !info.IsDir() {
			target, ok := strings.CutPrefix(strings.TrimSpace(string(hostFileHead(git))), "gitdir: ")
			if !ok || target == "" {
				return nil, ""
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(dir, target)
			}
			git = realDir(target)
		}
		if !grokGitHead.MatchString(strings.TrimSpace(string(hostFileHead(filepath.Join(git, "HEAD"))))) {
			return nil, ""
		}
		common, trust := git, dir
		if link := filepath.Join(git, "commondir"); exists(link) {
			common = strings.TrimSpace(string(hostFileHead(link)))
			if common == "" {
				return nil, ""
			}
			if !filepath.IsAbs(common) {
				common = filepath.Join(git, common)
			}
			common = realDir(common)
			if filepath.Base(common) != ".git" || filepath.Dir(git) != filepath.Join(common, "worktrees") {
				return nil, ""
			}
			trust = filepath.Dir(common)
		}
		for _, name := range []string{"refs", "objects"} {
			if info, err := os.Stat(filepath.Join(common, name)); err != nil || !info.IsDir() {
				return nil, ""
			}
		}
		return dirs[:i+1], trust
	}
	if len(dirs) == 0 {
		return nil, ""
	}
	return dirs[:1], dirs[0]
}

// TrustGrokProject is called only after explicit folder approval. Grok's
// sandbox locks trusted_folders.toml before its interactive question can save
// the answer. --trust records it before sandbox setup in this run's GROK_HOME.
func TrustGrokProject(plans *Plans, workRoot string) error {
	if plans == nil || plans.Projection.HostID != HostGrok || !filepath.IsAbs(workRoot) {
		return fmt.Errorf("%w: missing Grok project", ErrSessionConflict)
	}
	lp := &plans.Launch
	if err := checkGrokFlags(lp.Args); err != nil {
		return err
	}
	lp.GrokProject = realDir(workRoot)
	lp.GrokTrustRoot = GrokTrustRoot(lp.GrokProject)
	lp.Args = append(slices.Clone(lp.Args), "--trust")
	return VerifyGrokTrust(*lp, workRoot)
}

// VerifyGrokTrust checks that the actual launch cannot persist trust in the
// user's normal home or extend an earlier prompt to a different repository.
func VerifyGrokTrust(lp LaunchPlan, workRoot string) error {
	n := len(lp.Args)
	if n == 0 || lp.Args[n-1] != "--trust" || lp.GrokProject == "" || lp.GrokProject != realDir(workRoot) ||
		lp.GrokTrustRoot == "" || lp.GrokTrustRoot != GrokTrustRoot(workRoot) ||
		lp.Env["GROK_HOME"] != WorkspaceToken+"/"+GrokHomeRel || lp.Env["HOME"] != PrivateToken+"/"+GrokUserHomeRel ||
		lp.Env["GROK_AUTH_PATH"] != UserHomeToken+"/.grok/auth.json" {
		return fmt.Errorf("%w: Grok project trust or session location changed; start the session again", ErrSessionConflict)
	}
	return checkGrokFlags(lp.Args[:n-1])
}
