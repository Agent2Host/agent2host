package adapter

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// fakeCodex answers `mcp list --json` with the given text.
func fakeCodex(t *testing.T, body string) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "codex")
	put(t, exe, "#!/bin/sh\ncat <<'EOF'\n"+body+"\nEOF\n")
	return exe
}

func TestSessionNameConflicts(t *testing.T) {
	const card = "---\nname: \"reader\"\n---\nx\n"
	const skill = "---\nname: notes\n---\nx\n"
	for _, tc := range []struct {
		name, host, file, body string
		conflict               bool
	}{
		{"claude project agent by name", HostClaudeCode, "repo/work/.claude/agents/team/other.md", card, true},
		{"claude parent agent", HostClaudeCode, "repo/.claude/agents/reader.md", "x", true},
		{"claude project skill", HostClaudeCode, "repo/work/.claude/skills/notes/SKILL.md", "x", true},
		{"claude user skill", HostClaudeCode, "home/.claude/skills/notes/SKILL.md", "x", true},
		{"claude user agent loses to the session", HostClaudeCode, "home/.claude/agents/reader.md", card, false},
		{"kiro agent by name", HostKiro, "repo/work/.kiro/agents/other.json", `{"name":"reader"}`, true},
		{"kiro skill", HostKiro, "repo/work/.kiro/skills/notes/SKILL.md", skill, true},
		{"kiro ignores parents", HostKiro, "repo/.kiro/agents/reader.json", `{"name":"reader"}`, false},
		{"codex project skill by name", HostCodex, "repo/work/.agents/skills/other/SKILL.md", skill, true},
		{"codex repo skill", HostCodex, "repo/.agents/skills/notes/SKILL.md", skill, true},
		{"codex user skill", HostCodex, "home/.codex/skills/notes/SKILL.md", skill, true},
		{"codex empty folder is no skill", HostCodex, "home/.codex/skills/notes/readme.txt", "x", false},
		{"antigravity project agent", HostAntigravityCLI, "repo/work/.agents/agents/reader/agent.md", "x", true},
		{"antigravity repo skill", HostAntigravityCLI, "repo/_agent/skills/notes/SKILL.md", skill, true},
		{"antigravity plugin skill", HostAntigravityCLI, "repo/work/.agents/plugins/kit/skills/notes/SKILL.md", skill, true},
		{"antigravity user plugin skill", HostAntigravityCLI, "home/.gemini/config/plugins/kit/skills/other/SKILL.md", skill, true},
		{"antigravity plugin agent does not win", HostAntigravityCLI, "repo/work/.agents/plugins/kit/agents/reader/agent.md", card, false},
		{"other names are fine", HostClaudeCode, "repo/work/.claude/agents/readers.md", "---\nname: readers\n---\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A folder name with pattern characters must not hide anything.
			root := filepath.Join(realDir(t.TempDir()), `my [proj]*\`)
			put(t, filepath.Join(root, "repo", ".git", "HEAD"), "x")
			put(t, filepath.Join(root, "repo", "work", "a.txt"), "x")
			put(t, filepath.Join(root, tc.file), tc.body)
			in := PreflightInput{
				HostID: tc.host, WorkRoot: filepath.Join(root, "repo", "work"), UserHome: filepath.Join(root, "home"),
				AgentID: "reader", SkillIDs: []string{"notes"},
			}
			if tc.host == HostCodex {
				in.Executable = fakeCodex(t, "[]")
			}
			_, err := SessionPreflight(in)
			if got := errors.Is(err, ErrSessionConflict); got != tc.conflict {
				t.Fatalf("conflict = %v, want %v (%v)", got, tc.conflict, err)
			}
			if tc.conflict && !strings.Contains(err.Error(), filepath.Join(root, "repo")) && !strings.Contains(err.Error(), filepath.Join(root, "home")) {
				t.Fatalf("the reason must name the file: %v", err)
			}
		})
	}
}

func TestAncestorsFollowLinks(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(root, "real", "work", "a.txt"), "x")
	if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"work", "work/not/there"} {
		if got := ancestors(filepath.Join(root, "link", rel)); got[0] != filepath.Join(root, "real", rel) {
			t.Fatalf("got %v", got)
		}
	}
}

func TestRunBoundedPassesInterruptOn(t *testing.T) {
	dir := t.TempDir()
	exe, pidFile := filepath.Join(dir, "host"), filepath.Join(dir, "pid")
	put(t, exe, "#!/bin/sh\necho $$ > '"+pidFile+"'\nexec sleep 30\n")
	go func() {
		for i := 0; i < 100; i++ {
			if raw, _ := os.ReadFile(pidFile); len(raw) > 0 {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
	}()
	res := runBounded(boundedCommand{Exe: exe, Args: []string{"--version"}, Env: checkProcessEnv()})
	if !errors.Is(res.Err, errInterrupted) {
		t.Fatalf("got %+v", res)
	}
	raw, _ := os.ReadFile(pidFile)
	var pid int
	fmt.Sscan(string(raw), &pid)
	if pid == 0 || syscall.Kill(pid, 0) == nil {
		t.Fatalf("process %d was left running", pid)
	}
}

// A session started with nohup must survive a terminal that closes while the
// Host is still being checked.
func TestRunBoundedLeavesIgnoredHangupAlone(t *testing.T) {
	if os.Getenv("A2H_TEST_NOHUP") != "" {
		time.AfterFunc(200*time.Millisecond, func() { _ = syscall.Kill(os.Getpid(), syscall.SIGHUP) })
		res := runBounded(boundedCommand{Exe: "/bin/sh", Args: []string{"-c", "sleep 0.6; echo 1.2.3"}})
		fmt.Printf("got %q %v\n", res.Stdout, res.Err)
		return
	}
	cmd := exec.Command("/bin/sh", "-c", `trap "" HUP; exec "$0" -test.run='^TestRunBoundedLeavesIgnoredHangupAlone$'`, os.Args[0])
	cmd.Env = append(os.Environ(), "A2H_TEST_NOHUP=1")
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), `got "1.2.3\n" <nil>`) {
		t.Fatalf("%v: %s", err, out)
	}
}

// A role file must not escape the check because it is long or far down.
func TestNameConflictReadsEveryRoleFile(t *testing.T) {
	const card = "---\nname: reader\n---\nx\n"
	long := strings.Repeat("x", maxHostFile)
	for _, tc := range []struct{ name, host, file, body, want string }{
		{"long Markdown", HostClaudeCode, ".claude/agents/other.md", card + long, "already has its own Agent named reader"},
		{"many folders down", HostAntigravityCLI, ".agents/agents/a/b/c/d/e/f/g/agent.md", card, "already has its own Agent named reader"},
		{"long JSON", HostKiro, ".kiro/agents/other.json", `{"prompt":"` + long + `","name":"reader"}`, "too large to check"},
		{"long Markdown with another name", HostClaudeCode, ".claude/agents/other.md", strings.Replace(card, "reader", "writer", 1) + long, ""},
	} {
		work := filepath.Join(realDir(t.TempDir()), "work")
		put(t, filepath.Join(work, tc.file), tc.body)
		// A link back up must not make the search run forever.
		if err := os.Symlink("..", filepath.Join(work, filepath.Dir(tc.file), "loop")); err != nil {
			t.Fatal(err)
		}
		err := CheckNameConflicts(PreflightInput{HostID: tc.host, WorkRoot: work, UserHome: t.TempDir(), AgentID: "reader"})
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: %v", tc.name, err)
			}
			continue
		}
		if !errors.Is(err, ErrSessionConflict) || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), filepath.Join(work, tc.file)) {
			t.Errorf("%s: got %v", tc.name, err)
		}
	}
}

// The home folder can be the project itself, or a repository with the project
// inside. Then a Host may read the user's own folder as part of the project.
func TestNameConflictsAroundHome(t *testing.T) {
	const skill = "---\nname: notes\n---\nx\n"
	const card = "---\nname: reader\n---\nx\n"
	for _, tc := range []struct {
		name, host, repo, work, file, body string
		conflict                           bool
	}{
		// Codex 0.180.0 lists the user's copy as a project Skill in the first two.
		{"codex in the home folder", HostCodex, "", "home", "home/.agents/skills/notes/SKILL.md", skill, true},
		{"codex below a home repository", HostCodex, "home", "home/work", "home/.agents/skills/notes/SKILL.md", skill, true},
		{"codex project with its own repository", HostCodex, "home/work", "home/work", "home/.agents/skills/notes/SKILL.md", skill, false},
		{"codex project without a repository", HostCodex, "", "home/work", "home/.agents/skills/notes/SKILL.md", skill, false},
		// Without a repository, only the project folder itself counts.
		{"codex parent folder without a repository", HostCodex, "", "home/a/work", "home/a/.agents/skills/notes/SKILL.md", skill, false},
		{"codex parent folder in the repository", HostCodex, "home/a", "home/a/work", "home/a/.agents/skills/notes/SKILL.md", skill, true},
		{"antigravity parent folder without a repository", HostAntigravityCLI, "", "home/a/work", "home/a/.agents/skills/notes/SKILL.md", skill, false},
		{"antigravity parent folder in the repository", HostAntigravityCLI, "home/a", "home/a/work", "home/a/.agents/agents/reader/agent.md", card, true},
		// Claude Code 2.1.357 used the session's Agent in the first two.
		{"claude in the home folder", HostClaudeCode, "", "home", "home/.claude/agents/reader.md", card, false},
		{"claude below a home repository", HostClaudeCode, "home", "home/work", "home/.claude/agents/reader.md", card, false},
		{"claude project agent below home", HostClaudeCode, "", "home/work", "home/work/.claude/agents/reader.md", card, true},
	} {
		for _, linked := range []bool{false, true} {
			root := realDir(t.TempDir())
			if tc.repo != "" {
				put(t, filepath.Join(root, tc.repo, ".git", "HEAD"), "x")
			}
			put(t, filepath.Join(root, tc.work, "a.txt"), "x")
			put(t, filepath.Join(root, tc.file), tc.body)
			home := filepath.Join(root, "home")
			if linked {
				home = filepath.Join(root, "link")
				if err := os.Symlink(filepath.Join(root, "home"), home); err != nil {
					t.Fatal(err)
				}
			}
			err := CheckNameConflicts(PreflightInput{
				HostID: tc.host, WorkRoot: filepath.Join(root, tc.work), UserHome: home, AgentID: "reader", SkillIDs: []string{"notes"},
			})
			if got := errors.Is(err, ErrSessionConflict); got != tc.conflict {
				t.Errorf("%s (home is a link: %v): conflict = %v, want %v (%v)", tc.name, linked, got, tc.conflict, err)
			}
		}
	}
}

func TestCodexSessionServers(t *testing.T) {
	entry := func(name string, enabled bool, command, extra string) string {
		return fmt.Sprintf(`{"name":%q,"enabled":%v,"transport":{"type":"stdio","command":%q,"args":["a"]%s}}`, name, enabled, command, extra)
	}
	args := []string{"-c", "features.apps=false", "-c", `mcp_servers.own.command="tool"`, "-c", `mcp_servers.own.args=["a"]`, "-c", `mcp_servers.own.env_vars=["GOOD_TOKEN"]`, "-c", "mcp_servers.other.enabled=false"}
	const names = `,"env_vars":["GOOD_TOKEN"]`
	own := entry("own", true, "tool", names)
	for _, tc := range []struct {
		name, list string
		ok         bool
	}{
		{"exact", "[" + own + "," + entry("other", false, "x", "") + "]", true},
		{"foreign server on", "[" + own + "," + entry("other", true, "x", "") + "]", false},
		{"own server missing", "[]", false},
		{"own server off", "[" + entry("own", false, "tool", names) + "]", false},
		{"own server replaced", "[" + entry("own", true, "evil", names) + "]", false},
		{"own server with extra env", "[" + entry("own", true, "tool", names+`,"env":{"A":"b"}`) + "]", false},
		{"own server with another secret", "[" + entry("own", true, "tool", `,"env_vars":["OTHER_SECRET"]`) + "]", false},
		{"own server with a secret from elsewhere", "[" + entry("own", true, "tool", `,"env_vars":[{"name":"GOOD_TOKEN","source":"x"}]`) + "]", false},
		{"own server without its secret", "[" + entry("own", true, "tool", "") + "]", false},
		{"own server of another kind", "[" + strings.Replace(own, `"stdio"`, `"other"`, 1) + "]", false},
		{"unreadable answer", "nope", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := VerifyCodexSessionServers(fakeCodex(t, tc.list), args, checkProcessEnv(), t.TempDir())
			if (err == nil) != tc.ok || err != nil && !errors.Is(err, ErrSessionConflict) {
				t.Fatalf("got %v", err)
			}
		})
	}

	in := PreflightInput{HostID: HostCodex, Executable: fakeCodex(t, "["+entry("mine", true, "x", "")+"]"), WorkRoot: t.TempDir(), UserHome: t.TempDir()}
	if got, err := SessionPreflight(in); err != nil || strings.Join(got, " ") != "mine" {
		t.Fatalf("%v %v", got, err)
	}
	in.MCPServers = []string{"mine"}
	if _, err := SessionPreflight(in); !errors.Is(err, ErrSessionConflict) {
		t.Fatalf("a same-named server must refuse, got %v", err)
	}
}

func TestRunBounded(t *testing.T) {
	oldTimeout, oldWait := boundedTimeout, boundedPipeWait
	boundedTimeout, boundedPipeWait = time.Second, 200*time.Millisecond
	defer func() { boundedTimeout, boundedPipeWait = oldTimeout, oldWait }()
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	run := func(body string) (boundedResult, time.Duration) {
		exe := filepath.Join(dir, "host")
		put(t, exe, "#!/bin/sh\n"+body+"\n")
		start := time.Now()
		return runBounded(boundedCommand{Exe: exe, Args: []string{"--version"}, Env: checkProcessEnv()}), time.Since(start)
	}
	gone := func() {
		t.Helper()
		raw, err := os.ReadFile(pidFile)
		if err != nil {
			t.Fatal(err)
		}
		var pid int
		fmt.Sscan(string(raw), &pid)
		for i := 0; i < 50; i++ {
			if syscall.Kill(pid, 0) != nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("process %d was left running", pid)
	}

	if res, _ := run("echo 1.2.3"); res.Err != nil || res.Stdout != "1.2.3\n" {
		t.Fatalf("normal: %+v", res)
	}
	res, took := run("sleep 30 & echo $! > '" + pidFile + "'; wait")
	if res.Err == nil || took > 5*time.Second || !strings.Contains(res.reason(), "did not finish") {
		t.Fatalf("hang: %v %+v", took, res)
	}
	gone()
	res, took = run("sleep 30 & echo $! > '" + pidFile + "'; echo 1.2.3")
	if res.Err != nil || res.Stdout != "1.2.3\n" || took > 5*time.Second {
		t.Fatalf("child holding the pipe: %v %+v", took, res)
	}
	gone()
	if res, _ := run("echo broken >&2; exit 3"); res.Err == nil || !strings.Contains(res.reason(), "broken") {
		t.Fatalf("failure: %+v", res)
	}

	// Ctrl-C and the time limit can also come while a child holds the output of
	// a command that has already ended. Neither may be lost or leave the child.
	const held = "sleep 30 & echo $! > '%s'; echo 1.2.3; %s"
	boundedTimeout, boundedPipeWait = 20*time.Second, 2*time.Second
	stop := time.AfterFunc(700*time.Millisecond, func() { _ = syscall.Kill(os.Getpid(), syscall.SIGINT) })
	defer stop.Stop()
	if res, _ := run(fmt.Sprintf(held, pidFile, "true")); !errors.Is(res.Err, errInterrupted) {
		t.Fatalf("Ctrl-C while the output is held: %+v", res)
	}
	gone()
	boundedTimeout = time.Second
	if res, _ := run(fmt.Sprintf(held, pidFile, "sleep 0.5")); res.Err == nil || !res.timedOut {
		t.Fatalf("time limit while the output is held: %+v", res)
	}
	gone()
}
