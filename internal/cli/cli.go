package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"golang.org/x/sys/unix"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/committed"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/runtime"
	"github.com/agent2host/agent2host/internal/source/decode"
	srcpath "github.com/agent2host/agent2host/internal/source/path"
	"github.com/agent2host/agent2host/internal/source/rule"
	"github.com/agent2host/agent2host/internal/space"
)

var checkHosts = committed.Default()
var hostHelp = "Hosts: " + strings.Join(checkHosts.HostIDs(), ", ")

const runOptions = "<system-id>/<agent-id> --host <host> [--project dir] [--require-strict-read] [--verbose] [--accept-warnings] [--trust-grok-project]"

// SetCheckHostsForTest replaces the Host registry used by check. Tests only.
func SetCheckHostsForTest(r *adapter.Registry) func() {
	prev := checkHosts
	checkHosts = r
	return func() { checkHosts = prev }
}

// Main runs the a2h CLI. args[0] is the program name.
func Main(args []string, stdout, stderr io.Writer) int {
	// Hosts call these from inside a session; they are not user commands.
	if len(args) == 3 && args[1] == adapter.WriteGuardCommand {
		return cmdWriteGuard(args[2], os.Stdin, stderr)
	}
	if len(args) == 3 && args[1] == adapter.MessageGuardCommand {
		return cmdMessageGuard(args[2], os.Stdin, stdout)
	}
	if len(args) == 2 && args[1] == adapter.CodeGuardCommand {
		return cmdCodeGuard(os.Stdin, stderr)
	}
	f, err := parseArgs(args[1:])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return ExitUsage
	}
	if f.printHelp || f.cmd == "help" {
		topic := f.cmd
		if topic == "help" && len(f.rest) == 1 {
			topic = f.rest[0]
		}
		if topic == "" || topic == "help" {
			return cmdHelp(stdout)
		}
		if err := cmdHelpTopic(stdout, topic); err != nil {
			fmt.Fprintln(stderr, err)
			return ExitUsage
		}
		return ExitOK
	}
	if f.jsonOut && f.verbose {
		fmt.Fprintln(stderr, "--json and --verbose cannot be used together")
		return ExitUsage
	}
	if f.verbose && f.cmd != "run" && f.cmd != "check" {
		fmt.Fprintln(stderr, "--verbose is only valid with check or run")
		return ExitUsage
	}
	if err := validateCommandFlags(f); err != nil {
		fmt.Fprintln(stderr, err)
		return ExitUsage
	}
	if f.printVersion || f.cmd == "version" {
		if f.cmd != "" && f.cmd != "version" {
			fmt.Fprintln(stderr, "usage: a2h version")
			return ExitUsage
		}
		if len(f.rest) != 0 {
			fmt.Fprintln(stderr, "usage: a2h version")
			return ExitUsage
		}
		return cmdVersion(f.jsonOut, stdout, stderr)
	}
	home, err := resolveHome(f.home)
	if err == nil {
		err = runtime.ValidateHome(home)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return ExitPrecondition
	}
	switch f.cmd {
	case "register":
		if len(f.rest) != 1 {
			fmt.Fprintln(stderr, "usage: a2h register <system-source-dir>")
			return ExitUsage
		}
		return cmdRegister(home, f.rest[0], f.jsonOut, stdout, stderr)
	case "list":
		if len(f.rest) != 0 {
			fmt.Fprintln(stderr, "usage: a2h list")
			return ExitUsage
		}
		return cmdList(home, f.jsonOut, stdout, stderr)
	case "inspect":
		if len(f.rest) != 1 {
			fmt.Fprintln(stderr, "usage: a2h inspect <system-id>/<agent-id>")
			return ExitUsage
		}
		return cmdInspect(home, f.rest[0], f.jsonOut, stdout, stderr)
	case "check":
		if len(f.rest) != 1 || f.host == "" {
			fmt.Fprintln(stderr, "usage: a2h check <system-id>/<agent-id> --host <host> [--project dir] [--require-strict-read] [--verbose]")
			return ExitUsage
		}
		return cmdCheck(home, f, stdout, stderr)
	case "run":
		if len(f.rest) < 1 || f.host == "" {
			fmt.Fprintln(stderr, "usage: a2h run "+runOptions)
			return ExitUsage
		}
		return cmdRun(home, f, stdout, stderr)
	case "remove":
		if len(f.rest) != 1 {
			fmt.Fprintln(stderr, "usage: a2h remove <system-id>")
			return ExitUsage
		}
		return cmdRemove(home, f.rest[0], f.jsonOut, stdout, stderr)
	case "clean":
		if len(f.rest) != 0 {
			fmt.Fprintln(stderr, "usage: a2h clean [--runtime] [--quarantine] [--host-state --host <id>] [--dry-run]")
			return ExitUsage
		}
		if f.hostState && f.host == "" {
			fmt.Fprintln(stderr, "clean --host-state requires --host")
			return ExitUsage
		}
		return cmdClean(home, runtime.CleanOpts{
			Runtime:    f.runtimeScope,
			Quarantine: f.quarantine,
			HostState:  f.hostState,
			Host:       f.host,
			DryRun:     f.dryRun,
		}, f.jsonOut, stdout, stderr)
	case "resolve":
		// Hidden development command; always JSON.
		if len(f.rest) != 1 {
			fmt.Fprintln(stderr, "usage: a2h resolve <system-id>/<agent-id>")
			return ExitUsage
		}
		return cmdResolve(home, f.rest[0], stdout, stderr)
	case "":
		fmt.Fprintln(stderr, "usage: a2h [--home dir] [--json] register|list|inspect|check|run|remove|clean|version ...")
		return ExitUsage
	default:
		fmt.Fprintf(stderr, "unknown command %q\n", f.cmd)
		return ExitUsage
	}
}

