package grok

import (
	"bytes"
	"fmt"
	"maps"
	"slices"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

// ReconcilePlans rejects changes to the session policy and launch after
// assessment, including extra arguments, hooks and undeclared MCP tools.
// Evaluation.Project checks all portable dispositions and payloads separately.
func ReconcilePlans(run *space.ResolvedAgentRun, intent adapter.ControlIntent, report compatibility.Report, np adapter.NativeProjectionPlan, lp adapter.LaunchPlan, pctx adapter.ProjectionContext) error {
	if run == nil || np.HostID != adapter.HostGrok || !intent.Has(adapter.ControlSandbox) || !intent.Has(adapter.ControlPermissions) || !intent.Has(adapter.ControlApprovals) {
		return fmt.Errorf("%w: missing Grok session controls", adapter.ErrSemanticMismatch)
	}
	want := launch(run, adapter.ProbeResult{Executable: lp.Executable}, report)
	if lp.ReadOnly != want.ReadOnly || lp.AgentSelect != want.AgentSelect || lp.WorkingDirClass != want.WorkingDirClass || !slices.Equal(lp.Args, want.Args) || !maps.Equal(lp.Env, want.Env) || !slices.Equal(lp.Secrets, want.Secrets) {
		return fmt.Errorf("%w: Grok launch differs from the session policy", adapter.ErrSemanticMismatch)
	}
	if err := adapter.CheckGrokSecretNames(lp.Secrets); err != nil {
		return err
	}
	config, err := controlFiles(run, report, pctx.TurnedOff)
	if err != nil {
		return err
	}
	expected := map[string]adapter.ProjectionFile{}
	for _, f := range config {
		expected[f.RelPath] = f
	}
	for _, f := range sessionFiles(run, report) {
		if f.RelPath == InstructionsRel {
			expected[f.RelPath] = f
		}
	}
	for _, f := range np.Files {
		switch f.RelPath {
		case InstructionsRel, ConfigRel, RequirementsRel, HooksRel:
			original, ok := expected[f.RelPath]
			if !ok || f.Class != adapter.DestProjection ||
				!bytes.Equal(original.Content, f.Content) || !slices.Equal(original.Verbatim, f.Verbatim) {
				return fmt.Errorf("%w: unexpected Grok session file or content at %s", adapter.ErrSemanticMismatch, f.RelPath)
			}
			delete(expected, f.RelPath)
		}
	}
	if len(expected) != 0 {
		return fmt.Errorf("%w: missing Grok session file", adapter.ErrSemanticMismatch)
	}
	return nil
}
