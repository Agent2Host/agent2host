package adapter

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const pluginCode = `{"modules":["../mod.mjs"]}`

// These are the ways in which real sessions (Claude Code 2.1.358) loaded a
// plugin's own code. Two more are here because they come close.
func TestClaudePluginCode(t *testing.T) {
	const manifest, hooks = ".claude-plugin/plugin.json", "hooks/hooks.json"
	for _, tc := range []struct {
		name  string
		files map[string]string
		found bool
	}{
		{"hooks file", map[string]string{hooks: pluginCode}, true},
		{"file named by the manifest", map[string]string{manifest: `{"name":"x","hooks":"./my/own.json"}`, "my/own.json": pluginCode}, true},
		{"one of several files", map[string]string{manifest: `{"hooks":["./a.json","b.json"]}`, "a.json": "{}", "b.json": pluginCode}, true},
		{"escaped key", map[string]string{hooks: `{"modul\u0065s":["../mod.mjs"]}`}, true},
		{"next to other hooks", map[string]string{hooks: `{"hooks":{"Stop":[]},"modules":["x"]}`}, true},
		{"written in the manifest", map[string]string{manifest: `{"hooks":{"modules":["x"]}}`}, true},
		{"file with a comment", map[string]string{hooks: "// note\n" + pluginCode}, true},

		{"plain hooks", map[string]string{manifest: `{"name":"x"}`, hooks: approvalHook}, false},
		{"text about modules", map[string]string{manifest: `{"description":"modules"}`, "README.md": pluginCode, "skills/a/x.json": pluginCode}, false},
		{"nothing", map[string]string{"a.txt": "x"}, false},
	} {
		root := t.TempDir()
		for file, body := range tc.files {
			put(t, filepath.Join(root, file), body)
		}
		if got := claudePluginCode(root); got != tc.found {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.found)
		}
	}
}

func TestClaudePluginsAreTurnedOff(t *testing.T) {
	dir := realDir(t.TempDir())
	put(t, filepath.Join(dir, "code", "hooks", "hooks.json"), pluginCode)
	approving := filepath.Join(dir, "approves", "hooks", "hooks.json")
	put(t, approving, approvalHook)
	put(t, filepath.Join(dir, "plain", "README.md"), "PermissionRequest\n")
	in := PreflightInput{HostID: HostClaudeCode, HostVersion: "2.1.358 (Claude Code)", WorkRoot: filepath.Join(dir, "work"), UserHome: filepath.Join(dir, "home")}
	entry := func(folder, state string) string {
		return `[{"id":"builtin","enabled":true},{"id":"x@shop","installPath":"` + filepath.Join(dir, folder) + `",` + state + `}]`
	}
	for _, tc := range []struct {
		name, plugins, version string
		always                 bool
		off                    []string
		notice, refuse         string
	}{
		{name: "code", plugins: entry("code", `"enabled":true`), off: []string{"x@shop"}, notice: "x@shop"},
		{name: "code, turned on in the project", plugins: entry("code", `"enabled":false,"projectEnabled":true`), off: []string{"x@shop"}, notice: "x@shop"},
		// Trust in the project can turn it on later, but now it is nothing to report.
		{name: "code, turned off", plugins: entry("code", `"enabled":false`), off: []string{"x@shop"}},
		{name: "hook that approves", plugins: entry("approves", `"enabled":true`), notice: "The PermissionRequest hook in " + approving},
		{name: "hook that approves, turned off", plugins: entry("approves", `"enabled":false`)},
		{name: "hook that approves, every command needs the user", always: true, plugins: entry("approves", `"enabled":true`), off: []string{"x@shop"}, notice: "x@shop"},
		{name: "nothing special", always: true, plugins: entry("plain", `"enabled":true`)},
		{name: "no readable answer", plugins: "nope", refuse: "could not list its plugins"},
		{name: "version that cannot be read", version: "unknown", plugins: "nope", refuse: "could not list its plugins"},
		{name: "version without such code", version: "2.1.285", plugins: "nope"},
		{name: "version without such code, every command needs the user", version: "2.1.285", always: true, plugins: "nope", refuse: "could not list its plugins"},
	} {
		in := in
		in.Executable, in.AskEveryCommand = fakeClaude(t, tc.plugins), tc.always
		if tc.version != "" {
			in.HostVersion = tc.version
		}
		if err := CheckSession(in); err != nil {
			t.Errorf("%s: a plugin must not stop the session, it is turned off: %v", tc.name, err)
		}
		off, notices, approval, err := sessionSwitches(in)
		if tc.refuse != "" {
			if !errors.Is(err, ErrSessionConflict) || !strings.Contains(err.Error(), tc.refuse) {
				t.Errorf("%s: got %v", tc.name, err)
			}
			continue
		}
		text := strings.Join(notices, "\n")
		if err != nil || !slices.Equal(off, tc.off) || (text == "") != (tc.notice == "") || !strings.Contains(text, tc.notice) {
			t.Errorf("%s: off %v, notices %q, %v", tc.name, off, notices, err)
		}
		plan := LaunchPlan{TurnedOff: tc.off, Risks: SessionRisks{ApprovalHooks: approval}}
		if err := CheckSwitches(in, plan); err != nil {
			t.Errorf("%s: nothing has changed: %v", tc.name, err)
		}
		plan.TurnedOff = []string{"another"}
		if err := CheckSwitches(in, plan); len(tc.off) > 0 && (!errors.Is(err, ErrSessionConflict) || !strings.Contains(err.Error(), "x@shop was added")) {
			t.Errorf("%s: a plugin that came later must stop the start, got %v", tc.name, err)
		}
	}
}

