package runtime

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
)

func TestGrokGitIdentity(t *testing.T) {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("system Git unavailable")
	}
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := Prepared{HostID: adapter.HostGrok, WorkingDir: work, UserHome: t.TempDir(), Private: t.TempDir()}
	if err := prepareNativeSession(p); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(p.Private, adapter.GrokUserHomeRel)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("/usr/bin/git", args...)
		cmd.Dir = work
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v %s", args, err, out)
		}
		return strings.TrimSuffix(string(out), "\n")
	}
	git("init", "-q")
	git("config", "--local", "user.name", "Repository Name")
	writeTestFile(t, filepath.Join(p.UserHome, ".config/git/config"), "[user]\n name = Old\n email = xdg@example.invalid\n")
	writeTestFile(t, filepath.Join(p.UserHome, ".gitconfig"), `[user]
 name = Default
 useConfigOnly
[includeIf "gitdir:`+work+`/"]
 path = ~/identity
[credential]
 helper = "!echo forbidden"
[alias]
 run = "!echo forbidden"
[http]
 extraHeader = forbidden
`)
	writeTestFile(t, filepath.Join(p.UserHome, "identity"), `[user]
 name = "A \"Name\" \\ Team"
[committer]
 email = committer@example.invalid
[core]
 hooksPath = forbidden
`)
	writeTestFile(t, filepath.Join(p.UserHome, ".git-credentials"), "forbidden")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(p.UserHome, ".git-credentials"))
	if err := prepareGrokGitIdentity(p, ""); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, ".gitconfig")
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		t.Fatalf("expected private copy: %v %v", info, err)
	}
	raw, err := os.ReadFile(file)
	if err != nil || strings.Contains(string(raw), "forbidden") || strings.Contains(string(raw), "includeIf") || strings.Contains(string(raw), "Repository Name") {
		t.Fatalf("unexpected setting: %s %v", raw, err)
	}
	if got := git("config", "--get", "user.name"); got != "Repository Name" {
		t.Fatal(got)
	}
	git("config", "--local", "--unset", "user.name")
	if got := git("config", "--get", "user.name"); got != `A "Name" \ Team` {
		t.Fatal(got)
	}
	if got := git("config", "--get", "user.email"); got != "xdg@example.invalid" {
		t.Fatal(got)
	}
	if got := git("config", "--get", "user.useConfigOnly"); got != "true" {
		t.Fatal(got)
	}
	if got := git("var", "GIT_COMMITTER_IDENT"); !strings.Contains(got, "<committer@example.invalid>") {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(home, ".git-credentials")); !os.IsNotExist(err) {
		t.Fatal("linked credentials")
	}
}

func TestGrokGitIdentityFallback(t *testing.T) {
	p := Prepared{HostID: adapter.HostGrok, WorkingDir: t.TempDir(), UserHome: t.TempDir(), Private: t.TempDir()}
	if err := prepareNativeSession(p); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(p.Private, adapter.GrokUserHomeRel, ".gitconfig")
	if err := prepareGrokGitIdentity(p, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("unexpected config without Git settings")
	}
	xdg := t.TempDir()
	writeTestFile(t, filepath.Join(xdg, "git/config"), "[broken global config\n")
	if err := prepareGrokGitIdentity(p, xdg); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(file); err != nil || string(raw) != noGuessedIdentity {
		t.Fatalf("expected safe fallback: %s %v", raw, err)
	}
	if got := gitIdentityConfig("global\x00user.name\nFirst\n[credential]\nhelper=forbidden\x00"); got != noGuessedIdentity {
		t.Fatal("accepted multiline Git identity")
	}
}
