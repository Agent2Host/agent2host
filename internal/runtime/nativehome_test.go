package runtime

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agent2host/agent2host/internal/adapter"
)

func recoverOnly(home string) error {
	_, err := RecoverLeftovers(home)
	return err
}

// treeState records name, type, mode, time and content of everything below root.
func treeState(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := os.Lstat(path)
		if err != nil {
			return err
		}
		state := fi.Mode().String() + fi.ModTime().String()
		if fi.Mode().IsRegular() {
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			state += string(body)
		}
		out[path] = state
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sameTree(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func populatedUserHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	// Claude Code would prefer the user's own Skill, so that case is refused
	// before launch. See TestSessionNameConflicts.
	for _, dir := range []string{".kiro", ".gemini", ".agents"} {
		// Same Skill ID as the session: the user's copy must survive.
		writeTestFile(t, filepath.Join(home, dir, "skills", "demo", "SKILL.md"), "user skill\n")
	}
	writeTestFile(t, filepath.Join(home, ".kiro", "settings", "cli.json"), "{}\n")
	writeTestFile(t, filepath.Join(home, ".ssh", "config"), "Host example\n")
	return home
}

func sessionFiles(host string) []adapter.ProjectionFile {
	class := adapter.DestHostPrivate
	if host == adapter.HostKiro {
		class = adapter.DestNativeHome
	}
	return []adapter.ProjectionFile{{RelPath: "skills/demo/SKILL.md", Class: class, Content: []byte("session skill\n")}}
}

func TestSessionLeavesUserHomeUnchanged(t *testing.T) {
	for _, host := range []string{adapter.HostClaudeCode, adapter.HostKiro, adapter.HostCodex, adapter.HostAntigravityCLI} {
		for name, script := range map[string]string{"success": "exit 0", "host failure": "exit 7", "missing executable": ""} {
			userHome := populatedUserHome(t)
			before := treeState(t, userHome)
			home := t.TempDir()
			p, err := Prepare(home, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			exe := filepath.Join(t.TempDir(), "host")
			if script != "" {
				if err := os.WriteFile(exe, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			plans := adapter.Plans{
				Projection: adapter.NativeProjectionPlan{HostID: host, Files: sessionFiles(host)},
				Launch:     adapter.LaunchPlan{Executable: exe, WorkingDirClass: adapter.DestWorkingDir},
			}
			if host == adapter.HostCodex {
				real, err := filepath.EvalSymlinks(userHome)
				if err != nil {
					t.Fatal(err)
				}
				plans.Launch.TurnedOff = []string{filepath.Join(real, ".agents", "skills", "demo", "SKILL.md")}
			}
			_, err = Execute(p, mustAuth(hostReport(host), plans), hostReport(host), ExecOpts{Getenv: homeEnv(userHome)})
			if (err != nil) != (script == "") {
				t.Fatalf("%s %s: %v", host, name, err)
			}
			if !sameTree(before, treeState(t, userHome)) {
				t.Errorf("%s %s: user home changed", host, name)
			}
			if left, _ := os.ReadDir(runsDir(home)); len(left) != 0 {
				t.Errorf("%s %s: run directory left behind", host, name)
			}
		}
	}
}

func TestCrashRecoveryDoesNotFollowLinksOutOfTheRun(t *testing.T) {
	for _, host := range []string{adapter.HostKiro, adapter.HostCodex} {
		userHome := populatedUserHome(t)
		home := t.TempDir()
		p, err := Prepare(home, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		p.HostID, p.UserHome = host, userHome
		if host == adapter.HostCodex {
			// Codex links the user's other Skills into its session home.
			writeTestFile(t, filepath.Join(userHome, ".agents", "skills", "mine", "SKILL.md"), "mine\n")
		}
		before := treeState(t, userHome)
		if err := prepareNativeSession(p); err != nil {
			t.Fatal(err)
		}
		if err := materialize(p, adapter.NativeProjectionPlan{Files: sessionFiles(host)}); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(userHome, ".ssh"), filepath.Join(p.Workspace, "link")); err != nil {
			t.Fatal(err)
		}
		simulateCrashedLock(t, p)
		rep, err := RecoverLeftovers(home)
		if err != nil || len(rep.Recovered) != 1 {
			t.Fatalf("%s: %+v %v", host, rep, err)
		}
		if _, err := os.Stat(p.Root); !os.IsNotExist(err) {
			t.Errorf("%s: crashed run left behind", host)
		}
		if !sameTree(before, treeState(t, userHome)) {
			t.Errorf("%s: user home changed", host)
		}
	}
}

func TestSecretWipeDoesNotWriteThroughLinks(t *testing.T) {
	p, err := Prepare(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	secret := "synthetic-secret"
	outside := filepath.Join(t.TempDir(), "user.txt")
	writeTestFile(t, outside, secret)
	plan := adapter.NativeProjectionPlan{Files: []adapter.ProjectionFile{
		{RelPath: "mcp.json", Class: adapter.DestHostPrivate, Content: []byte(`{"env":{"T":"` + adapter.SecretPlaceholder("T") + `"}}`)},
		{RelPath: "plain.md", Class: adapter.DestProjection, Content: []byte("text\n")},
	}}
	// The session may also link a whole folder that holds a planned file.
	linkedDir := t.TempDir()
	inLinked := filepath.Join(linkedDir, "server.py")
	writeTestFile(t, inLinked, secret)
	plan.Files = append(plan.Files, adapter.ProjectionFile{RelPath: "mcp/server.py", Class: adapter.DestProjection, Content: []byte("x")})
	if err := os.Symlink(linkedDir, filepath.Join(p.Workspace, "mcp")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(p.Private, "mcp.json"), filepath.Join(p.Workspace, "plain.md")} {
		if err := os.Symlink(outside, path); err != nil {
			t.Fatal(err)
		}
	}
	if err := wipeSecrets(p, plan, map[string]string{"T": secret}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(outside); string(got) != secret {
		t.Fatalf("file outside the run was rewritten: %q", got)
	}
	if got, _ := os.ReadFile(inLinked); string(got) != secret {
		t.Fatalf("file in a linked folder was rewritten: %q", got)
	}
}

// Each failure must run each cleanup action once and leave one final record.
func TestExecuteCleansUpOnce(t *testing.T) {
	boom := errors.New("boom")
	for name, tc := range map[string]struct {
		wipeErr, deleteErr          error
		missingSecret, badLaunch    bool
		wipes, deletes, quarantines int
		stage                       string
	}{
		"normal exit":        {wipes: 1, deletes: 1, stage: "host"},
		"pre-launch failure": {missingSecret: true, deletes: 1, stage: "secrets"},
		"launch failure":     {badLaunch: true, wipes: 1, deletes: 1, stage: "launch"},
		"wipe failure":       {wipeErr: boom, wipes: 1, quarantines: 1, stage: "wipe_secrets"},
		"delete failure":     {deleteErr: boom, wipes: 1, deletes: 1, quarantines: 1, stage: "cleanup"},
		"launch and delete":  {badLaunch: true, deleteErr: boom, wipes: 1, deletes: 1, quarantines: 1, stage: "cleanup"},
	} {
		t.Run(name, func(t *testing.T) {
			var wipes, deletes, quarantines int
			oldWipe, oldDelete, oldQuarantine := wipeSecretsAfterRun, deleteWorkspaceAfterRun, quarantineAfterRun
			t.Cleanup(func() {
				wipeSecretsAfterRun, deleteWorkspaceAfterRun, quarantineAfterRun = oldWipe, oldDelete, oldQuarantine
			})
			wipeSecretsAfterRun = func(p Prepared, plan adapter.NativeProjectionPlan, v map[string]string) error {
				wipes++
				if tc.wipeErr != nil {
					return tc.wipeErr
				}
				return oldWipe(p, plan, v)
			}
			deleteWorkspaceAfterRun = func(p Prepared) error {
				deletes++
				if tc.deleteErr != nil {
					return tc.deleteErr
				}
				return oldDelete(p)
			}
			quarantineAfterRun = func(p Prepared) error { quarantines++; return oldQuarantine(p) }

			home := t.TempDir()
			p, err := Prepare(home, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			exe := "/usr/bin/true"
			if tc.badLaunch {
				exe = filepath.Join(t.TempDir(), "missing")
			}
			launch := adapter.LaunchPlan{Executable: exe}
			if tc.missingSecret {
				launch.Secrets = []adapter.SecretRef{{Name: "ABSENT_TOKEN", Consumer: "/environment", Required: true}}
			}
			report := hostReport(adapter.HostClaudeCode)
			out, err := Execute(p, mustAuth(report, adapter.Plans{Launch: launch}), report, ExecOpts{Getenv: homeEnv(t.TempDir())})
			if out.Stage != tc.stage || (err == nil) != (name == "normal exit") {
				t.Fatalf("stage %q err %v", out.Stage, err)
			}
			if wipes != tc.wipes || deletes != tc.deletes || quarantines != tc.quarantines {
				t.Fatalf("wipes %d deletes %d quarantines %d", wipes, deletes, quarantines)
			}
			recs, rerr := listRecords(home)
			if rerr != nil || len(recs) != 1 || recs[0].rec.Stage != tc.stage {
				t.Fatalf("records %+v %v", recs, rerr)
			}
			if err != nil && recs[0].rec.Error != err.Error() {
				t.Fatalf("record %q does not match returned error %q", recs[0].rec.Error, err)
			}
			kept, _ := os.ReadDir(quarantineDir(home))
			if len(kept) != tc.quarantines {
				t.Fatalf("%d quarantined directories", len(kept))
			}
			if left, _ := os.ReadDir(runsDir(home)); len(left) != 0 {
				t.Fatal("run directory left in runs")
			}
		})
	}
}

func TestRecoverSkipsRunThatIsStillStarting(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(runsDir(home), "starting")
	if err := os.MkdirAll(root, 0o750); err != nil {
		t.Fatal(err)
	}
	if rep, err := RecoverLeftovers(home); err != nil || len(rep.Recovered) != 0 {
		t.Fatalf("a run without a begun mark was taken: %+v %v", rep, err)
	}
	old := time.Now().Add(-2 * startGrace)
	if err := os.Chtimes(root, old, old); err != nil {
		t.Fatal(err)
	}
	if rep, err := RecoverLeftovers(home); err != nil || len(rep.Recovered) != 1 {
		t.Fatalf("an abandoned start was kept: %+v %v", rep, err)
	}
}

func TestParallelStartAndFinish(t *testing.T) {
	home := t.TempDir()
	report := hostReport(adapter.HostClaudeCode)
	const workers, rounds = 12, 25
	errs := make(chan error, workers)
	for range workers {
		go func() {
			for range rounds {
				p, err := Prepare(home, home)
				if err == nil {
					_, err = Execute(p, mustAuth(report, adapter.Plans{
						Projection: adapter.NativeProjectionPlan{Files: sessionFiles(adapter.HostClaudeCode)},
						Launch:     adapter.LaunchPlan{Executable: "/usr/bin/true"},
					}), report, ExecOpts{Getenv: homeEnv(home)})
				}
				if err != nil {
					errs <- err
					return
				}
			}
			errs <- nil
		}()
	}
	for range workers {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if q, _ := os.ReadDir(quarantineDir(home)); len(q) != 0 {
		t.Errorf("%d runs quarantined", len(q))
	}
}