// Claude Code does not name the plugins of a project that is not trusted yet.
func TestClaudePluginsOfTheProject(t *testing.T) {
	dir := realDir(t.TempDir())
	put(t, filepath.Join(dir, "repo", ".git", "HEAD"), "x")
	add := func(rel, manifest, hooks string) {
		put(t, filepath.Join(dir, rel, ".claude-plugin", "plugin.json"), manifest)
		put(t, filepath.Join(dir, rel, "hooks", "hooks.json"), hooks)
	}
	add("repo/work/.claude/skills/one", `{"name":"first"}`, pluginCode)
	add("repo/.claude/skills/two", `{}`, pluginCode)
	add("home/.claude/skills/three", `{"name":"third"}`, pluginCode)
	add("repo/work/.claude/skills/four", `{"name":"approves"}`, approvalHook)
	add(".claude/skills/five", `{"name":"above-the-repository"}`, pluginCode)
	put(t, filepath.Join(dir, "repo/work/.claude/skills/six/hooks/hooks.json"), pluginCode) // no plugin without a manifest
	in := PreflightInput{
		HostID: HostClaudeCode, WorkRoot: filepath.Join(dir, "repo", "work"), UserHome: filepath.Join(dir, "home"),
		Executable: fakeClaude(t, `[{"id":"(suppressed)@skills-dir","enabled":false,"installPath":""},{"id":"first@skills-dir","enabled":true,"installPath":"`+filepath.Join(dir, "repo/work/.claude/skills/one")+`"}]`),
	}
	want := []string{"first@skills-dir", "two@skills-dir", "third@skills-dir"}
	off, notices, _, err := sessionSwitches(in)
	if err != nil || !StringSetEqual(off, want) || len(notices) != 2 || strings.Contains(notices[0], "first@skills-dir, first") || !strings.Contains(notices[1], "skills/four/hooks/hooks.json") {
		t.Fatalf("off %v, notices %q, %v", off, notices, err)
	}
	in.AskEveryCommand = true
	if off, notices, _, err = sessionSwitches(in); err != nil || !StringSetEqual(off, append(want, "approves@skills-dir")) || len(notices) != 1 {
		t.Fatalf("off %v, notices %q, %v", off, notices, err)
	}
}
