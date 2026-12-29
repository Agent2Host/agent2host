package runtime

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
)

type grokTestGit struct {
	t               *testing.T
	dir, home, path string
}

func (g grokTestGit) run(args ...string) (string, error) {
	cmd := exec.Command("/usr/bin/git", args...)
	cmd.Dir = g.dir
	cmd.Env = []string{"HOME=" + g.home, "PATH=" + g.path, "GIT_CONFIG_NOSYSTEM=1"}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (g grokTestGit) must(args ...string) string {
	g.t.Helper()
	out, err := g.run(args...)
	if err != nil {
		g.t.Fatalf("git %v: %v %s", args, err, out)
	}
	return out
}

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
	g := grokTestGit{t, work, home, "/usr/bin:/bin"}
	git := func(args ...string) string { return strings.TrimSuffix(g.must(args...), "\n") }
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
 sshCommand = forbidden
`)
	writeTestFile(t, filepath.Join(p.UserHome, ".git-credentials"), "forbidden")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(p.UserHome, ".git-credentials"))
	if err := prepareGrokGitConfig(p, "", false); err != nil {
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
	if err := prepareGrokGitConfig(p, "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("unexpected config without Git settings")
	}
	xdg := t.TempDir()
	writeTestFile(t, filepath.Join(xdg, "git/config"), "[broken global config\n")
	if err := prepareGrokGitConfig(p, xdg, false); err == nil || !strings.Contains(err.Error(), "global Git") {
		t.Fatalf("writable session silently dropped broken Git settings: %v", err)
	}
	if err := prepareGrokGitConfig(p, xdg, true); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(file); err != nil || string(raw) != "[user]\n\tuseconfigonly = \"true\"\n" {
		t.Fatalf("expected safe fallback: %s %v", raw, err)
	}
	if got := parseGrokGitSettings("global\x00user.name\nFirst\n[credential]\nhelper=forbidden\x00"); got != nil {
		t.Fatal("accepted multiline Git identity")
	}
}

func TestGrokGitStaging(t *testing.T) {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("system Git unavailable")
	}
	for _, variant := range []string{"defaults", "xdg", "explicit", "lfs", "untrusted filter", "missing helper"} {
		t.Run(variant, func(t *testing.T) {
			p := Prepared{HostID: adapter.HostGrok, WorkingDir: t.TempDir(), UserHome: t.TempDir(), Private: t.TempDir()}
			if err := prepareNativeSession(p); err != nil {
				t.Fatal(err)
			}
			session := filepath.Join(p.Private, adapter.GrokUserHomeRel)
			path := "/usr/bin:/bin"
			if variant == "lfs" {
				lfs, err := exec.LookPath("git-lfs")
				if err != nil {
					t.Skip("git-lfs unavailable")
				}
				path = filepath.Dir(lfs) + ":" + path
			}
			if variant == "missing helper" {
				path = t.TempDir()
			}
			g := grokTestGit{t, p.WorkingDir, session, path}
			git, run := g.must, g.run
			git("init", "-q")
			xdg := filepath.Join(p.UserHome, ".config")
			if variant == "xdg" {
				xdg = filepath.Join(t.TempDir(), "Git settings")
			}
			ignore := filepath.Join(xdg, "git/ignore")
			attrs := filepath.Join(xdg, "git/attributes")
			const lfs = `[filter "lfs"]
	clean = git-lfs clean -- %f
	smudge = git-lfs smudge --skip -- %f
	process = git-lfs filter-process --skip
	required = true
`
			switch variant {
			case "explicit":
				writeTestFile(t, ignore, "keep.txt\n")
				ignore = filepath.Join(p.UserHome, ".gitignore_global")
				attrs = filepath.Join(p.UserHome, "global attributes")
				writeTestFile(t, filepath.Join(p.UserHome, ".gitconfig"), "[include]\n path = ~/rules\n")
				writeTestFile(t, filepath.Join(p.UserHome, "rules"), "[core]\n excludesFile = ~/.gitignore_global\n attributesFile = \""+attrs+"\"\n")
			case "lfs", "missing helper":
				writeTestFile(t, filepath.Join(xdg, "git/config"), lfs)
			case "untrusted filter":
				writeTestFile(t, filepath.Join(p.UserHome, ".gitconfig"), strings.Replace(lfs, "git-lfs filter-process --skip", "echo forbidden", 1))
			}
			writeTestFile(t, ignore, ".env.local\n.claude/settings.local.json\n")
			writeTestFile(t, attrs, "*.bin filter=lfs -text\n")
			for _, name := range []string{".env.local", ".claude/settings.local.json", "keep.txt"} {
				writeTestFile(t, filepath.Join(p.WorkingDir, name), "fixture\n")
			}
			if err := prepareGrokGitConfig(p, xdg, false); err != nil {
				t.Fatal(err)
			}
			git("add", "-A")
			if got := git("ls-files"); got != "keep.txt\n" {
				t.Fatalf("unexpected staged files: %s", got)
			}
			if got := git("check-attr", "filter", "--", "large.bin"); got != "large.bin: filter: lfs\n" {
				t.Fatal(got)
			}
			writeTestFile(t, filepath.Join(p.WorkingDir, "large.bin"), strings.Repeat("X", 3<<20))
			switch variant {
			case "lfs":
				git("add", "large.bin")
				ptr := git("cat-file", "blob", ":large.bin")
				if !strings.HasPrefix(ptr, "version https://git-lfs.github.com/spec/v1\noid sha256:") || !strings.HasSuffix(ptr, "size 3145728\n") || len(ptr) > 160 {
					t.Fatalf("expected LFS pointer, got %d bytes", len(ptr))
				}
			case "untrusted filter", "missing helper":
				if got := git("config", "--global", "--list"); strings.Contains(got, "forbidden") {
					t.Fatal("copied a custom LFS command")
				}
				if _, err := run("add", "large.bin"); err == nil || git("ls-files", "large.bin") != "" {
					t.Fatal("staged raw bytes when the required LFS filter could not run")
				}
			}
		})
	}
}

func TestGrokGitCommitChecks(t *testing.T) {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("system Git unavailable")
	}
	for _, hooks := range []string{"~/global checks", ".githooks"} {
		t.Run(hooks, func(t *testing.T) {
			p := Prepared{HostID: adapter.HostGrok, WorkingDir: t.TempDir(), UserHome: t.TempDir(), Private: t.TempDir()}
			if err := prepareNativeSession(p); err != nil {
				t.Fatal(err)
			}
			home := filepath.Join(p.Private, adapter.GrokUserHomeRel)
			g := grokTestGit{t, p.WorkingDir, home, "/usr/bin:/bin"}
			git, run := g.must, g.run
			git("init", "-q")
			config := filepath.Join(p.UserHome, ".gitconfig")
			body := "[user]\n name = Fixture\n email = test@example.invalid\n[include]\n path = ~/commit-rules\n"
			writeTestFile(t, config, body)
			writeTestFile(t, filepath.Join(p.UserHome, "commit-rules"), "[core]\n hooksPath = "+hooks+"\n autocrlf = input\n safecrlf = warn\n eol = lf\n")
			dir := filepath.Join(p.WorkingDir, hooks)
			if strings.HasPrefix(hooks, "~/") {
				dir = filepath.Join(p.UserHome, strings.TrimPrefix(hooks, "~/"))
			}
			hook := filepath.Join(dir, "pre-commit")
			writeTestFile(t, hook, "#!/bin/sh\necho fixture-pre-commit >&2\nexit 1\n")
			if err := os.Chmod(hook, 0700); err != nil {
				t.Fatal(err)
			}
			if err := prepareGrokGitConfig(p, "", false); err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, filepath.Join(p.WorkingDir, "lines.txt"), "a\r\nb\r\n")
			git("add", "lines.txt")
			if text := git("cat-file", "blob", ":lines.txt"); text != "a\nb\n" {
				t.Fatalf("unexpected staged bytes %q", text)
			}
			if git("config", "core.safecrlf") != "warn\n" || git("config", "core.eol") != "lf\n" {
				t.Fatal("lost line ending policy")
			}
			if out, err := run("commit", "-m", "fixture"); err == nil || !strings.Contains(out, "fixture-pre-commit") {
				t.Fatalf("pre-commit hook did not stop commit: %v %q", err, out)
			}
			if _, err := run("rev-parse", "--verify", "HEAD"); err == nil {
				t.Fatal("unexpected commit")
			}
			git("config", "--local", "core.hooksPath", ".local-hooks")
			if git("config", "core.hooksPath") != ".local-hooks\n" {
				t.Fatal("repository override lost")
			}
			git("config", "--global", "core.autocrlf", "false")
			if got, err := os.ReadFile(config); err != nil || string(got) != body {
				t.Fatal("wrote to the original Git configuration")
			}
		})
	}
}

func TestGrokLFSRequiredWithoutFilters(t *testing.T) {
	for _, value := range []string{"false", "FaLsE", "off", "NO", "0", ""} {
		if got := grokLFSConfig(map[string]string{"filter.lfs.required": value}); got != "" {
			t.Errorf("unexpected LFS requirement for %q: %q", value, got)
		}
	}
	for _, value := range []string{"true", "yes", "1", "invalid"} {
		if got := grokLFSConfig(map[string]string{"filter.lfs.required": value}); got != lfsRequired {
			t.Errorf("lost LFS requirement for %q: %q", value, got)
		}
	}
	for _, command := range []string{"git-lfs filter-process", "custom filter"} {
		got := grokLFSConfig(map[string]string{"filter.lfs.required": "false", "filter.lfs.process": command})
		if !strings.HasPrefix(got, lfsRequired) || strings.Contains(got, "custom filter") {
			t.Errorf("unsafe filter config for %q: %q", command, got)
		}
	}
}

func TestGrokGitDisabledLFSAndBrokenRepo(t *testing.T) {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("system Git unavailable")
	}
	p := Prepared{HostID: adapter.HostGrok, WorkingDir: t.TempDir(), UserHome: t.TempDir(), Private: t.TempDir()}
	if err := prepareNativeSession(p); err != nil {
		t.Fatal(err)
	}
	g := grokTestGit{t, p.WorkingDir, p.UserHome, "/usr/bin:/bin"}
	writeTestFile(t, filepath.Join(p.UserHome, ".gitconfig"), "[filter \"lfs\"]\n required = false\n")
	g.must("init", "-q")
	writeTestFile(t, filepath.Join(p.WorkingDir, ".gitattributes"), "*.bin filter=lfs -text\n")
	writeTestFile(t, filepath.Join(p.WorkingDir, "plain.bin"), "test\n")
	g.must("add", "plain.bin")
	g.must("rm", "--cached", "plain.bin")
	if err := prepareGrokGitConfig(p, "", false); err != nil {
		t.Fatal(err)
	}
	g.home = filepath.Join(p.Private, adapter.GrokUserHomeRel)
	g.must("add", "plain.bin")

	writeTestFile(t, filepath.Join(p.WorkingDir, ".git/config"), "[broken local config\n")
	if err := prepareGrokGitConfig(p, "", false); err == nil || !strings.Contains(err.Error(), ".git/config") {
		t.Errorf("expected local Git config hint: %v", err)
	}
}

func TestGrokGitBooleanSettings(t *testing.T) {
	cfg := parseGrokGitSettings("global\x00core.autocrlf\x00global\x00core.safecrlf\x00global\x00filter.lfs.required\n\x00")
	if cfg["core.autocrlf"] != "true" || cfg["core.safecrlf"] != "true" || grokLFSConfig(cfg) != "" {
		t.Fatal("confused bare and explicitly empty Git settings")
	}
	if parseGrokGitSettings("global\x00core.hookspath\x00") != nil {
		t.Fatal("accepted a missing Git hook path")
	}
}
