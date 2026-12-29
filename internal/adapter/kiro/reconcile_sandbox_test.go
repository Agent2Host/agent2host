package kiro

import (
	"errors"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

func TestKiroV3ReconcileChecksSandboxContent(t *testing.T) {
	mode, required := "read_only", false
	run := &space.ResolvedAgentRun{
		AgentID: "reader", SOP: "sops/a.sop.md", Content: map[string][]byte{"sops/a.sop.md": []byte("# sop\n")},
		Sandbox: &decode.Sandbox{Mode: &mode, Required: &required},
	}
	probe := adapter.ProbeResult{HostID: adapter.HostKiro, Found: true, Executable: "/opt/kiro-cli"}
	probe.Capabilities.Dialect = adapter.DialectKiroAgentJSONV3
	a := New(nil, nil)
	assess, intent, err := a.Assess(run, probe)
	if err != nil {
		t.Fatal(err)
	}
	if assess.Security.Sandbox.Enforcement != "unknown" {
		t.Fatalf("Kiro 3.x has not been verified, got %+v", assess.Security.Sandbox)
	}
	report := compatibility.Report{Decision: "allowed_with_warnings"}
	np, lp, err := a.Project(run, probe, report, adapter.ProjectionContext{})
	if err != nil {
		t.Fatal(err)
	}
	check := func(edit func([]adapter.ProjectionFile) []adapter.ProjectionFile) error {
		bad := np
		bad.Files = edit(append([]adapter.ProjectionFile{}, np.Files...))
		return ReconcilePlans(run, intent, report, bad, lp, adapter.ProjectionContext{})
	}
	if err := check(func(f []adapter.ProjectionFile) []adapter.ProjectionFile { return f }); err != nil {
		t.Fatalf("the generated plan must pass again: %v", err)
	}
	set := func(body string) func([]adapter.ProjectionFile) []adapter.ProjectionFile {
		return func(files []adapter.ProjectionFile) []adapter.ProjectionFile {
			for i := range files {
				if files[i].RelPath == SandboxRel {
					files[i].Content = []byte(body)
				}
			}
			return files
		}
	}
	raw, ok := adapter.ProjectionContent(np, SandboxRel)
	if !ok {
		t.Fatal("missing sandbox file")
	}
	for name, edit := range map[string]func([]adapter.ProjectionFile) []adapter.ProjectionFile{
		"missing": func(files []adapter.ProjectionFile) (kept []adapter.ProjectionFile) {
			for _, f := range files {
				if f.RelPath != SandboxRel {
					kept = append(kept, f)
				}
			}
			return kept
		},
		"empty":        set("{}"),
		"disabled":     set(strings.Replace(string(raw), "true", "false", 1)),
		"wrong policy": set(strings.Replace(string(raw), `"block"`, `"allow"`, 1)),
		"broken":       set("{"),
	} {
		if err := check(edit); !errors.Is(err, adapter.ErrSemanticMismatch) {
			t.Errorf("%s: want mismatch, got %v", name, err)
		}
	}
}
