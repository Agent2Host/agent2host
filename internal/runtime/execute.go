package runtime

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/codex"
	"github.com/agent2host/agent2host/internal/compatibility"
)

var (
	wipeSecretsAfterRun     = wipeSecrets
	deleteWorkspaceAfterRun = deleteRunWorkspace
	quarantineAfterRun      = quarantineRun
)

// Outcome is this invocation’s result.
type Outcome struct {
	Class               string   `json:"class"`
	ExitCode            int      `json:"exit_code"`
	Stage               string   `json:"stage,omitempty"`
	RunID               string   `json:"run_id"`
	Omitted             []string `json:"omitted_secrets,omitempty"`
	Interrupted         bool     `json:"interrupted,omitempty"`
	HostStateSaveFailed bool     `json:"-"`
}

const (
	ClassHostProcess = "host_process"
	ClassPreLaunch   = "pre_launch_rejection"
	ClassInfra       = "runtime_infrastructure_failure"
)

// ExecOpts is Execute I/O and secret lookup. Tests inject getenv.
type ExecOpts struct {
	WorkRoot               WorkRootResolution
	Stdin                  io.Reader
	Stdout                 io.Writer
	Stderr                 io.Writer
	Getenv                 func(string) string
	HostState              adapter.HostStateBinder
	OnHostStarting         func()
	OnHostStateBindFailure func()
	OnHostStateSaveFailure func()
}

// execution is one Execute call. run does the work and only returns errors;
// finish is the single place that cleans up and writes the record.
type execution struct {
	p        Prepared
	report   compatibility.Report
	opts     ExecOpts
	plan     adapter.NativeProjectionPlan
	secrets  map[string]string
	hostAuth bool // Host login state was bound and may need saving
	overlaid bool // files may hold secret values
	stop     chan os.Signal
}

// Execute materializes run-locally, resolves secrets, launches, records.
// Agent2Host does not reuse a projection cache for execution.
func Execute(p Prepared, auth *Authorization, report compatibility.Report, opts ExecOpts) (Outcome, error) {
	x := &execution{p: p, report: report, opts: opts, stop: make(chan os.Signal, 1)}
	// Files can hold secret values from here on. Neither a signal nor output to
	// a closed pipe may end Agent2Host before finish has removed them.
	signal.Notify(x.stop, adapter.StopSignals()...)
	defer signal.Stop(x.stop)
	closedPipe := make(chan os.Signal, 1)
	signal.Notify(closedPipe, syscall.SIGPIPE)
	defer signal.Stop(closedPipe)
	out := Outcome{RunID: p.RunID}
	err := x.run(auth, &out)
	return x.finish(out, err)
}

func (o *Outcome) fail(class, stage string, err error) error {
	o.Class, o.Stage = class, stage
	return err
}

