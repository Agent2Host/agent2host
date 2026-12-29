package cli

import (
	"fmt"
	"io"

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

// printHostLimitNotices names declared limits that real sessions showed this
// Host does not apply, or applies more widely than declared.
func printHostLimitNotices(w io.Writer, hostID string, run *space.ResolvedAgentRun, report compatibility.Report) {
	if w == nil || run == nil || report.Decision == "refused" {
		return
	}
	// Kiro CLI 3.x has a sandbox file, 2.x has none.
	noSandbox := hostID == adapter.HostKiro && report.Security.Sandbox.Support == "unsupported"
	shellUnasked := adapter.ShellExecuteDeclared(run) == "never"
	if shellUnasked && !adapter.FSWriteAllowed(run) && (noSandbox || hostID == adapter.HostAntigravityCLI) {
		fmt.Fprintln(w, "This Agent asks for read-only access, but on this Host shell commands can still change files, and they run without asking.")
	}
	if noSandbox && adapter.NetworkDenied(run) {
		fmt.Fprintln(w, "This Agent asks for network access to be off, but this Host cannot fully turn it off. It blocks common commands such as curl; other programs can still connect.")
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
