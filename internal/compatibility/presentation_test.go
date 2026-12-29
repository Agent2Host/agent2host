package compatibility

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestRoutineDifferencesRequirePositiveEvidence(t *testing.T) {
	base := defaultReport(Envelope{})
	base.Decision = decisionWarnings
	base.Security.Permissions = PolicyRow{RequirementResult: resultSatisfied, Enforcement: "host_enforced"}
	base.Security.Approvals = PolicyRow{RequirementResult: resultSatisfied, Enforcement: "host_enforced", Confidence: "documented"}
	base.Security.Sandbox = base.Security.Permissions
	mapped := Activation{Mode: "primary_mapped", Confidence: "documented", RequirementResult: resultDegraded, ReasonCode: "mapped_activation"}
	stricter := PolicyRow{RequirementResult: resultDegraded, Enforcement: "host_enforced", Confidence: "documented", ReasonCode: "approval_stricter"}

	for _, tc := range []struct {
		name                 string
		role, approval, want bool
	}{
		{"no explanation", false, false, false},
		{"mapped role", true, false, true},
		{"extra approval", false, true, true},
		{"both", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := base
			if tc.role {
				r.Activation = mapped
			}
			if tc.approval {
				r.Security.Approvals = stricter
			}
			before, _ := json.Marshal(r)
			set := WarningSet(r)
			if OnlyRoutineDifferences(r, false) != tc.want {
				t.Fatal("unexpected confirmation policy")
			}
			if slices.Contains(DisplayReasons(r, false), "insufficient_evidence") {
				t.Fatal("placeholder shown as a limit")
			}
			if !slices.Contains(DisplayReasons(r, true), "insufficient_evidence") || OnlyRoutineDifferences(r, true) {
				t.Fatal("unverified declared output was ignored")
			}
			after, _ := json.Marshal(r)
			if set != WarningSet(r) || string(before) != string(after) {
				t.Fatal("presentation modified the report")
			}
		})
	}
	base.Activation, base.Security.Approvals = mapped, stricter
	for name, change := range map[string]func(*Report){
		"refused":               func(r *Report) { r.Decision = decisionRefused },
		"future schema":         func(r *Report) { r.SchemaVersion = "vNext" },
		"version evidence":      func(r *Report) { r.Activation.Confidence = "inferred" },
		"weaker approval":       func(r *Report) { r.Security.Approvals.ReasonCode = "approval_weaker" },
		"prompt only":           func(r *Report) { r.Security.Approvals.Enforcement = "prompt_only" },
		"permission":            func(r *Report) { r.Security.Permissions.RequirementResult = resultDegraded },
		"unrecognized":          func(r *Report) { r.Security.Permissions.ReasonCode = "future_code" },
		"misplaced":             func(r *Report) { r.Security.Permissions.ReasonCode = "approval_stricter" },
		"sandbox":               func(r *Report) { r.Security.Sandbox.RequirementResult = resultUnknown },
		"unexpected validation": func(r *Report) { r.Security.OutputValidation.Enforcement = "none" },
		"lost hook": func(r *Report) {
			r.Capabilities.Hooks.Items = []HookItem{{RequirementResult: resultDegraded, Disposition: dispInclude, ReasonCode: "visible_loss"}}
		},
		"omitted skill": func(r *Report) {
			r.Capabilities.Skills.Items = []SkillItem{{RequirementResult: resultSatisfied, Disposition: dispOmit}}
		},
		"unknown tool": func(r *Report) { r.Capabilities.MCP.Items = []MCPItem{{}} },
		"credential": func(r *Report) {
			r.Security.SecretIsolation.Items = []SecretIsolationItem{{RequirementResult: resultUnknown}}
		},
		"context": func(r *Report) {
			r.Security.ContextIsolation.Items = []ContextIsolationItem{{RequirementResult: resultUnknown}}
		},
		"tool isolation": func(r *Report) {
			r.Security.MCPToolIsolation.Items = []MCPIsolationItem{{RequirementResult: resultUnknown}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := base
			change(&r)
			if OnlyRoutineDifferences(r, false) {
				t.Fatal("unsafe routine classification")
			}
		})
	}
}
