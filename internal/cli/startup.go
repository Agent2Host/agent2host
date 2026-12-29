package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

// check and run describe the same assessment. Never derive permission to
// start from a translated message, its visibility, or the --verbose flag.
type startupReview struct {
	limits      []string
	routine     bool
	needsReview bool
}

func reviewStartup(run *space.ResolvedAgentRun, r compatibility.Report, notices []string, risks adapter.SessionRisks) startupReview {
	host := r.Host.ID
	var v startupReview
	add := func(line string) {
		if line != "" && !slices.Contains(v.limits, line) {
			v.limits = append(v.limits, line)
		}
	}
	for _, notice := range notices {
		add(notice)
	}
	if r.Decision == "refused" {
		return v
	}
	v.needsReview = risks.RequiresConfirmation()
	add(codexRuleNotice(risks.CodexRules))
	// A personal reminder must not hide an unrelated, unexplained limit.
	onlyReminder := len(notices) == 0 && !v.needsReview && risks.CodexRules.User
	shared := risks.SharedCredentials
	if shared {
		add("Tool credentials are shared with the host process. Other tools may read them.")
	}
	hostLimits := hostLimitNotices(host, run, r, risks)
	for _, line := range hostLimits {
		add(line)
	}
	if r.Decision != "allowed_with_warnings" {
		return v
	}

	// The version policy and local session findings are outside WarningSet.
	// Treat them independently, including any tool credential exposure.
	v.routine = run != nil && knownStartupVersion(host, r.Host.Version) &&
		len(notices) == 0 && !v.needsReview && len(hostLimits) == 0 &&
		compatibility.OnlyRoutineDifferences(r, run.Output != nil)
	v.needsReview = !v.routine
	if v.routine {
		return v
	}
	if r.Security.Permissions.ReasonCode == "insufficient_evidence" && !adapter.NetworkDenied(run) {
		add("Some requested access limits could not be verified.")
	}
	if r.Security.Sandbox.ReasonCode == "sandbox_stricter" {
		add("The sandbox may block actions this Agent expects to use.")
	}
	for _, item := range r.Security.ContextIsolation.Items {
		if item.RequirementResult != "satisfied" {
			add("The host could not verify who can access some reference files.")
		}
	}
	// Unknown or unsatisfied tool isolation currently refuses in Evaluate.
	// Keep an explicit explanation for any future non-blocking degradation.
	for _, item := range r.Security.MCPToolIsolation.Items {
		if item.RequirementResult != "satisfied" {
			add("The host may expose tools this Agent did not request.")
		}
	}
	for _, item := range r.Security.SecretIsolation.Items {
		if !shared && item.RequirementResult != "satisfied" {
			add("The host could not verify which tools can read the credentials.")
		}
	}
	if r.Capabilities.SOP.RequirementResult != "satisfied" {
		add("Some Agent instructions may load differently.")
	}
	for _, h := range r.Capabilities.Hooks.Items {
		if h.Disposition == "omit" {
			add("Some Agent hooks will not run.")
		} else if h.RequirementResult != "satisfied" && host != adapter.HostCodex {
			add("Some Agent hooks may behave differently.")
		}
	}
	for _, sk := range r.Capabilities.Skills.Items {
		if sk.RequirementResult != "satisfied" {
			add("Some Agent Skills may be missing or work differently.")
		}
	}
	for _, tool := range r.Capabilities.MCP.Items {
		if tool.RequirementResult != "satisfied" {
			add("Some Agent tools may be missing or work differently.")
		}
	}
	for _, ctx := range r.Capabilities.Context.Items {
		if ctx.RequirementResult != "satisfied" {
			add("Some reference files may be unavailable or load differently.")
		}
	}
	if r.Capabilities.OutputSchema.RequirementResult != "satisfied" {
		add("The requested output format may not be available.")
	} else if run != nil && run.Output != nil && r.Security.OutputValidation.RequirementResult != "satisfied" {
		add("The host may return output without checking its format.")
	}
	if (len(v.limits) == 0 || onlyReminder && len(v.limits) == 1) && (knownStartupVersion(host, r.Host.Version) || adapter.HostVersionUnverifiedReason(host, r.Host.Version) == "") {
		add("Some requirements could not be verified. Use --verbose for details.")
	}
	return v
}

func codexRuleNotice(rules adapter.CodexRules) string {
	var source string
	switch {
	case rules.Project && rules.System:
		source = "Project and system"
	case rules.Project && rules.User:
		source = "Project and user"
	case rules.Project:
		source = "Project"
	case rules.System:
		source = "System"
	case rules.User:
		return "Your saved Codex rules may let commands run outside the sandbox without asking."
	default:
		return ""
	}
	return source + " rules may let Codex run commands outside the sandbox without asking."
}

// A verified series or the exact build used in Grok acceptance tests.
// Never treat a synthetic version suffix as evidence for skipping a prompt.
func knownStartupVersion(host, version string) bool {
	if host == adapter.HostGrok {
		return version == adapter.GrokTestedBuild
	}
	return len(adapter.HostVersionFamily(host)) > 0 && !strings.Contains(version, "-test") &&
		adapter.HostVersionVerified(host, version)
}

func (v startupReview) print(w io.Writer) {
	for _, line := range v.limits {
		fmt.Fprintln(w, line)
	}
}

// Expose the original machine decision and individual differences on demand.
// Keep credentials and paths from the detailed report out of these lines.
func printCompatibilityDetails(w io.Writer, r compatibility.Report, hasOutput bool) {
	fmt.Fprintf(w, "Host  %s\n", r.Host.Version)
	fmt.Fprintf(w, "Compatibility  %s\n", r.Decision)
	fmt.Fprintf(w, "Activation  %s\n", r.Activation.Mode)
	printRoutineDetails(w, r)
	if codes := slices.Compact(compatibility.DisplayReasons(r, hasOutput)); len(codes) > 0 {
		fmt.Fprintf(w, "Reasons  %s\n", strings.Join(codes, ", "))
	}
}

func printRoutineDetails(w io.Writer, r compatibility.Report) {
	if r.Activation.ReasonCode == "mapped_activation" {
		fmt.Fprintln(w, "The host loads the Agent instructions in its standard interface.")
	}
	if r.Security.Approvals.ReasonCode == "approval_stricter" {
		fmt.Fprintln(w, "The host asks for command approval more often than this Agent requires.")
	}
}