func cmdHelp(stdout io.Writer) int {
	fmt.Fprint(stdout, `Agent2Host — register an Agent System and run a named agent on a host.

Usage:
  a2h [--home dir] [--json] <command> ...

Commands:
  register <system-source-dir>
  list
  inspect <system-id>/<agent-id>
  check   <system-id>/<agent-id> --host <host> [--project dir] [--require-strict-read] [--verbose]
  run     `+runOptions+`
  remove  <system-id>
  clean   [--runtime] [--quarantine] [--host-state --host <id>] [--dry-run]
  version
  help

`+hostHelp+`

The host working folder is the work root declared by the Agent System,
not the folder you registered from. See the README.

`)
	return ExitOK
}

func cmdHelpTopic(stdout io.Writer, topic string) error {
	text, ok := commandHelp[topic]
	if !ok {
		return fmt.Errorf("unknown command %q", topic)
	}
	fmt.Fprint(stdout, text)
	return nil
}

var commandHelp = map[string]string{
	"register": `Usage:
  a2h register <system-source-dir>

Stores a snapshot of the Agent System folder. Edit the files, then register again.
`,
	"list": `Usage:
  a2h list

Lists registered systems. The id is from system.json, not the folder name.
`,
	"inspect": `Usage:
  a2h inspect <system-id>/<agent-id>
`,
	"check": `Usage:
  a2h check <system-id>/<agent-id> --host <host> [--project dir] [--require-strict-read] [--verbose]

` + hostHelp + `

Checks the installed host without opening a session.
Does not create a missing fixed work root.
Use --verbose for the host version, compatibility details and planned files.
`,
	"run": `Usage:
  a2h run ` + runOptions + `

` + hostHelp + `

Starts the host in the work root declared by the Agent System.
--project is only valid when work_root.mode is invocation.
Use --verbose for compatibility and session details.
--accept-warnings accepts session limits for this run. It cannot override a refusal.

Grok requires an interactive terminal and separate project trust for each run.
--trust-grok-project grants that trust for this session only (--host grok).
Trust can cover the whole Git repository, including a linked worktree's main
checkout. Git commands can run configured hooks in the session sandbox.
--accept-warnings leaves the trust question unanswered.
`,
	"remove": `Usage:
  a2h remove <system-id>
`,
	"clean": `Usage:
  a2h clean [--runtime] [--quarantine] [--host-state --host <id>] [--dry-run]
`,
	"version": `Usage:
  a2h version
`,
}

