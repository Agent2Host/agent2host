package runtime

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/codex"
)

func projectedSkillIDs(plan adapter.NativeProjectionPlan) []string {
	seen := map[string]bool{}
	var ids []string
	for _, f := range plan.Files {
		if plan.Layout != nil {
			if id, ok := plan.Layout.SkillID(f); ok && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
			continue
		}
		rel := filepath.ToSlash(f.RelPath)
		var id string
		switch {
		case strings.HasPrefix(rel, "skills/") && strings.HasSuffix(rel, "/SKILL.md"):
			id = strings.TrimSuffix(strings.TrimPrefix(rel, "skills/"), "/SKILL.md")
		case strings.HasPrefix(rel, ".agents/skills/") && strings.HasSuffix(rel, "/SKILL.md"):
			id = strings.TrimSuffix(strings.TrimPrefix(rel, ".agents/skills/"), "/SKILL.md")
		case strings.Contains(rel, "/.agents/skills/") && strings.HasSuffix(rel, "/SKILL.md"):
			_, rest, _ := strings.Cut(rel, "/.agents/skills/")
			id = strings.TrimSuffix(rest, "/SKILL.md")
		}
		if id == "" || strings.Contains(id, "/") || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids
}

var errNoSessionHome = errors.New("runtime: Codex session home requires a run-private directory")

// prepareNativeSession sets up the per-run home that Kiro, Codex and Grok load
// session files from. It lives in the run directory, so concurrent sessions
// stay apart and nothing is written to the user's own Host home.
func prepareNativeSession(p Prepared) error {
	switch p.HostID {
	case adapter.HostGrok:
		// Grok unpacks its own runtime under HOME/.grok even when GROK_HOME
		// points elsewhere. Never copy the user's login or install directory.
		if !filepath.IsAbs(p.Private) || !filepath.IsAbs(p.UserHome) {
			return errors.New("runtime: Grok needs an absolute HOME and a private session directory")
		}
		return os.Mkdir(filepath.Join(p.Private, adapter.GrokUserHomeRel), runtimeDirMode)
	case adapter.HostKiro:
		return prepareKiroSessionHome(p)
	case adapter.HostCodex:
		return prepareCodexSessionHome(p)
	default:
		return nil
	}
}

func prepareKiroSessionHome(p Prepared) error {
	session, err := rootFor(p, adapter.DestNativeHome)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(session, runtimeDirMode); err != nil {
		return err
	}
	return copyKiroUserSettings(p, session)
}

func copyKiroUserSettings(p Prepared, session string) error {
	if p.UserHome == "" {
		return nil
	}
	src := filepath.Join(p.UserHome, ".kiro", "settings", "cli.json")
	info, err := os.Lstat(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	body, err := io.ReadAll(io.LimitReader(in, 1<<20))
	if err != nil {
		return err
	}
	destDir := filepath.Join(session, "settings")
	if err := os.MkdirAll(destDir, runtimeDirMode); err != nil {
		return err
	}
	dest := filepath.Join(destDir, "cli.json")
	return os.WriteFile(dest, body, 0o600)
}

func prepareCodexSessionHome(p Prepared) error {
	if p.Private == "" {
		return errNoSessionHome
	}
	session := filepath.Join(p.Private, codex.SessionUserHomeRel)
	if err := os.MkdirAll(filepath.Join(session, ".agents", "skills"), runtimeDirMode); err != nil {
		return err
	}
	if err := preserveCodexUserHomeLinks(p, session); err != nil {
		return err
	}
	return linkCodexUserSkills(p, session)
}

// codexGitFiles are the Git settings a session still sees under its own HOME.
// SSH keys and stored Git passwords are left out on purpose.
var codexGitFiles = []string{
	".gitconfig",
	".gitignore_global",
	filepath.Join(".config", "git", "config"),
	filepath.Join(".config", "git", "ignore"),
	filepath.Join(".config", "git", "attributes"),
}

func preserveCodexUserHomeLinks(p Prepared, session string) error {
	if p.UserHome == "" {
		return nil
	}
	for _, rel := range codexGitFiles {
		src := filepath.Join(p.UserHome, rel)
		if _, err := os.Lstat(src); err != nil {
			continue
		}
		dest := filepath.Join(session, rel)
		if err := os.MkdirAll(filepath.Dir(dest), runtimeDirMode); err != nil {
			return err
		}
		if _, err := os.Lstat(dest); err == nil {
			continue
		}
		if err := os.Symlink(src, dest); err != nil && !os.IsExist(err) {
			return err
		}
	}
	return nil
}

func linkCodexUserSkills(p Prepared, session string) error {
	if p.UserHome == "" {
		return nil
	}
	srcRoot := filepath.Join(p.UserHome, ".agents", "skills")
	entries, err := os.ReadDir(srcRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	skip := map[string]bool{}
	for _, id := range p.SkillIDs {
		skip[id] = true
	}
	destRoot := filepath.Join(session, ".agents", "skills")
	for _, entry := range entries {
		name := entry.Name()
		if name == "" || skip[name] {
			continue
		}
		src := filepath.Join(srcRoot, name)
		if skip[adapter.SkillFolderName(src)] {
			continue
		}
		info, err := os.Lstat(src)
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			followed, ferr := os.Stat(src)
			if ferr != nil || !followed.IsDir() {
				continue
			}
		} else if !info.IsDir() {
			continue
		}
		dest := filepath.Join(destRoot, name)
		if _, err := os.Lstat(dest); err == nil {
			continue
		}
		if err := os.Symlink(src, dest); err != nil && !os.IsExist(err) {
			return err
		}
	}
	return nil
}
