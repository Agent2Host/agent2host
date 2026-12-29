package adapter

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGrokProjectConflicts(t *testing.T) {
	for rel, contents := range map[string]string{
		".grok/skills/team/renamed/SKILL.md": "---\nname: notes\n---\n",
		".agents/commands/notes.md":          "a command can override a Skill",
		".grok/hooks/other.json":             "{}",
		".cursor/cli.json":                   `{"permissions":{"deny":["Shell(git *)"]}}`,
		".cursor/permissions.json":           `{"instructions":"More instructions"}`,
		".grok/lsp.json":                     "{}",
		".claude/plugins/extra/plugin.json":  "{}",
		".grok/config.toml":                  "[permission]\nallow = [\"Bash\"]\n",
		".claude/settings.local.json":        `{"permissions":{"deny":["Bash"]}}`,
		".claude/settings.json":              `{"extraKnownMarketplaces":{}}`,
		".mcp.json":                          `{"mcpServers":{"extra":{}}}`,
	} {
		t.Run(rel, func(t *testing.T) {
			root := t.TempDir()
			if err := grokEmptyProject(root); err != nil {
				t.Fatal(err)
			}
			child := filepath.Join(root, "child")
			put(t, filepath.Join(child, "AGENTS.md"), "regular project instructions")
			in := PreflightInput{HostID: HostGrok, WorkRoot: child, SkillIDs: []string{"notes"}}
			if err := CheckSession(in); err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(root, rel), contents)
			if err := CheckSession(in); !errors.Is(err, ErrSessionConflict) {
				t.Fatalf("failed to refuse %s: %v", rel, err)
			}
			if err := grokEmptyProject(child); err != nil {
				t.Fatal(err)
			}
			if err := CheckSession(in); err != nil {
				t.Fatalf("crossed nested repository: %v", err)
			}
		})
	}
}

func TestGrokNativeHomeAndReadOnlyProject(t *testing.T) {
	user := t.TempDir()
	for _, dir := range []string{user, filepath.Dir(user), filepath.Join(user, ".grok", "downloads")} {
		if err := CheckSession(PreflightInput{HostID: HostGrok, WorkRoot: dir, UserHome: user}); !errors.Is(err, ErrSessionConflict) {
			t.Errorf("did not guard real Grok installation at %q", dir)
		}
	}
	in := PreflightInput{HostID: HostGrok, WorkRoot: t.TempDir(), ReadOnly: true}
	if err := CheckSession(in); !errors.Is(err, ErrSessionConflict) {
		t.Fatal("read-only inside writable temporary directory")
	}
	in.ReadOnly = false
	if err := CheckSession(in); err != nil {
		t.Fatal(err)
	}
}

func TestGrokTrustOnlyForApprovedSession(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "project")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	plans := grokLoadCheckPlans()
	if err := VerifyGrokTrust(plans.Launch, dir); err == nil {
		t.Fatal("trust was implicit")
	}
	before, err := DigestPlans(plans)
	if err != nil {
		t.Fatal(err)
	}
	if err := TrustGrokProject(&plans, dir); err != nil {
		t.Fatal(err)
	}
	after, err := DigestPlans(plans)
	if err != nil || before == after {
		t.Fatal("trust missing from plan digest")
	}
	if err := VerifyGrokTrust(plans.Launch, dir); err != nil {
		t.Fatal(err)
	}
	if err := TrustGrokProject(&plans, dir); err == nil {
		t.Fatal("duplicate trust")
	}
	if err := grokEmptyProject(root); err != nil {
		t.Fatal(err)
	}
	if err := VerifyGrokTrust(plans.Launch, dir); err == nil {
		t.Fatal("trust silently expanded to parent repository")
	}
	if got := GrokTrustRoot(dir); got != realDir(root) {
		t.Fatal(got)
	}
	main := filepath.Join(root, "other")
	if err := grokEmptyProject(main); err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(main, ".git/worktrees/one")
	put(t, filepath.Join(worktree, "HEAD"), "ref: refs/heads/other")
	put(t, filepath.Join(worktree, "commondir"), "../..")
	put(t, filepath.Join(dir, ".git"), "gitdir: "+worktree)
	if got := GrokTrustRoot(dir); got != realDir(main) {
		t.Fatal(got)
	}
	plans = grokLoadCheckPlans()
	plans.Launch.Env["GROK_HOME"] = main
	if err := TrustGrokProject(&plans, dir); err == nil {
		t.Fatal("accepted a non-session home")
	}
}