func resolveHome(flagHome string) (string, error) {
	if flagHome != "" {
		return srcpath.ResolveRoot(flagHome)
	}
	if v := os.Getenv("A2H_HOME"); v != "" {
		return srcpath.ResolveRoot(v)
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return srcpath.ResolveRoot(filepath.Join(h, ".a2h"))
}

type parsed struct {
	home, host, cmd, project                    string
	rest                                        []string
	jsonOut, verbose, acceptWarnings            bool
	trustGrokProject                            bool
	requireStrictRead                           bool
	runtimeScope, quarantine, hostState, dryRun bool
	printVersion                                bool
	printHelp                                   bool
}

func parseArgs(args []string) (parsed, error) {
	var f parsed
	var pos []string
	values := map[string]*string{"--home": &f.home, "--host": &f.host, "--project": &f.project}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, value, joined := strings.Cut(a, "=")
		if target, ok := values[name]; ok {
			if !joined && i+1 < len(args) {
				i++
				value = args[i]
			}
			// An empty value is often an unset variable in a script. Without
			// this, the command would go on with the user's own folder.
			if value == "" {
				return parsed{}, fmt.Errorf("missing %s value", name)
			}
			*target = value
			continue
		}
		switch {
		case a == "--help", a == "-h":
			f.printHelp = true
		case a == "--version":
			f.printVersion = true
		case a == "--json":
			f.jsonOut = true
		case a == "--verbose":
			f.verbose = true
		case a == "--accept-warnings":
			f.acceptWarnings = true
		case a == "--trust-grok-project":
			f.trustGrokProject = true
		case a == "--require-strict-read":
			f.requireStrictRead = true
		case a == "--runtime":
			f.runtimeScope = true
		case a == "--quarantine":
			f.quarantine = true
		case a == "--host-state":
			f.hostState = true
		case a == "--dry-run":
			f.dryRun = true
		case a == "--force", a == "--yes":
			return parsed{}, fmt.Errorf("unknown flag %s (use --accept-warnings)", a)
		case a == "--":
			pos = append(pos, args[i+1:]...)
			i = len(args)
		case strings.HasPrefix(a, "-"):
			return parsed{}, fmt.Errorf("unknown flag %s", a)
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) == 0 {
		return f, nil
	}
	f.cmd = pos[0]
	f.rest = pos[1:]
	return f, nil
}

func validateCommandFlags(f parsed) error {
	if f.trustGrokProject && (f.cmd != "run" || f.host != adapter.HostGrok) {
		return fmt.Errorf("--trust-grok-project is only valid with run --host grok")
	}
	cmd := f.cmd
	if f.printHelp && (cmd == "" || cmd == "help") {
		cmd = "help"
	}
	if f.printVersion && (cmd == "" || cmd == "version") {
		cmd = "version"
	}
	switch cmd {
	case "check":
		return unusedFlags(cmd, map[string]bool{
			"--accept-warnings": f.acceptWarnings,
			"--runtime":         f.runtimeScope,
			"--quarantine":      f.quarantine,
			"--host-state":      f.hostState,
			"--dry-run":         f.dryRun,
		})
	case "run":
		return unusedFlags(cmd, map[string]bool{
			"--runtime":    f.runtimeScope,
			"--quarantine": f.quarantine,
			"--host-state": f.hostState,
			"--dry-run":    f.dryRun,
		})
	case "clean":
		if f.host != "" && !f.hostState {
			return fmt.Errorf("--host is only valid with clean --host-state")
		}
		return unusedFlags(cmd, map[string]bool{
			"--accept-warnings":     f.acceptWarnings,
			"--require-strict-read": f.requireStrictRead,
			"--project":             f.project != "",
		})
	case "register", "list", "inspect", "remove", "resolve", "version", "help", "":
		if f.host != "" {
			return unusedFlagMessage(cmd, "--host")
		}
		return unusedFlags(cmd, map[string]bool{
			"--accept-warnings":     f.acceptWarnings,
			"--require-strict-read": f.requireStrictRead,
			"--project":             f.project != "",
			"--runtime":             f.runtimeScope,
			"--quarantine":          f.quarantine,
			"--host-state":          f.hostState,
			"--dry-run":             f.dryRun,
		})
	default:
		return nil
	}
}

func unusedFlags(cmd string, flags map[string]bool) error {
	var names []string
	for name, set := range flags {
		if set {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil
	}
	return unusedFlagMessage(cmd, names[0])
}

func unusedFlagMessage(cmd, flag string) error {
	if cmd == "" {
		return fmt.Errorf("%s is not valid here", flag)
	}
	return fmt.Errorf("%s is not valid with %s", flag, cmd)
}

func open(home string) (*space.Space, error) {
	return space.Open(home)
}

func resolveAndPrintWorkRoot(run *space.ResolvedAgentRun, home string, f parsed, stderr io.Writer) (runtime.WorkRootResolution, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return runtime.WorkRootResolution{}, err
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return runtime.WorkRootResolution{}, err
	}
	res, err := runtime.ResolveRunWorkRoot(run, f.project, cwd, userHome)
	if err != nil {
		return runtime.WorkRootResolution{}, err
	}
	if err := runtime.CheckWorkRootOutsideHome(home, res.Path); err != nil {
		return runtime.WorkRootResolution{}, err
	}
	switch {
	case res.Mode == decode.WorkRootFixed && !res.Exists:
		_, err = fmt.Fprintf(stderr, "Starting the Agent will create %q.\n", res.Path)
	case f.verbose || f.jsonOut:
		_, err = fmt.Fprintf(stderr, "Work root (%s): %s\n", res.Mode, res.Path)
	case res.Mode == decode.WorkRootFixed:
		_, err = fmt.Fprintf(stderr, "Fixed project  %q\n", res.Path)
	default:
		_, err = fmt.Fprintf(stderr, "Project  %q\n", res.Path)
	}
	return res, err
}

// withSession tells the preflight where the Host will start, whose home it uses
// and where its input comes from. check and run must look at the same things.
func withSession(pctx adapter.ProjectionContext, root runtime.WorkRootResolution) adapter.ProjectionContext {
	pctx.SessionWorkRoot = root.Path
	pctx.UserHome, _ = os.UserHomeDir()
	pctx.PipedInput = !stdinIsTTY()
	return pctx
}

func exitWorkRoot(err error) int {
	if errors.Is(err, runtime.ErrWorkRootProject) || errors.Is(err, runtime.ErrWorkRootBadRel) {
		return ExitUsage
	}
	return ExitPrecondition
}

func cmdRegister(home, dir string, jsonOut bool, stdout, stderr io.Writer) int {
	sp, err := open(home)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return ExitPrecondition
	}
	rep, err := sp.Register(dir)
	if err != nil {
		printRegisterErr(stderr, err)
		return exitSpaceOrRegistry(err)
	}
	for _, w := range rep.Warnings {
		if w.Detail != "" {
			fmt.Fprintf(stderr, "warning: %s (%s)\n", w.Detail, w.ID)
		} else {
			fmt.Fprintf(stderr, "warning: %s\n", w.ID)
		}
	}
	if jsonOut {
		warnings := rep.Warnings
		if warnings == nil {
			warnings = []rule.Warning{}
		}
		return writeJSON(stdout, stderr, map[string]any{
			"system_id":         rep.SystemID,
			"version":           rep.Version,
			"artifact_revision": rep.Revision,
			"agents":            rep.Agents,
			"warnings":          warnings,
		})
	}
	fmt.Fprintf(stdout, "registered %s %s (%d agents)\n", rep.SystemID, rep.Revision, len(rep.Agents))
	return 0
}