func (x *execution) run(auth *Authorization, out *Outcome) error {
	if auth == nil {
		return out.fail(ClassPreLaunch, "authorize", ErrUnauthorized)
	}
	if err := auth.ValidFor(x.report, auth.Plans); err != nil {
		return out.fail(ClassPreLaunch, "authorize", err)
	}
	plans, opts := auth.Plans, x.opts
	x.plan = plans.Projection
	p, err := attachAuthProfile(x.p, opts.HostState)
	if err != nil {
		return out.fail(ClassInfra, "auth_profile", err)
	}
	p.HostID = plans.Projection.HostID
	if p.HostID == "" {
		p.HostID = x.report.Host.ID
	}
	p.UserHome = lookupEnv(opts.Getenv, "HOME")
	if p.AgentID == "" {
		p.AgentID = x.report.Subject.AgentID
	}
	if len(p.SkillIDs) == 0 {
		p.SkillIDs = projectedSkillIDs(plans.Projection)
	}
	x.p = p
	if err := prepareNativeSession(p); err != nil {
		return out.fail(ClassInfra, "native_home", err)
	}
	if err := materialize(p, plans.Projection); err != nil {
		return out.fail(ClassInfra, "materialize", err)
	}
	if p.HostID == adapter.HostGrok {
		if err := adapter.CheckGrokSecretNames(plans.Launch.Secrets); err != nil {
			return out.fail(ClassPreLaunch, "secrets", err)
		}
	}
	sec, err := resolveSecrets(plans.Launch.Secrets, opts.Getenv)
	if err != nil {
		return out.fail(ClassPreLaunch, "secrets", err)
	}
	out.Omitted = sec.omitted
	if err := renderSessionFiles(p, plans.Projection, sec.omitted); err != nil {
		return out.fail(ClassPreLaunch, "delivery", err)
	}
	if err := persistSecretBaselines(p, plans.Projection); err != nil {
		return out.fail(ClassInfra, "secrets", err)
	}
	x.secrets, x.overlaid = sec.values, true
	if err := overlaySecrets(p, plans.Projection, sec.values, sec.omitted); err != nil {
		return out.fail(ClassInfra, "secrets", err)
	}
	if err := adapter.VerifyLaunchPlan(plans.Launch); err != nil {
		return out.fail(ClassPreLaunch, "launch_reconcile", err)
	}
	x.hostAuth = true
	bind, err := bindHostAuth(p, opts.HostState)
	if err != nil {
		if opts.OnHostStateBindFailure != nil {
			opts.OnHostStateBindFailure()
		} else {
			hostAuthNote(opts.Stderr, "bind", err)
		}
	}
	stopPersist := watchHostAuth(p, opts.HostState)
	defer stopPersist()
	launchArgs := append(append([]string{}, plans.Launch.Args...), bind.Args...)
	if p.HostID == adapter.HostCodex {
		if launchArgs, err = codex.DropOmittedMCPEnvVars(launchArgs, sec.omitted); err != nil {
			return out.fail(ClassPreLaunch, "codex_mcp_env", err)
		}
		if err := codex.ValidateMCPArgs(launchArgs); err != nil {
			return out.fail(ClassPreLaunch, "codex_mcp_env", err)
		}
		if p.UserHome == "" && strings.Contains(plans.Launch.Env["CODEX_HOME"], adapter.UserHomeToken) {
			return out.fail(ClassPreLaunch, "codex_home", errors.New("Codex launch requires HOME to locate the user's Codex home"))
		}
	}
	cmd := exec.Command(plans.Launch.Executable, expandPlanArgs(p, plans.Launch, launchArgs)...)
	hostStartHooks.Store(cmd, func(pid int) {
		_ = writeHostPID(p.Root, pid)
	})
	defer hostStartHooks.Delete(cmd)
	cmd.Dir = launchCWD(p, plans.Launch.WorkingDirClass)
	// Minimal parent env + Host-specific native auth + Plan env + Host-state
	// bind env + authorized Agent secrets. Do not inherit the full parent
	// process environment.
	launchEnv := overlayEnv(baseLaunchEnv(p.HostID, opts.Getenv), expandLaunchEnv(p, mergeLaunchEnv(plans.Launch.Env, bind.Env)))
	if cmd.Env, err = overlaySecretEnv(launchEnv, sec.env); err != nil {
		return out.fail(ClassPreLaunch, "secrets", err)
	}
	cmd.Stdin = opts.Stdin
	cmd.Stdout = opts.Stdout
	cmd.Stderr = opts.Stderr
	// Materialization and credential setup can take time after approval.
	if opts.WorkRoot.home != "" {
		fresh, err := recheckFixed(opts.WorkRoot)
		if err == nil && (!fresh.Exists || fresh.Path != p.WorkingDir) {
			err = ErrWorkRootChanged
		}
		if err != nil {
			return out.fail(ClassPreLaunch, "work_root", err)
		}
	}
	if err := CheckWorkRootOutsideHome(p.Home, p.WorkingDir); err != nil {
		return out.fail(ClassPreLaunch, "work_root", err)
	}
	if p.HostID == adapter.HostGrok {
		// Git resolves conditional includes in the approved project. Repeat
		// the normal session checks afterwards in case the path changed.
		if err := adapter.VerifyGrokTrust(plans.Launch, p.WorkingDir); err != nil {
			return out.fail(ClassPreLaunch, "session_conflict", err)
		}
		if err := prepareGrokGitConfig(p, lookupEnv(opts.Getenv, "XDG_CONFIG_HOME"), plans.Launch.ReadOnly); err != nil {
			return out.fail(ClassInfra, "native_home", err)
		}
	}
	if err := recheckSession(p, plans, cmd, x.report.Host.Version); err != nil {
		return out.fail(ClassPreLaunch, "session_conflict", err)
	}
	if err := verifyExpandedDelivery(p, plans.Projection, cmd.Args[1:], sec.omitted); err != nil {
		return out.fail(ClassPreLaunch, "delivery", err)
	}
	select {
	case <-x.stop:
		return out.fail(ClassPreLaunch, "interrupted", errors.New("interrupted before the Host started"))
	default:
	}
	// Only now is it certain that the Host starts.
	if opts.OnHostStarting != nil {
		opts.OnHostStarting()
	}
	process, runErr := runHostProcessFn(cmd, plans.Launch)
	out.Interrupted = process.Interrupted
	if cmd.ProcessState != nil {
		out.ExitCode = cmd.ProcessState.ExitCode()
	}
	var exitErr *exec.ExitError
	if runErr != nil && !errors.As(runErr, &exitErr) {
		return out.fail(ClassInfra, "launch", runErr)
	}
	return out.fail(ClassHostProcess, "host", nil)
}