func TestGrokReservedBindings(t *testing.T) {
	for _, name := range []string{"GROK_CONFIG", "GROK_HOME", "GROK_AUTH_PATH", "XAI_API_KEY", "CURSOR_API_KEY", "NODE_OPTIONS", "GIT_CONFIG_KEY_0", "LD_PRELOAD"} {
		if err := CheckGrokSecretNames([]SecretRef{{Name: name}}); !errors.Is(err, ErrDeliveryIncomplete) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := CheckGrokSecretNames([]SecretRef{{Name: "A2H_TEST_TOKEN"}}); err != nil {
		t.Fatal(err)
	}
}

func TestGrokProjectConfigBoundaries(t *testing.T) {
	root := t.TempDir()
	in := PreflightInput{HostID: HostGrok, WorkRoot: root}
	for _, value := range []string{"[not valid", "[mcp_servers.alias]\ncommand = \"node\""} {
		put(t, filepath.Join(root, ".grok/config.toml"), value)
		if err := CheckSession(in); !errors.Is(err, ErrSessionConflict) {
			t.Errorf("accepted project config %q: %v", value, err)
		}
	}
	put(t, filepath.Join(root, ".grok/config.toml"), "[mcp]\nmax_output_bytes=8192")
	if err := CheckSession(in); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(root, ".git/HEAD"), "ref: refs/heads/main")
	if err := CheckSession(in); !errors.Is(err, ErrSessionConflict) || GrokTrustRoot(root) != "" {
		t.Errorf("unexpected scope for incomplete git directory: %v", err)
	}
}

func TestGrokTrustRejectsSiblingRedirect(t *testing.T) {
	root := t.TempDir()
	if err := grokEmptyProject(root); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(root, "a")
	project := filepath.Join(parent, "sub")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	plans := grokLoadCheckPlans()
	if err := TrustGrokProject(&plans, project); err != nil {
		t.Fatal(err)
	}
	sibling := filepath.Join(root, "b")
	if err := os.Rename(parent, sibling); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sibling, parent); err != nil {
		t.Fatal(err)
	}
	if GrokTrustRoot(project) != plans.Launch.GrokTrustRoot {
		t.Fatal("expected same repository")
	}
	if err := VerifyGrokTrust(plans.Launch, project); !errors.Is(err, ErrSessionConflict) {
		t.Errorf("redirect accepted: %v", err)
	}
}

