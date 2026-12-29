package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/runtime"
	"github.com/agent2host/agent2host/internal/space"
)

// AuthorizeOpts is the Execute-bound path through warning policy and Project.
type AuthorizeOpts struct {
	Registry          *adapter.Registry
	Host              string
	Run               *space.ResolvedAgentRun
	Pctx              adapter.ProjectionContext
	Agent2HostVersion string
	AcceptWarnings    bool
	TrustGrokProject  bool
	RequireStrictRead bool
	TTY               bool
	Stdin             io.Reader
	Stderr            io.Writer
	ShowStartNotice   bool
}

// AuthorizeExecute evaluates, applies warning policy, then Projects and mints.
// Grok trust requires a separate decision after the plans have been checked.
// check must not call this.
func AuthorizeExecute(opts AuthorizeOpts) (*runtime.Authorization, compatibility.Report, error) {
	ev, err := adapter.EvaluatePipeline(opts.Registry, opts.Host, opts.Run, opts.Pctx, opts.Agent2HostVersion, adapter.RunPolicy{
		RequireStrictRead: opts.RequireStrictRead,
		ForExecute:        true,
	})
	if err != nil {
		return nil, compatibility.Report{}, err
	}
	if ev.Report.Decision == "refused" && ev.RefuseReason != "" {
		return nil, ev.Report, fmt.Errorf("%w: %s", ErrExecuteRefused, ev.RefuseReason)
	}
	if opts.Host == adapter.HostGrok && ev.Report.Decision != "refused" {
		if !opts.TTY {
			ev.Report.Decision = "refused"
			return nil, ev.Report, fmt.Errorf("%w: Grok requires an interactive terminal even with --trust-grok-project", ErrExecuteRefused)
		}
		// Both prompts must see the same input, including any buffered lines.
		if opts.Stdin != nil {
			opts.Stdin = bufio.NewReader(opts.Stdin)
		}
	}
	if opts.ShowStartNotice && ev.Report.Decision != "refused" {
		printRunReadNotice(opts.Stderr, opts.RequireStrictRead, opts.Host, ev.Report, opts.Pctx)
		printSharedCredentialNotice(opts.Stderr, ev.Report)
		printUnverifiedVersionWarning(opts.Stderr, opts.Host, ev.Report.Host.Version)
	}
	// Shown with --json too: these are limits the user accepts by starting.
	printHostLimitNotices(opts.Stderr, opts.Host, opts.Run, ev.Report)
	printStartQuestionNotice(opts.Stderr, opts.Host, opts.TTY, ev.Report)
	printSessionNotices(opts.Stderr, ev.Notices)
	acc, err := ConfirmWarnings(ev.Report, opts.AcceptWarnings, opts.TTY, opts.Stdin, opts.Stderr)
	if err != nil {
		return nil, ev.Report, err
	}
	plans, err := ev.Project(opts.Run, opts.Pctx)
	if err != nil {
		if errors.Is(err, adapter.ErrDeliveryIncomplete) {
			ev.Report.Decision = "refused"
			return nil, ev.Report, fmt.Errorf("%w: %s", ErrExecuteRefused, adapter.SafeRefuseReason(err))
		}
		return nil, ev.Report, err
	}
	if err := ev.CheckPlans(plans, opts.Pctx); err != nil {
		ev.Report.Decision = "refused"
		return nil, ev.Report, fmt.Errorf("%w: %s", ErrExecuteRefused, adapter.SafeRefuseReason(err))
	}
	if opts.Host == adapter.HostGrok {
		if err := confirmGrokTrust(opts, &plans); err != nil {
			if errors.Is(err, ErrExecuteRefused) {
				ev.Report.Decision = "refused"
			}
			return nil, ev.Report, err
		}
	}
	auth, err := MintAuthorization(ev.Report, plans, acc, opts.Host)
	if err != nil {
		return nil, ev.Report, err
	}
	return auth, ev.Report, nil
}

func confirmGrokTrust(opts AuthorizeOpts, plans *adapter.Plans) error {
	project := opts.Pctx.SessionWorkRoot
	root := adapter.GrokTrustRoot(project)
	if opts.Stderr == nil || root == "" {
		return fmt.Errorf("%w: cannot show the Grok project trust scope", ErrExecuteRefused)
	}
	if _, err := fmt.Fprintf(opts.Stderr, "Grok will open %q.\n"+
		"Trust applies to %q for this session only.\n"+
		"It can cover the whole Git repository, including a linked worktree's main checkout, and activate project instructions and Skills.\n"+
		"Git commands can run configured Git hooks in the session sandbox.\n", project, root); err != nil {
		return err
	}
	if !opts.TrustGrokProject {
		if _, err := fmt.Fprint(opts.Stderr, "Trust this project in Grok for this session? [y/N] "); err != nil {
			return err
		}
		if err := readConfirmation(opts.Stdin, errGrokTrustDeclined); err != nil {
			return err
		}
	}
	if err := adapter.TrustGrokProject(plans, project); err != nil {
		return fmt.Errorf("%w: %s", ErrExecuteRefused, adapter.SafeRefuseReason(err))
	}
	if plans.Launch.GrokTrustRoot != root || plans.Launch.GrokProject != project {
		return fmt.Errorf("%w: Grok project trust scope changed. Review the project and try again", ErrExecuteRefused)
	}
	return nil
}

// MintAuthorization binds this Report and these exact Plans. Runtime does
// not mint. A mismatched acceptance must not authorize Execute.
func MintAuthorization(r compatibility.Report, plans adapter.Plans, acc WarningAcceptance, hostID string) (*runtime.Authorization, error) {
	if r.Decision == "refused" {
		return nil, ErrExecuteRefused
	}
	if !acc.Matches(r) {
		return nil, ErrAcceptanceMismatch
	}
	digest, err := adapter.DigestPlans(plans)
	if err != nil {
		return nil, err
	}
	return &runtime.Authorization{
		Binding:          compatibility.BindingOf(r),
		Decision:         r.Decision,
		WarningSet:       compatibility.WarningSet(r),
		HostID:           hostID,
		Plans:            plans,
		PlansDigest:      digest,
		AcceptedWarnings: r.Decision == "allowed_with_warnings",
		Executable:       plans.Launch.Executable,
	}, nil
}
