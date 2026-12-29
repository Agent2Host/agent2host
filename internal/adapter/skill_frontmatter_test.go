package adapter_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/committed"
	"github.com/agent2host/agent2host/internal/source/skilldoc"
	"github.com/agent2host/agent2host/internal/space"
)

func TestSkillProjectionIgnoresSameNamedWorkspaceReferences(t *testing.T) {
	reg := committed.New(foundLook(), stubVersion)
	for host, paths := range map[string][]string{
		adapter.HostKiro:  {"agents/example-agent.json", "skills/search-policy/SKILL.md"},
		adapter.HostCodex: {"codex-home/config.toml", "codex-user-home/.agents/skills/search-policy/SKILL.md"},
	} {
		t.Run(host, func(t *testing.T) {
			run := withNetworkAllow(sampleRun(false, false))
			for _, rel := range paths {
				run.Contexts = append(run.Contexts, space.ResolvedContext{Path: rel, Isolation: isolationNone()})
				run.Content[rel] = []byte("reference $A2H_HOME")
			}
			ev, err := adapter.EvaluatePipeline(reg, host, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
			if err != nil {
				t.Fatal(err)
			}
			ev.Report.Decision = "allowed"
			plans, err := ev.Project(run, adapter.ProjectionContext{})
			if err != nil {
				t.Fatal(err)
			}
			if err := adapter.LoadCheck(ev.Probe, plans); err != nil {
				t.Fatal(err)
			}
			for i, f := range plans.Projection.Files {
				if _, ok := plans.Projection.Layout.SkillID(f); ok {
					plans.Projection.Files[i].Content = []byte("broken")
				}
			}
			if err := adapter.LoadCheck(ev.Probe, plans); !errors.Is(err, adapter.ErrLoadCheck) {
				t.Fatalf("accepted invalid native header: %v", err)
			}
		})
	}
}

func TestSkillProjectionAndLocalLoadCheck(t *testing.T) {
	const body = "\r\n# Body  \r\n---\r\nname: body\r\n---\r\n$A2H_HOME\r\n"
	const oldHeader = "\ufeff---\r\nname: old\r\ndescription: stale\r\nallowed-tools: [Shell]\r\nhooks:\r\n  test: bad\r\nmodel: legacy\r\nlicense: MIT\r\nversion: 1\r\n---\r\n"
	reg := committed.New(foundLook(), stubVersion)
	for _, host := range reg.HostIDs() {
		t.Run(host, func(t *testing.T) {
			run := withNetworkAllow(sampleRun(false, false))
			sk := run.Skills[0]
			run.Content[sk.Document] = []byte(oldHeader + body)
			ev, err := adapter.EvaluatePipeline(reg, host, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
			if err != nil {
				t.Fatal(err)
			}
			ev.Report.Decision = "allowed"
			plans, err := ev.Project(run, adapter.ProjectionContext{})
			if err != nil {
				t.Fatal(err)
			}
			if err := adapter.LoadCheck(ev.Probe, plans); err != nil {
				t.Fatal(err)
			}
			rel := plans.Projection.Layout.SkillsDir + "/" + sk.ID + "/SKILL.md"
			var file *adapter.ProjectionFile
			for i := range plans.Projection.Files {
				f := &plans.Projection.Files[i]
				if bytes.Contains(f.Content, []byte("allowed-tools: [Shell]")) || bytes.Contains(f.Content, []byte("model: legacy")) {
					t.Fatalf("source frontmatter leaked into %s", f.RelPath)
				}
				if f.RelPath == rel {
					file = f
				}
			}
			if file == nil {
				t.Fatalf("missing %s", rel)
			}
			const clean = "---\nname: search-policy\ndescription: d\n---\n\n"
			if string(file.Content) != clean+body || string(run.Content[sk.Document]) != oldHeader+body {
				t.Fatalf("projection %q, snapshot %q", file.Content, run.Content[sk.Document])
			}
			file.Content = []byte(clean + strings.TrimSpace(body))
			if err := adapter.CheckProjectedDelivery(run, ev.Report, plans); !errors.Is(err, adapter.ErrDeliveryIncomplete) {
				t.Errorf("trimmed body passed delivery check: %v", err)
			}
			for _, header := range []string{
				"",
				strings.Replace(clean, "search-policy", "Search", 1),
				strings.Replace(clean, "description: d", "description: stale", 1),
				strings.Replace(clean, "description: d", "description: [", 1),
				strings.Replace(clean, "description: d", "description: d\nallowed-tools: [Shell]", 1),
				strings.Replace(clean, "description: d", "description: d\nhooks: {}", 1),
				strings.Replace(clean, "description: d", "description: d\nmodel: x", 1),
				strings.Replace(clean, "description: d", "description: d\nversion: 1", 1),
			} {
				file.Content = []byte(header + body)
				if err := adapter.LoadCheck(ev.Probe, plans); !errors.Is(err, adapter.ErrLoadCheck) || !strings.Contains(err.Error(), "SKILL.md") {
					t.Errorf("load-check did not reject altered header %q: %v", header, err)
				}
			}
			plans.Projection.Files = stripSkillMember(plans.Projection.Files, sk.ID, "SKILL.md")
			if err := adapter.LoadCheck(ev.Probe, plans); !errors.Is(err, adapter.ErrLoadCheck) {
				t.Errorf("load-check did not reject missing Skill: %v", err)
			}
		})
	}
}

func TestSkillProjectionPreservesMarkdownAndYAMLStrings(t *testing.T) {
	const body = "---\n# Heading\n\nPlain prose.\n---\n# End\n"
	for _, description := range []string{"true", "123", "one\r\ntwo: # text\nhooks: []", "a\u2028b", "tabs\tand \"quotes\""} {
		run := sampleRun(false, false)
		run.Skills[0].Description = description
		sk := run.Skills[0]
		run.Content[sk.Document] = []byte(body)
		plans := projectAllowed(t, adapter.HostClaudeCode, run)
		raw := []byte(fileBody(plans.Projection.Files, plans.Projection.Layout.SkillsDir+"/"+sk.ID+"/SKILL.md"))
		if !skilldoc.Matches(raw, sk.ID, description) || string(adapter.SkillBody(raw)) != "\n"+body {
			t.Errorf("did not preserve description %q and Markdown: %q", description, raw)
		}
	}
}
