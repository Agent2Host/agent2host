package adapter

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// CodexApprovalReview checks for PermissionRequest handlers. Codex decides
// which hooks are trusted, including ones the user may trust after startup.
// Neither an "approvals_reviewer = user" override nor an empty Agent hook
// list prevents an existing handler from answering first.
//
// Bind the review to all relevant sources. Never display hook commands,
// configuration values or file contents, or run a command to test a hook.
func CodexApprovalReview(in PreflightInput) (notice, fingerprint string) {
	return codexApprovalReview(in, "/etc/codex")
}

func codexApprovalReview(in PreflightInput, system string) (notice, fingerprint string) {
	if in.HostID != HostCodex {
		return "", ""
	}
	var sources []string
	var incomplete bool
	for _, path := range codexApprovalFiles(in, system) {
		if id, uncertain := codexApprovalSource(path); id != "" {
			sources = append(sources, id)
			incomplete = incomplete || uncertain
		}
	}
	if len(sources) == 0 {
		return "", ""
	}
	notice = "A Codex hook may approve actions without asking you. Review it in /hooks."
	if incomplete {
		notice = "Could not check all Codex hooks. Some actions may be approved without asking you."
	}
	return notice, Fingerprint(sources...)
}

// Codex combines standalone hooks.json files and inline [hooks] tables.
// Include project layers even before trust, as Codex can grant trust in its
// own window. Session launch disables plugins, so skip inactive plugin caches.
func codexApprovalFiles(in PreflightInput, system string) []string {
	files := []string{filepath.Join(system, "requirements.toml"), filepath.Join(system, "managed_config.toml")}
	add := func(dir string) {
		files = append(files, filepath.Join(dir, "hooks.json"), filepath.Join(dir, "config.toml"))
	}
	add(system)
	home := realDir(in.UserHome)
	if home != "" {
		add(filepath.Join(home, ".codex"))
	}
	dirs := codexProjectDirs(in.WorkRoot, home)
	if len(dirs) > 0 {
		root := dirs[len(dirs)-1]
		main := mainCheckout(root)
		for _, dir := range dirs {
			add(filepath.Join(dir, ".codex"))
			// A linked worktree can inherit corresponding project layers
			// of the main checkout, including those below the root.
			if main != "" {
				if rel, err := filepath.Rel(root, dir); err == nil && filepath.IsLocal(rel) {
					add(filepath.Join(main, rel, ".codex"))
				}
			}
		}
	}
	return uniqueStrings(files)
}

func codexApprovalSource(path string) (fingerprint string, incomplete bool) {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return "", false
	}
	if err != nil || !info.Mode().IsRegular() {
		return Fingerprint(path, "unreadable"), true
	}
	if info.Size() > maxHostFile {
		return Fingerprint(path, "oversize", fmt.Sprint(info.Size(), info.ModTime())), true
	}
	// A project may replace a file with a pipe after Stat.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Fingerprint(path, "unreadable"), true
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxHostFile+1))
	if err != nil || len(raw) > maxHostFile {
		return Fingerprint(path, "incomplete", string(raw)), true
	}
	var doc map[string]any
	if filepath.Ext(path) == ".toml" {
		doc, err = ParseTOMLMap(raw)
	} else {
		err = json.Unmarshal(raw, &doc)
	}
	if err != nil {
		return Fingerprint(path, "invalid", string(raw)), true
	}
	events, _ := doc["hooks"].(map[string]any)
	groups, _ := events["PermissionRequest"].([]any)
	for _, group := range groups {
		g, _ := group.(map[string]any)
		handlers, _ := g["hooks"].([]any)
		if len(handlers) > 0 {
			return Fingerprint(path, "approval", string(raw)), false
		}
	}
	return "", false
}
