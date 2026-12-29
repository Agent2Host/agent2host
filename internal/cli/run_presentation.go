package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/runtime"
)

func hostDisplayName(hostID string) string {
	switch hostID {
	case adapter.HostClaudeCode:
		return "Claude Code"
	case adapter.HostKiro:
		return "Kiro"
	case adapter.HostCodex:
		return "Codex"
	case adapter.HostAntigravityCLI:
		return "Antigravity CLI"
	case adapter.HostGrok:
		return "Grok Build CLI"
	default:
		return hostID
	}
}

func printRunReadNotice(w io.Writer, requireStrict bool, hostID string, report compatibility.Report, pctx adapter.ProjectionContext) {
	if w == nil || requireStrict || adapter.StrictReadEnforced(hostID, pctx) || report.Decision == "refused" {
		return
	}
	fmt.Fprintln(w, "This session can read files outside your project folder.")
}

func renderRunAuthorizationFailure(stdout, stderr io.Writer, report compatibility.Report, err error, verbose bool) {
	switch {
	case errors.Is(err, ErrWarningsNotAccepted), errors.Is(err, errGrokTrustDeclined):
		if stdinIsTTY() {
			fmt.Fprintln(stdout, "Canceled. No session was started.")
		} else {
			fmt.Fprintln(stderr, "Not started. This run needs an explicit warning confirmation.")
		}
	case errors.Is(err, ErrExecuteRefused):
		fmt.Fprintln(stderr, "Not started. This Host cannot meet this Agent's requirements.")
		if reason := refuseReasonFromError(err); reason != "" {
			fmt.Fprintf(stderr, "Reason: %s\n", reason)
		} else {
			printReportRefusalReasons(stderr, report)
		}
	default:
		fmt.Fprintf(stderr, "Not started. Agent2Host could not prepare this session.\nReason: %v\n", err)
	}
	renderRunDetails(stderr, report, runtime.Outcome{}, err, verbose)
}

func renderRunOutcome(stdout, stderr io.Writer, report compatibility.Report, out runtime.Outcome, err error, verbose bool) {
	switch {
	case out.Stage == "work_root":
		fmt.Fprintln(stderr, "Not started. The fixed working directory changed during startup.")
	case out.Stage == "wipe_secrets" || out.Stage == "cleanup":
		fmt.Fprintln(stderr, "Agent2Host could not clean up all temporary run files. Files that were set aside can be deleted with a2h clean --quarantine.")
		if cause := runtime.EarlierFailure(err); cause != nil {
			fmt.Fprintf(stderr, "Before that, the session failed: %v\n", cause)
		} else if out.ExitCode != 0 {
			fmt.Fprintf(stderr, "The session itself ended with exit code %d.\n", out.ExitCode)
		}
	case out.Class == runtime.ClassHostProcess:
		if out.Interrupted || out.ExitCode == 0 {
			fmt.Fprintln(stdout, "Session ended.")
			if report.Host.ID == adapter.HostGrok {
				fmt.Fprintln(stdout, "Grok cannot resume this temporary session. Use a2h run to start a new one.")
			}
		} else {
			fmt.Fprintln(stderr, "Session ended unexpectedly. Run again with --verbose if you need details.")
		}
	case errors.Is(err, adapter.ErrSessionConflict):
		fmt.Fprintf(stderr, "Not started. %v.\n", err)
	case errors.Is(err, runtime.ErrMissingSecret):
		if name := missingCredentialName(err); name != "" {
			fmt.Fprintf(stderr, "Not started. A required credential is missing: %s.\n", name)
		} else {
			fmt.Fprintln(stderr, "Not started. A required credential is missing.")
		}
	case out.Stage == "interrupted":
		fmt.Fprintln(stderr, "Not started. The start was interrupted.")
	case out.Stage == "launch":
		fmt.Fprintf(stderr, "Could not start %s. Make sure it can start normally, then try again.\n", hostDisplayName(report.Host.ID))
	default:
		fmt.Fprintln(stderr, "Not started. Agent2Host could not prepare this session. Run again with --verbose for details.")
	}
	if out.HostStateSaveFailed {
		fmt.Fprintln(stderr, "Host sign-in updates from this session might not have been saved.")
	}
	renderRunDetails(stderr, report, out, err, verbose)
}

func missingCredentialName(err error) string {
	if err == nil {
		return ""
	}
	prefix := runtime.ErrMissingSecret.Error() + ": "
	if name, ok := strings.CutPrefix(err.Error(), prefix); ok {
		return name
	}
	return ""
}

