package claude

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

type ProjectedSettings struct {
	DisableAllHooks *bool           `json:"disableAllHooks"`
	Hooks           map[string]any  `json:"hooks"`
	EnabledPlugins  map[string]bool `json:"enabledPlugins"`
	Sandbox         *struct {
		Enabled                  bool  `json:"enabled"`
		FailIfUnavailable        bool  `json:"failIfUnavailable"`
		AllowUnsandboxedCommands bool  `json:"allowUnsandboxedCommands"`
		AutoAllowBashIfSandboxed *bool `json:"autoAllowBashIfSandboxed"`
		Network                  *struct {
			StrictAllowlist bool     `json:"strictAllowlist"`
			AllowedDomains  []string `json:"allowedDomains"`
			DeniedDomains   []string `json:"deniedDomains"`
		} `json:"network"`
		Filesystem *struct {
			DenyRead  []string `json:"denyRead"`
			AllowRead []string `json:"allowRead"`
			DenyWrite []string `json:"denyWrite"`
		} `json:"filesystem"`
	} `json:"sandbox"`
	Permissions *struct {
		Deny  []string `json:"deny"`
		Ask   []string `json:"ask"`
		Allow []string `json:"allow"`
		Fence bool     `json:"blockWritesOutsideWorkingDirectories"`
	} `json:"permissions"`
}