// recheckSession repeats the preflight on the final command. Codex is also
// asked which tool servers it would load, with the arguments, environment and
// folder it is about to get.
func recheckSession(p Prepared, plans adapter.Plans, cmd *exec.Cmd, hostVersion string) error {
	in := adapter.PreflightInput{
		HostID: p.HostID, HostVersion: hostVersion, Executable: cmd.Path, WorkRoot: p.WorkingDir, UserHome: p.UserHome,
		AgentID: p.AgentID, SkillIDs: p.SkillIDs, AskEveryCommand: plans.Launch.AskEveryCommand,
		Subagents: adapter.AntigravityOffersSubagents(plans.Projection),
	}
	if p.HostID == adapter.HostGrok {
		in.ReadOnly = plans.Launch.ReadOnly
		if err := adapter.VerifyGrokTrust(plans.Launch, p.WorkingDir); err != nil {
			return err
		}
	}
	err := adapter.CheckSession(in)
	if err == nil {
		err = adapter.CheckSwitches(in, plans.Launch)
	}
	if err != nil || p.HostID != adapter.HostCodex || !adapter.CodexSessionArgs(cmd.Args) {
		return err
	}
	if err := adapter.VerifyCodexSessionServers(cmd.Path, cmd.Args[1:], cmd.Env, cmd.Dir); err != nil {
		return err
	}
	// The external tool listing can take several seconds. Do not carry a
	// stale approval decision across it, even with --accept-warnings.
	return adapter.CheckSwitches(in, plans.Launch)
}

// finish saves Host login state, removes secrets, removes the run directory,
// and writes the record once with the final result. A directory that cannot be
// cleaned is moved to quarantine, never dropped silently.
func (x *execution) finish(out Outcome, err error) (Outcome, error) {
	if x.hostAuth {
		if perr := finalizeHostAuth(x.p, x.opts.HostState); perr != nil {
			out.HostStateSaveFailed = true
			if x.opts.OnHostStateSaveFailure != nil {
				x.opts.OnHostStateSaveFailure()
			} else {
				hostAuthNote(x.opts.Stderr, "save", perr)
			}
		}
	}
	if stage, cerr := x.cleanup(); cerr != nil {
		clearLiveLock(x.p)
		if qerr := quarantineAfterRun(x.p); qerr != nil {
			cerr = fmt.Errorf("%w (quarantine: %v)", cerr, qerr)
		}
		err = out.fail(ClassInfra, stage, withCause(err, cerr))
	}
	if rerr := writeRecord(x.p, x.report, out, err); rerr != nil && err == nil {
		err = out.fail(ClassInfra, "record", rerr)
	}
	return out, err
}

func (x *execution) cleanup() (stage string, err error) {
	if err := checkRunDirectory(x.p); err != nil {
		return "cleanup", fmt.Errorf("%w: %v", ErrWorkspaceCleanup, err)
	}
	if x.overlaid {
		if err := wipeSecretsAfterRun(x.p, x.plan, x.secrets); err != nil {
			return "wipe_secrets", fmt.Errorf("%w: %v", ErrSecretWipe, err)
		}
		// The baselines only serve recovery of a run that was not wiped.
		if err := os.RemoveAll(secretBaselineDir(x.p.Root)); err != nil {
			return "cleanup", fmt.Errorf("%w: %v", ErrWorkspaceCleanup, err)
		}
	}
	// The live lock goes away with the directory.
	if err := deleteWorkspaceAfterRun(x.p); err != nil {
		return "cleanup", fmt.Errorf("%w: %v", ErrWorkspaceCleanup, err)
	}
	return "", nil
}

// withCause keeps the earlier failure visible next to a cleanup failure.
func withCause(cause, err error) error {
	if cause == nil {
		return err
	}
	return fmt.Errorf("%w (after: %w)", err, cause)
}

// EarlierFailure returns the failure that came before a cleanup failure.
func EarlierFailure(err error) error {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		if errs := joined.Unwrap(); len(errs) == 2 {
			return errs[1]
		}
	}
	return nil
}

func lookupEnv(getenv func(string) string, key string) string {
	if getenv == nil {
		return os.Getenv(key)
	}
	return getenv(key)
}

// RejectNativeArgs is the V0 fail-closed allowlist (empty).
func RejectNativeArgs(args []string) error {
	if len(args) == 0 {
		return nil
	}
	return ErrNativeArgs
}
