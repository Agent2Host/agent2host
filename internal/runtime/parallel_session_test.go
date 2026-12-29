package runtime

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/agent2host/agent2host/internal/adapter"
)

func TestCrossProcessParallelNativeSessions(t *testing.T) {
	if os.Getenv("A2H_PARALLEL_CHILD") == "1" {
		runParallelSessionChild(t)
		return
	}
	for _, host := range []string{adapter.HostKiro, adapter.HostCodex} {
		t.Run(host, func(t *testing.T) {
			userHome := t.TempDir()
			if err := os.MkdirAll(filepath.Join(userHome, "."+host), 0o755); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			readyA, readyB := filepath.Join(dir, "ready-a"), filepath.Join(dir, "ready-b")
			releaseA, releaseB := filepath.Join(dir, "release-a"), filepath.Join(dir, "release-b")
			dumpA, dumpB := filepath.Join(dir, "dump-a"), filepath.Join(dir, "dump-b")
			childA := startParallelChild(t, host, userHome, "session-a-only", readyA, releaseA, dumpA)
			childB := startParallelChild(t, host, userHome, "session-b-only", readyB, releaseB, dumpB)
			waitForPath(t, readyA, childA)
			waitForPath(t, readyB, childB)
			assertDumpOnly(t, dumpA, "session-a-only", "session-b-only")
			assertDumpOnly(t, dumpB, "session-b-only", "session-a-only")

			if err := childA.Process.Signal(syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
			_, _ = childA.Process.Wait()
			if childB.ProcessState != nil && childB.ProcessState.Exited() {
				t.Fatal("killing one session must not stop the other")
			}
			if err := syscall.Kill(childB.Process.Pid, 0); err != nil {
				t.Fatalf("second session died after first was killed: %v", err)
			}
			assertDumpOnly(t, dumpB, "session-b-only", "session-a-only")
			if err := os.WriteFile(releaseB, []byte("1\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- childB.Wait() }()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				_ = childB.Process.Kill()
				t.Fatal("second session did not finish")
			}
		})
	}
}

func TestCodexDebugPromptIsolatesSessionSkills(t *testing.T) {
	codex, err := exec.LookPath("codex")
	if err != nil {
		t.Skip("codex not installed")
	}
	codexHome := t.TempDir()
	project := t.TempDir()
	homeA, homeB := t.TempDir(), t.TempDir()
	writeCodexSkill(t, homeA, "role-skill", "session A skill")
	writeCodexSkill(t, homeB, "role-skill", "session B skill")
	outA := codexPromptInput(t, codex, homeA, codexHome, project)
	outB := codexPromptInput(t, codex, homeB, codexHome, project)
	// Codex 0.180.0 can leave the description out, but always names the folder.
	folder := func(home string) string {
		real, err := filepath.EvalSymlinks(home)
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Join(real, ".agents", "skills")
	}
	if !strings.Contains(outA, "role-skill") || !strings.Contains(outA, folder(homeA)) || strings.Contains(outA, folder(homeB)) {
		t.Fatalf("session A loaded unexpected skills:\n%s", outA)
	}
	if !strings.Contains(outB, "role-skill") || !strings.Contains(outB, folder(homeB)) || strings.Contains(outB, folder(homeA)) {
		t.Fatalf("session B loaded unexpected skills:\n%s", outB)
	}
}

func startParallelChild(t *testing.T, host, userHome, marker, ready, release, dump string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run", "^TestCrossProcessParallelNativeSessions$", "-test.v")
	cmd.Env = append(os.Environ(),
		"A2H_PARALLEL_CHILD=1",
		"A2H_PARALLEL_HOST="+host,
		"A2H_PARALLEL_USER_HOME="+userHome,
		"A2H_PARALLEL_MARKER="+marker,
		"A2H_PARALLEL_READY="+ready,
		"A2H_PARALLEL_RELEASE="+release,
		"A2H_PARALLEL_DUMP="+dump,
		"HOME="+userHome,
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	})
	return cmd
}

func runParallelSessionChild(t *testing.T) {
	t.Helper()
	host := os.Getenv("A2H_PARALLEL_HOST")
	userHome := os.Getenv("A2H_PARALLEL_USER_HOME")
	marker := os.Getenv("A2H_PARALLEL_MARKER")
	ready := os.Getenv("A2H_PARALLEL_READY")
	release := os.Getenv("A2H_PARALLEL_RELEASE")
	dump := os.Getenv("A2H_PARALLEL_DUMP")
	p, err := Prepare(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files, launch := parallelSkillPlan(host, p, "role", marker+"\n")
	stub := filepath.Join(t.TempDir(), "host")
	skillPath := parallelSkillPath(host, p, "role")
	script := "#!/bin/sh\n" +
		"skill='" + skillPath + "'\n" +
		"if [ -n \"$KIRO_HOME\" ]; then skill=\"$KIRO_HOME/skills/role/SKILL.md\"; fi\n" +
		"if [ -f \"$HOME/.agents/skills/role/SKILL.md\" ]; then skill=\"$HOME/.agents/skills/role/SKILL.md\"; fi\n" +
		"cat \"$skill\" > '" + dump + "'\n" +
		"touch '" + ready + "'\n" +
		// The first session is killed and never released, so its Host also ends
		// when the test folder is gone.
		"while [ -f '" + ready + "' ] && [ ! -f '" + release + "' ]; do sleep 0.05; done\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	launch.Executable = stub
	if _, err := Execute(p, mustAuth(hostReport(host), adapter.Plans{
		Projection: adapter.NativeProjectionPlan{HostID: host, Files: files},
		Launch:     launch,
	}), hostReport(host), ExecOpts{Getenv: homeEnv(userHome)}); err != nil {
		t.Fatal(err)
	}
}

func waitForPath(t *testing.T, path string, cmd *exec.Cmd) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if cmd.ProcessState != nil && cmd.ProcessState.Exited() {
			t.Fatalf("child exited before %s", path)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", path)
}

func assertDumpOnly(t *testing.T, path, want, forbidden string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), want) {
		t.Fatalf("dump %s missing %q: %q", path, want, got)
	}
	if strings.Contains(string(got), forbidden) {
		t.Fatalf("dump %s saw other session content %q: %q", path, forbidden, got)
	}
}

func writeCodexSkill(t *testing.T, home, id, desc string) {
	t.Helper()
	dir := filepath.Join(home, ".agents", "skills", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: " + id + "\ndescription: " + desc + "\n---\n" + desc + "\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func codexPromptInput(t *testing.T, exe, home, codexHome, cwd string) string {
	t.Helper()
	cmd := exec.Command(exe, "-C", cwd, "debug", "prompt-input")
	cmd.Env = []string{
		"HOME=" + home,
		"CODEX_HOME=" + codexHome,
		"PATH=" + os.Getenv("PATH"),
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("codex debug prompt-input: %v\n%s", err, out)
	}
	return string(out)
}