func reconcileSemanticClaude(run *space.ResolvedAgentRun, intent adapter.ControlIntent, report compatibility.Report, np adapter.NativeProjectionPlan, lp adapter.LaunchPlan, pctx adapter.ProjectionContext) error {
	if run == nil {
		return fmt.Errorf("%w: nil run", adapter.ErrSemanticMismatch)
	}
	if intent.Has(adapter.ControlPermissions) || intent.Has(adapter.ControlApprovals) || intent.Has(adapter.ControlSandbox) {
		if !adapter.LaunchArgPresent(lp.Args, "--settings") {
			return fmt.Errorf("%w: security controls planned but --settings missing", adapter.ErrSemanticMismatch)
		}
		settingsPath, ok := adapter.LaunchArgValue(lp.Args, "--settings")
		if !ok || !strings.Contains(settingsPath, SettingsRel) {
			return fmt.Errorf("%w: --settings must load %s", adapter.ErrSemanticMismatch, SettingsRel)
		}
	}
	if _, ok := lp.Env[EnvConfig]; ok {
		return fmt.Errorf("%w: %s must not redirect the user's Claude settings", adapter.ErrSemanticMismatch, EnvConfig)
	}
	if !adapter.LaunchArgPresent(lp.Args, "--strict-mcp-config") {
		return fmt.Errorf("%w: --strict-mcp-config missing, so undeclared tool servers would load", adapter.ErrSemanticMismatch)
	}
	if path, ok := adapter.LaunchArgValue(lp.Args, "--mcp-config"); !ok || !strings.HasSuffix(path, "/"+MCPRel) {
		return fmt.Errorf("%w: --mcp-config must load %s", adapter.ErrSemanticMismatch, MCPRel)
	}
	if _, ok := adapter.ProjectionContent(np, MCPRel); !ok {
		return fmt.Errorf("%w: missing %s", adapter.ErrSemanticMismatch, MCPRel)
	}
	if !adapter.LaunchArgPresent(lp.Args, "--agent") {
		return fmt.Errorf("%w: --agent missing", adapter.ErrSemanticMismatch)
	}
	if agent, ok := adapter.LaunchArgValue(lp.Args, "--agent"); !ok || agent != adapter.ClaudeSessionAgent(run.AgentID) {
		return fmt.Errorf("%w: --agent must select %q", adapter.ErrSemanticMismatch, adapter.ClaudeSessionAgent(run.AgentID))
	}

	raw, ok := adapter.ProjectionContent(np, SettingsRel)
	if !ok && (intent.Has(adapter.ControlSandbox) || intent.Has(adapter.ControlPermissions) || intent.Has(adapter.ControlApprovals)) {
		return fmt.Errorf("%w: missing %s", adapter.ErrSemanticMismatch, SettingsRel)
	}
	if !ok {
		return nil
	}
	var set ProjectedSettings
	if err := json.Unmarshal(raw, &set); err != nil {
		return fmt.Errorf("%w: invalid %s: %v", adapter.ErrSemanticMismatch, SettingsRel, err)
	}
	if len(set.Hooks) > 0 && (set.DisableAllHooks == nil || *set.DisableAllHooks) {
		return fmt.Errorf("%w: the Agent has hooks but %s does not keep hooks on", adapter.ErrSemanticMismatch, SettingsRel)
	}
	var off []string
	for id, on := range set.EnabledPlugins {
		if on {
			return fmt.Errorf("%w: %s must not turn on the plugin %s", adapter.ErrSemanticMismatch, SettingsRel, id)
		}
		off = append(off, id)
	}
	if !adapter.StringSetEqual(off, pctx.TurnedOff) {
		return fmt.Errorf("%w: %s must turn off exactly the plugins that can approve or change what the Agent does", adapter.ErrSemanticMismatch, SettingsRel)
	}
	if intent.Has(adapter.ControlSandbox) {
		if set.Sandbox == nil || !set.Sandbox.Enabled || !set.Sandbox.FailIfUnavailable || set.Sandbox.AllowUnsandboxedCommands {
			return fmt.Errorf("%w: sandbox must be enabled with fail-closed semantics", adapter.ErrSemanticMismatch)
		}
		if claudeShellAskFloor(run) {
			if set.Sandbox.AutoAllowBashIfSandboxed == nil || *set.Sandbox.AutoAllowBashIfSandboxed {
				return fmt.Errorf("%w: shell ask floor requires autoAllowBashIfSandboxed=false", adapter.ErrSemanticMismatch)
			}
		}
	}
	if adapter.NetworkDenied(run) && intent.Has(adapter.ControlPermissions) {
		if set.Sandbox == nil || set.Sandbox.Network == nil || !set.Sandbox.Network.StrictAllowlist ||
			len(set.Sandbox.Network.AllowedDomains) > 0 || !adapter.StringSetEqual(set.Sandbox.Network.DeniedDomains, []string{"*"}) {
			return fmt.Errorf("%w: sandbox.network must be closed for an Agent without network access", adapter.ErrSemanticMismatch)
		}
	}
	if !adapter.FSWriteAllowed(run) {
		got, _ := json.Marshal(set.Hooks[claudeWorktreeEvent])
		if want, _ := json.Marshal(claudeWorktreeGuard()); string(got) != string(want) {
			return fmt.Errorf("%w: nothing stops new worktrees for an Agent without write access", adapter.ErrSemanticMismatch)
		}
	}
	// Shell commands bypass the rules for the file tools, so a limited run needs
	// the sandbox to block the project folder as well.
	var denyRead, allowRead, denyWrite []string
	if set.Sandbox != nil && set.Sandbox.Filesystem != nil {
		denyRead, allowRead, denyWrite = set.Sandbox.Filesystem.DenyRead, set.Sandbox.Filesystem.AllowRead, set.Sandbox.Filesystem.DenyWrite
	}
	wantDenyRead, wantAllowRead := claudeShellReads(run, pctx)
	if !adapter.StringSetEqual(denyRead, wantDenyRead) || !adapter.StringSetEqual(allowRead, wantAllowRead) {
		return fmt.Errorf("%w: sandbox.filesystem does not match the declared read access", adapter.ErrSemanticMismatch)
	}
	if intent.Has(adapter.ControlPermissions) && !adapter.StringSetEqual(denyWrite, claudeDenyWrite(run)) {
		return fmt.Errorf("%w: sandbox.filesystem.denyWrite does not match the declared write access", adapter.ErrSemanticMismatch)
	}
	if intent.Has(adapter.ControlPermissions) || intent.Has(adapter.ControlApprovals) {
		if set.Permissions == nil {
			return fmt.Errorf("%w: permissions block missing in %s", adapter.ErrSemanticMismatch, SettingsRel)
		}
		wantDeny, wantAsk, wantAllow := claudePermissionRules(run, report, pctx, set.Permissions.Fence)
		if !adapter.StringSetEqual(set.Permissions.Deny, wantDeny) ||
			!adapter.StringSetEqual(set.Permissions.Ask, wantAsk) ||
			!adapter.StringSetEqual(set.Permissions.Allow, wantAllow) {
			return fmt.Errorf("%w: projected permission rules do not match adapter.ControlIntent synthesis", adapter.ErrSemanticMismatch)
		}
	}
	return nil
}
