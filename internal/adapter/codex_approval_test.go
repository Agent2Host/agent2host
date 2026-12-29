package adapter

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const codexApprovalJSON = `{"hooks":{"PermissionRequest":[{"matcher":"Bash","hooks":[{"type":"command","command":"PRIVATE_VALUE"}]}]}}`
const codexApprovalTOML = `
[[hooks.PermissionRequest]]
matcher = "Bash"

[[hooks.PermissionRequest.hooks]]
type = "command"
command = "PRIVATE_VALUE"
`

func codexApprovalFixture(t *testing.T) (root string, review func() (string, string)) {
	t.Helper()
	root = realDir(t.TempDir())
	put(t, filepath.Join(root, "repo", ".git", "HEAD"), "ref: refs/heads/main\n")
	in := PreflightInput{HostID: HostCodex, UserHome: filepath.Join(root, "home"), WorkRoot: filepath.Join(root, "repo", "src")}
	return root, func() (string, string) { return codexApprovalReview(in, filepath.Join(root, "system")) }
}

func TestCodexApprovalSources(t *testing.T) {
	for _, tc := range []struct {
		file, body string
		want       bool
	}{
		{"home/.codex/hooks.json", codexApprovalJSON, true},
		{"home/.codex/config.toml", codexApprovalTOML, true},
		{"repo/.codex/hooks.json", strings.Replace(codexApprovalJSON, "Permission", `Permissio\u006e`, 1), true},
		{"repo/src/.codex/hooks.json", codexApprovalJSON, true},
		{"repo/.codex/config.toml", codexApprovalTOML, true},
		{"repo/src/.codex/config.toml", `hooks.PermissionRequest = [{hooks = [{type = "mcp_tool", server = "x", tool = "y"}]}]`, true},
		{"system/requirements.toml", codexApprovalTOML, true},
		{"system/managed_config.toml", codexApprovalTOML, true},
		{"system/config.toml", codexApprovalTOML, true},
		{"system/hooks.json", codexApprovalJSON, true},
		{"home/.codex/hooks.json", `{"hooks":{"PermissionRequest":[]}}`, false},
		{"repo/.codex/config.toml", `hooks.PermissionRequest = [{hooks = []}]`, false},
		{"repo/.codex/hooks.json", strings.Replace(codexApprovalJSON, "PermissionRequest", "SessionStart", 1), false},
		{"repo/.codex/config.toml", `# [[hooks.PermissionRequest]]`, false},
		{"home/.codex/config.toml", `description = "PermissionRequest"`, false},
		{"home/.codex/hooks.json", `{"description":"PermissionRequest","hooks":{}}`, false},
		{"home/.codex/plugins/cache/sample/hooks/hooks.json", codexApprovalJSON, false},
		{".codex/hooks.json", codexApprovalJSON, false},
		{"repo/other/.codex/config.toml", codexApprovalTOML, false},
	} {
		t.Run(tc.file, func(t *testing.T) {
			root, review := codexApprovalFixture(t)
			put(t, filepath.Join(root, tc.file), tc.body)
			notice, id := review()
			if (id != "") != tc.want || (notice != "") != tc.want ||
				tc.want && !strings.Contains(notice, "/hooks") || strings.Contains(notice+id, root) || strings.Contains(notice+id, "PRIVATE_VALUE") {
				t.Errorf("approval review = %q, %q", notice, id)
			}
		})
	}
}

func TestCodexApprovalReviewTracksChanges(t *testing.T) {
	root := realDir(t.TempDir())
	in := PreflightInput{HostID: HostCodex, WorkRoot: filepath.Join(root, "repo"), UserHome: filepath.Join(root, "home")}
	path := filepath.Join(in.WorkRoot, ".codex", "hooks.json")
	plan := func() LaunchPlan {
		t.Helper()
		_, notices, id, err := sessionSwitches(in)
		if err != nil || len(notices) != 1 || id == "" {
			t.Fatalf("expected a single notice, got %q (%v)", notices, err)
		}
		p := LaunchPlan{Risks: SessionRisks{ApprovalHooks: id}}
		if err := CheckSwitches(in, p); err != nil {
			t.Fatalf("unchanged settings must pass recheck: %v", err)
		}
		return p
	}
	rejectChanged := func(p LaunchPlan) {
		t.Helper()
		if err := CheckSwitches(in, p); !errors.Is(err, ErrSessionConflict) {
			t.Fatalf("approval change did not stop startup: %v", err)
		}
	}

	put(t, path, codexApprovalJSON)
	rejectChanged(LaunchPlan{})
	p := plan()
	put(t, filepath.Join(in.WorkRoot, ".codex", "config.toml"), codexApprovalTOML)
	rejectChanged(p)
	p = plan()
	put(t, path, strings.Replace(codexApprovalJSON, "PRIVATE_VALUE", "changed", 1))
	rejectChanged(p)
	p = plan()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	rejectChanged(p)

	in.HostID = HostKiro
	if msg, id := CodexApprovalReview(in); msg != "" || id != "" {
		t.Fatal("Codex config changed another host's behavior")
	}
}

func TestCodexApprovalLinkedWorktree(t *testing.T) {
	root := realDir(t.TempDir())
	gitDir := filepath.Join(root, "main", ".git", "worktrees", "linked")
	put(t, filepath.Join(gitDir, "commondir"), "../..\n")
	put(t, filepath.Join(root, "linked", ".git"), "gitdir: "+gitDir+"\n")
	in := PreflightInput{HostID: HostCodex, WorkRoot: filepath.Join(root, "linked", "src"), UserHome: filepath.Join(root, "home")}
	put(t, filepath.Join(root, "main", "src", ".codex", "hooks.json"), codexApprovalJSON)
	if note, id := codexApprovalReview(in, filepath.Join(root, "system")); note == "" || id == "" {
		t.Fatal("missing main checkout hook at corresponding layer")
	}
}

func TestCodexApprovalUnverifiableFile(t *testing.T) {
	root, review := codexApprovalFixture(t)
	path := filepath.Join(root, "repo", ".codex", "hooks.json")
	put(t, path, "PRIVATE_VALUE")
	verify := func() {
		t.Helper()
		msg, id := review()
		if id == "" || !strings.Contains(msg, "Could not check") || strings.Contains(msg+id, "PRIVATE_VALUE") {
			t.Fatalf("unverifiable source = %q, %q", msg, id)
		}
	}
	verify()
	if err := os.Truncate(path, maxHostFile+1); err != nil {
		t.Fatal(err)
	}
	verify()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	verify()
}