func cmdList(home string, jsonOut bool, stdout, stderr io.Writer) int {
	sp, err := open(home)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return ExitPrecondition
	}
	rows, err := sp.List()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return ExitPrecondition
	}
	if jsonOut {
		if rows == nil {
			rows = []space.ListedSystem{}
		}
		return writeJSON(stdout, stderr, map[string]any{"systems": rows})
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tVERSION\tAGENTS\tREVISION")
	for _, r := range rows {
		fmt.Fprintf(w, "%s\t%s\t%d\t%s\n", r.ID, r.Version, r.AgentCount, r.ActiveRevision)
	}
	_ = w.Flush()
	return 0
}

func cmdInspect(home, target string, jsonOut bool, stdout, stderr io.Writer) int {
	sys, agent, err := space.ParseTarget(target)
	if err != nil {
		printErr(stderr, err)
		return exitParseTarget(err)
	}
	sp, err := open(home)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return ExitPrecondition
	}
	ins, err := sp.Inspect(sys, agent)
	if err != nil {
		printErr(stderr, err)
		return exitSpaceOrRegistry(err)
	}
	if jsonOut {
		return writeJSON(stdout, stderr, ins)
	}
	fmt.Fprintf(stdout, "system:   %s\n", ins.SystemID)
	fmt.Fprintf(stdout, "agent:    %s\n", ins.AgentID)
	fmt.Fprintf(stdout, "version:  %s\n", ins.Version)
	fmt.Fprintf(stdout, "revision: %s\n", ins.ArtifactRevision)
	fmt.Fprintf(stdout, "source:   %s\n", ins.Source)
	fmt.Fprintf(stdout, "work root: %s", ins.WorkRoot.Mode)
	if ins.WorkRoot.PathFromHome != "" {
		fmt.Fprintf(stdout, " (%s)", ins.WorkRoot.PathFromHome)
	}
	fmt.Fprintln(stdout)
	if len(ins.Skills) > 0 {
		fmt.Fprintf(stdout, "skills:   %s\n", strings.Join(ins.Skills, ", "))
	}
	return 0
}

