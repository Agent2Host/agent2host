package codex

import (
	"fmt"
	"strings"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

func reconcileSemanticCodex(run *space.ResolvedAgentRun, intent adapter.ControlIntent, report compatibility.Report, np adapter.NativeProjectionPlan, lp adapter.LaunchPlan, pctx adapter.ProjectionContext) error {
	if lp.Env[EnvUserHome] != SessionUserHomeToken() {
		return fmt.Errorf("%w: Codex launch must set HOME to the per-run session home", adapter.ErrSemanticMismatch)
	}
	if lp.Env[EnvHome] != UserCodexHomeToken() {
		return fmt.Errorf("%w: %s must stay on the user's Codex home", adapter.ErrSemanticMismatch, EnvHome)
	}
	if strings.Contains(lp.Env[EnvHome], adapter.PrivateToken) {
		return fmt.Errorf("%w: %s must not redirect the user's Codex home", adapter.ErrSemanticMismatch, EnvHome)
	}
	if err := checkCodexAddDir(run, lp.Args); err != nil {
		return err
	}
	rawCfg, _ := adapter.ProjectionContent(np, ConfigRel)
	if strings.Contains(string(rawCfg), adapter.SecretPlaceholderPrefix) {
		return fmt.Errorf("%w: Codex config must not carry secret placeholders or values", adapter.ErrSemanticMismatch)
	}
	if err := ValidateMCPArgs(lp.Args); err != nil {
		return fmt.Errorf("%w: %v", adapter.ErrSemanticMismatch, err)
	}
	if len(rawCfg) > 0 {
		overrides, err := CodexConfigCLIOverrides(rawCfg)
		if err != nil {
			return fmt.Errorf("%w: cannot rebuild Codex -c overrides: %v", adapter.ErrSemanticMismatch, err)
		}
		if _, err := adapter.CodexVerifiedLaunchOverrides(lp.Args, overrides); err != nil {
			return fmt.Errorf("%w: Codex launch -c overrides do not match projected config", adapter.ErrSemanticMismatch)
		}
		for i := 0; i < len(lp.Args); i++ {
			if lp.Args[i] != "-c" || i+1 >= len(lp.Args) {
				continue
			}
			pair := lp.Args[i+1]
			i++
			if strings.Contains(pair, `.filesystem."`) {
				return fmt.Errorf("%w: Codex filesystem -c keys must use an inline table", adapter.ErrSemanticMismatch)
			}
		}
	}
	legacy := strings.Contains(string(rawCfg), "sandbox_mode")
	if intent.Has(adapter.ControlSandbox) && !legacy {
		if adapter.LaunchArgPresent(lp.Args, "--sandbox") {
			return fmt.Errorf("%w: --sandbox selects legacy sandbox_mode and ignores default_permissions", adapter.ErrSemanticMismatch)
		}
	}
	if intent.Has(adapter.ControlApprovals) {
		got, ok := adapter.LaunchArgValue(lp.Args, "--ask-for-approval")
		if !ok && !legacy {
			return fmt.Errorf("%w: --ask-for-approval missing", adapter.ErrSemanticMismatch)
		}
		if ok && run != nil && got != ApprovalFlag(run) {
			return fmt.Errorf("%w: --ask-for-approval %q does not match synthesis", adapter.ErrSemanticMismatch, got)
		}
	}
	if intent.Has(adapter.ControlPermissions) || intent.Has(adapter.ControlSandbox) || intent.Has(adapter.ControlApprovals) {
		raw, ok := adapter.ProjectionContent(np, ConfigRel)
		if !ok {
			return fmt.Errorf("%w: missing %s", adapter.ErrSemanticMismatch, ConfigRel)
		}
		if run != nil {
			if err := checkCodexProjectedConfig(run, raw, pctx); err != nil {
				return err
			}
			if err := checkCodexSessionScope(run, report, raw, pctx); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkCodexAddDir(run *space.ResolvedAgentRun, args []string) error {
	count := 0
	value := ""
	for i, a := range args {
		if a == "--add-dir" || a == "-add-dir" || strings.HasPrefix(a, "--add-dir=") || strings.HasPrefix(a, "-add-dir=") {
			count++
			if a == "--add-dir" || a == "-add-dir" {
				if i+1 < len(args) {
					value = args[i+1]
				}
			} else if _, v, ok := strings.Cut(a, "="); ok {
				value = v
			}
			if strings.Contains(value, adapter.PrivateToken) {
				return fmt.Errorf("%w: private assets must not appear in --add-dir", adapter.ErrSemanticMismatch)
			}
		}
	}
	if !codexLaunchAllowsAddDir(run) {
		if count != 0 {
			return fmt.Errorf("%w: --add-dir is not allowed when Codex write permission is denied", adapter.ErrSemanticMismatch)
		}
		return nil
	}
	if count != 1 || value != adapter.WorkingDirToken {
		return fmt.Errorf("%w: writable Codex launch must pass --add-dir %s exactly once", adapter.ErrSemanticMismatch, adapter.WorkingDirToken)
	}
	return nil
}

func checkCodexProjectedConfig(run *space.ResolvedAgentRun, raw []byte, pctx adapter.ProjectionContext) error {
	doc, err := adapter.ParseTOMLMap(raw)
	if err != nil {
		return fmt.Errorf("%w: invalid config.toml: %v", adapter.ErrSemanticMismatch, err)
	}
	if _, has := doc["sandbox_mode"]; has {
		if _, hasProfile := doc["default_permissions"]; hasProfile {
			return fmt.Errorf("%w: config must not mix sandbox_mode with default_permissions", adapter.ErrSemanticMismatch)
		}
		return checkCodexLegacyConfig(run, doc)
	}
	if _, has := doc["sandbox_workspace_write"]; has {
		return fmt.Errorf("%w: config must not set sandbox_workspace_write (mutually exclusive with default_permissions)", adapter.ErrSemanticMismatch)
	}
	gotPerm, ok := adapter.TOMLString(doc, "default_permissions")
	if !ok || gotPerm != codexPermissionProfileName {
		return fmt.Errorf("%w: config default_permissions must be %q", adapter.ErrSemanticMismatch, codexPermissionProfileName)
	}
	gotApproval, ok := adapter.TOMLString(doc, "approval_policy")
	if !ok || gotApproval != ApprovalFlag(run) {
		return fmt.Errorf("%w: config approval_policy mismatch", adapter.ErrSemanticMismatch)
	}
	perms, ok := adapter.TOMLTable(doc, "permissions")
	if !ok {
		return fmt.Errorf("%w: config missing permissions table", adapter.ErrSemanticMismatch)
	}
	profile, ok := adapter.TOMLTable(perms, codexPermissionProfileName)
	if !ok {
		return fmt.Errorf("%w: config missing permissions.%s table", adapter.ErrSemanticMismatch, codexPermissionProfileName)
	}
	if base, _ := adapter.TOMLString(profile, "extends"); base != ":read-only" {
		return fmt.Errorf("%w: config permission profile must extend :read-only", adapter.ErrSemanticMismatch)
	}
	fs, ok := adapter.TOMLTable(profile, "filesystem")
	if !ok {
		return fmt.Errorf("%w: config missing permissions.%s.filesystem", adapter.ErrSemanticMismatch, codexPermissionProfileName)
	}
	ws, ok := adapter.TOMLString(fs, ":workspace_roots")
	if !ok || ws != codexWorkspaceFSAccess(run) {
		return fmt.Errorf("%w: config workspace filesystem access mismatch", adapter.ErrSemanticMismatch)
	}
	for _, path := range codexDeniedPaths(pctx) {
		if got, ok := adapter.TOMLString(fs, path); !ok || got != "deny" {
			return fmt.Errorf("%w: config must deny the user's SSH folder", adapter.ErrSemanticMismatch)
		}
	}
	if root, ok := adapter.TOMLString(fs, ":root"); ok && root == "deny" {
		return fmt.Errorf("%w: config must not deny :root (blocks Codex TUI bootstrap)", adapter.ErrSemanticMismatch)
	}
	if adapter.NetworkDenied(run) {
		net, ok := adapter.TOMLTable(profile, "network")
		if !ok {
			return fmt.Errorf("%w: config network must be disabled", adapter.ErrSemanticMismatch)
		}
		enabled, ok := adapter.TOMLBool(net, "enabled")
		if !ok || enabled {
			return fmt.Errorf("%w: config network must be disabled", adapter.ErrSemanticMismatch)
		}
	}
	return nil
}

// checkCodexSessionScope requires the config to turn off everything the Agent
// did not declare, and never to record hook trust.
func checkCodexSessionScope(run *space.ResolvedAgentRun, report compatibility.Report, raw []byte, pctx adapter.ProjectionContext) error {
	doc, err := adapter.ParseTOMLMap(raw)
	if err != nil {
		return fmt.Errorf("%w: invalid config.toml: %v", adapter.ErrSemanticMismatch, err)
	}
	if who, _ := adapter.TOMLString(doc, "approvals_reviewer"); who != "user" {
		return fmt.Errorf("%w: config must leave approvals to the user", adapter.ErrSemanticMismatch)
	}
	if search, has := doc["web_search"]; has != adapter.NetworkDenied(run) || has && search != "disabled" {
		return fmt.Errorf("%w: config web_search does not match the declared network access", adapter.ErrSemanticMismatch)
	}
	features, _ := adapter.TOMLTable(doc, "features")
	for _, name := range adapter.CodexSessionFeatures {
		if on, ok := adapter.TOMLBool(features, name); !ok || on {
			return fmt.Errorf("%w: config must turn off %s for the session", adapter.ErrSemanticMismatch, name)
		}
	}
	codeMode, _ := adapter.TOMLTable(features, "code_mode")
	if left, _ := codeMode["excluded_tool_namespaces"].([]any); len(left) != 1 || left[0] != adapter.CodexWindowTools {
		return fmt.Errorf("%w: config must leave out the tools of the Codex window", adapter.ErrSemanticMismatch)
	}
	skills, _ := adapter.TOMLTable(doc, "skills")
	entries, _ := skills["config"].([]any)
	var off []string
	for _, raw := range entries {
		entry, _ := raw.(map[string]any)
		path, _ := entry["path"].(string)
		if on, ok := entry["enabled"].(bool); !ok || on || len(entry) != 2 {
			return fmt.Errorf("%w: config must not turn a Skill on", adapter.ErrSemanticMismatch)
		}
		off = append(off, path)
	}
	if !adapter.StringSetEqual(off, pctx.TurnedOff) {
		return fmt.Errorf("%w: config must turn off exactly the other Skills with the Agent's names", adapter.ErrSemanticMismatch)
	}
	servers, _ := adapter.TOMLTable(doc, "mcp_servers")
	own := adapter.IncludedMCPServerIDs(run, report)
	if want := len(pctx.ForeignMCPServers) + len(own); len(servers) != want {
		return fmt.Errorf("%w: config lists %d tool servers, want %d", adapter.ErrSemanticMismatch, len(servers), want)
	}
	for _, srv := range pctx.ForeignMCPServers {
		if entry, _ := adapter.TOMLTable(servers, srv.Name); !adapter.CodexServerOff(entry) {
			return fmt.Errorf("%w: config must turn off the tool server %s", adapter.ErrSemanticMismatch, srv.Name)
		}
	}
	for _, name := range own {
		entry, _ := adapter.TOMLTable(servers, name)
		tools, _ := entry["enabled_tools"].([]any)
		mode, has := entry["default_tools_approval_mode"]
		if has != (len(tools) > 0) || has && mode != "approve" {
			return fmt.Errorf("%w: tool server %s must allow exactly its declared tools", adapter.ErrSemanticMismatch, name)
		}
	}
	hooks, _ := adapter.TOMLTable(doc, "hooks")
	if on, _ := adapter.TOMLBool(features, "hooks"); on != (len(hooks) > 0) {
		return fmt.Errorf("%w: config must turn hooks on exactly when the Agent has some", adapter.ErrSemanticMismatch)
	}
	if _, has := hooks["state"]; has {
		return fmt.Errorf("%w: config must not record hook trust", adapter.ErrSemanticMismatch)
	}
	return nil
}

func checkCodexLegacyConfig(run *space.ResolvedAgentRun, doc map[string]any) error {
	gotMode, ok := adapter.TOMLString(doc, "sandbox_mode")
	if !ok || gotMode != codexSandboxFlag(run) {
		return fmt.Errorf("%w: legacy sandbox_mode mismatch", adapter.ErrSemanticMismatch)
	}
	gotApproval, ok := adapter.TOMLString(doc, "approval_policy")
	if !ok || gotApproval != ApprovalFlag(run) {
		return fmt.Errorf("%w: config approval_policy mismatch", adapter.ErrSemanticMismatch)
	}
	net, ok := adapter.TOMLTable(doc, "sandbox_workspace_write")
	if !ok {
		return fmt.Errorf("%w: legacy config missing sandbox_workspace_write", adapter.ErrSemanticMismatch)
	}
	enabled, ok := adapter.TOMLBool(net, "network_access")
	if !ok || enabled == adapter.NetworkDenied(run) {
		return fmt.Errorf("%w: legacy network_access does not match declaration", adapter.ErrSemanticMismatch)
	}
	if roots, ok := net["writable_roots"].([]any); !ok || len(roots) != 0 {
		return fmt.Errorf("%w: legacy config must not leave other writable folders on", adapter.ErrSemanticMismatch)
	}
	return nil
}
