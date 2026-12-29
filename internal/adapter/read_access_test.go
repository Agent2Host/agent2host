package adapter_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/antigravity"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

// "read": [] is about the user's files. The Agent's own files must still reach
// it, although the Hosts turn their reading tools off as a whole.
func TestAgentWithoutReadAccess(t *testing.T) {
	const own, skill = "OWN-CONTEXT-TEXT", "# skill"
	for _, host := range []string{adapter.HostClaudeCode, adapter.HostKiro, adapter.HostCodex, adapter.HostAntigravityCLI} {
		for _, readable := range []bool{true, false} {
			read, write := []string{}, []string{}
			if readable {
				read = append(read, "working_directory")
			}
			run := withNetworkAllow(sampleRun(false, false))
			run.Permissions.Filesystem = &decode.FilesystemPermissions{Read: &read, Write: &write}
			run.Contexts = []space.ResolvedContext{{Path: "contexts/facts.md"}}
			run.Content["contexts/facts.md"] = []byte(own + "\n")
			plans := mustPlans(t, host, run).Plans
			files, layout := plans.Projection.Files, plans.Projection.Layout
			text := fileBody(files, layout.SOPRel)
			if host == adapter.HostCodex {
				// Codex reads its own files with the shell, and the text would
				// make the command line too long.
				text = strings.Join(plans.Launch.Args, "\n")
			}
			want := !readable && host != adapter.HostCodex
			for _, f := range files {
				// Being told to read a file and that it cannot, a small model gave up.
				if body := string(f.Content); strings.Contains(body, "Read them when the task needs them") == want && strings.Contains(body, "Reference files for this agent") {
					t.Errorf("%s readable=%v: %s tells the Agent the wrong thing about its reference files:\n%s", host, readable, f.RelPath, body)
				}
			}
			if strings.Contains(text, own) != want || strings.Contains(text, skill) != want {
				t.Errorf("%s readable=%v: own files in the instructions must be %v:\n%s", host, readable, want, text)
			}
			switch host {
			case adapter.HostClaudeCode:
				var doc struct {
					Permissions struct{ Deny []string }
					Sandbox     struct {
						Filesystem struct{ DenyRead, AllowRead []string }
					}
				}
				if err := json.Unmarshal([]byte(fileBody(files, layout.HooksRel)), &doc); err != nil {
					t.Fatal(err)
				}
				for _, tool := range []string{"Read", "Glob", "Grep"} {
					if adapter.StringSetContains(doc.Permissions.Deny, tool) == readable {
						t.Errorf("readable=%v: %s in %v", readable, tool, doc.Permissions.Deny)
					}
				}
				if fs := doc.Sandbox.Filesystem; adapter.StringSetContains(fs.DenyRead, adapter.WorkingDirToken) == readable || !readable && len(fs.AllowRead) > 0 {
					t.Errorf("readable=%v: shell reads %+v", readable, fs)
				}
			case adapter.HostCodex:
				if strings.Contains(text, `":workspace_roots"="deny"`) == readable {
					t.Errorf("readable=%v: %s", readable, text)
				}
			case adapter.HostAntigravityCLI:
				settings := fileBody(files, layout.HooksRel) + fileBody(files, "host-config/settings.json")
				for _, rule := range []string{"read_file(*)", "read_file(" + adapter.WorkingDirToken + ")"} {
					if strings.Contains(settings, rule) == readable {
						t.Errorf("readable=%v: rule %s is wrong", readable, rule)
					}
				}
				// Real sessions showed that generate_image opens any picture by its
				// path, that no rule covers this, and that a new subagent gets the tool.
				card := fileBody(files, antigravity.AgentCardRel(run.AgentID))
				for _, tool := range []string{"generate_image", "define_subagent"} {
					if strings.Contains(card, "\n  - "+tool+"\n") != readable {
						t.Errorf("readable=%v: %s is wrong in\n%s", readable, tool, card)
					}
				}
			}
		}
	}
}