func TestGrokHomeCaseAlias(t *testing.T) {
	user := t.TempDir()
	if err := os.Mkdir(filepath.Join(user, ".grok"), 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(user, ".GROK")
	if _, err := os.Stat(alias); os.IsNotExist(err) {
		t.Skip("case-sensitive volume")
	}
	if err := CheckSession(PreflightInput{HostID: HostGrok, WorkRoot: alias, UserHome: user}); !errors.Is(err, ErrSessionConflict) {
		t.Errorf("case alias accepted: %v", err)
	}
}

func TestGrokLoginLinkedIntoProject(t *testing.T) {
	user, project := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(user, ".grok"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(project, "login.json")
	put(t, path, "synthetic")
	if err := os.Symlink(path, filepath.Join(user, ".grok/auth.json")); err != nil {
		t.Fatal(err)
	}
	if err := CheckSession(PreflightInput{HostID: HostGrok, WorkRoot: project, UserHome: user}); !errors.Is(err, ErrSessionConflict) {
		t.Errorf("login in project: %v", err)
	}
}

func TestGrokLinkedWorktreeSettings(t *testing.T) {
	root := t.TempDir()
	main, linked := filepath.Join(root, "main"), filepath.Join(root, "linked")
	if err := grokEmptyProject(main); err != nil {
		t.Fatal(err)
	}
	git := filepath.Join(main, ".git/worktrees/linked")
	put(t, filepath.Join(git, "HEAD"), "ref: refs/heads/topic\n")
	put(t, filepath.Join(git, "commondir"), "../..\n")
	put(t, filepath.Join(linked, ".git"), "gitdir: "+git+"\n")
	project := filepath.Join(linked, "sub/pkg")
	put(t, filepath.Join(project, ".cursor/cli.json"), `{"theme":"light"}`)
	in := PreflightInput{HostID: HostGrok, WorkRoot: project}

	const deny = `{"permissions":{"deny":["Bash(ls *)"]}}`
	const ask = `{"permissions":{"ask":["Bash(git *)"]}}`
	const ignored = `{"permissions":{"allow":["Bash(ls *)"],"ask":[],"deny":[]}}`
	const file = ".claude/settings.local.json"
	put(t, filepath.Join(main, "other", file), deny)
	put(t, filepath.Join(main, "sub", ".claude/settings.json"), deny)
	put(t, filepath.Join(main, "sub/pkg", file), ignored)
	if err := CheckSession(in); err != nil {
		t.Fatalf("blocked settings that Grok does not inherit: %v", err)
	}
	for _, tc := range []struct{ dir, value string }{
		{"", deny}, {"sub", ask}, {"sub/pkg", deny}, {"sub", `{"permissions":null}`}, {"sub", "{"},
	} {
		path := filepath.Join(main, tc.dir, file)
		put(t, path, tc.value)
		if err := CheckSession(in); !errors.Is(err, ErrSessionConflict) || !strings.Contains(err.Error(), realDir(path)) {
			t.Errorf("missed %s: %v", path, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGrokCursorPolicyRecheckedAfterApproval(t *testing.T) {
	project := t.TempDir()
	path := filepath.Join(project, ".cursor/cli.json")
	in := PreflightInput{HostID: HostGrok, WorkRoot: project}
	put(t, path, `{"theme":"dark"}`)
	if err := CheckSession(in); err != nil {
		t.Fatal(err)
	}
	plans := grokLoadCheckPlans()
	if err := TrustGrokProject(&plans, project); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`{"permissions":{"deny":["Shell(git *)"]}}`, `{"approvalMode":"auto-review"}`, `{"permissions":`} {
		put(t, path, raw)
		if err := CheckSession(in); !errors.Is(err, ErrSessionConflict) {
			t.Errorf("accepted %q: %v", raw, err)
		}
	}
}

func TestGrokClaudeGrantSwitch(t *testing.T) {
	project := t.TempDir()
	in := PreflightInput{HostID: HostGrok, WorkRoot: project}
	for _, file := range []string{"settings.local.json", "settings.json"} {
		path := filepath.Join(project, ".claude", file)
		for _, raw := range []string{
			`{"permissions":{"allow":["Bash(ls *)","Edit"],"ask":[],"deny":[]}}`,
			`{"permissions":{"defaultMode":"acceptEdits"}}`,
			`{"defaultMode":"acceptEdits"}`,
		} {
			put(t, path, raw)
			if err := CheckSession(in); err != nil {
				t.Fatal(err)
			}
			off, notices, _, err := sessionSwitches(in)
			if err != nil || len(off) != 1 || off[0] != GrokClaudeGrants || len(notices) != 1 {
				t.Fatalf("missing switch or notice: %v %v %v", off, notices, err)
			}
			if err := CheckSwitches(in, LaunchPlan{}); !errors.Is(err, ErrSessionConflict) {
				t.Fatalf("accepted late grant: %v", err)
			}
			if err := CheckSwitches(in, LaunchPlan{TurnedOff: off}); err != nil {
				t.Fatal(err)
			}
		}
		for _, raw := range []string{
			`{"permissions":{"allow":[],"ask":["Bash"]}}`,
			`{"permissions":{"allow":["Edit"],"deny":["Read"]}}`,
			`{"permissions":{"allow":"Bash"}}`,
			`{"permissions":{"allow":[null]}}`,
			`{"permissions":{"defaultMode":"dontAsk"}}`,
			`{"defaultMode":"bypassPermissions"}`,
			`{"hooks":{"PreToolUse":[]}}`,
			`{"env":{"NAME":"other"}}`,
		} {
			put(t, path, raw)
			if err := CheckSession(in); !errors.Is(err, ErrSessionConflict) {
				t.Errorf("accepted %s: %v", raw, err)
			}
		}
		put(t, path, `{"theme":"dark"}`)
		if err := CheckSession(in); err != nil {
			t.Fatal(err)
		}
		if err := CheckSwitches(in, LaunchPlan{}); err != nil {
			t.Fatal(err)
		}
	}
}
