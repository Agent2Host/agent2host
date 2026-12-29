package compatibility

import "sort"

// DisplayReasons omits only the placeholder for an undeclared output.
// WarningSet must still bind the original report, including that row.
func DisplayReasons(r Report, hasOutput bool) []string {
	if !hasOutput && r.Security.OutputValidation == defaultReport(Envelope{}).Security.OutputValidation {
		r.Security.OutputValidation.ReasonCode = ""
	}
	codes := collectReasonCodes(r)
	sort.Strings(codes)
	return codes
}

// OnlyRoutineDifferences classifies an evaluated report for interactive
// presentation. It cannot grant trust, alter a decision or waive a refusal.
// All other rows must be satisfied. New or misplaced codes fail closed.
func OnlyRoutineDifferences(r Report, hasOutput bool) bool {
	if r.Decision != decisionWarnings || r.SchemaVersion != schemaVersion {
		return false
	}
	mapped := r.Activation.Mode == "primary_mapped" && r.Activation.RequirementResult == resultDegraded &&
		r.Activation.ReasonCode == "mapped_activation" && r.Activation.Confidence == "documented"
	a := r.Security.Approvals
	stricter := a.RequirementResult == resultDegraded && a.ReasonCode == "approval_stricter" &&
		a.Enforcement == "host_enforced" && a.Confidence == "documented"
	if !mapped && !stricter {
		return false
	}
	if mapped {
		r.Activation.ReasonCode = ""
	} else if r.Activation.RequirementResult != resultSatisfied {
		return false
	}
	if stricter {
		r.Security.Approvals.ReasonCode = ""
	} else if a.RequirementResult != resultSatisfied {
		return false
	}
	sec := r.Security
	if sec.Permissions.RequirementResult != resultSatisfied || sec.Sandbox.RequirementResult != resultSatisfied {
		return false
	}
	if sec.OutputValidation.RequirementResult != resultSatisfied &&
		(hasOutput || sec.OutputValidation != defaultReport(Envelope{}).Security.OutputValidation) {
		return false
	}
	for _, it := range sec.ContextIsolation.Items {
		if it.RequirementResult != resultSatisfied {
			return false
		}
	}
	for _, it := range sec.MCPToolIsolation.Items {
		if it.RequirementResult != resultSatisfied {
			return false
		}
	}
	for _, it := range sec.SecretIsolation.Items {
		if it.RequirementResult != resultSatisfied {
			return false
		}
	}
	included := func(result, disposition string) bool {
		return result == resultSatisfied && disposition == dispInclude
	}
	c := r.Capabilities
	if !included(c.SOP.RequirementResult, c.SOP.Disposition) || !included(c.OutputSchema.RequirementResult, c.OutputSchema.Disposition) {
		return false
	}
	for _, it := range c.Skills.Items {
		if !included(it.RequirementResult, it.Disposition) {
			return false
		}
	}
	for _, it := range c.Context.Items {
		if !included(it.RequirementResult, it.Disposition) {
			return false
		}
	}
	for _, it := range c.Hooks.Items {
		if !included(it.RequirementResult, it.Disposition) {
			return false
		}
	}
	for _, it := range c.MCP.Items {
		if !included(it.RequirementResult, it.Disposition) {
			return false
		}
	}
	return len(DisplayReasons(r, hasOutput)) == 0
}
