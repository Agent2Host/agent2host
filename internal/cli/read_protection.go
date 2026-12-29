package cli

import (
	"fmt"
	"io"
	"runtime"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

func printReadProtection(w io.Writer, requireStrict bool, hostID string, report compatibility.Report, pctx adapter.ProjectionContext) {
	fmt.Fprintln(w, formatReadProtection(requireStrict, hostID, report, pctx))
}

func printUnverifiedVersionWarning(w io.Writer, hostID, version string) {
	reason := adapter.HostVersionUnverifiedReason(hostID, version)
	if reason == "" {
		return
	}
	fmt.Fprintf(w, "host version %q is outside the historically verified family; %s\n", version, reason)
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

// printSessionNotices names what was found in this folder or on this machine.
func printSessionNotices(w io.Writer, notices []string) {
	if w == nil {
		return
	}
	for _, notice := range notices {
		fmt.Fprintln(w, notice)
	}
}

// printStartQuestionNotice explains a question that Claude Code (seen with
// 2.1.357) asks in its window. The answer it suggests ends the session.
func printStartQuestionNotice(w io.Writer, hostID string, terminal bool, report compatibility.Report) {
	if w == nil || !terminal || hostID != adapter.HostClaudeCode || report.Decision == "refused" {
		return
	}
	fmt.Fprintln(w, "Claude Code may ask about a new directory. It is Agent2Host's folder for this session. \"No, exit\" ends the session.")
}

// printHostLimitNotices explains known gaps and extra restrictions before
// the user decides whether to start a session.
func printHostLimitNotices(w io.Writer, hostID string, run *space.ResolvedAgentRun, report compatibility.Report) {
	if w == nil || run == nil {
		return
	}
	if report.Decision == "refused" {
		if hostID == adapter.HostGrok {
			if report.Security.Permissions.ReasonCode == "permission_overgrant" && !adapter.FSReadAllowed(run) {
				fmt.Fprintln(w, "Grok can load project instructions even when file tools are off. This Agent forbids reading project files.")
			}
			if report.Security.Approvals.ReasonCode == "approval_weaker" && adapter.ShellExecuteDeclared(run) == "always" {
				fmt.Fprintln(w, "This Grok build cannot guarantee a separate confirmation for every shell command this Agent runs.")
			}
		}
		return
	}
	// Kiro CLI 3.x has a sandbox file, 2.x has none.
	noSandbox := hostID == adapter.HostKiro && report.Security.Sandbox.Support == "unsupported"
	if noSandbox && adapter.ShellExecuteDeclared(run) == "never" {
		switch {
		case !adapter.FSReadAllowed(run):
			fmt.Fprintln(w, "This Agent asks for no access to your files, but on this Host shell commands can still read and change them, and they run without asking.")
		case !adapter.FSWriteAllowed(run):
			fmt.Fprintln(w, "This Agent asks for read-only access, but on this Host shell commands can still change files, and they run without asking.")
		default:
			fmt.Fprintln(w, "This Agent may change files in the project folder only, but on this Host shell commands can also change files elsewhere, and they run without asking.")
		}
	}
	if hostID != adapter.HostKiro && adapter.FSWriteAllowed(run) && !adapter.FSReadAllowed(run) {
		fmt.Fprintln(w, "This Agent may write files but not read them. This Host cannot separate the two, so here it can do neither.")
	}
	if noSandbox && adapter.NetworkDenied(run) {
		fmt.Fprintln(w, "This Agent asks for network access to be off, but this Host cannot fully turn it off. It blocks common commands such as curl; other programs can still connect.")
	}
	if hostID == adapter.HostGrok {
		if runtime.GOOS == "darwin" && adapter.NetworkDenied(run) {
			fmt.Fprintln(w, "Grok cannot guarantee offline operation on macOS. Programs that ignore proxy settings can still connect.")
		}
		// A session with MCP tools has a PreToolUse guard, even if the
		// Agent did not declare any hooks of its own.
		if len(adapter.IncludedHookBindings(hostID, run, report)) > 0 || len(adapter.IncludedMCPServerIDs(run, report)) > 0 {
			fmt.Fprintln(w, "Grok requires folder trust to run session hooks. Review the project's instructions and Skills before granting it.")
		}
	}
	if hostID == adapter.HostCodex {
		if hooks := adapter.IncludedHookBindings(hostID, run, report); len(hooks) > 0 {
			fmt.Fprintln(w, "Codex does not turn on session hooks by itself. After Codex starts, run /hooks and trust them; until then this Agent's hooks do not run.")
			for _, h := range hooks {
				if h.Event == adapter.HookSessionStart {
					fmt.Fprintln(w, "Trust them before you send your first message; otherwise the session_start hook does not run.")
					break
				}
			}
		}
	}
	if hostID == adapter.HostAntigravityCLI && (len(adapter.IncludedHookBindings(hostID, run, report)) > 0 || len(adapter.IncludedMCPServerIDs(run, report)) > 0) {
		fmt.Fprintln(w, "If Antigravity CLI cannot reach its own service while it starts, it can run without this Agent's tools and hooks and not say so. If the tools are missing, start again.")
	}
	if hostID == adapter.HostAntigravityCLI && !adapter.NetworkDenied(run) {
		fmt.Fprintln(w, "This Agent allows network access. On this Host, the terminal sandbox may still block it for shell commands.")
	}
}
