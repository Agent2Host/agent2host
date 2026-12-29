package kiro

import (
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

func reconcileSemanticKiro(run *space.ResolvedAgentRun, intent adapter.ControlIntent, report compatibility.Report, np adapter.NativeProjectionPlan, lp adapter.LaunchPlan) error {
	if run == nil {
		return fmt.Errorf("%w: nil run", adapter.ErrSemanticMismatch)
	}
	if got := lp.Env[EnvHome]; got != SessionHomeToken() {
		return fmt.Errorf("%w: %s must be the per-run session home %s", adapter.ErrSemanticMismatch, EnvHome, SessionHomeToken())
	}
	if adapter.LaunchArgPresent(lp.Args, "--agent") {
		if agent, ok := adapter.LaunchArgValue(lp.Args, "--agent"); !ok || agent != run.AgentID {
			return fmt.Errorf("%w: --agent must select %q", adapter.ErrSemanticMismatch, run.AgentID)
		}
	}
	agentRel := AgentsDirRel + "/" + run.AgentID + ".json"
	if intent.Has(adapter.ControlPermissions) || intent.Has(adapter.ControlApprovals) || intent.Has(adapter.ControlMCP) {
		raw, ok := adapter.ProjectionContent(np, agentRel)
		if !ok {
			return fmt.Errorf("%w: missing %s", adapter.ErrSemanticMismatch, agentRel)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("%w: invalid %s: %v", adapter.ErrSemanticMismatch, agentRel, err)
		}
		if intent.Has(adapter.ControlPermissions) {
			if err := reconcileKiroTools(run, report, doc); err != nil {
				return err
			}
		}
		_, hasV3 := doc["permissions"]
		if intent.Has(adapter.ControlSandbox) && !hasV3 {
			return fmt.Errorf("%w: kiro V3 agent is missing permissions", adapter.ErrSemanticMismatch)
		}
		if intent.Has(adapter.ControlApprovals) {
			if hasV3 {
				if err := reconcileKiroPermissions(run, report, doc); err != nil {
					return err
				}
			} else {
				if err := reconcileKiroToolsSettings(run, doc); err != nil {
					return err
				}
				if !adapter.StringSetEqual(stringSliceField(doc, "allowedTools"), kiroAllowedTools(run, report)) {
					return fmt.Errorf("%w: kiro allowedTools do not match approval synthesis", adapter.ErrSemanticMismatch)
				}
			}
		}
	}
	if intent.Has(adapter.ControlSandbox) {
		return reconcileKiroSandbox(run, np)
	}
	return nil
}

func reconcileKiroSandbox(run *space.ResolvedAgentRun, np adapter.NativeProjectionPlan) error {
	raw, ok := adapter.ProjectionContent(np, SandboxRel)
	if !ok {
		return fmt.Errorf("%w: missing %s", adapter.ErrSemanticMismatch, SandboxRel)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		return fmt.Errorf("%w: invalid %s: %v", adapter.ErrSemanticMismatch, SandboxRel, err)
	}
	if !reflect.DeepEqual(got, kiroSandboxDoc(run)) {
		return fmt.Errorf("%w: %s does not match the declared sandbox", adapter.ErrSemanticMismatch, SandboxRel)
	}
	return nil
}

func reconcileKiroTools(run *space.ResolvedAgentRun, report compatibility.Report, doc map[string]any) error {
	want := kiroNativeTools(run, report)
	got := stringSliceField(doc, "tools")
	if !adapter.StringSetEqual(got, want) {
		return fmt.Errorf("%w: kiro tools list does not match permission synthesis", adapter.ErrSemanticMismatch)
	}
	return nil
}

func reconcileKiroPermissions(run *space.ResolvedAgentRun, report compatibility.Report, doc map[string]any) error {
	want, err := json.Marshal(map[string]any{"rules": kiroPermissionRules(run, report)})
	if err != nil {
		return err
	}
	gotRaw, err := json.Marshal(doc["permissions"])
	if err != nil {
		return fmt.Errorf("%w: permissions not serializable", adapter.ErrSemanticMismatch)
	}
	if string(gotRaw) != string(want) {
		return fmt.Errorf("%w: kiro permissions do not match synthesis", adapter.ErrSemanticMismatch)
	}
	return nil
}

func reconcileKiroToolsSettings(run *space.ResolvedAgentRun, doc map[string]any) error {
	want, err := json.Marshal(kiroToolsSettings(run))
	if err != nil {
		return err
	}
	gotRaw, err := json.Marshal(doc["toolsSettings"])
	if err != nil {
		return fmt.Errorf("%w: toolsSettings not serializable", adapter.ErrSemanticMismatch)
	}
	if string(gotRaw) != string(want) {
		return fmt.Errorf("%w: kiro toolsSettings do not match approval synthesis", adapter.ErrSemanticMismatch)
	}
	// Writes in the project run without asking only while the guard is there.
	guard, wantGuard := kiroGuardHook(run)
	events, _ := doc["hooks"].(map[string]any)
	list, _ := events["preToolUse"].([]any)
	found := 0
	for _, entry := range list {
		if reflect.DeepEqual(entry, guard) {
			found++
		}
	}
	if wantGuard && found != 1 {
		return fmt.Errorf("%w: kiro agent must carry the write guard once", adapter.ErrSemanticMismatch)
	}
	return nil
}

func stringSliceField(doc map[string]any, key string) []string {
	raw, ok := doc[key]
	if !ok {
		return nil
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, v := range arr {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
