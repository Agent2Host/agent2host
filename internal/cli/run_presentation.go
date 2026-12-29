package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/runtime"
	"github.com/agent2host/agent2host/internal/space"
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

func renderRunAuthorizationFailure(stdout, stderr io.Writer, report compatibility.Report, run *space.ResolvedAgentRun, err error, verbose bool) {
	switch {
	case errors.Is(err, ErrWarningsNotAccepted), errors.Is(err, errGrokTrustDeclined):
		if stdinIsTTY() {
			fmt.Fprintln(stdout, "Canceled. No session was started.")
		}
	case errors.Is(err, ErrExecuteRefused):
		if reason := refuseReasonFromError(err); reason != "" {
			fmt.Fprintf(stderr, "Not started. %s\n", startupProblem(report.Host.ID, reason, verbose))
		} else {
			printReportRefusalReasons(stderr, report, run)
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
			if report.Host.ID == adapter.HostGrok {
				fmt.Fprintln(stdout, "Session ended. Grok cannot resume this temporary session.")
			} else {
				fmt.Fprintln(stdout, "Session ended.")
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

// A session warning must never expose credential names or values.
func sharesCredentials(report compatibility.Report) bool {
	if report.Decision == "refused" {
		return false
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
		return true
	}
	return false
}

func printReportRefusalReasons(w io.Writer, report compatibility.Report, run *space.ResolvedAgentRun) {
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
		msg := host + " cannot provide the required " + label + "."
		if result == "unknown" {
			msg = host + " cannot verify the required " + label + "."
		}
		switch code {
		case "approval_weaker":
			msg = host + " may run commands without the required approval."
			if report.Host.ID == adapter.HostGrok && adapter.ShellExecuteDeclared(run) == "always" {
				msg = "This Grok build cannot guarantee confirmation for every shell command."
			}
		case "permission_overgrant":
			msg = host + " may allow access beyond the Agent's permissions."
			if report.Host.ID == adapter.HostGrok && !adapter.FSReadAllowed(run) {
				msg = "Grok can load project instructions. This Agent forbids reading project files."
			}
		case "activation_not_primary":
			msg = host + " cannot start this Agent in the main session."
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
		add(it.Required, it.RequirementResult, "credential isolation", it.ReasonCode)
	}
	if len(reasons) == 0 {
		fmt.Fprintf(w, "%s cannot start this Agent with the requested settings.\n", host)
		return
	}
	seen := make(map[string]bool)
	for _, reason := range reasons {
		if !seen[reason] {
			fmt.Fprintln(w, reason)
			seen[reason] = true
		}
	}
}

// The same host-level refusal is shown by check and run. Prefer concrete
// reasons from the probe or preflight to a list of derived failures.
func startupRefusal(host string, probe adapter.ProbeResult, reason string, strict, detailed bool) string {
	if reason != "" {
		return startupProblem(host, reason, detailed)
	}
	if !probe.Found {
		return fmt.Sprintf("Cannot find %s. Install it and check your PATH.", hostDisplayName(host))
	}
	if !probe.Capabilities.Satisfied() {
		msg := fmt.Sprintf("%s lacks required startup options. Check the installed version.", hostDisplayName(host))
		if detailed {
			msg += " Missing " + strings.Join(probe.Capabilities.Missing, ", ")
		}
		return msg
	}
	if strict {
		return fmt.Sprintf("%s cannot restrict all reads to this project.", hostDisplayName(host))
	}
	return ""
}

// These diagnostics have already been sanitized by the adapter. Only
// shorten known wrappers for people. Preserve paths that identify conflicts.
func startupProblem(host, reason string, detailed bool) string {
	if detailed {
		return reason
	}
	msg, load := strings.CutPrefix(reason, adapter.ErrLoadCheck.Error()+": ")
	if load {
		const kiroCheck = "Kiro could not check the agent file: "
		if host == adapter.HostKiro && strings.HasPrefix(msg, kiroCheck) {
			switch {
			case strings.Contains(msg, "You are not logged in"):
				return "Kiro needs you to sign in. Run kiro-cli login, then try again."
			case strings.Contains(msg, "did not finish within"):
				return "Kiro timed out while checking the Agent. Try again or use --verbose for details."
			}
		}
		if host == adapter.HostGrok && strings.HasPrefix(msg, "Grok could not inspect the session configuration with its sandbox: exit status ") {
			return "Grok could not check the session in its sandbox. Use --verbose for details."
		}
		return msg
	}
	return strings.TrimPrefix(reason, adapter.ErrSessionConflict.Error()+": ")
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
