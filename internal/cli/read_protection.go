package cli

import (
	"fmt"
	"io"
	"runtime"
	"strings"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

func printReadProtection(w io.Writer, requireStrict bool, hostID string, report compatibility.Report, pctx adapter.ProjectionContext) {
	fmt.Fprintln(w, formatReadProtection(requireStrict, hostID, report, pctx))
}

func printUnverifiedVersionWarning(w io.Writer, hostID, version string, verbose bool) {
	reason := adapter.HostVersionUnverifiedReason(hostID, version)
	if reason == "" || (!verbose && knownStartupVersion(hostID, version)) {
		return
	}
	if verbose {
		fmt.Fprintf(w, "Version check  %q  %s\n", version, reason)
		return
	}
	family := adapter.HostVersionFamily(hostID)
	if len(family) == 0 {
		fmt.Fprintf(w, "Compatibility with this version of %s is unverified.\n", hostDisplayName(hostID))
		return
	}
	fmt.Fprintf(w, "%s %q is outside the tested series (%sx).\n", hostDisplayName(hostID), version, strings.Join(family, "x, "))
}

func formatReadProtection(requireStrict bool, hostID string, report compatibility.Report, pctx adapter.ProjectionContext) string {
	if requireStrict {
		// "enforced" is allowed only when the Host probe path actually confines
		// reads. StrictReadEnforced is false for all committed Hosts today.
		if adapter.StrictReadEnforced(hostID, pctx) && report.Decision != "refused" {
			return "Read protection: strict workspace read (enforced)"
		}
		return "Read protection: strict workspace read required; this host cannot enforce it (use ordinary run without --require-strict-read)"
	}
	if hostID == adapter.HostClaudeCode && adapter.ClaudePartialReadProtection(pctx) {
		return "Read protection: partial privacy (home-tree reads denied when run layout is outside $HOME); not strictly confined to workspace"
	}
	_ = report
	return "Read protection: ordinary run; reads are not strictly confined to the workspace"
}

// printStartQuestionNotice explains a question that Claude Code (seen with
// 2.1.357) asks in its window. The answer it suggests ends the session.
func printStartQuestionNotice(w io.Writer, hostID string, terminal bool, report compatibility.Report) {
	if w == nil || !terminal || hostID != adapter.HostClaudeCode || report.Decision == "refused" {
		return
	}
	fmt.Fprintln(w, "Claude Code may ask to add a temporary folder. \"No, exit\" ends the session.")
}

// hostLimitNotices explains known gaps and extra restrictions before
// the user decides whether to start a session.
func hostLimitNotices(hostID string, run *space.ResolvedAgentRun, report compatibility.Report, risks adapter.SessionRisks) []string {
	if run == nil || report.Decision == "refused" {
		return nil
	}
	var lines []string
	add := func(line string) { lines = append(lines, line) }
	// Kiro CLI 3.x has a sandbox file, 2.x has none.
	noSandbox := hostID == adapter.HostKiro && report.Security.Sandbox.Support == "unsupported"
	if risks.KiroShell {
		switch {
		case !adapter.FSReadAllowed(run):
			add("Kiro commands can still read and change files without asking, despite the file restrictions.")
		case !adapter.FSWriteAllowed(run):
			add("This Agent requests read-only access. Kiro commands can still change files without asking.")
		default:
			add("This Agent limits writes to the project. Kiro commands can also change files elsewhere without asking.")
		}
	}
	if hostID != adapter.HostKiro && adapter.FSWriteAllowed(run) && !adapter.FSReadAllowed(run) {
		add("This host cannot provide write-only access. The Agent can neither read nor write files.")
	}
	if adapter.NetworkDenied(run) {
		switch {
		case noSandbox:
			add("Kiro blocks common network commands. Other programs can still connect.")
		case hostID == adapter.HostGrok && runtime.GOOS == "darwin":
			add("On macOS, programs that ignore proxy settings can still connect to the internet.")
		case report.Security.Permissions.ReasonCode == "insufficient_evidence":
			add("This Agent requests no network access. Some tools may still connect.")
		}
	}
	if hostID == adapter.HostCodex {
		if hooks := adapter.IncludedHookBindings(hostID, run, report); len(hooks) > 0 {
			msg := "In Codex, open /hooks and trust the Agent hooks to enable them."
			for _, h := range hooks {
				if h.Event == adapter.HookSessionStart {
					msg = "In Codex, trust the Agent hooks in /hooks before your first message or startup hooks will be skipped."
					break
				}
			}
			add(msg)
		}
	}
	if hostID == adapter.HostAntigravityCLI && (len(adapter.IncludedHookBindings(hostID, run, report)) > 0 || len(adapter.IncludedMCPServerIDs(run, report)) > 0) {
		add("If the service is offline, Antigravity may start without this Agent's tools and hooks. Restart if missing.")
	}
	if hostID == adapter.HostAntigravityCLI && !adapter.NetworkDenied(run) {
		add("The terminal sandbox may still block network access for commands.")
	}
	return lines
}

// Trust is mandatory and separately bound to the project. Its purpose
// belongs with that question, not among the limits the user may accept.
func grokTrustNote(run *space.ResolvedAgentRun, report compatibility.Report) string {
	if run == nil || report.Host.ID != adapter.HostGrok || report.Decision == "refused" {
		return ""
	}
	hooks := len(adapter.IncludedHookBindings(adapter.HostGrok, run, report)) > 0
	tools := len(adapter.IncludedMCPServerIDs(run, report)) > 0
	switch {
	case hooks && tools:
		return "Grok needs project trust to run Agent hooks and limit access to tools."
	case hooks:
		return "Grok needs project trust to run Agent hooks."
	case tools:
		return "Grok needs project trust to limit access to the Agent's tools."
	}
	return ""
}