func renderRunDetails(w io.Writer, report compatibility.Report, out runtime.Outcome, runErr error, verbose bool) {
	if !verbose || w == nil {
		return
	}
	fmt.Fprintln(w, "Details:")
	if report.Decision != "" {
		fmt.Fprintf(w, "  decision: %s\n", report.Decision)
	}
	if out.RunID != "" {
		fmt.Fprintf(w, "  run: %s\n", out.RunID)
	}
	if out.Class != "" {
		fmt.Fprintf(w, "  class: %s\n", out.Class)
	}
	if out.Stage != "" {
		fmt.Fprintf(w, "  stage: %s\n", out.Stage)
	}
	if out.Class == runtime.ClassHostProcess {
		fmt.Fprintf(w, "  exit: %d\n", out.ExitCode)
	}
	if out.Interrupted {
		fmt.Fprintln(w, "  interrupted: true")
	}
	if runErr != nil {
		fmt.Fprintf(w, "  error: %v\n", runErr)
	}
}

// Tell the user before approval when a tool credential is visible to the
// host process. This notice never prints variable names or secret values.
func printSharedCredentialNotice(w io.Writer, report compatibility.Report) {
	if w == nil || report.Decision == "refused" {
		return
	}
	keep := adapter.IncludedMCPServers(report)
	for _, item := range report.Security.SecretIsolation.Items {
		if item.Enforcement != "unknown" || item.Scope != "agent" {
			continue
		}
		if id, ok := strings.CutPrefix(item.Consumer, "/mcp_servers/"); ok {
			if len(report.Capabilities.MCP.Items) > 0 && !keep[id] {
				continue
			}
		} else if !strings.HasPrefix(item.Consumer, "/hooks/") {
			continue
		}
		fmt.Fprintln(w, "Tool credentials are shared with the host process. Other tools in this session may be able to read them.")
		return
	}
}

func printCheckRefusal(w io.Writer, host string, out adapter.Outcome) {
	if w == nil {
		return
	}
	if out.RefuseReason != "" {
		fmt.Fprintf(w, "refused: %s cannot start this Agent: %s\n", hostDisplayName(host), out.RefuseReason)
		return
	}
	printReportRefusalReasons(w, out.Report)
}

func printReportRefusalReasons(w io.Writer, report compatibility.Report) {
	if w == nil {
		return
	}
	host := hostDisplayName(report.Host.ID)
	var reasons []string
	add := func(required bool, result, label, code string) {
		if !required {
			return
		}
		if result != "unsatisfied" && result != "unknown" {
			return
		}
		msg := label + " is " + result
		if code != "" {
			msg += " (" + code + ")"
		}
		reasons = append(reasons, msg)
	}
	add(true, report.Activation.RequirementResult, "activation", report.Activation.ReasonCode)
	add(true, report.Capabilities.SOP.RequirementResult, "SOP", report.Capabilities.SOP.ReasonCode)
	for _, it := range report.Capabilities.Skills.Items {
		add(it.Required, it.RequirementResult, "skill "+it.ID, it.ReasonCode)
	}
	for _, it := range report.Capabilities.Context.Items {
		add(it.Required, it.RequirementResult, "context "+it.Path, it.ReasonCode)
	}
	for _, it := range report.Capabilities.MCP.Items {
		add(it.Required, it.RequirementResult, "MCP "+it.ServerID+"/"+it.Name, it.ReasonCode)
	}
	for _, it := range report.Capabilities.Hooks.Items {
		add(it.Required, it.RequirementResult, "hook "+it.Ref, it.ReasonCode)
	}
	add(report.Capabilities.OutputSchema.Disposition != "" || report.Capabilities.OutputSchema.RequirementResult != "", report.Capabilities.OutputSchema.RequirementResult, "output schema", report.Capabilities.OutputSchema.ReasonCode)
	add(true, report.Security.Permissions.RequirementResult, "permissions", report.Security.Permissions.ReasonCode)
	add(true, report.Security.Approvals.RequirementResult, "approvals", report.Security.Approvals.ReasonCode)
	add(true, report.Security.Sandbox.RequirementResult, "sandbox", report.Security.Sandbox.ReasonCode)
	// Default reports leave output validation unknown when the Agent declared no
	// output. Required validation failures are unsatisfied, not unknown.
	add(report.Security.OutputValidation.RequirementResult == "unsatisfied", report.Security.OutputValidation.RequirementResult, "output validation", report.Security.OutputValidation.ReasonCode)
	for _, it := range report.Security.ContextIsolation.Items {
		add(it.Required, it.RequirementResult, "context isolation "+it.Path, it.ReasonCode)
	}
	for _, it := range report.Security.MCPToolIsolation.Items {
		add(true, it.RequirementResult, "MCP isolation "+it.ServerID, it.ReasonCode)
	}
	for _, it := range report.Security.SecretIsolation.Items {
		add(it.Required, it.RequirementResult, "secret "+it.Target, it.ReasonCode)
	}
	if len(reasons) == 0 {
		fmt.Fprintf(w, "refused: %s cannot meet this Agent's requirements.\n", host)
		return
	}
	fmt.Fprintf(w, "refused: %s cannot meet this Agent's requirements:\n", host)
	for _, reason := range reasons {
		fmt.Fprintf(w, "- %s\n", reason)
	}
}

func refuseReasonFromError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	prefix := ErrExecuteRefused.Error() + ": "
	if reason, ok := strings.CutPrefix(msg, prefix); ok {
		return reason
	}
	return ""
}
