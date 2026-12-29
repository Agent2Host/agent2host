package runtime

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
)

func TestConcurrentNativeSessionsDoNotShareTemporarySkills(t *testing.T) {
	for _, host := range []string{adapter.HostKiro, adapter.HostCodex} {
		t.Run(host, func(t *testing.T) {
			userHome := t.TempDir()
			native := filepath.Join(userHome, map[string]string{adapter.HostKiro: ".kiro", adapter.HostCodex: ".codex"}[host])
			if err := os.Mkdir(native, 0o755); err != nil {
				t.Fatal(err)
			}
			first, err := Prepare(t.TempDir(), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			second, err := Prepare(t.TempDir(), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			skillA, launchA := parallelSkillPlan(host, first, "role", "session-a skill\n")
			skillB, launchB := parallelSkillPlan(host, second, "role", "session-b skill\n")
			readyA, releaseA := filepath.Join(t.TempDir(), "ready-a"), filepath.Join(t.TempDir(), "release-a")
			readyB, releaseB := filepath.Join(t.TempDir(), "ready-b"), filepath.Join(t.TempDir(), "release-b")
			stubA := writeStayAliveHost(t, readyA, releaseA)
			stubB := writeStayAliveHost(t, readyB, releaseB)
			launchA.Executable = stubA
			launchB.Executable = stubB

			doneA := make(chan error, 1)
			doneB := make(chan error, 1)
			go func() {
				_, err := Execute(first, mustAuth(hostReport(host), adapter.Plans{
					Projection: adapter.NativeProjectionPlan{HostID: host, Files: skillA},
					Launch:     launchA,
				}), hostReport(host), ExecOpts{Getenv: homeEnv(userHome)})
				doneA <- err
			}()
			waitForFile(t, readyA, doneA)
			go func() {
				_, err := Execute(second, mustAuth(hostReport(host), adapter.Plans{
					Projection: adapter.NativeProjectionPlan{HostID: host, Files: skillB},
					Launch:     launchB,
				}), hostReport(host), ExecOpts{Getenv: homeEnv(userHome)})
				doneB <- err
			}()
			waitForFile(t, readyB, doneB)

			pathA := parallelSkillPath(host, first, "role")
			pathB := parallelSkillPath(host, second, "role")
			if got, err := os.ReadFile(pathA); err != nil || string(got) != "session-a skill\n" {
				t.Fatalf("first session skill: %q %v", got, err)
			}
			if got, err := os.ReadFile(pathB); err != nil || string(got) != "session-b skill\n" {
				t.Fatalf("second session skill: %q %v", got, err)
			}
			if _, err := os.Stat(filepath.Join(native, "skills", "role", "SKILL.md")); err == nil {
				t.Fatal("temporary skills must not land in the shared user native home")
			}
			if _, err := os.Stat(filepath.Join(native, ".agents", "skills", "role", "SKILL.md")); err == nil {
				t.Fatal("temporary Codex skills must not land in the shared user native home")
			}

			if err := os.WriteFile(releaseA, []byte("1\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-doneA:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(hostStepLimit):
				t.Fatal("first session did not finish")
			}
			if _, err := os.Stat(pathA); err == nil {
				t.Fatal("finished session must remove its temporary skills")
			}
			if got, err := os.ReadFile(pathB); err != nil || string(got) != "session-b skill\n" {
				t.Fatalf("ending one session must leave the other skill: %q %v", got, err)
			}
			if err := os.WriteFile(releaseB, []byte("1\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-doneB:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(hostStepLimit):
				t.Fatal("second session did not finish")
			}
		})
	}
}

func parallelSkillPlan(host string, p Prepared, skillID, body string) ([]adapter.ProjectionFile, adapter.LaunchPlan) {
	if host == adapter.HostCodex {
		return []adapter.ProjectionFile{{
			RelPath: "codex-user-home/.agents/skills/" + skillID + "/SKILL.md", Class: adapter.DestHostPrivate, Content: []byte(body),
		}}, adapter.LaunchPlan{
			WorkingDirClass: adapter.DestWorkingDir,
			Env: map[string]string{
				"HOME":       adapter.PrivateToken + "/codex-user-home",
				"CODEX_HOME": adapter.UserHomeToken + "/.codex",
			},
		}
	}
	return []adapter.ProjectionFile{{
		RelPath: "skills/" + skillID + "/SKILL.md", Class: adapter.DestNativeHome, Content: []byte(body),
	}}, adapter.LaunchPlan{
		WorkingDirClass: adapter.DestWorkingDir,
		Env:             map[string]string{"KIRO_HOME": p.Private + "/kiro-home"},
	}
}

func parallelSkillPath(host string, p Prepared, skillID string) string {
	if host == adapter.HostCodex {
		return filepath.Join(p.Private, "codex-user-home", ".agents", "skills", skillID, "SKILL.md")
	}
	return filepath.Join(p.Private, "kiro-home", "skills", skillID, "SKILL.md")
}

func writeStayAliveHost(t *testing.T, ready, release string) string {
	t.Helper()
	stub := filepath.Join(t.TempDir(), "host")
	script := "#!/bin/sh\ntouch '" + ready + "'\nwhile [ -f '" + ready + "' ] && [ ! -f '" + release + "' ]; do sleep 0.05; done\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return stub
}

func TestRecoverKeepsLiveHostChildFilesAfterParentKill(t *testing.T) {
	home := t.TempDir()
	p, err := Prepare(home, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.HostID = adapter.HostKiro
	sop := filepath.Join(p.Workspace, "kiro-home", "projection", "sop.md")
	if err := os.MkdirAll(filepath.Dir(sop), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sop, []byte("live sop\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := prepareNativeSession(p); err != nil {
		t.Fatal(err)
	}
	if err := materialize(p, adapter.NativeProjectionPlan{
		Files: []adapter.ProjectionFile{{
			RelPath: "skills/demo/SKILL.md", Class: adapter.DestNativeHome, Content: []byte("session skill\n"),
		}},
	}); err != nil {
		t.Fatal(err)
	}
	host := exec.Command("sleep", "30")
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = host.Process.Kill()
		_, _ = host.Process.Wait()
	})
	if err := writeHostPID(p.Root, host.Process.Pid); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(liveLockPath(p.Root), []byte("999999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !runIsLive(p.Root) {
		t.Fatal("living host child must keep the run live after the parent pid is gone")
	}

	rep, err := RecoverLeftovers(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Recovered)+len(rep.Quarantined) != 0 {
		t.Fatalf("live host child must keep the run: %+v", rep)
	}
	if got, err := os.ReadFile(sop); err != nil || string(got) != "live sop\n" {
		t.Fatalf("SOP: %q %v", got, err)
	}
	skill := filepath.Join(p.Private, "kiro-home", "skills", "demo", "SKILL.md")
	if got, err := os.ReadFile(skill); err != nil || string(got) != "session skill\n" {
		t.Fatalf("skill: %q %v", got, err)
	}

	if err := host.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_, _ = host.Process.Wait()
	deadline := time.Now().Add(2 * time.Second)
	for pidAlive(host.Process.Pid) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	rep, err = RecoverLeftovers(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Recovered) != 1 {
		t.Fatalf("after host exit: %+v", rep)
	}
	if _, err := os.Stat(skill); err == nil {
		t.Fatal("dead session leftovers must be cleaned")
	}
	if _, err := os.Stat(sop); err == nil {
		t.Fatal("dead session SOP must be cleaned with the run workspace")
	}
}

func hostReport(host string) compatibility.Report {
	r := sampleReport()
	r.Host.ID = host
	r.Adapter.ID = host
	return r
}

func homeEnv(userHome string) func(string) string {
	return func(k string) string {
		switch k {
		case "HOME":
			return userHome
		case "PATH":
			return "/bin:/usr/bin"
		default:
			return ""
		}
	}
}

// hostStepLimit leaves room for a busy machine.
const hostStepLimit = 15 * time.Second

func waitForFile(t *testing.T, path string, done <-chan error) {
	t.Helper()
	deadline := time.After(hostStepLimit)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("host exited before ready: %v", err)
		case <-deadline:
			t.Fatal("host did not start")
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}
}