func cmdResolve(home, target string, stdout, stderr io.Writer) int {
	sys, agent, err := space.ParseTarget(target)
	if err != nil {
		printErr(stderr, err)
		return exitParseTarget(err)
	}
	sp, err := open(home)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return ExitPrecondition
	}
	run, err := sp.Resolve(sys, agent, "")
	if err != nil {
		printErr(stderr, err)
		return exitSpaceOrRegistry(err)
	}
	return writeJSON(stdout, stderr, run)
}

const executionContract = "agent2host/execution-contract/v1alpha1"

func cmdCheck(home string, f parsed, stdout, stderr io.Writer) int {
	target, host := f.rest[0], f.host
	sys, agent, err := space.ParseTarget(target)
	if err != nil {
		printErr(stderr, err)
		return exitParseTarget(err)
	}
	sp, err := open(home)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return ExitPrecondition
	}
	run, err := sp.Resolve(sys, agent, "")
	if err != nil {
		printErr(stderr, err)
		return exitSpaceOrRegistry(err)
	}
	policy := adapter.RunPolicy{RequireStrictRead: f.requireStrictRead}
	workRoot, err := resolveAndPrintWorkRoot(run, home, f, stderr)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitWorkRoot(err)
	}
	pctx, _, err := runtime.PrepareContext(home, "", runtime.ContextCheck)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return ExitPrecondition
	}
	pctx = withSession(pctx, workRoot)
	out, err := adapter.RunPipeline(checkHosts, host, run, pctx, Version, policy)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitProject(err)
	}
	review := reviewStartup(run, out.Report, out.Notices, out.Risks)
	if f.jsonOut {
		if code := writeJSON(stdout, stderr, out.Report); code != ExitOK {
			return code
		}
	} else {
		action := "Ready to run"
		if out.Report.Decision == "refused" {
			action = "Cannot run"
		} else if review.needsReview {
			action = "Review limits before running"
		}
		fmt.Fprintf(stdout, "%s %s in %s.\n", action, target, hostDisplayName(host))
		if f.verbose {
			printCompatibilityDetails(stdout, out.Report, run.Output != nil)
			if out.Plans != nil {
				fmt.Fprintf(stdout, "Planned files  %d (no files written)\n", len(out.Plans.Projection.Files))
			}
		}
	}
	detailed := f.jsonOut || f.verbose
	if detailed {
		printReadProtection(stderr, f.requireStrictRead, host, out.Report, pctx)
	} else {
		printRunReadNotice(stderr, f.requireStrictRead, host, out.Report, pctx)
	}
	if out.Report.Decision != "refused" {
		printUnverifiedVersionWarning(stderr, host, out.Report.Host.Version, f.verbose)
	}
	review.print(stderr)
	if note := grokTrustNote(run, out.Report); note != "" {
		fmt.Fprintln(stderr, note)
	}
	if out.Report.Decision == "refused" {
		strict := f.requireStrictRead && !adapter.StrictReadEnforced(host, pctx)
		// Detailed output already includes the strict-read explanation.
		if reason := startupRefusal(host, out.Probe, out.RefuseReason, strict && !detailed, detailed); reason != "" {
			fmt.Fprintln(stderr, reason)
		} else if !strict {
			printReportRefusalReasons(stderr, out.Report, run)
		}
		return ExitRefused
	}
	return ExitOK
}

