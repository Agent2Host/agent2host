package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/cli"
	"github.com/agent2host/agent2host/internal/source/rule"
	"github.com/agent2host/agent2host/internal/space"
)

func TestCLIRegisterSkillFrontmatter(t *testing.T) {
	const doc = "---\r\nname: Display\r\ndescription: old\r\nallowed-tools: [Shell]\r\nhooks:\r\n  post: private-command\r\nmodel: private-model\r\nversion: 1\r\nlicense: MIT\r\n---\r\n# Original\r\n---\r\n"
	source, home := t.TempDir(), t.TempDir()
	for name, text := range map[string]string{
		"system.json": `{
			"schema_version":"agent2host/v1alpha1","kind":"AgentSystem",
			"id":"example","version":"1.0.0","agents":["./agents/demo.agent.json"],
			"skills":{"demo-skill":{"name":"Display","description":"new","document":"./skills/demo.skill.md"}}
		}`,
		"agents/demo.agent.json": `{
			"schema_version":"agent2host/v1alpha1","kind":"Agent","id":"demo",
			"sop":"./sops/demo.sop.md","skills":["demo-skill"]
		}`,
		"sops/demo.sop.md":     "---\nmodel: literal SOP\n---\n",
		"skills/demo.skill.md": doc,
	} {
		p := filepath.Join(source, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out, stderr bytes.Buffer
	if code := cli.Main([]string{"a2h", "--home", home, "--json", "register", source}, &out, &stderr); code != 0 {
		t.Fatalf("register %d: %s", code, stderr.String())
	}
	var result struct {
		Warnings []rule.Warning `json:"warnings"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Warnings) != 5 {
		t.Fatalf("expected 2 identity warnings and 3 ignored fields, got %v", result.Warnings)
	}
	for i, key := range []string{"allowed-tools", "description", "hooks", "model", "name"} {
		w := result.Warnings[i]
		want, hint := "SKILL-FRONTMATTER-IGNORED", "agent.json"
		if key == "name" || key == "description" {
			want, hint = "SKILL-FRONTMATTER-MISMATCH", "system.json"
		}
		if w.ID != want || !strings.Contains(w.Detail, key) || !strings.Contains(w.Detail, hint) || !strings.Contains(w.Detail, "demo-skill") || !strings.Contains(stderr.String(), w.Detail) {
			t.Errorf("missing %q warning: %+v, stderr %q", key, w, stderr.String())
		}
	}
	for _, term := range []string{"license", "version", "private-model", "private-command", "literal SOP"} {
		if strings.Contains(stderr.String(), term) {
			t.Errorf("unexpected warning content: %s", stderr.String())
		}
	}
	if raw, err := os.ReadFile(filepath.Join(source, "skills/demo.skill.md")); err != nil || string(raw) != doc {
		t.Fatalf("source changed: %q, %v", raw, err)
	}
	sp, err := space.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	run, err := sp.Resolve("example", "demo", "")
	if err != nil {
		t.Fatal(err)
	}
	if string(run.Content["skills/demo.skill.md"]) != doc {
		t.Fatal("artifact must keep the complete original Skill")
	}
}
