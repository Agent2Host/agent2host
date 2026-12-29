package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
)

var (
	// ErrExecuteRefused is decision: refused. --accept-warnings is ignored.
	ErrExecuteRefused = errors.New("compatibility refused")
	// ErrWarningsNotAccepted is a declined or missing Execute-bound confirmation.
	ErrWarningsNotAccepted = errors.New("warnings not accepted")
	errGrokTrustDeclined   = errors.New("Grok project trust declined")
	// ErrAcceptanceMismatch is a prior acceptance that does not match this Report.
	ErrAcceptanceMismatch = errors.New("warning acceptance does not match this report")
)

// WarningAcceptance binds the CLI warning policy to a single report.
// It is not ExecutionAuthorization.
type WarningAcceptance struct {
	Binding    compatibility.Binding
	Decision   string
	WarningSet string
	risks      adapter.SessionRisks
}

// Matches is true when acceptance is for this Report binding and warning set.
func (a WarningAcceptance) Matches(r compatibility.Report) bool {
	return a.Decision == r.Decision &&
		a.WarningSet == compatibility.WarningSet(r) &&
		a.Binding == compatibility.BindingOf(r) &&
		a.Binding.Fingerprint != ""
}

// ConfirmWarnings records acceptance for an Execute-bound path.
// The caller shows the session-specific limits first. check never calls this.
func ConfirmWarnings(r compatibility.Report, acceptFlag, tty bool, stdin io.Reader, stderr io.Writer) (WarningAcceptance, error) {
	return confirmSession(r, adapter.SessionRisks{}, acceptFlag, tty, stdin, stderr)
}

func confirmSession(r compatibility.Report, risks adapter.SessionRisks, acceptFlag, tty bool, stdin io.Reader, stderr io.Writer) (WarningAcceptance, error) {
	switch r.Decision {
	case "refused":
		return WarningAcceptance{}, ErrExecuteRefused
	case "allowed":
		if !risks.RequiresConfirmation() {
			return acceptanceOf(r, risks), nil
		}
	case "allowed_with_warnings":
	default:
		return WarningAcceptance{}, fmt.Errorf("unknown decision %q", r.Decision)
	}
	if !acceptFlag {
		if !tty {
			if stderr != nil {
				fmt.Fprintln(stderr, "Not started. To accept these limits in a script, pass --accept-warnings.")
			}
			return WarningAcceptance{}, ErrWarningsNotAccepted
		}
		if stderr == nil {
			return WarningAcceptance{}, ErrWarningsNotAccepted
		}
		if _, err := fmt.Fprint(stderr, "Continue with these limits? [y/N] "); err != nil {
			return WarningAcceptance{}, err
		}
		if err := readConfirmation(stdin, ErrWarningsNotAccepted); err != nil {
			return WarningAcceptance{}, err
		}
	}
	return acceptanceOf(r, risks), nil
}

func acceptanceOf(r compatibility.Report, risks adapter.SessionRisks) WarningAcceptance {
	return WarningAcceptance{
		risks:      risks,
		Binding:    compatibility.BindingOf(r),
		Decision:   r.Decision,
		WarningSet: compatibility.WarningSet(r),
	}
}

func readConfirmation(stdin io.Reader, declined error) error {
	if stdin == nil {
		return declined
	}
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return nil
	default:
		return declined
	}
}
