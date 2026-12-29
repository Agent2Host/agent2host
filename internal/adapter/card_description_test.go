package adapter_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/source/skilldoc"
)

func TestCardDescription(t *testing.T) {
	for _, tc := range []struct{ name, source, want string }{
		{"omitted", `{}`, "Agent example-agent"},
		{"empty", `{"description":""}`, "Agent Example Agent"},
		{"blank", `{"description":"   \t\u3000"}`, "Agent Example Agent"},
		{"explicit", `{"description":"  Read: #1\r\nonly  "}`, "  Read: #1\r\nonly  "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var spec decode.AgentSource
			if err := json.Unmarshal([]byte(tc.source), &spec); err != nil {
				t.Fatal(err)
			}
			run := withNetworkAllow(sampleRun(false, false))
			run.Description = ""
			if spec.Description == nil {
				run.Name = "" // The minimal Agent has only an ID.
			} else {
				run.Description = *spec.Description
			}
			before := run.Description
			check := func(host string, card []byte) {
				t.Helper()
				fields, _ := skilldoc.Split(card)
				if got := fields["description"].Value; got != tc.want {
					t.Errorf("%s description = %q, want %q", host, got, tc.want)
				}
			}
			check("shared", adapter.AgentCard(run, true))
			for _, host := range []string{adapter.HostClaudeCode, adapter.HostAntigravityCLI} {
				out := mustPlans(t, host, run)
				p := out.Plans.Projection
				card, _ := adapter.ProjectionContent(p, p.Layout.SOPRel)
				check(host, card)
				if err := adapter.LoadCheck(out.Probe, *out.Plans); err != nil {
					t.Errorf("%s: %v", host, err)
				}
			}
			if run.Description != before {
				t.Fatal("projection modified the resolved description")
			}
		})
	}
}

func TestLoadCheckRejectsInvalidCardDescription(t *testing.T) {
	for _, host := range []string{adapter.HostClaudeCode, adapter.HostAntigravityCLI} {
		t.Run(host, func(t *testing.T) {
			run := withNetworkAllow(sampleRun(false, false))
			run.Description = "valid"
			out := mustPlans(t, host, run)
			p := out.Plans.Projection
			for i, f := range p.Files {
				if f.RelPath != p.Layout.SOPRel {
					continue
				}
				for _, field := range []string{"", "description:\n", "description: \"\"\n", "description: \"   \\t\"\n", "description: null\n"} {
					card := strings.Replace(string(f.Content), "description: valid\n", field, 1)
					p.Files[i].Content = []byte(card + "\ndescription: body only\n")
					err := adapter.LoadCheck(out.Probe, *out.Plans)
					if !errors.Is(err, adapter.ErrLoadCheck) || !strings.Contains(err.Error(), "description") {
						t.Errorf("invalid field %q: %v", field, err)
					}
				}
				return
			}
			t.Fatal("missing role card")
		})
	}
}
