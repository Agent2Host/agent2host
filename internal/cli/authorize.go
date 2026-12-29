package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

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
	JSON              bool
	Verbose           bool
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
	if ev.Report.Decision == "refused" {
		strict := opts.RequireStrictRead && !adapter.StrictReadEnforced(opts.Host, opts.Pctx)
		if reason := startupRefusal(opts.Host, ev.Probe, ev.RefuseReason, strict, opts.Verbose || opts.JSON); reason != "" {
			return nil, ev.Report, fmt.Errorf("%w: %s", ErrExecuteRefused, reason)
		}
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
	review := reviewStartup(opts.Run, ev.Report, ev.Notices, ev.Risks)
	var messages strings.Builder
	if opts.Verbose {
		printCompatibilityDetails(&messages, ev.Report, opts.Run.Output != nil)
	} else if review.routine && (opts.JSON || !opts.TTY) && !opts.AcceptWarnings {
		printRoutineDetails(&messages, ev.Report)
	}
	if ev.Report.Decision != "refused" {
		if !opts.JSON {
			printRunReadNotice(&messages, opts.RequireStrictRead, opts.Host, ev.Report, opts.Pctx)
		}
		printUnverifiedVersionWarning(&messages, opts.Host, ev.Report.Host.Version, opts.Verbose)
		printStartQuestionNotice(&messages, opts.Host, opts.TTY, ev.Report)
	}
	review.print(&messages)
	if opts.Stderr != nil {
		if _, err := io.WriteString(opts.Stderr, messages.String()); err != nil {
			return nil, ev.Report, err
		}
	}
	// In the human terminal, the user's run command is enough for routine
	// differences. Bind the original decision and full warning set, just as
	// for a prompt. Scripts, JSON and Grok project trust have separate rules.
	var acc WarningAcceptance
	if !opts.JSON && opts.TTY && opts.Stderr != nil && review.routine {
		acc = acceptanceOf(ev.Report, ev.Risks)
	} else {
		acc, err = confirmSession(ev.Report, ev.Risks, opts.AcceptWarnings, opts.TTY, opts.Stdin, opts.Stderr)
		if err != nil {
			return nil, ev.Report, err
		}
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
		if err := confirmGrokTrust(opts, &plans, grokTrustNote(opts.Run, ev.Report)); err != nil {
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

func confirmGrokTrust(opts AuthorizeOpts, plans *adapter.Plans, note string) error {
	project := opts.Pctx.SessionWorkRoot
	root := adapter.GrokTrustRoot(project)
	if opts.Stderr == nil || root == "" {
		return fmt.Errorf("%w: cannot show the Grok project trust scope", ErrExecuteRefused)
	}
	// The CLI already displayed the working folder. Show both paths when
	// the scope extends beyond it, including linked worktrees.
	var scope strings.Builder
	if root != project {
		fmt.Fprintf(&scope, "Grok will open %q. Trust covers %q, including the main checkout.\n", project, root)
	} else {
		fmt.Fprintf(&scope, "Grok trust covers %q for this session.\n", root)
	}
	if note != "" {
		fmt.Fprintln(&scope, note)
	}
	scope.WriteString("Trust enables project instructions and Skills. Git may run configured Git hooks in the sandbox.\n")
	if _, err := io.WriteString(opts.Stderr, scope.String()); err != nil {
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
	if !acc.Matches(r) || acc.risks != plans.Launch.Risks {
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
		AcceptedWarnings: r.Decision == "allowed_with_warnings" || acc.risks.RequiresConfirmation(),
		Executable:       plans.Launch.Executable,
	}, nil
}