func cmdRun(home string, f parsed, stdout, stderr io.Writer) int {
	if err := runtime.RejectNativeArgs(f.rest[1:]); err != nil {
		fmt.Fprintln(stderr, err)
		return ExitUsage
	}
	sys, agent, err := space.ParseTarget(f.rest[0])
	if err != nil {
		printErr(stderr, err)
		return exitParseTarget(err)
	}
	sp, err := open(home)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return ExitPrecondition
	}
	run, err := sp.Resolve(sys, agent, "")
	if err != nil {
		printErr(stderr, err)
		return exitSpaceOrRegistry(err)
	}
	// A proposed project may itself be under runs/. Refuse it before recovery
	// can remove any files, even if the user accepts all warnings.
	root, err := resolveAndPrintWorkRoot(run, home, f, stderr)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitWorkRoot(err)
	}
	recovered, err := runtime.RecoverLeftovers(home)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return ExitPrecondition
	}
	printSetAside(stderr, recovered.Quarantined)
	pctx, reserved, err := runtime.PrepareContext(home, root.Path, runtime.ContextRun)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return ExitPrecondition
	}
	pctx = withSession(pctx, root)
	host, jsonOut, verbose := f.host, f.jsonOut, f.verbose
	auth, report, err := AuthorizeExecute(AuthorizeOpts{
		Registry:          checkHosts,
		Host:              host,
		Run:               run,
		Pctx:              pctx,
		Agent2HostVersion: Version,
		AcceptWarnings:    f.acceptWarnings,
		TrustGrokProject:  f.trustGrokProject,
		RequireStrictRead: f.requireStrictRead,
		TTY:               stdinIsTTY(),
		Stdin:             os.Stdin,
		Stderr:            stderr,
		JSON:              jsonOut,
		Verbose:           verbose,
	})
	if err != nil {
		if jsonOut && (report.Decision == "refused" || report.SchemaVersion != "") {
			_ = writeJSON(stdout, stderr, runJSON{SchemaVersion: executionContract, Kind: "run", Report: report})
			if report.Decision == "refused" {
				if reason := refuseReasonFromError(err); reason != "" {
					fmt.Fprintf(stderr, "Reason: %s\n", reason)
				} else {
					printReportRefusalReasons(stderr, report, run)
				}
			}
		} else if jsonOut {
			// There is no report to print, so the reason is all there is.
			fmt.Fprintln(stderr, err)
		} else {
			renderRunAuthorizationFailure(stdout, stderr, report, run, err, verbose)
		}
		return exitAuthorize(err)
	}
	// The user may have paused at the approval prompt.
	if err := runtime.ValidateHome(home); err != nil {
		fmt.Fprintln(stderr, err)
		return ExitPrecondition
	}
	root, err = runtime.EnsureWorkRoot(root)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitWorkRoot(err)
	}
	prep, err := runtime.BeginRun(reserved)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return ExitPrecondition
	}
	hostOut, hostErr := stdout, stderr
	if jsonOut {
		hostOut, hostErr = stderr, stderr
	}
	var hostState adapter.HostStateBinder
	if a, selErr := checkHosts.Select(host); selErr == nil {
		hostState = a.HostState()
	}
	out, err := runtime.Execute(prep, auth, report, runtime.ExecOpts{
		WorkRoot:  root,
		Stdin:     os.Stdin,
		Stdout:    hostOut,
		Stderr:    hostErr,
		HostState: hostState,
		OnHostStarting: func() {
			if !jsonOut {
				fmt.Fprintf(stdout, "Starting %s in %s…\n", agent, hostDisplayName(host))
			}
		},
		OnHostStateBindFailure: func() {
			if !jsonOut {
				fmt.Fprintln(stderr, "Saved Host sign-in state could not be loaded. You may need to sign in again.")
			}
		},
		OnHostStateSaveFailure: func() {
			// renderRunOutcome reports this once, after the Host exits.
		},
	})
	if jsonOut {
		if code := writeJSON(stdout, stderr, runJSON{
			SchemaVersion: executionContract,
			Kind:          "run",
			Report:        report,
			Outcome:       &out,
		}); code != ExitOK {
			return code
		}
	} else {
		renderRunOutcome(stdout, stderr, report, out, err, verbose)
	}
	return exitExecute(out, err)
}

