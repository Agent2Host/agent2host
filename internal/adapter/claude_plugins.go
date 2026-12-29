package adapter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// A Claude Code plugin can bring code that runs inside Claude Code itself. In
// real sessions (2.1.358) such code approved a command before any question, let
// one through that the Agent's own hook blocks, and added a tool. Claude Code
// has no switch for the code alone, so the session turns the whole plugin off.
const claudeCodeKey = "modules"

type claudePlugin struct {
	id, root string
	on       bool
}

// claudeSwitches lists the plugins that this session turns off, and what the
// user should know about them and about other hooks that approve.
func claudeSwitches(in PreflightInput) (off, notices []string, err error) {
	plugins, err := claudePlugins(in)
	if err != nil {
		return nil, nil, err
	}
	var named []string
	hook := claudeApprovalHook(in)
	for _, p := range plugins {
		approves := claudePluginHook(p.root)
		switch {
		case claudePluginCode(p.root), approves != "" && in.AskEveryCommand:
			off = append(off, p.id)
			if p.on {
				named = append(named, p.id)
			}
		case p.on && hook == "":
			hook = approves
		}
	}
	if len(named) > 0 {
		notices = append(notices, fmt.Sprintf("These Claude Code plugins are off in this session, because they can approve or change what this Agent does: %s.", strings.Join(uniqueStrings(named), ", ")))
	}
	if hook != "" && !in.AskEveryCommand {
		notices = append(notices, fmt.Sprintf("The %s hook in %s can answer Claude Code's approval questions for you.", claudeApprovalEvent, hook))
	}
	return uniqueStrings(off), notices, nil
}

// claudePlugins lists the plugins that Claude Code could load in this folder.
// It knows best itself, but does not name those of a project that is not trusted
// yet, and loads them once the user trusts the folder in the session's window.
func claudePlugins(in PreflightInput) ([]claudePlugin, error) {
	var plugins []claudePlugin
	// Older versions do not load such code.
	if in.AskEveryCommand || !HostVersionBefore(in.HostVersion, 2, 1, 286) {
		res := runBounded(boundedCommand{
			Exe: in.Executable, Args: []string{"plugin", "list", "--json"}, Env: hostListEnv(in.UserHome), Dir: nearestExistingDir(in.WorkRoot),
		})
		var listed []struct {
			ID             string `json:"id"`
			Enabled        bool   `json:"enabled"`
			ProjectEnabled bool   `json:"projectEnabled"`
			InstallPath    string `json:"installPath"`
		}
		if res.Err != nil || json.Unmarshal([]byte(res.Stdout), &listed) != nil {
			return nil, fmt.Errorf("%w: Claude Code could not list its plugins, and a plugin can approve what this Agent may not do", ErrSessionConflict)
		}
		for _, p := range listed {
			// Those that are part of Claude Code have no path.
			if p.InstallPath != "" {
				plugins = append(plugins, claudePlugin{id: p.ID, root: p.InstallPath, on: p.Enabled || p.ProjectEnabled})
			}
		}
	}
	_, dirs := conflictDirs(in)
	for _, dir := range uniqueStrings(dirs) {
		entries, _ := os.ReadDir(filepath.Join(dir, "skills"))
		for _, entry := range entries {
			root := filepath.Join(dir, "skills", entry.Name())
			manifest := filepath.Join(root, ".claude-plugin", "plugin.json")
			if !exists(manifest) {
				continue
			}
			name := declaredName(manifest)
			if name == "" {
				name = entry.Name()
			}
			if id := name + "@skills-dir"; !slices.ContainsFunc(plugins, func(p claudePlugin) bool { return p.id == id && p.root == root }) {
				plugins = append(plugins, claudePlugin{id: id, root: root, on: true})
			}
		}
	}
	return plugins, nil
}

// claudePluginCode reports whether a plugin brings such code. Claude Code finds
// it through hooks/hooks.json or a file that the manifest names. Anything else
// with the key counts too, and so does a file that is not plain JSON.
func claudePluginCode(root string) bool {
	manifest := hostFileHead(filepath.Join(root, ".claude-plugin", "plugin.json"))
	docs := [][]byte{manifest, hostFileHead(filepath.Join(root, "hooks", "hooks.json"))}
	var doc struct {
		Hooks any `json:"hooks"`
	}
	_ = json.Unmarshal(manifest, &doc)
	files, ok := doc.Hooks.([]any)
	if !ok {
		files = []any{doc.Hooks}
	}
	for _, file := range files {
		if rel, ok := file.(string); ok {
			docs = append(docs, hostFileHead(filepath.Join(root, rel)))
		}
	}
	return slices.ContainsFunc(docs, func(raw []byte) bool {
		var doc any
		if json.Unmarshal(raw, &doc) != nil {
			return bytes.Contains(raw, []byte(claudeCodeKey))
		}
		return hasJSONKey(doc, claudeCodeKey)
	})
}

func hasJSONKey(doc any, key string) bool {
	switch v := doc.(type) {
	case map[string]any:
		for name, value := range v {
			if name == key || hasJSONKey(value, key) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(v, func(value any) bool { return hasJSONKey(value, key) })
	}
	return false
}

// claudePluginHook returns the first file of a plugin that sets up a hook for
// the approval event.
func claudePluginHook(root string) string {
	for _, path := range hostFiles(root, map[string]bool{}) {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".md":
			if claudeFrontmatterHook(path) {
				return path
			}
		case ".json":
			if raw := hostFileHead(path); bytes.Contains(raw, []byte(claudeApprovalEvent)) || claudeSettingsHook(raw) {
				return path
			}
		}
	}
	return ""
}
