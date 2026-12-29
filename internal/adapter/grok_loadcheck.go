package adapter

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	grokPrompt       = GrokHomeRel + "/rules/a2h.md"
	grokRequirements = GrokHomeRel + "/requirements.toml"
	grokConfig       = GrokHomeRel + "/config.toml"
	grokHooks        = GrokHomeRel + "/hooks/a2h.json"
)

func checkGrokProjection(probe ProbeResult, plans Plans) error {
	lp := plans.Launch
	if probe.Capabilities.Dialect != DialectGrok {
		return fmt.Errorf("%w: unsupported Grok format", ErrLoadCheck)
	}
	if lp.WorkingDirClass != DestWorkingDir || lp.Env["GROK_HOME"] != WorkspaceToken+"/"+GrokHomeRel ||
		lp.Env["HOME"] != PrivateToken+"/"+GrokUserHomeRel {
		return fmt.Errorf("%w: Grok requires a fresh session home and the selected working directory", ErrLoadCheck)
	}
	if err := checkGrokFlags(lp.Args); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, f := range plans.Projection.Files {
		if !strings.HasPrefix(f.RelPath, GrokHomeRel+"/") {
			continue
		}
		if f.Class != DestProjection || seen[f.RelPath] || filepath.Clean(f.RelPath) != f.RelPath {
			return fmt.Errorf("%w: invalid or duplicate Grok session file", ErrLoadCheck)
		}
		seen[f.RelPath] = true
		switch f.RelPath {
		case grokPrompt:
			if len(bytes.TrimSpace(f.Content)) == 0 {
				return fmt.Errorf("%w: Grok requires nonempty session instructions", ErrLoadCheck)
			}
		case grokConfig, grokRequirements:
			doc, err := ParseTOMLMap(f.Content)
			if err != nil {
				return fmt.Errorf("%w: invalid Grok %s", ErrLoadCheck, filepath.Base(f.RelPath))
			}
			if f.RelPath == grokConfig {
				compat, _ := TOMLTable(doc, "claude_compat")
				if (compat["imported"] == true) != slices.Contains(lp.TurnedOff, GrokClaudeGrants) {
					return fmt.Errorf("%w: unexpected Grok handling of Claude permissions", ErrLoadCheck)
				}
			}
			if f.RelPath == grokRequirements {
				features, _ := TOMLTable(doc, "features")
				if features["cursor_project_policy"] != false {
					return fmt.Errorf("%w: Grok must disable Cursor project policy", ErrLoadCheck)
				}
				ui, _ := TOMLTable(doc, "ui")
				if doc["allow_managed_mcp_servers_only"] != true || doc["enable_all_project_mcp_servers"] != false || ui["disable_bypass_permissions_mode"] != true {
					return fmt.Errorf("%w: Grok requires managed MCP servers and locked approval settings", ErrLoadCheck)
				}
			}
		case grokHooks:
			if !json.Valid(f.Content) {
				return fmt.Errorf("%w: invalid Grok hooks", ErrLoadCheck)
			}
		default:
			if !strings.HasPrefix(f.RelPath, GrokHomeRel+"/skills/") {
				return fmt.Errorf("%w: unexpected file in the Grok session home", ErrLoadCheck)
			}
		}
	}
	if !seen[grokConfig] || !seen[grokRequirements] || !seen[grokPrompt] {
		return fmt.Errorf("%w: missing Grok configuration or instructions", ErrLoadCheck)
	}
	return nil
}

// Only options for an interactive launch may reach inspection. Never let a
// positional prompt, a second selector, --trust or -p change what check does.
func checkGrokFlags(args []string) error {
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if seen[arg] {
			return fmt.Errorf("%w: duplicate Grok option", ErrLoadCheck)
		}
		seen[arg] = true
		switch arg {
		case "--no-memory", "--no-leader", "--no-subagents", "--disable-web-search":
		case "--sandbox", "--permission-mode", "--disallowed-tools":
			i++
			if i >= len(args) || args[i] == "" || strings.HasPrefix(args[i], "-") {
				return fmt.Errorf("%w: missing Grok option value", ErrLoadCheck)
			}
		default:
			return fmt.Errorf("%w: unexpected Grok launch argument", ErrLoadCheck)
		}
	}
	sandbox, _ := LaunchArgValue(args, "--sandbox")
	mode, _ := LaunchArgValue(args, "--permission-mode")
	if sandbox != "a2h" || mode != "default" ||
		!seen["--no-memory"] || !seen["--no-subagents"] || !seen["--no-leader"] || !seen["--disallowed-tools"] {
		return fmt.Errorf("%w: Grok must use the session instructions, sandbox and permission mode", ErrLoadCheck)
	}
	return nil
}

