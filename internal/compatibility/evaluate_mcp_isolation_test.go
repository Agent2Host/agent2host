package compatibility

import "testing"

func TestEvalMCPIsolationUnknownRefuses(t *testing.T) {
	items := evalMCPIsolation([]MCPIsoAssess{{
		ServerID: "db", Support: "approximate", Scope: "agent",
		Enforcement: "unknown", Confidence: "documented",
	}})
	if len(items) != 1 {
		t.Fatal(items)
	}
	if items[0].RequirementResult != resultUnknown || items[0].ReasonCode != "insufficient_evidence" {
		t.Fatalf("%+v", items[0])
	}
}

func TestEvalContextIsolationUnknownIsNotSatisfied(t *testing.T) {
	items := evalContextIsolation([]IsolationAssess{{
		Path: "contexts/handbook.md", Required: true, Support: "unknown",
		Scope: "agent", Enforcement: "unknown", Confidence: "documented",
	}})
	if len(items) != 1 {
		t.Fatal(items)
	}
	if items[0].RequirementResult != resultUnknown || items[0].ReasonCode != "insufficient_evidence" {
		t.Fatalf("%+v", items[0])
	}
	got := Evaluate(testEnv(), Requirement{}, Assessment{
		Contexts: []ContextAssess{{
			Path: "contexts/handbook.md", Required: boolPtr(true), Loading: "on_demand",
			Isolation: "required", Support: "mapped", Scope: "agent", Confidence: "documented",
		}},
		ContextIsolation: []IsolationAssess{{
			Path: "contexts/handbook.md", Required: true, Support: "unknown",
			Scope: "agent", Enforcement: "unknown", Confidence: "documented",
		}},
		Security: &SecurityAssess{
			Permissions: &PolicyAssess{Support: "mapped", Scope: "agent", Enforcement: "host_enforced", Confidence: "documented", GrantSubseteqDeclared: boolPtr(true)},
			Approvals:   &PolicyAssess{Support: "mapped", Scope: "agent", Enforcement: "host_enforced", Confidence: "documented", GateVsDeclared: "equal"},
		},
	})
	if got.Decision != decisionRefused {
		t.Fatalf("required unknown context isolation must refuse, got %s", got.Decision)
	}
	if got.Security.ContextIsolation.Items[0].RequirementResult == resultSatisfied {
		t.Fatalf("unknown isolation must not report satisfied: %+v", got.Security.ContextIsolation.Items[0])
	}
}

func TestEvalMCPIsolationHostScopeIsNotSatisfied(t *testing.T) {
	items := evalMCPIsolation([]MCPIsoAssess{{
		ServerID: "db", Support: "approximate", Scope: "host",
		Enforcement: "none", Confidence: "documented",
	}})
	if items[0].RequirementResult == resultSatisfied {
		t.Fatalf("host-scoped MCP must not report isolation satisfied: %+v", items[0])
	}
}

func TestOmittedContextIsolationDefaultsToNone(t *testing.T) {
	got := Evaluate(testEnv(), Requirement{
		Contexts: []ContextReq{{Path: "contexts/handbook.md", Required: true, Loading: "on_demand"}},
	}, Assessment{
		Contexts: []ContextAssess{{
			Path: "contexts/handbook.md", Required: boolPtr(true), Loading: "on_demand",
			Support: "mapped", Scope: "agent", Confidence: "documented",
		}},
		Security: &SecurityAssess{
			Permissions: &PolicyAssess{Support: "mapped", Scope: "agent", Enforcement: "host_enforced", Confidence: "documented", GrantSubseteqDeclared: boolPtr(true)},
			Approvals:   &PolicyAssess{Support: "mapped", Scope: "agent", Enforcement: "host_enforced", Confidence: "documented", GateVsDeclared: "equal"},
		},
	})
	if len(got.Capabilities.Context.Items) != 1 || got.Capabilities.Context.Items[0].Isolation != "none" {
		t.Fatalf("omitted isolation must default to none: %+v", got.Capabilities.Context.Items)
	}
	if len(got.Security.ContextIsolation.Items) != 0 {
		t.Fatalf("omitted isolation must not invent a required isolation gate: %+v", got.Security.ContextIsolation)
	}
	if got.Decision == decisionRefused {
		t.Fatalf("omitted isolation must not refuse: %s", got.Decision)
	}
}

func TestBestEffortAndNoneIsolationDoNotRefuse(t *testing.T) {
	for _, iso := range []string{"best_effort", "none"} {
		got := Evaluate(testEnv(), Requirement{
			Contexts: []ContextReq{{Path: "contexts/handbook.md", Required: true, Loading: "on_demand", Isolation: iso}},
		}, Assessment{
			Contexts: []ContextAssess{{
				Path: "contexts/handbook.md", Required: boolPtr(true), Loading: "on_demand", Isolation: iso,
				Support: "mapped", Scope: "agent", Confidence: "documented",
			}},
			Security: &SecurityAssess{
				Permissions: &PolicyAssess{Support: "mapped", Scope: "agent", Enforcement: "host_enforced", Confidence: "documented", GrantSubseteqDeclared: boolPtr(true)},
				Approvals:   &PolicyAssess{Support: "mapped", Scope: "agent", Enforcement: "host_enforced", Confidence: "documented", GateVsDeclared: "equal"},
			},
		})
		if got.Capabilities.Context.Items[0].Isolation != iso {
			t.Fatalf("%s isolation rewritten: %+v", iso, got.Capabilities.Context.Items[0])
		}
		if got.Decision == decisionRefused {
			t.Fatalf("%s isolation must not refuse: %s", iso, got.Decision)
		}
		if len(got.Security.ContextIsolation.Items) != 0 {
			t.Fatalf("%s isolation must not add a required isolation item: %+v", iso, got.Security.ContextIsolation)
		}
	}
}

func TestEvalMCPIsolationAgent2HostEnforcedSatisfied(t *testing.T) {
	items := evalMCPIsolation([]MCPIsoAssess{{
		ServerID: "db", Support: "approximate", Scope: "agent",
		Enforcement: "agent2host_enforced", Confidence: "documented",
	}})
	if items[0].RequirementResult != resultSatisfied {
		t.Fatalf("%+v", items[0])
	}
}
