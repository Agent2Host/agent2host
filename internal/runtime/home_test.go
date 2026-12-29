package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
)

func TestValidateHome(t *testing.T) {
	home := filepath.Join(t.TempDir(), "trial")
	if err := ValidateHome(home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("validation created home: %v", err)
	}
	for _, name := range []string{"", "space", "runs", "records", "quarantine", "auth-profiles", "host-auth"} {
		if err := os.Mkdir(filepath.Join(home, name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := ValidateHome(home); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".DS_Store"), []byte("macOS"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateHome(home); err != nil {
		t.Fatal(err)
	}
}

func TestValidateHomeRejectsUnrelatedFilesAndWrongTypes(t *testing.T) {
	for _, tc := range []struct{ name, kind string }{
		{"notes.md", "file"}, {"Documents", "dir"}, {"records", "file"},
		{".DS_Store", "dir"}, {".DS_Store", "symlink"}, {"space", "symlink"},
		{"runs", "symlink"}, {"records", "symlink"}, {"auth-profiles", "symlink"},
	} {
		t.Run(tc.name+"-"+tc.kind, func(t *testing.T) {
			home := t.TempDir()
			path := filepath.Join(home, tc.name)
			var err error
			switch tc.kind {
			case "file":
				err = os.WriteFile(path, []byte("keep"), 0o600)
			case "dir":
				err = os.Mkdir(path, 0o700)
			case "symlink":
				err = os.Symlink(t.TempDir(), path)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := ValidateHome(home); err == nil || !strings.Contains(err.Error(), tc.name) ||
				!strings.Contains(err.Error(), filepath.Join(home, ".a2h")) {
				t.Fatalf("expected rejection with a safe alternative, got %v", err)
			}
		})
	}
}

func TestCheckWorkRootOutsideHome(t *testing.T) {
	parent := t.TempDir()
	home := filepath.Join(parent, ".a2h")
	if err := CheckWorkRootOutsideHome(home, filepath.Join(home, "future")); err == nil {
		t.Fatal("accepted a fixed work root in a pending data directory")
	}
	if err := os.MkdirAll(filepath.Join(home, "runs"), 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(parent, "alias")
	if err := os.Symlink(home, alias); err != nil {
		t.Fatal(err)
	}
	inside := []string{home, filepath.Join(home, "runs"), alias, filepath.Join(alias, "runs", "future")}
	alt := filepath.Join(parent, ".A2H")
	if _, err := os.Stat(alt); err == nil {
		inside = append(inside, filepath.Join(alt, "runs"))
	}
	for _, path := range inside {
		if err := CheckWorkRootOutsideHome(home, path); err == nil {
			t.Errorf("accepted %s inside %s", path, home)
		}
	}
	for _, path := range []string{parent, home + "-trial"} {
		if err := CheckWorkRootOutsideHome(home, path); err != nil {
			t.Error(err)
		}
	}
}

func TestRunRechecksWorkRootAfterPathChanges(t *testing.T) {
	for _, stage := range []string{"begin", "launch"} {
		t.Run(stage, func(t *testing.T) {
			home := t.TempDir()
			parent := filepath.Join(t.TempDir(), "parent")
			project := filepath.Join(parent, "runs")
			if err := os.MkdirAll(project, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(runsDir(home), 0o700); err != nil {
				t.Fatal(err)
			}
			_, res, err := PrepareContext(home, project, ContextRun)
			if err != nil {
				t.Fatal(err)
			}
			var prep Prepared
			if stage == "launch" {
				prep, err = BeginRun(res)
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Rename(parent, parent+"-old"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(home, parent); err != nil {
				t.Fatal(err)
			}
			if stage == "begin" {
				if _, err := BeginRun(res); err == nil || !strings.Contains(err.Error(), "Agent2Host home") {
					t.Fatalf("BeginRun returned %v", err)
				}
				return
			}
			report := hostReport(adapter.HostClaudeCode)
			auth := mustAuth(report, adapter.Plans{
				Projection: adapter.NativeProjectionPlan{Files: sessionFiles(adapter.HostClaudeCode)},
				Launch:     adapter.LaunchPlan{Executable: "/usr/bin/true", WorkingDirClass: adapter.DestWorkingDir},
			})
			out, err := Execute(prep, auth, report, ExecOpts{
				Getenv: homeEnv(t.TempDir()), OnHostStarting: func() { t.Error("announced an unsafe launch") },
			})
			if err == nil || out.Class != ClassPreLaunch || out.Stage != "work_root" {
				t.Fatalf("outcome %+v, error %v", out, err)
			}
		})
	}
}