// Test the generated session files with Grok itself. Only copy its settings,
// instructions and Skill documents. Do not stage scripts, resolve credentials,
// run a tool, grant folder trust, or put the real project on Grok's search path.
func nativeGrokLoadCheck(probe ProbeResult, plans Plans) error {
	// The read-only profile refuses to start inside a writable temporary
	// directory, including the system temp root even with TMPDIR overridden.
	parent, err := os.UserCacheDir()
	if err != nil {
		return fmt.Errorf("%w: locate cache for Grok inspection: %v", ErrLoadCheck, err)
	}
	if _, err := os.Stat(parent); os.IsNotExist(err) {
		parent, err = os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("%w: locate temporary folder for Grok inspection: %v", ErrLoadCheck, err)
		}
	}
	c, err := newGrokCheck(parent)
	if err != nil {
		return fmt.Errorf("%w: create Grok inspection folders: %v", ErrLoadCheck, err)
	}
	defer c.close()
	np := plans.Projection
	if slices.Contains(plans.Launch.TurnedOff, GrokClaudeGrants) {
		// The user's Claude settings are visible even before folder trust.
		// Use synthetic grants in the check-only HOME. Loading any of them
		// will fail the count and source checks on the native inspection.
		dir := filepath.Join(c.root, GrokUserHomeRel, ".claude")
		if err := os.MkdirAll(dir, 0700); err != nil {
			return fmt.Errorf("%w: create Grok permission probe: %v", ErrLoadCheck, err)
		}
		const sentinel = `{"permissions":{"allow":["Bash(echo a2h-probe)","Edit","Read"],"defaultMode":"acceptEdits"}}`
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(sentinel), 0600); err != nil {
			return fmt.Errorf("%w: write Grok permission probe: %v", ErrLoadCheck, err)
		}
	}
	for _, f := range np.Files {
		if !strings.HasPrefix(f.RelPath, GrokHomeRel+"/") {
			continue
		}
		if strings.HasPrefix(f.RelPath, GrokHomeRel+"/skills/") && !strings.HasSuffix(f.RelPath, "/SKILL.md") {
			continue
		}
		dest := filepath.Join(c.root, f.RelPath)
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			return fmt.Errorf("%w: create Grok inspection folder: %v", ErrLoadCheck, err)
		}
		if err := os.WriteFile(dest, f.Content, 0600); err != nil {
			return fmt.Errorf("%w: write Grok inspection copy: %v", ErrLoadCheck, err)
		}
	}
	args := slices.Clone(plans.Launch.Args)
	inspect := append(args, "inspect", "--json")
	raw, err := c.run(probe.Executable, inspect...)
	if errors.Is(err, errGrokWritableTemp) {
		if err = c.moveEmptyProject(); err == nil {
			defer os.RemoveAll(c.cwd)
			raw, err = c.run(probe.Executable, inspect...)
		}
	}
	if err != nil {
		return fmt.Errorf("%w: Grok could not inspect the session configuration with its sandbox: %v", ErrLoadCheck, err)
	}
	if err := checkGrokInspection(raw, probe, np, c.root); err != nil {
		return err
	}
	// inspect lists only a server's transport and executable. The list
	// command also tells us whether the exact server arguments survived.
	raw, err = c.run(probe.Executable, append(args, "mcp", "list", "--json")...)
	if err != nil {
		return fmt.Errorf("%w: Grok could not list session MCP servers: %v", ErrLoadCheck, err)
	}
	return checkGrokServers(raw, np)
}

type grokHook struct {
	Event, Matcher, Target, HookType string
}