type runJSON struct {
	SchemaVersion string               `json:"schema_version"`
	Kind          string               `json:"kind"`
	Report        compatibility.Report `json:"report"`
	Outcome       *runtime.Outcome     `json:"outcome,omitempty"`
}

func cmdRemove(home, systemID string, jsonOut bool, stdout, stderr io.Writer) int {
	sp, err := open(home)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return ExitPrecondition
	}
	if err := sp.Remove(systemID); err != nil {
		fmt.Fprintln(stderr, err)
		return exitSpaceOrRegistry(err)
	}
	if err := runtime.InvalidateSystem(home, systemID); err != nil {
		fmt.Fprintf(stderr, "removed %s, but leftover run files could not be cleaned. Use a2h clean.\n", systemID)
		return ExitPrecondition
	}
	if jsonOut {
		return writeJSON(stdout, stderr, map[string]any{"removed": systemID})
	}
	fmt.Fprintf(stdout, "removed %s\n", systemID)
	return ExitOK
}

func cmdClean(home string, opts runtime.CleanOpts, jsonOut bool, stdout, stderr io.Writer) int {
	res, err := runtime.Clean(home, opts)
	if err != nil {
		fmt.Fprintln(stderr, err)
		if errors.Is(err, runtime.ErrHostStateNeedsHost) ||
			errors.Is(err, runtime.ErrUnknownHost) ||
			errors.Is(err, runtime.ErrPathEscape) {
			return ExitUsage
		}
		return ExitPrecondition
	}
	printSetAside(stderr, res.Quarantined)
	if opts.HostState && !opts.DryRun && len(res.Paths) > 0 {
		fmt.Fprintln(stderr, "Deleted Agent2Host's saved Host state copy only. This does not sign you out of the Host product.")
	}
	if jsonOut {
		return writeJSON(stdout, stderr, map[string]any{"dry_run": opts.DryRun, "paths": res.Paths})
	}
	if opts.DryRun {
		if len(res.Paths) == 0 {
			fmt.Fprintln(stdout, "nothing to delete")
			return ExitOK
		}
		fmt.Fprintln(stdout, "would delete:")
		for _, p := range res.Paths {
			fmt.Fprintln(stdout, p)
		}
		return ExitOK
	}
	fmt.Fprintf(stdout, "deleted %d items\n", len(res.Paths))
	return ExitOK
}

func printSetAside(stderr io.Writer, runs []string) {
	for _, id := range runs {
		fmt.Fprintf(stderr, "A previous run could not be cleaned safely and was set aside (%s). Use a2h clean --quarantine to delete it.\n", id)
	}
}

var stdinIsTTY = func() bool { return isTerminal(os.Stdin) }

// isTerminal asks for the window size, which only a terminal has. /dev/null is
// a character device too, but not a terminal.
func isTerminal(f *os.File) bool {
	_, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	return err == nil
}

func printErr(stderr io.Writer, err error) {
	if err == nil || stderr == nil {
		return
	}
	fmt.Fprintln(stderr, err)
	var se *space.Error
	if !errors.As(err, &se) {
		return
	}
	switch se.Kind {
	case space.KindBadTarget:
		fmt.Fprintln(stderr, "The name must be system-id/agent-id. Run a2h list to see registered agents.")
	case space.KindUnknownAgent:
		fmt.Fprintln(stderr, "That agent is not in the registered system. Run a2h list to see available agents.")
	}
}

func printRegisterErr(stderr io.Writer, err error) {
	printErr(stderr, err)
	if err == nil || stderr == nil {
		return
	}
	msg := err.Error()
	if strings.Contains(msg, "jsonschema") || strings.Contains(msg, "missing property") {
		fmt.Fprintln(stderr, "New systems need schema_version agent2host/v1alpha2 and a work_root. See docs/guides/write-your-first-system.md")
	}
}

func writeJSON(stdout, stderr io.Writer, v any) int {
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintln(stderr, err)
		return ExitInternal
	}
	return ExitOK
}
