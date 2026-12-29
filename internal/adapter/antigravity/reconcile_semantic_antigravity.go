package antigravity

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

type ProjectedSettings struct {
	ToolPermission          string `json:"toolPermission"`
	EnableTerminalSandbox   bool   `json:"enableTerminalSandbox"`
	AllowNonWorkspaceAccess *bool  `json:"allowNonWorkspaceAccess"`
	AgentMode               string `json:"agentMode"`
	Permissions             *struct {
		Deny  []string `json:"deny"`
		Ask   []string `json:"ask"`
		Allow []string `json:"allow"`
	} `json:"permissions"`
}

func reconcileSemanticAntigravity(run *space.ResolvedAgentRun, intent adapter.ControlIntent, report compatibility.Report, np adapter.NativeProjectionPlan, lp adapter.LaunchPlan, pctx adapter.ProjectionContext) error {
	if run == nil {
		return fmt.Errorf("%w: nil run", adapter.ErrSemanticMismatch)
	}
	if err := adapter.VerifyAntigravityLaunchArgs(lp.Args, run.AgentID); err != nil {
		return fmt.Errorf("%w: %v", adapter.ErrSemanticMismatch, err)
	}
	if err := reconcileAntigravityProjectionFiles(run, np); err != nil {
		return err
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
	if want := toolPermission(run); set.ToolPermission != want {
		return fmt.Errorf("%w: toolPermission must be %s", adapter.ErrSemanticMismatch, want)
	}
	if set.AllowNonWorkspaceAccess == nil {
		return fmt.Errorf("%w: allowNonWorkspaceAccess missing", adapter.ErrSemanticMismatch)
	}
	if *set.AllowNonWorkspaceAccess {
		return fmt.Errorf("%w: allowNonWorkspaceAccess must be false", adapter.ErrSemanticMismatch)
	}
	if intent.Has(adapter.ControlSandbox) {
		if !set.EnableTerminalSandbox {
			return fmt.Errorf("%w: enableTerminalSandbox must be true", adapter.ErrSemanticMismatch)
		}
		if !adapter.LaunchArgPresent(lp.Args, "--sandbox") {
			return fmt.Errorf("%w: sandbox control planned but --sandbox missing", adapter.ErrSemanticMismatch)
		}
	}
	if err := adapter.VerifyAntigravityExpectedMode(set.AgentMode); err != nil {
		return fmt.Errorf("%w: %v", adapter.ErrSemanticMismatch, err)
	}
	mode, ok := adapter.LaunchArgValue(lp.Args, "--mode")
	if !ok || mode != set.AgentMode {
		return fmt.Errorf("%w: --mode must match settings agentMode", adapter.ErrSemanticMismatch)
	}
	if err := adapter.VerifyAntigravityExpectedMode(mode); err != nil {
		return fmt.Errorf("%w: %v", adapter.ErrSemanticMismatch, err)
	}
	if intent.Has(adapter.ControlPermissions) || intent.Has(adapter.ControlApprovals) {
		if set.Permissions == nil {
			return fmt.Errorf("%w: permissions block missing in %s", adapter.ErrSemanticMismatch, SettingsRel)
		}
		wantDeny, wantAsk, wantAllow := PermissionRules(run, report)
		if !adapter.StringSetEqual(set.Permissions.Deny, wantDeny) ||
			!adapter.StringSetEqual(set.Permissions.Ask, wantAsk) ||
			!adapter.StringSetEqual(set.Permissions.Allow, wantAllow) {
			return fmt.Errorf("%w: projected permission rules do not match adapter.ControlIntent synthesis", adapter.ErrSemanticMismatch)
		}
		if !adapter.FSWriteAllowed(run) && !adapter.StringSetContains(set.Permissions.Deny, "write_file(*)") {
			return fmt.Errorf("%w: read-only sessions must keep write_file deny", adapter.ErrSemanticMismatch)
		}
	}
	var hooks map[string]any
	if raw, ok := adapter.ProjectionContent(np, HooksRel); ok {
		if err := json.Unmarshal(raw, &hooks); err != nil {
			return fmt.Errorf("%w: invalid %s: %v", adapter.ErrSemanticMismatch, HooksRel, err)
		}
	}
	guard, want := hooks[adapter.AntigravityMessageHook], any(nil)
	if adapter.HasLimits(run) {
		want = adapter.AntigravityMessageGuard()
	}
	gotJSON, _ := json.Marshal(guard)
	if wantJSON, _ := json.Marshal(want); !bytes.Equal(gotJSON, wantJSON) {
		return fmt.Errorf("%w: %s must keep the messages of an Agent with limits inside its session", adapter.ErrSemanticMismatch, HooksRel)
	}
	card, ok := adapter.ProjectionContent(np, AgentCardRel(run.AgentID))
	if !ok {
		return fmt.Errorf("%w: missing agent card", adapter.ErrSemanticMismatch)
	}
	// Exact compare against the generated card avoids a second YAML parser
	// and rejects name drift or extra tools.
	if !bytes.Equal(card, antigravityCardFile(run, report, pctx).Content) {
		return fmt.Errorf("%w: agent card does not match generated role card", adapter.ErrSemanticMismatch)
	}
	return nil
}

func reconcileAntigravityProjectionFiles(run *space.ResolvedAgentRun, np adapter.NativeProjectionPlan) error {
	settingsCount := 0
	cardCount := 0
	wantCard := AgentCardRel(run.AgentID)
	for _, f := range np.Files {
		if f.RelPath == SettingsRel {
			settingsCount++
			if f.Class != adapter.DestHostPrivate {
				return fmt.Errorf("%w: %s must be host_private", adapter.ErrSemanticMismatch, SettingsRel)
			}
		}
		if adapter.IsAntigravityRoleCardRel(f.RelPath) {
			cardCount++
			if f.RelPath != wantCard {
				return fmt.Errorf("%w: role card must be %s", adapter.ErrSemanticMismatch, wantCard)
			}
			if f.Class != adapter.DestProjection {
				return fmt.Errorf("%w: role card must stay in the workspace projection", adapter.ErrSemanticMismatch)
			}
		}
	}
	if settingsCount != 1 {
		return fmt.Errorf("%w: projected settings file must appear exactly once", adapter.ErrSemanticMismatch)
	}
	if cardCount != 1 {
		return fmt.Errorf("%w: projected role card must appear exactly once", adapter.ErrSemanticMismatch)
	}
	return nil
}