func checkGrokInspection(raw string, probe ProbeResult, np NativeProjectionPlan, root string) error {
	var info struct {
		GrokVersion         string
		ProjectInstructions []struct {
			Path, Scope, FileType string
			SizeBytes             int
		}
		Permissions struct {
			Loaded                int
			Sources               []string
			MCPManagedServersOnly string
			Skipped               []json.RawMessage
			Enforced              []struct {
				Setting string
				Enabled *bool
			}
		}
		MCPConfigProblems []json.RawMessage
		ConfigWarnings    []json.RawMessage
		ExternalCompat    struct {
			Cells []struct {
				Vendor, Surface string
				Enabled         *bool
			}
		}
		Skills []struct {
			Name   string
			Source struct{ Type string }
		}
		Hooks []grokHook
	}
	if err := json.Unmarshal([]byte(raw), &info); err != nil || info.GrokVersion != normalizeHostVersion(probe.HostVersion) {
		return fmt.Errorf("%w: Grok inspection did not identify the expected version", ErrLoadCheck)
	}
	// The daemon can silently start the default agent. In the empty test
	// project Grok must discover exactly our global instruction file.
	rules := info.ProjectInstructions
	body, ok := ProjectionContent(np, grokPrompt)
	if !ok || len(rules) != 1 || rules[0].Path != filepath.Join(root, grokPrompt) ||
		rules[0].Scope != "global" || rules[0].FileType != "rules" || rules[0].SizeBytes != len(body) {
		return fmt.Errorf("%w: Grok did not load the session instructions from rules/a2h.md", ErrLoadCheck)
	}
	p := info.Permissions
	locked := map[string]bool{}
	for _, rule := range p.Enforced {
		if rule.Enabled != nil && !*rule.Enabled {
			locked[rule.Setting] = true
		}
	}
	if p.MCPManagedServersOnly != "enforced" || !locked["alwaysApprove"] || !locked["projectMcpServers"] ||
		len(p.Skipped) != 0 || len(info.MCPConfigProblems) != 0 {
		return fmt.Errorf("%w: Grok did not accept the session's tool restrictions", ErrLoadCheck)
	}
	if !grokPermissionsMatch(np, root, p.Loaded, p.Sources) {
		if grokClaudeMarkerEnabled(np) {
			return fmt.Errorf("%w: Grok %s could not verify isolation from Claude Code grants: permission count or sources differ from the session's requirements.toml", ErrLoadCheck, info.GrokVersion)
		}
		return fmt.Errorf("%w: Grok %s did not load the expected permission rules from the session's requirements.toml", ErrLoadCheck, info.GrokVersion)
	}
	if !grokWarningsOK(info.ConfigWarnings, np) {
		return fmt.Errorf("%w: Grok %s reported an unexpected session configuration warning", ErrLoadCheck, info.GrokVersion)
	}
	// Project preflight skips Claude and Cursor Skills only because these
	// imports are disabled. A missing setting does not establish that.
	disabledSkills := make(map[string]bool)
	for _, cell := range info.ExternalCompat.Cells {
		if cell.Enabled == nil || *cell.Enabled {
			return fmt.Errorf("%w: Grok did not confirm that other Host integrations are disabled", ErrLoadCheck)
		}
		if cell.Surface == "skills" {
			disabledSkills[cell.Vendor] = true
		}
	}
	if !disabledSkills["claude"] || !disabledSkills["cursor"] {
		return fmt.Errorf("%w: Grok %s did not confirm that Claude and Cursor Skill imports are disabled", ErrLoadCheck, info.GrokVersion)
	}
	if np.Layout == nil || len(info.Skills) != len(np.Layout.SkillDescriptions) {
		return fmt.Errorf("%w: Grok did not load the expected Skills", ErrLoadCheck)
	}
	seen := map[string]bool{}
	for _, skill := range info.Skills {
		if _, ok := np.Layout.SkillDescriptions[skill.Name]; !ok || seen[skill.Name] || skill.Source.Type != "user" {
			return fmt.Errorf("%w: Grok did not load the expected Skills", ErrLoadCheck)
		}
		seen[skill.Name] = true
	}
	if !grokHooksMatch(info.Hooks, np) {
		return fmt.Errorf("%w: Grok did not load the expected hooks", ErrLoadCheck)
	}
	return nil
}

