package adapter_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/committed"
	"github.com/agent2host/agent2host/internal/space"
)

func TestSelfContainedAcceptFixtureProjectsSkillCollateral(t *testing.T) {
	src := writeAcceptFixture(t)
	sp, err := space.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Register(src); err != nil {
		t.Fatal(err)
	}
	run, err := sp.Resolve("accept-fixture", "reader", "")
	if err != nil {
		t.Fatal(err)
	}
	reg := committed.New(foundLook(), stubVersion)
	for _, host := range []string{adapter.HostClaudeCode, adapter.HostKiro, adapter.HostCodex, adapter.HostAntigravityCLI} {
		out, err := adapter.RunPipeline(reg, host, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		if out.Plans == nil {
			t.Fatalf("%s refused self-contained reader: %s %s", host, out.Report.Decision, out.RefuseReason)
		}
		if !projectedHasSkillMember(out.Plans.Projection.Files, "read-notes", "assets/glossary.txt") {
			t.Fatalf("%s missing skill asset", host)
		}
		if !projectedHasSkillMember(out.Plans.Projection.Files, "read-notes", "contexts/reader-baseline.md") {
			t.Fatalf("%s missing skill context", host)
		}
		if !projectedMentions(out.Plans.Projection.Files, "contexts/reader-handbook.md") {
			t.Fatalf("%s did not deliver or name the agent context", host)
		}
	}
}

func writeAcceptFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	mustWrite := func(rel, body string, mode os.FileMode) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("system.json", `{
  "schema_version": "agent2host/v1alpha2",
  "kind": "AgentSystem",
  "id": "accept-fixture",
  "name": "Accept fixture",
  "version": "0.1.0",
  "work_root": { "mode": "invocation" },
  "agents": ["./agents/reader.agent.json"],
  "skills": {
    "read-notes": {
      "name": "Read notes",
      "description": "Read fixture notes.",
      "document": "./skills/read-notes.skill.md",
      "assets": ["./assets/glossary.txt"],
      "contexts": ["./contexts/reader-baseline.md"]
    }
  }
}
`, 0o644)
	mustWrite("agents/reader.agent.json", `{
  "schema_version": "agent2host/v1alpha1",
  "kind": "Agent",
  "id": "reader",
  "sop": "./sops/reader.sop.md",
  "skills": ["read-notes"],
  "contexts": [{ "path": "./contexts/reader-handbook.md", "loading": "on_demand" }],
  "permissions": {
    "filesystem": { "read": ["working_directory"], "write": [] },
    "network": { "default": "deny" }
  }
}
`, 0o644)
	mustWrite("sops/reader.sop.md", "# Reader\n", 0o644)
	mustWrite("skills/read-notes.skill.md", "Use `assets/glossary.txt` and `contexts/reader-baseline.md`.\n", 0o644)
	mustWrite("assets/glossary.txt", "glossary\n", 0o644)
	mustWrite("contexts/reader-baseline.md", "# baseline\n", 0o644)
	mustWrite("contexts/reader-handbook.md", "# handbook\n", 0o644)
	if !strings.Contains(root, string(filepath.Separator)) {
		t.Fatal(root)
	}
	return root
}