func grokClaudeMarkerEnabled(np NativeProjectionPlan) bool {
	raw, _ := ProjectionContent(np, grokConfig)
	config, err := ParseTOMLMap(raw)
	compat, _ := TOMLTable(config, "claude_compat")
	return err == nil && compat["imported"] == true
}

// Some builds flag the import marker even when they honor it. Accept only
// this exact diagnostic after verifying that none of the synthetic grants
// reached the session. The version number cannot establish that behavior.
func grokWarningsOK(warnings []json.RawMessage, np NativeProjectionPlan) bool {
	if len(warnings) == 0 {
		return true
	}
	if len(warnings) != 1 || !grokClaudeMarkerEnabled(np) {
		return false
	}
	var warning map[string]string
	return json.Unmarshal(warnings[0], &warning) == nil && len(warning) == 4 &&
		warning["target"] == "configKey" && warning["path"] == "claude_compat" &&
		warning["kind"] == "unknown-field" && warning["reason"] == "unrecognized config key"
}

// Grok reports a total across all permission sources, not individual rules.
// The count is meaningful only when the entire set came from this session.
// Build 2.0.25 appends " (requirements)" to the absolute source path.
func grokPermissionsMatch(np NativeProjectionPlan, root string, loaded int, sources []string) bool {
	if len(sources) != 1 || strings.TrimSuffix(sources[0], " (requirements)") != filepath.Join(root, grokRequirements) {
		return false
	}
	raw, _ := ProjectionContent(np, grokRequirements)
	doc, err := ParseTOMLMap(raw)
	policy, ok := TOMLTable(doc, "permission")
	if err != nil || !ok {
		return false
	}
	want := 0
	for _, key := range []string{"allow", "ask", "deny"} {
		rules, ok := policy[key].([]any)
		if !ok || len(stringList(rules)) != len(rules) {
			return false
		}
		want += len(rules)
	}
	return want > 0 && loaded == want
}

func grokHooksMatch(got []grokHook, np NativeProjectionPlan) bool {
	raw, ok := ProjectionContent(np, grokHooks)
	if !ok {
		return len(got) == 0
	}
	var config struct {
		Hooks map[string][]struct {
			Matcher string
			Hooks   []struct{ Command string }
		}
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		return false
	}
	names := map[string]string{"SessionStart": "session_start", "PreToolUse": "pre_tool_use", "PostToolUse": "post_tool_use", "Stop": "stop", "SessionEnd": "session_end"}
	counts := map[grokHook]int{}
	for event, groups := range config.Hooks {
		for _, group := range groups {
			for _, hook := range group.Hooks {
				counts[grokHook{names[event], group.Matcher, hook.Command, "command"}]++
			}
		}
	}
	for _, hook := range got {
		counts[hook]--
	}
	for _, n := range counts {
		if n != 0 {
			return false
		}
	}
	return true
}

func checkGrokServers(raw string, np NativeProjectionPlan) error {
	var listed []struct {
		Name, Command, Scope string
		BlockedReason        string `json:"blocked_reason"`
		Args                 []string
		Env                  map[string]any
		Enabled              bool
	}
	if err := json.Unmarshal([]byte(raw), &listed); err != nil || listed == nil {
		return fmt.Errorf("%w: invalid Grok MCP list", ErrLoadCheck)
	}
	body, _ := ProjectionContent(np, grokRequirements)
	doc, _ := ParseTOMLMap(body)
	want, _ := TOMLTable(doc, "mcp_servers")
	for _, server := range listed {
		entry, ok := TOMLTable(want, server.Name)
		env, _ := TOMLTable(entry, "env")
		// Grok can report enabled=true and still block the command by policy.
		if !ok || !server.Enabled || server.Scope != "user" || server.BlockedReason != "" ||
			entry["command"] != server.Command ||
			!slices.Equal(stringList(entry["args"]), server.Args) || !tomlTablesEqual(env, server.Env) {
			return fmt.Errorf("%w: Grok would load a different set of MCP servers", ErrLoadCheck)
		}
		delete(want, server.Name)
	}
	if len(want) != 0 {
		return fmt.Errorf("%w: Grok did not load every session MCP server", ErrLoadCheck)
	}
	return nil
}
